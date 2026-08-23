package core

import (
	"fmt"
	"net"
	"testing"
)

func TestCheckPort(t *testing.T) {
	if _, err := CheckPort(0); err == nil {
		t.Fatal("port 0 must be rejected by ValidatePort")
	}

	ln, listenErr := net.Listen("tcp4", "127.0.0.1:0")
	if listenErr != nil {
		t.Skip("cannot bind test listener")
	}
	defer ln.Close()
	busyPort := ln.Addr().(*net.TCPAddr).Port

	if free, _ := CheckPort(busyPort); free {
		t.Fatalf("port %d is bound but reported free", busyPort)
	}

	// Find a definitely-free port above the busy one for the positive case.
	for candidate := busyPort + 1; candidate < busyPort+200; candidate++ {
		l2, e := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", candidate))
		if e != nil {
			continue
		}
		l2.Close()
		ok, err := CheckPort(candidate)
		if err != nil || !ok {
			t.Fatalf("expected %d free, got free=%v err=%v", candidate, ok, err)
		}
		return
	}
	t.Log("no provably-free candidate found; positive case skipped")
}

func TestNextFreePort(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skip("cannot bind test listener")
	}
	defer ln.Close()
	busy := ln.Addr().(*net.TCPAddr).Port

	got := NextFreePort(busy)
	if got == busy {
		t.Fatalf("NextFreePort returned the busy port %d", busy)
	}
	if got < busy || got > busy+50 {
		t.Fatalf("NextFreePort = %d, want within (%d, %d]", got, busy, busy+50)
	}
}
