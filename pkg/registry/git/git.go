// Package git implements the Git registry backend for Striatum.
// It supports Inspect (read manifest) and Pull (clone files) from Git repos.
package git

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/memory"
	"github.com/hbelmiro/striatum/pkg/artifact"
	"github.com/hbelmiro/striatum/pkg/registry"
)

var _ registry.GitBackend = (*Backend)(nil)

// Backend implements registry.GitBackend using go-git.
type Backend struct{}

// Inspect reads the artifact manifest from the git repository.
func (b *Backend) Inspect(ctx context.Context, dep *artifact.GitDependency) (*artifact.Manifest, error) {
	var m *artifact.Manifest
	err := withTree(ctx, dep, func(tree *object.Tree, commit string) error {
		var readErr error
		m, readErr = readManifestFromTree(tree, dep.Path)
		if readErr == nil {
			return nil
		}
		if !errors.Is(readErr, object.ErrFileNotFound) {
			return readErr
		}
		var synthErr error
		m, synthErr = synthesizeManifest(tree, dep, commit)
		return synthErr
	})
	return m, err
}

// ResolveCommit returns the pinned commit, resolving the ref when needed.
func (b *Backend) ResolveCommit(ctx context.Context, dep *artifact.GitDependency) (string, error) {
	if dep.Commit != "" {
		return dep.Commit, nil
	}
	if artifact.IsValidCommitSHA(dep.Ref) {
		return dep.Ref, nil
	}

	remote := gogit.NewRemote(memory.NewStorage(), &config.RemoteConfig{
		URLs: []string{dep.URL},
	})
	refs, err := remote.ListContext(ctx, &gogit.ListOptions{
		PeelingOption: gogit.AppendPeeled,
	})
	if err != nil {
		return "", fmt.Errorf("ls-remote %s: %w", dep.URL, err)
	}

	var candidates []string
	switch {
	case dep.Ref == "HEAD":
		for _, ref := range refs {
			if ref.Name().String() == "HEAD" {
				if ref.Hash().IsZero() && ref.Target() != "" {
					target := ref.Target().String()
					for _, r := range refs {
						if r.Name().String() == target {
							return r.Hash().String(), nil
						}
					}
					return "", fmt.Errorf("HEAD target %q not found in %s", target, dep.URL)
				}
				return ref.Hash().String(), nil
			}
		}
		return "", fmt.Errorf("HEAD not found in %s", dep.URL)
	case strings.HasPrefix(dep.Ref, "refs/"):
		candidates = []string{dep.Ref}
	default:
		candidates = candidateRefs(dep.Ref)
	}

	type match struct {
		direct plumbing.Hash
		peeled plumbing.Hash
	}
	matches := make(map[string]*match)

	for _, ref := range refs {
		name := ref.Name().String()
		for _, c := range candidates {
			if name == c {
				if matches[c] == nil {
					matches[c] = &match{}
				}
				matches[c].direct = ref.Hash()
			}
			if name == c+"^{}" {
				if matches[c] == nil {
					matches[c] = &match{}
				}
				matches[c].peeled = ref.Hash()
			}
		}
	}

	if len(matches) == 0 {
		return "", fmt.Errorf("ref %q not found in %s", dep.Ref, dep.URL)
	}

	if len(matches) > 1 {
		var resolved []plumbing.Hash
		for _, m := range matches {
			if !m.peeled.IsZero() {
				resolved = append(resolved, m.peeled)
			} else {
				resolved = append(resolved, m.direct)
			}
		}
		if len(resolved) >= 2 && resolved[0] != resolved[1] {
			return "", fmt.Errorf("ref %q is ambiguous in %s (matches both a branch and a tag with different commits); use a fully-qualified ref (refs/heads/%s or refs/tags/%s)", dep.Ref, dep.URL, dep.Ref, dep.Ref)
		}
	}

	for _, m := range matches {
		if !m.peeled.IsZero() {
			return m.peeled.String(), nil
		}
		return m.direct.String(), nil
	}
	return "", fmt.Errorf("ref %q not found in %s", dep.Ref, dep.URL)
}

