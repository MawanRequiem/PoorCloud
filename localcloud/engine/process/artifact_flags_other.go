//go:build !unix

package process

import "os"

func artifactReadFlags() int { return os.O_RDONLY }
