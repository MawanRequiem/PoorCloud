//go:build !unix

package projects

import "os"

func environmentFileReadFlags() int { return os.O_RDONLY }