// Pull checks out the dependency's files into outputDir.
func (b *Backend) Pull(ctx context.Context, dep *artifact.GitDependency, outputDir string) error {
	return withTree(ctx, dep, func(tree *object.Tree, commit string) error {
		m, err := readManifestFromTree(tree, dep.Path)
		synthetic := false
		if err != nil {
			if !errors.Is(err, object.ErrFileNotFound) {
				return err
			}
			m, err = synthesizeManifest(tree, dep, commit)
			if err != nil {
				return err
			}
			synthetic = true
		}

		if err := validateFilePaths(m.Spec.Files); err != nil {
			return err
		}

		name := m.Metadata.Name
		if strings.TrimSpace(name) == "" || name == "." || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") || name != strings.TrimSpace(name) {
			return fmt.Errorf("unsafe artifact name %q in manifest", name)
		}
		destDir := filepath.Join(outputDir, name)
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return fmt.Errorf("create output dir: %w", err)
		}

		base := dep.Path
		for _, f := range m.Spec.Files {
			srcPath := f
			if base != "" {
				srcPath = base + "/" + f
			}
			if err := extractFile(tree, srcPath, filepath.Join(destDir, f)); err != nil {
				return fmt.Errorf("extract %s: %w", f, err)
			}
		}

		if synthetic {
			return writeSyntheticManifest(m, filepath.Join(destDir, "artifact.json"))
		}
		manifestSrc := "artifact.json"
		if base != "" {
			manifestSrc = base + "/" + manifestSrc
		}
		return extractFile(tree, manifestSrc, filepath.Join(destDir, "artifact.json"))
	})
}

// withTree clones the repo, resolves the ref, and calls fn with the resulting
// tree and the resolved commit SHA. The cloned repo is cleaned up after fn returns.
func withTree(ctx context.Context, dep *artifact.GitDependency, fn func(*object.Tree, string) error) error {
	tmpDir, err := os.MkdirTemp("", "striatum-git-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	repo, err := gogit.PlainCloneContext(ctx, tmpDir, false, &gogit.CloneOptions{
		URL: dep.URL,
	})
	if err != nil {
		return fmt.Errorf("clone %s: %w", dep.URL, err)
	}

	ref := dep.Ref
	if dep.Commit != "" {
		ref = dep.Commit
	}
	hash, err := resolveClonedRevision(repo, ref)
	if err != nil {
		return fmt.Errorf("resolve ref %q in %s: %w", ref, dep.URL, err)
	}

	commit, err := repo.CommitObject(hash)
	if err != nil {
		return fmt.Errorf("read commit: %w", err)
	}

	tree, err := commit.Tree()
	if err != nil {
		return fmt.Errorf("read tree: %w", err)
	}

	return fn(tree, commit.Hash.String())
}

// candidateRefs returns the refs a short, fully-qualified, or SHA ref may
// point at, in a heads-before-tags order. ResolveCommit and
// resolveClonedRevision both derive their candidates from this list so the
// ls-remote and clone paths can never disagree on precedence. Note:
// refs/remotes/* refs resolve in a clone (remote-tracking refs exist
// locally) but ls-remote never advertises them, so ResolveCommit rejects
// them — use refs/heads/* instead.
func candidateRefs(ref string) []string {
	switch {
	case ref == "HEAD":
		return []string{"HEAD"}
	case strings.HasPrefix(ref, "refs/"):
		return []string{ref}
	case artifact.IsValidCommitSHA(ref):
		return []string{ref}
	default:
		return []string{
			"refs/heads/" + ref,
			"refs/tags/" + ref,
		}
	}
}

// resolveClonedRevision resolves a ref inside a freshly cloned repository.
// A clone only creates a local branch for the remote's HEAD; every other
// branch exists solely as refs/remotes/origin/<name>, and go-git's
// ResolveRevision does not fall back to remote-tracking refs for short or
// refs/heads-qualified names — so try those explicitly. Branch candidates
// are checked before tag candidates and ambiguity is an error, matching
// ResolveCommit.
func resolveClonedRevision(repo *gogit.Repository, ref string) (plumbing.Hash, error) {
	var lastErr error
	type resolved struct {
		candidate string
		hash      plumbing.Hash
	}
	var matches []resolved
	for _, c := range candidateRefs(ref) {
		names := []string{c}
		if base, ok := strings.CutPrefix(c, "refs/heads/"); ok {
			// The local branch exists only for the cloned default; the
			// remote-tracking ref is the reliable location.
			names = []string{"refs/remotes/origin/" + base, c}
		}
		for _, name := range names {
			hash, err := repo.ResolveRevision(plumbing.Revision(name))
			if err != nil {
				lastErr = err
				continue
			}
			matches = append(matches, resolved{c, *hash})
			break
		}
	}
	if len(matches) > 1 && matches[0].hash != matches[1].hash {
		return plumbing.ZeroHash, fmt.Errorf("ref %q is ambiguous (matches both a branch and a tag with different commits); use a fully-qualified ref (refs/heads/%s or refs/tags/%s)", ref, ref, ref)
	}
	if len(matches) > 0 {
		return matches[0].hash, nil
	}
	return plumbing.ZeroHash, lastErr
}

