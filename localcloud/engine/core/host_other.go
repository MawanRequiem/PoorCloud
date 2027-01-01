//go:build !linux && !windows

package core

func readHostCounters() (*cpuTimes, *int64) { return nil, nil }
