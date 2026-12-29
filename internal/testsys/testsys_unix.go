//go:build unix

// Package testsys provides Unix-only test helpers (umask, FIFO creation)
// with no-op or erroring fallbacks on other platforms, so tests using them
// compile everywhere.
package testsys

import "syscall"

// Umask sets the process umask to n and returns a restore function.
func Umask(n int) (restore func()) {
	old := syscall.Umask(n)
	return func() { syscall.Umask(old) }
}

// Mkfifo creates a FIFO at path.
func Mkfifo(path string) error {
	return syscall.Mkfifo(path, 0o600)
}