func readManifestFromTree(tree *object.Tree, basePath string) (*artifact.Manifest, error) {
	manifestPath := "artifact.json"
	if basePath != "" {
		manifestPath = basePath + "/" + manifestPath
	}
	f, err := tree.File(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("artifact.json not found at %q: %w", manifestPath, err)
	}
	reader, err := f.Reader()
	if err != nil {
		return nil, fmt.Errorf("read artifact.json: %w", err)
	}
	defer func() {
		_ = reader.Close()
	}()

	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read artifact.json: %w", err)
	}
	var m artifact.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse artifact.json: %w", err)
	}
	return &m, nil
}

// synthesizeManifest builds a manifest for a repo path without artifact.json.
// Fields unset on dep are inferred: kind from a SKILL.md file (the agent-skills
// convention), entrypoint from SKILL.md for Skill kind, name from the path or
// repo basename, version from the pinned commit (verbatim) or the commit the
// ref resolved to (short SHA). Explicit dep fields always win over inference.
func synthesizeManifest(tree *object.Tree, dep *artifact.GitDependency, resolvedCommit string) (*artifact.Manifest, error) {
	var files []string
	if dep.Files != nil {
		files = slices.Clone(dep.Files)
	} else {
		var err error
		files, err = collectFilesFromTree(tree, dep.Path)
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("no files found under path %q", dep.Path)
		}
	}

	name := dep.Name
	if name == "" {
		if dep.Path != "" {
			name = filepath.Base(dep.Path)
		} else {
			name = repoBasename(dep.URL)
		}
	}

	version := dep.Commit
	if version == "" {
		if resolvedCommit == "" {
			return nil, fmt.Errorf("manifestless git dependency: commit is required when no artifact.json is present and the ref did not resolve to a commit")
		}
		version = shortCommit(resolvedCommit)
	}

	m, err := artifact.SynthesizeManifest(dep.Kind, name, version, dep.Entrypoint, files)
	if err != nil {
		return nil, fmt.Errorf("manifestless git dependency: %w", err)
	}
	return m, nil
}

// repoBasename derives an artifact name from a Git URL, e.g.
// "https://github.com/org/skills.git" -> "skills".
func repoBasename(url string) string {
	base := filepath.Base(strings.TrimSuffix(strings.TrimRight(url, "/"), ".git"))
	if base == "/" || base == "." {
		return ""
	}
	return base
}

// shortCommit returns the 7-char short form of a commit SHA.
func shortCommit(sha string) string {
	if len(sha) <= 7 {
		return sha
	}
	return sha[:7]
}

func collectFilesFromTree(tree *object.Tree, basePath string) ([]string, error) {
	subtree := tree
	if basePath != "" {
		var err error
		subtree, err = tree.Tree(basePath)
		if err != nil {
			return nil, fmt.Errorf("path %q: %w", basePath, err)
		}
	}
	var files []string
	err := subtree.Files().ForEach(func(f *object.File) error {
		files = append(files, f.Name)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("enumerate files: %w", err)
	}
	return files, nil
}

func writeSyntheticManifest(m *artifact.Manifest, path string) error {
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("marshal synthetic artifact.json: %w", err)
	}
	return os.WriteFile(path, data, 0o644)
}

// validateFilePaths rejects paths that would escape the destination directory.
func validateFilePaths(files []string) error {
	for _, f := range files {
		cleaned := filepath.Clean(filepath.FromSlash(f))
		if filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, "..") {
			return fmt.Errorf("unsafe file path in spec.files: %q", f)
		}
	}
	return nil
}

func extractFile(tree *object.Tree, srcPath, destPath string) error {
	// Reject non-regular entries (symlinks, submodules) instead of writing
	// their blob content as a regular file: a symlink exported that way
	// carries the link-target string as content and is unusable. Executable
	// files are regular content and must pass (go-git's IsRegular excludes
	// the executable mode).
	entry, err := tree.FindEntry(srcPath)
	if err != nil {
		return fmt.Errorf("file %q not found in tree: %w", srcPath, err)
	}
	if !entry.Mode.IsRegular() && entry.Mode != filemode.Executable {
		return fmt.Errorf("file %q in tree is not a regular file (mode %s); symlinks and special entries are not supported", srcPath, entry.Mode)
	}
	f, err := tree.File(srcPath)
	if err != nil {
		return fmt.Errorf("file %q not found in tree: %w", srcPath, err)
	}
	reader, err := f.Reader()
	if err != nil {
		return fmt.Errorf("open reader for %q: %w", srcPath, err)
	}
	defer func() {
		_ = reader.Close()
	}()

	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return fmt.Errorf("create parent dirs for %q: %w", destPath, err)
	}
	out, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("create %q: %w", destPath, err)
	}
	defer func() {
		_ = out.Close()
	}()

	if _, err = io.Copy(out, reader); err != nil {
		return fmt.Errorf("write %q: %w", destPath, err)
	}
	return nil
}
