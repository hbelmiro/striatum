package installer

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var nonAlphanumeric = regexp.MustCompile(`[^a-zA-Z0-9]`)

const maxSlugLen = 128

// ProjectPathToSlug converts an absolute path to a Claude Code project slug
// by replacing all non-alphanumeric characters with "-". Long paths are
// truncated and a hash is appended.
func ProjectPathToSlug(absPath string) string {
	slug := nonAlphanumeric.ReplaceAllString(absPath, "-")
	if len(slug) > maxSlugLen {
		h := sha256.Sum256([]byte(absPath))
		slug = slug[:maxSlugLen-17] + "-" + fmt.Sprintf("%x", h[:8])
	}
	return slug
}

// MemoryTargetDir resolves a project path to the Claude Code memory directory:
// ~/.claude/projects/<slug>/memory/
func MemoryTargetDir(projectPath string) (string, error) {
	root, err := ResolveProjectRoot(projectPath)
	if err != nil {
		return "", err
	}
	slug := ProjectPathToSlug(root)

	home := os.Getenv("HOME")
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(home, ".claude", "projects", slug, "memory"), nil
}

// ResolveProjectRoot resolves a project path to its git root (or the absolute
// path itself if not inside a git repo). This is the canonical path that should
// be stored in the DB for Memory artifacts.
func ResolveProjectRoot(projectPath string) (string, error) {
	if strings.TrimSpace(projectPath) == "" {
		return "", errors.New("project path is required for Memory artifacts")
	}
	abs, err := filepath.Abs(strings.TrimSpace(projectPath))
	if err != nil {
		return "", fmt.Errorf("resolve project path: %w", err)
	}
	return findGitRoot(abs), nil
}

func findGitRoot(dir string) string {
	cur := dir
	for {
		_, err := os.Lstat(filepath.Join(cur, ".git"))
		if err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return dir
		}
		cur = parent
	}
}

// IsWorktree reports whether the directory at path is a git worktree
// (has a .git file rather than a .git directory).
func IsWorktree(path string) bool {
	info, err := os.Lstat(filepath.Join(path, ".git"))
	if err != nil {
		return false
	}
	return !info.IsDir()
}

// SlugToPath reconstructs the original filesystem path from a Claude Code
// project slug by greedily matching directory segments against the filesystem.
// Each "-" in the slug could represent "/" (path separator) or a literal
// non-alphanumeric character (-, _, .) within a directory name. The algorithm
// uses DFS with filesystem checks as oracle to find the correct reconstruction.
func SlugToPath(slug string) (string, error) {
	if slug == "" || slug[0] != '-' {
		return "", fmt.Errorf("invalid slug %q: must start with '-'", slug)
	}
	return slugDFS("/", slug[1:], 0)
}

func slugDFS(prefix, remaining string, depth int) (string, error) {
	if depth > 200 {
		return "", fmt.Errorf("max recursion depth exceeded")
	}
	if remaining == "" {
		if isDir(prefix) {
			return filepath.Clean(prefix), nil
		}
		return "", fmt.Errorf("path %q does not exist", prefix)
	}

	seg := ""
	for i := 0; i < len(remaining); i++ {
		if remaining[i] != '-' {
			seg += string(remaining[i])
			continue
		}

		afterDash := remaining[i+1:]

		if seg == "" {
			// Empty segment from "--": the "-" was a non-"/" char (most commonly "." for hidden dirs)
			for _, c := range []string{".", "_"} {
				result, err := slugDFS(prefix, c+afterDash, depth+1)
				if err == nil {
					return result, nil
				}
			}
			return "", fmt.Errorf("cannot reconstruct at empty segment (position %d)", i)
		}

		// Try "/" interpretation: seg is a complete directory name
		tryDir := filepath.Join(prefix, seg)
		if isDir(tryDir) {
			result, err := slugDFS(tryDir, afterDash, depth+1)
			if err == nil {
				return result, nil
			}
		}

		// Try "_" and "." as literal replacements for this "-"
		for _, c := range []string{"_", "."} {
			result, err := slugDFS(prefix, seg+c+afterDash, depth+1)
			if err == nil {
				return result, nil
			}
		}

		// Treat "-" as a literal hyphen in the directory name and continue
		seg += "-"
	}

	// End of remaining: try seg as the final directory name
	if seg != "" {
		tryDir := filepath.Join(prefix, seg)
		if isDir(tryDir) {
			return filepath.Clean(tryDir), nil
		}
	}
	return "", fmt.Errorf("cannot reconstruct path: %q does not exist", filepath.Join(prefix, seg))
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// AllMemoryTargetDirs scans ~/.claude/projects/*/, reconstructs each slug to a
// filesystem path, skips worktrees, and returns memory target directories for
// the remaining projects.
func AllMemoryTargetDirs() ([]string, error) {
	home := os.Getenv("HOME")
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, err
		}
	}
	projectsDir := filepath.Join(home, ".claude", "projects")
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read projects dir: %w", err)
	}

	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		slug := e.Name()
		realPath, err := SlugToPath(slug)
		if err != nil {
			continue
		}
		if IsWorktree(realPath) {
			continue
		}
		dirs = append(dirs, filepath.Join(projectsDir, slug, "memory"))
	}
	return dirs, nil
}

type memoryFrontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// ParseMemoryFrontmatter extracts the name and description from a memory
// file's YAML frontmatter (delimited by ---).
func ParseMemoryFrontmatter(data []byte) (name, description string, err error) {
	content := string(data)
	if !strings.HasPrefix(content, "---") {
		return "", "", errors.New("no frontmatter found")
	}
	end := strings.Index(content[3:], "---")
	if end < 0 {
		return "", "", errors.New("unclosed frontmatter")
	}
	yamlBlock := content[3 : 3+end]

	var fm memoryFrontmatter
	if err := yaml.Unmarshal([]byte(yamlBlock), &fm); err != nil {
		return "", "", fmt.Errorf("parse frontmatter: %w", err)
	}
	if strings.TrimSpace(fm.Name) == "" {
		return "", "", errors.New("frontmatter: name is required")
	}
	return fm.Name, fm.Description, nil
}

// KebabToTitleCase converts a kebab-case string to Title Case.
// "feedback-testing" becomes "Feedback Testing".
func KebabToTitleCase(s string) string {
	parts := strings.Split(strings.ToLower(s), "-")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

// InstallMemoryToTarget copies only spec.files (not artifact.json) from
// cacheDir to memoryDir/<artifactName>/. The copy is staged in a sibling
// temp dir and swapped in via a backup rename, so a failure at any point
// does not leave a partial install and does not destroy a previously
// installed memory.
func InstallMemoryToTarget(cacheDir, memoryDir, artifactName string, specFiles []string) error {
	if err := os.MkdirAll(memoryDir, 0o755); err != nil {
		return fmt.Errorf("create memory target dir: %w", err)
	}
	return stageAndSwap(filepath.Join(memoryDir, artifactName), artifactName+".staging-", func(staging string) error {
		return copyMemoryFiles(cacheDir, staging, specFiles)
	})
}

func copyMemoryFiles(cacheDir, staging string, specFiles []string) error {
	// Open the cache dir as a root: os.Root.Open resolves symlinks and
	// fails for any path that escapes the cache, closing the
	// intermediate-directory symlink gap (e.g. a symlinked sub/ inside the
	// cache pointing outside it).
	cacheRoot, err := os.OpenRoot(cacheDir)
	if err != nil {
		return fmt.Errorf("open cache dir: %w", err)
	}
	defer func() { _ = cacheRoot.Close() }()
	for _, f := range specFiles {
		dstPath := filepath.Join(staging, filepath.FromSlash(f))
		if rel, relErr := filepath.Rel(staging, dstPath); relErr != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("file %q escapes target directory", f)
		}
		data, mode, err := readSpecFile(cacheRoot, f)
		if err != nil {
			return err
		}
		if dir := filepath.Dir(dstPath); dir != staging {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("create dir for %s: %w", f, err)
			}
		}
		if err := os.WriteFile(dstPath, data, mode); err != nil {
			return fmt.Errorf("write %s: %w", f, err)
		}
	}
	return nil
}

// readSpecFile reads a spec file relative to the cache root. os.Root.Open
// rejects paths that escape the root, including via symlinks, and the opened
// file must be a regular file. The returned file mode is the source's
// permissions masked to a safe subset.
func readSpecFile(root *os.Root, f string) (data []byte, mode os.FileMode, err error) {
	fh, err := rootOpenNonBlock(root, filepath.FromSlash(f))
	if err != nil {
		return nil, 0, fmt.Errorf("open %s: %w", f, err)
	}
	finfo, err := fh.Stat()
	if err != nil {
		fh.Close()
		return nil, 0, fmt.Errorf("stat %s: %w", f, err)
	}
	if !finfo.Mode().IsRegular() {
		fh.Close()
		return nil, 0, fmt.Errorf("refusing to read %s: not a regular file (mode %s); cached artifacts must contain only directories and regular files", f, finfo.Mode())
	}
	data, err = io.ReadAll(fh)
	fh.Close()
	if err != nil {
		return nil, 0, fmt.Errorf("read %s: %w", f, err)
	}
	return data, finfo.Mode().Perm() & 0o755, nil
}
