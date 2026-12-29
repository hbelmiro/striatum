//go:build unix

package installer

import (
	"os"
	"syscall"
)

// rootOpenNonBlock opens name relative to the cache root without following
// symlinks out of it (os.Root enforces that). O_NONBLOCK keeps a FIFO or
// device file swapped in between the directory read and this open from
// blocking; the caller re-checks the opened file with f.Stat before reading.
func rootOpenNonBlock(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
