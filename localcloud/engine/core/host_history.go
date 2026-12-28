package core

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const hostHistoryInterval = time.Minute
const maxHostDayBytes = 1024 * 1024
const hostDayLayout = "2006-01-02"

var hostHistoryMu sync.Mutex

func CollectHostHistory(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(hostHistoryInterval)
	defer ticker.Stop()
	failed := false
	for {
		if ctx.Err() != nil {
			return
		}
		dir, err := GetStorageDir()
		if err == nil {
			hostHistoryMu.Lock()
			err = appendHostHistory(filepath.Join(dir, "host-metrics"), SampleHost())
			hostHistoryMu.Unlock()
		}
		if err != nil && !failed {
			report(err)
		}
		failed = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func LoadHostHistory() ([]HostDayRollup, error) {
	dir, err := GetStorageDir()
	if err != nil {
		return nil, err
	}
	hostHistoryMu.Lock()
	defer hostHistoryMu.Unlock()
	return readHostHistory(filepath.Join(dir, "host-metrics"), time.Now())
}

func appendHostHistory(dir string, sample HostSample) error {
	return appendDailyHistory(dir, time.UnixMilli(sample.Timestamp), maxHostDayBytes, sample)
}

func appendDailyHistory(dir string, at time.Time, maxBytes int64, sample interface{}) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	at = at.UTC()
	if err := pruneHostHistory(dir, at); err != nil {
		return err
	}
	line, err := json.Marshal(sample)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(dir, at.Format(hostDayLayout)+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err == nil {
		if info.Size()+int64(len(line))+2 > maxBytes {
			err = fmt.Errorf("daily metrics history reached its size limit")
		} else {
			// A leading newline isolates any interrupted previous write.
			_, err = file.Write(append(append([]byte{'\n'}, line...), '\n'))
		}
	}
	return errors.Join(err, file.Close())
}

func pruneHostHistory(dir string, now time.Time) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	oldest := now.UTC().AddDate(0, 0, -6).Format(hostDayLayout)
	for _, entry := range entries {
		day, ok := strings.CutSuffix(entry.Name(), ".jsonl")
		if _, err := time.Parse(hostDayLayout, day); !ok || err != nil || day >= oldest || !entry.Type().IsRegular() {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func readHostHistory(dir string, now time.Time) ([]HostDayRollup, error) {
	var samples []HostSample
	if err := readDailyHistory(dir, now, maxHostDayBytes, func(line []byte) {
		var sample HostSample
		if json.Unmarshal(line, &sample) == nil && sample.Timestamp > 0 {
			samples = append(samples, sample)
		}
	}); err != nil {
		return nil, err
	}
	return RollupHostSamples(samples, now.UnixMilli(), 2*hostHistoryInterval), nil
}

func readDailyHistory(dir string, now time.Time, maxBytes int64, receive func([]byte)) error {
	return readDailyHistoryBounded(dir, now, maxBytes, 0, receive)
}

func readDailyHistoryBounded(dir string, now time.Time, maxBytes int64, maxObservations int, receive func([]byte)) error {
	if err := pruneHostHistory(dir, now); err != nil {
		return err
	}
	observations := 0
	for daysAgo := 6; daysAgo >= 0; daysAgo-- {
		path := filepath.Join(dir, now.UTC().AddDate(0, 0, -daysAgo).Format(hostDayLayout)+".jsonl")
		file, err := os.Open(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		info, statErr := file.Stat()
		if statErr == nil && info.Size() > maxBytes {
			statErr = fmt.Errorf("daily metrics history exceeds its size limit")
		}
		if statErr == nil {
			scanner := bufio.NewScanner(io.LimitReader(file, maxBytes))
			for scanner.Scan() {
				if maxObservations > 0 && observations >= maxObservations {
					statErr = fmt.Errorf("daily history exceeds %d observations", maxObservations)
					break
				}
				observations++
				receive(scanner.Bytes())
			}
			statErr = errors.Join(statErr, scanner.Err())
		}
		if err := errors.Join(statErr, file.Close()); err != nil {
			return err
		}
	}
	return nil
}
