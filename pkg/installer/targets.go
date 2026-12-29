package installer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
)

var kindToSubdir = map[string]string{
	"Skill":    "skills",
	"Prompt":   "prompts",
	"Workflow": "workflows",
}

// Targets returns the absolute path of the install directory for the given target, project path, and artifact kind.
// target must be "cursor", "claude", or "codex". kind selects the subdirectory via kindToSubdir.
// Workflow artifacts only support target "claude".
// projectPath should already be absolute when provided; if relative, it is resolved via filepath.Abs.
// When empty, the user's home directory is used.
func Targets(target, projectPath, kind string) (string, error) {
	base, ok := kindToSubdir[kind]
	if !ok {
		return "", fmt.Errorf("kind %q is not installable; installable kinds: Skill, Prompt, Workflow", kind)
	}

	switch target {
	case "cursor", "claude", "codex":
		// ok
	default:
		return "", errors.New("target must be cursor, claude, or codex")
	}

	if kind == "Workflow" && target != "claude" {
		return "", fmt.Errorf("workflow artifacts only support --target claude")
	}

	subdir := "." + target
	var baseDir string
	if projectPath != "" {
		if !filepath.IsAbs(projectPath) {
			abs, err := filepath.Abs(projectPath)
			if err != nil {
				return "", err
			}
			projectPath = abs
		}
		baseDir = filepath.Join(projectPath, subdir, base)
	} else {
		home := os.Getenv("HOME")
		if home == "" {
			var err error
			home, err = os.UserHomeDir()
			if err != nil {
				return "", err
			}
		}
		baseDir = filepath.Join(home, subdir, base)
	}
	return filepath.Clean(baseDir), nil
}

// InstallToTarget copies the contents of cacheDir to targetDir/name/ (creates or overwrites).
// The copy is staged in a sibling temp dir and swapped in via a backup rename,
// so a failure at any point does not leave a partial install and does not
// destroy a previously installed artifact.
func InstallToTarget(cacheDir, targetDir, name string) error {
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}
	return stageAndSwap(filepath.Join(targetDir, name), name+".staging-", func(staging string) error {
		return copyDir(cacheDir, staging)
	})
}

// stageAndSwap copies into a fresh sibling staging dir of dest (random name,
// so a fixed "<name>.staging" cannot collide with a legitimately installed
// artifact of that name or break concurrent installs), fixes its mode, and
// swaps it into place via backup rename. Staging is cleaned on any failure.
func stageAndSwap(dest, stagingPattern string, copy func(staging string) error) error {
	staging, err := os.MkdirTemp(filepath.Dir(dest), stagingPattern+"*")
	if err != nil {
		return err
	}
	if err := copy(staging); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	if err := os.Chmod(staging, 0o755); err != nil {
		_ = os.RemoveAll(staging)
		return fmt.Errorf("set staged install mode: %w", err)
	}
	if err := swapIntoPlace(staging, dest); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	return nil
}

