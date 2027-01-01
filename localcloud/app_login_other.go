//go:build !linux && !windows

package main

import "errors"

func loginRegistration(string, *bool) (bool, error) {
	return false, errors.New("desktop login startup is supported only on Linux and Windows")
}
