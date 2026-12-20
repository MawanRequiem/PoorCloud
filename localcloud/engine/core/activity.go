package core

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Activity records structured lifecycle metadata, never logs or credentials.
type Activity struct {
	ProjectID   string `json:"projectID"`
	ServiceID   string `json:"serviceID,omitempty"`
	OperationID string `json:"operationID,omitempty"`
	Kind        string `json:"kind"`
	Status      string `json:"status"`
	Timestamp   int64  `json:"timestamp"`
}

var activityMu sync.Mutex

func activityDir(journal string) (string, error) {
	if journal != "events" && journal != "deployments" {
		return "", fmt.Errorf("unknown activity journal")
	}
	base, err := GetStorageDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "activity", journal), nil
}

func RecordActivity(journal string, event Activity) error {
	dir, err := activityDir(journal)
	if err != nil {
		return err
	}
	now := time.Now()
	event.Timestamp = now.UnixMilli()
	activityMu.Lock()
	defer activityMu.Unlock()
	return appendDailyHistory(dir, now, 1<<20, event)
}

func ListActivity(journal, projectID string) ([]Activity, error) {
	dir, err := activityDir(journal)
	if err != nil {
		return nil, err
	}
	activityMu.Lock()
	defer activityMu.Unlock()
	var out []Activity
	err = readDailyHistory(dir, time.Now(), 1<<20, func(line []byte) {
		var item Activity
		if json.Unmarshal(line, &item) == nil && item.ProjectID == projectID && item.Timestamp > 0 {
			if len(out) == 500 {
				copy(out, out[1:])
				out = out[:499]
			}
			out = append(out, item)
		}
	})
	slices.Reverse(out)
	return out, err
}