// swapIntoPlace replaces dest with staging using a backup rename: dest is
// moved aside first, staging is renamed in, and only then is the backup
// removed. On a returned error the backup is restored, so dest is never left
// missing. Two caveats by construction: a hard crash between the two renames
// leaves dest missing with the old install in a "<name>.backup-*" sibling
// (rename over an existing dir is not atomically possible in Go), and
// concurrent installs of the same artifact are not serialized.
func swapIntoPlace(staging, dest string) error {
	backup, err := os.MkdirTemp(filepath.Dir(dest), filepath.Base(dest)+".backup-*")
	if err != nil {
		return err
	}
	// MkdirTemp created the backup dir; RemoveAll so Rename can replace it.
	_ = os.RemoveAll(backup)
	if _, statErr := os.Lstat(dest); statErr == nil {
		if err := os.Rename(dest, backup); err != nil {
			return fmt.Errorf("move existing install aside: %w", err)
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	if err := os.Rename(staging, dest); err != nil {
		// Roll back: restore the old install.
		if _, restoreStatErr := os.Lstat(backup); restoreStatErr == nil {
			if restoreErr := os.Rename(backup, dest); restoreErr != nil {
				return fmt.Errorf("swap staged install into place: %w (previous install left at %s: %v)", err, backup, restoreErr)
			}
		}
		return fmt.Errorf("swap staged install into place: %w", err)
	}
	_ = os.RemoveAll(backup)
	return nil
}

// RemoveFromTarget removes the directory targetDir/name. Returns nil if it does not exist.
// Returns an error if the path exists but is not a directory.
func RemoveFromTarget(targetDir, name string) error {
	p := filepath.Join(targetDir, name)
	info, err := os.Stat(p)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("path is not a directory")
	}
	return os.RemoveAll(p)
}

// CreateWorkflowSymlink creates a relative symlink at targetDir/<name>.js -> <name>/<entrypoint>.
// If a symlink already exists at that path it is replaced (idempotent). If a regular file or
// directory occupies the path an error is returned.
func CreateWorkflowSymlink(targetDir, name, entrypoint string) error {
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}
	linkPath := filepath.Join(targetDir, name+".js")
	linkTarget := filepath.Join(name, entrypoint)

	info, err := os.Lstat(linkPath)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if removeErr := os.Remove(linkPath); removeErr != nil {
				return fmt.Errorf("remove existing workflow symlink %s: %w", linkPath, removeErr)
			}
		} else {
			return fmt.Errorf("cannot create workflow symlink: %s already exists and is not a symlink", linkPath)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	return os.Symlink(linkTarget, linkPath)
}

// RemoveWorkflowSymlink removes the symlink at targetDir/<name>.js if it exists and is a symlink.
// If the path does not exist or is not a symlink, it is left unchanged and nil is returned.
func RemoveWorkflowSymlink(targetDir, name string) error {
	linkPath := filepath.Join(targetDir, name+".js")
	info, err := os.Lstat(linkPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	return os.Remove(linkPath)
}

// copyDir copies the tree rooted at cacheDir into dst. All reads go through
// an os.Root of the cache, so symlinks (including intermediate-directory
// swaps) cannot escape it, and opens are nonblocking on Unix so a swapped-in
// FIFO cannot hang the install.
func copyDir(cacheDir, dst string) error {
	root, err := os.OpenRoot(cacheDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return copyTree(root, ".", dst)
}

func copyTree(root *os.Root, rel, dst string) error {
	// Nonblocking open here too: a directory entry swapped for a FIFO
	// between the parent ReadDir and this open must not hang the install.
	fh, err := rootOpenNonBlock(root, rel)
	if err != nil {
		return err
	}
	entries, err := fh.ReadDir(-1)
	fh.Close()
	if err != nil {
		return err
	}
	for _, e := range entries {
		srcRel := path.Join(rel, e.Name())
		dstPath := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := os.MkdirAll(dstPath, 0o755); err != nil {
				return err
			}
			if err := copyTree(root, srcRel, dstPath); err != nil {
				return err
			}
		} else {
			info, err := e.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("refusing to install %s: not a regular file (mode %s); cached artifacts must contain only directories and regular files", srcRel, info.Mode())
			}
			f, err := rootOpenNonBlock(root, srcRel)
			if err != nil {
				return err
			}
			// Re-check on the open file to narrow the race between the
			// regular-file check above and the read (TOCTOU).
			finfo, err := f.Stat()
			if err != nil {
				f.Close()
				return err
			}
			if !finfo.Mode().IsRegular() {
				f.Close()
				return fmt.Errorf("refusing to install %s: not a regular file (mode %s)", srcRel, finfo.Mode())
			}
			data, err := io.ReadAll(f)
			f.Close()
			if err != nil {
				return err
			}
			if err := os.WriteFile(dstPath, data, finfo.Mode().Perm()&0o755); err != nil {
				return err
			}
		}
	}
	return nil
}
