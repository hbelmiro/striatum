//go:build !unix

package testsys

import "errors"

// Umask is a no-op on non-Unix platforms; the returned restore is a no-op too.
func Umask(_ int) (restore func()) { return func() {} }

// Mkfifo always fails on non-Unix platforms; callers are expected to skip.
func Mkfifo(_ string) error { return errors.New("mkfifo not supported on this platform") }
