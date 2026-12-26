package keyring

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestDBusMissingEntryUsesErrorName(t *testing.T) {
	for _, name := range []string{"ServiceUnknown", "NameHasNoOwner", "UnknownObject", "AccessDenied"} {
		err := dbus.Error{Name: "org.freedesktop.DBus.Error." + name, Body: []any{"The name org.freedesktop.secrets was not provided by any .service files"}}
		if got := isDBusMissingEntryError(err); got != (name != "AccessDenied") {
			t.Fatalf("%s: missing = %v", name, got)
		}
	}
}
