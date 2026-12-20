package core

import "testing"

func TestNotificationsGroupAndPersistReadState(t *testing.T) {
	SetStorageDir(t.TempDir())
	t.Cleanup(ResetStorageDir)
	if err := RecordNotification("p", "s", "oom", "Memory cap exceeded"); err != nil {
		t.Fatal(err)
	}
	if err := RecordNotification("p", "s", "oom", "Memory cap exceeded"); err != nil {
		t.Fatal(err)
	}
	items, err := ListNotifications()
	if err != nil || len(items) != 1 || items[0].Count != 2 || items[0].Read {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	if err := MarkNotificationsRead(); err != nil {
		t.Fatal(err)
	}
	items, err = ListNotifications()
	if err != nil || !items[0].Read {
		t.Fatalf("read state=%+v %v", items, err)
	}
	if err := RecordNotification("p", "s", "oom", "Memory cap exceeded"); err != nil {
		t.Fatal(err)
	}
	items, err = ListNotifications()
	if err != nil || items[0].Read || items[0].Count != 3 {
		t.Fatalf("new alert=%+v %v", items, err)
	}
}
