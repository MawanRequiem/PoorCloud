//go:build unix

package projects

import (
	"os"

	"golang.org/x/sys/unix"
)

func environmentFileReadFlags() int { return os.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW }
