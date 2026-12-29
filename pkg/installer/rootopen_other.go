//go:build !unix

package installer

import "os"

// rootOpenNonBlock opens name relative to the cache root. O_NONBLOCK is
// unavailable off Unix, so a swapped-in FIFO could block the open here; the
// caller still re-checks the opened file with f.Stat before reading. Release
// builds target Unix (see .goreleaser.yaml goos: darwin, linux).
func rootOpenNonBlock(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}
