package installer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hbelmiro/striatum/internal/testsys"
)

// A world-writable file in the source must not keep that mode in the
// install target: the copied file's permissions are masked on copy.
func TestInstallMemoryToTarget_MasksInsecureMode(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "feedback_testing.md"), []byte("# x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(cacheDir, "feedback_testing.md"), 0o7777); err != nil {
		t.Fatal(err)
	}
	// Process-wide umask dance: safe because no test in this package uses t.Parallel.
	restoreUmask := testsys.Umask(0o000)
	defer restoreUmask()

	dest := t.TempDir()
	if err := InstallMemoryToTarget(cacheDir, dest, "my-memory", []string{"feedback_testing.md"}); err != nil {
		t.Fatalf("InstallMemoryToTarget: %v", err)
	}
	info, err := os.Stat(filepath.Join(dest, "my-memory", "feedback_testing.md"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode(); perm&0o7000 != 0 || perm.Perm()&0o022 != 0 {
		t.Errorf("installed mode = %o, want group/world write and set*id bits stripped", perm)
	}
}

// A symlinked spec file in the cache must be rejected, not dereferenced:
// its out-of-cache target contents must not leak into the memory dir.
func TestInstallMemoryToTarget_RejectsSymlink(t *testing.T) {
	cacheDir := t.TempDir()
	outsideDir := t.TempDir()
	secretPath := filepath.Join(outsideDir, "secret.md")
	if err := os.WriteFile(secretPath, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(cacheDir, "leak.md")); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	err := InstallMemoryToTarget(cacheDir, dest, "my-memory", []string{"leak.md"})
	if err == nil {
		t.Fatal("InstallMemoryToTarget with symlinked spec file want error, got nil")
	}
	if _, statErr := os.Lstat(filepath.Join(dest, "my-memory", "leak.md")); statErr == nil {
		t.Error("symlink target contents must not land in memory dir")
	}
}

// Same for the generic install path.
func TestInstallToTarget_MasksInsecureMode(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("# x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(cacheDir, "SKILL.md"), 0o7777); err != nil {
		t.Fatal(err)
	}
	// Process-wide umask dance: safe because no test in this package uses t.Parallel.
	restoreUmask := testsys.Umask(0o000)
	defer restoreUmask()

	targetDir := t.TempDir()
	if err := InstallToTarget(cacheDir, targetDir, "my-skill"); err != nil {
		t.Fatalf("InstallToTarget: %v", err)
	}
	info, err := os.Stat(filepath.Join(targetDir, "my-skill", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode(); perm&0o7000 != 0 || perm.Perm()&0o022 != 0 {
		t.Errorf("installed mode = %o, want group/world write and set*id bits stripped", perm)
	}
}

// A failed memory install must leave a previously installed memory intact.
func TestInstallMemoryToTarget_FailurePreservesExistingInstall(t *testing.T) {
	dest := t.TempDir()
	target := filepath.Join(dest, "my-memory")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep.md"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "keep.md"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretPath := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secretPath, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(cacheDir, "leak.md")); err != nil {
		t.Fatal(err)
	}

	if err := InstallMemoryToTarget(cacheDir, dest, "my-memory", []string{"keep.md", "leak.md"}); err == nil {
		t.Fatal("InstallMemoryToTarget want error for symlinked spec file, got nil")
	}
	data, err := os.ReadFile(filepath.Join(target, "keep.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "old" {
		t.Errorf("existing memory install destroyed by failed install; keep.md = %q", data)
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "my-memory" {
			t.Errorf("leftover staging dir %q after failed install", e.Name())
		}
	}
}

// A FIFO in the cache must be rejected by the memory install path without
// hanging, even though no writer ever opens it.
func TestInstallMemoryToTarget_RejectsFIFO(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "keep.md"), []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifoPath := filepath.Join(cacheDir, "pipe.md")
	if err := testsys.Mkfifo(fifoPath); err != nil {
		t.Skipf("cannot create FIFO: %v", err)
	}

	dest := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- InstallMemoryToTarget(cacheDir, dest, "my-memory", []string{"keep.md", "pipe.md"})
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("InstallMemoryToTarget with FIFO in cache want error, got nil")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("InstallMemoryToTarget hung on FIFO; opens must be nonblocking")
	}
}

// Same for the MEMORY.md index builder.
func TestBuildMemoryIndexEntries_RejectsFIFO(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "ok.md"), []byte("---\nname: ok\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := testsys.Mkfifo(filepath.Join(cacheDir, "pipe.md")); err != nil {
		t.Skipf("cannot create FIFO: %v", err)
	}
	done := make(chan []MemoryIndexEntry, 1)
	go func() { done <- BuildMemoryIndexEntries(cacheDir, "my-memory", []string{"ok.md", "pipe.md"}) }()
	select {
	case entries := <-done:
		for _, e := range entries {
			if e.RelPath == "my-memory/pipe.md" {
				t.Errorf("FIFO leaked into MEMORY.md index: %+v", e)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("BuildMemoryIndexEntries hung on FIFO; opens must be nonblocking")
	}
}
