//go:build !linux && !windows

package projects

import "errors"

func dockerHostKeyringPaths(string) ([]string, error) { return nil, nil }
func localDockerBindRoot(string, uint64) bool         { return false }
func dockerBindEntry(string) (uint64, bool, error) {
	return 0, false, errors.New("Docker bind validation unavailable on this host")
}
