package core

import (
	"fmt"
	"net"
)

// CheckPort reports whether port is free to bind on localhost.
// false means some process already owns it.
func CheckPort(port int) (bool, error) {
	if err := ValidatePort(port); err != nil {
		return false, err
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false, nil // busy
	}
	_ = ln.Close()
	return true, nil
}

// NextFreePort returns the first free port at or above start, scanning up to
// 50 candidates. Returns start unchanged if nothing is free in that range.
func NextFreePort(start int) int {
	for p := start; p < start+50 && p <= 65535; p++ {
		if free, err := CheckPort(p); err == nil && free {
			return p
		}
	}
	return start
}
