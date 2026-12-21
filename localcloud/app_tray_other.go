//go:build !windows && !linux

package main

import (
	"context"
	"fmt"

	"localcloud/engine/core"
)

func launchVerifiedUpdate(string, core.ReleaseAsset) error {
	return fmt.Errorf("installation is unavailable on this platform")
}

func runNativeTray(ctx context.Context, available func(bool), action func(int), summary func() string) {
	available(false)
}
