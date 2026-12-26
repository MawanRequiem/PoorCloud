package process

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestLogArchiveRestrictsInheritedWindowsGrants(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FR;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := filepath.Join(dir, logArchivePrefix("project")+now.UTC().Format("2006-01-02")+"-old.jsonl")
	if err := os.WriteFile(old, []byte("\n"), 0600); err != nil {
		t.Fatal(err)
	}
	EnableLogArchive(dir, func(err error) { t.Error(err) })
	t.Cleanup(func() { EnableLogArchive("", nil) })
	retainLogBatch("project", []LogLineEntry{{Seq: 1, Timestamp: now.UnixMilli(), Text: "private"}})
	retainLogBatch("other", []LogLineEntry{{Seq: 2, Timestamp: now.UnixMilli(), Text: "new"}})
	entries, err := loadArchivedLogs("project", "", false)
	if err != nil || len(entries) != 1 || entries[0].Text != "private" {
		t.Fatalf("replay: %v %v", entries, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 2 {
		t.Fatalf("segments: %v %v", files, err)
	}
	for _, path := range []string{dir, old, filepath.Join(dir, files[0].Name()), filepath.Join(dir, files[1].Name())} {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(sd.String(), ";;;WD)") {
			t.Fatalf("%s still grants Everyone access", filepath.Base(path))
		}
	}
}
