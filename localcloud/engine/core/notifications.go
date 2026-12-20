package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Notification struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectID"`
	ServiceID string `json:"serviceID,omitempty"`
	Kind      string `json:"kind"`
	Message   string `json:"message"`
	Timestamp int64  `json:"timestamp"`
	Count     int    `json:"count"`
	Read      bool   `json:"read"`
}

var notificationMu sync.Mutex

func loadNotifications() (string, []Notification, error) {
	dir, err := GetStorageDir()
	if err != nil {
		return "", nil, err
	}
	path := filepath.Join(dir, "notifications.json")
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return path, []Notification{}, nil
	}
	if err != nil {
		return path, nil, err
	}
	if info.Size() > 2<<20 {
		return path, nil, fmt.Errorf("notification journal exceeds size limit")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return path, nil, err
	}
	var items []Notification
	err = json.Unmarshal(data, &items)
	return path, items, err
}
func saveNotifications(path string, items []Notification) error {
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".notifications-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
func RecordNotification(projectID, serviceID, kind, message string) error {
	notificationMu.Lock()
	defer notificationMu.Unlock()
	path, items, err := loadNotifications()
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	if len(message) > 512 {
		message = message[:512]
	}
	for i := range items {
		n := &items[i]
		if n.ProjectID == projectID && n.ServiceID == serviceID && n.Kind == kind && n.Message == message && now-n.Timestamp <= int64(time.Hour/time.Millisecond) && now >= n.Timestamp {
			n.Count++
			n.Read = false
			n.Timestamp = now
			return saveNotifications(path, items)
		}
	}
	items = append(items, Notification{ID: uuid.NewString(), ProjectID: projectID, ServiceID: serviceID, Kind: kind, Message: message, Timestamp: now, Count: 1})
	if len(items) > 500 {
		items = items[len(items)-500:]
	}
	return saveNotifications(path, items)
}
func ListNotifications() ([]Notification, error) {
	notificationMu.Lock()
	defer notificationMu.Unlock()
	_, items, err := loadNotifications()
	return items, err
}
func MarkNotificationsRead() error {
	notificationMu.Lock()
	defer notificationMu.Unlock()
	path, items, err := loadNotifications()
	if err != nil {
		return err
	}
	for i := range items {
		items[i].Read = true
	}
	return saveNotifications(path, items)
}
