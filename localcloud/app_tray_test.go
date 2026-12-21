package main

import "testing"

func TestTrayCloseRequiresAvailability(t *testing.T) {
	var tray desktopTray
	hidden, restored := false, false
	if tray.hide(func() { hidden = true }) || hidden {
		t.Fatal("unavailable tray hid window")
	}
	tray.setAvailable(true, func() { restored = true })
	if !tray.hide(func() { hidden = true }) || !hidden {
		t.Fatal("available tray did not hide window")
	}
	tray.setAvailable(false, func() { restored = true })
	if !restored {
		t.Fatal("lost tray stranded hidden window")
	}
	if tray.hide(func() { t.Fatal("lost tray hid window") }) {
		t.Fatal("lost tray accepted close")
	}
}
