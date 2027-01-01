//go:build unix

package process

import (
	"golang.org/x/sys/unix"
	"os"
)

// Nonblocking prevents a regular file swapped for a FIFO from hanging the
// caller before fstat can reject it. NOFOLLOW also rejects final symlink swaps.
func artifactReadFlags() int { return os.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW }
