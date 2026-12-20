package process

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const logSegmentBytes = 4 << 20
const logProjectBytes = 100 << 20
const logArchiveBytes = 500 << 20
const logArchiveAge = 7 * 24 * time.Hour

type logArchive struct {
	dir string
}

var retainedLogs struct {
	sync.Mutex
	dir    string
	report func(error)
	failed bool
}

// EnableLogArchive is called before process startup. Live logs stay available
// if the archive cannot be written.
func EnableLogArchive(dir string, report func(error)) {
	retainedLogs.Lock()
	defer retainedLogs.Unlock()
	retainedLogs.dir, retainedLogs.report, retainedLogs.failed = dir, report, false
	globalLogStore.nextSeq.Store(time.Now().UnixMicro())
}

func retainLogBatch(project string, entries []LogLineEntry) {
	retainedLogs.Lock()
	defer retainedLogs.Unlock()
	if retainedLogs.dir == "" {
		return
	}
	err := (logArchive{dir: retainedLogs.dir}).append(project, entries, time.Now())
	if err != nil && !retainedLogs.failed && retainedLogs.report != nil {
		retainedLogs.report(err)
	}
	retainedLogs.failed = err != nil
}

func loadArchivedLogs(project, service string, exact bool) ([]LogLineEntry, error) {
	retainedLogs.Lock()
	defer retainedLogs.Unlock()
	if retainedLogs.dir == "" {
		return nil, nil
	}
	return (logArchive{dir: retainedLogs.dir}).read(project, service, exact, time.Now())
}

func logArchivePrefix(project string) string {
	return fmt.Sprintf("%x-", sha256.Sum256([]byte(project)))
}

func (a logArchive) append(project string, entries []LogLineEntry, now time.Time) error {
	if len(entries) == 0 {
		return nil
	}
	if err := os.MkdirAll(a.dir, 0700); err != nil {
		return err
	}
	var data bytes.Buffer
	data.WriteByte('\n') // isolate any interrupted previous append
	encoder := json.NewEncoder(&data)
	for _, entry := range entries {
		if err := encoder.Encode(entry); err != nil {
			return err
		}
	}
	if data.Len() > logSegmentBytes {
		return fmt.Errorf("log batch exceeds segment size")
	}
	prefix := logArchivePrefix(project)
	dayPrefix := prefix + now.UTC().Format("2006-01-02") + "-"
	files, err := a.prune(prefix, int64(data.Len()), now)
	if err != nil {
		return err
	}
	var file *os.File
	for i := len(files) - 1; i >= 0; i-- {
		item := files[i]
		if strings.HasPrefix(item.Name(), dayPrefix) && item.Size()+int64(data.Len()) <= logSegmentBytes {
			file, err = os.OpenFile(filepath.Join(a.dir, item.Name()), os.O_APPEND|os.O_WRONLY, 0)
			break
		}
	}
	if file == nil && err == nil {
		file, err = os.CreateTemp(a.dir, dayPrefix+"*.jsonl")
	}
	if err != nil {
		return err
	}
	_, err = file.Write(data.Bytes())
	return errors.Join(err, file.Close())
}

func (a logArchive) prune(prefix string, extra int64, now time.Time) ([]os.FileInfo, error) {
	entries, err := os.ReadDir(a.dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all, project int64
	var files []os.FileInfo
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || len(name) <= 71 || name[64] != '-' || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		files = append(files, info)
		all += info.Size()
		if strings.HasPrefix(name, prefix) {
			project += info.Size()
		}
	}
	slices.SortFunc(files, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	kept := files[:0]
	for _, file := range files {
		matches := strings.HasPrefix(file.Name(), prefix)
		if file.ModTime().Before(now.Add(-logArchiveAge)) || all+extra > logArchiveBytes || matches && project+extra > logProjectBytes {
			if err := os.Remove(filepath.Join(a.dir, file.Name())); err != nil {
				return nil, err
			}
			all -= file.Size()
			if matches {
				project -= file.Size()
			}
			continue
		}
		kept = append(kept, file)
	}
	return kept, nil
}

func (a logArchive) read(project, service string, exact bool, now time.Time) ([]LogLineEntry, error) {
	prefix := logArchivePrefix(project)
	files, err := a.prune(prefix, 0, now)
	if err != nil {
		return nil, err
	}
	var result []LogLineEntry
	cutoff := now.Add(-logArchiveAge).UnixMilli()
	for _, item := range files {
		if !strings.HasPrefix(item.Name(), prefix) {
			continue
		}
		file, err := os.Open(filepath.Join(a.dir, item.Name()))
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(io.LimitReader(file, logSegmentBytes))
		for scanner.Scan() {
			var entry LogLineEntry
			if json.Unmarshal(scanner.Bytes(), &entry) != nil || entry.Timestamp < cutoff || entry.Seq <= 0 || exact && entry.ServiceID != service {
				continue
			}
			result = append(result, entry)
		}
		if err := errors.Join(scanner.Err(), file.Close()); err != nil {
			return nil, err
		}
		slices.SortFunc(result, func(a, b LogLineEntry) int { return cmp.Compare(a.Seq, b.Seq) })
		if len(result) > MaxLinesPerProject {
			result = slices.Clone(result[len(result)-MaxLinesPerProject:])
		}
	}
	return result, nil
}
