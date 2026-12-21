//go:build !windows && !linux

package main

import "context"

func runNativeTray(ctx context.Context, available func(bool), action func(int), summary func() string) {
	available(false)
}
