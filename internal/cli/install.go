package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hbelmiro/striatum/pkg/artifact"
	"github.com/hbelmiro/striatum/pkg/installer"
	"github.com/hbelmiro/striatum/pkg/oci"
	"github.com/hbelmiro/striatum/pkg/registry"
	gitbackend "github.com/hbelmiro/striatum/pkg/registry/git"
	"github.com/hbelmiro/striatum/pkg/resolver"
	"github.com/hbelmiro/striatum/pkg/selfcontained"
	"github.com/spf13/cobra"
	"oras.land/oras-go/v2"
)

func newInstallCmd() *cobra.Command {
	var target, projectPath, kind string
	var force, reinstallAll, allExistingProjects bool
	cmd := &cobra.Command{
		Use:     "install",
		Short:   "Pull and install an artifact into the appropriate target directory",
		Long:    "Resolves the artifact and dependencies, copies them to the install target. The artifact kind is auto-detected from the manifest. Requires --target (cursor, claude, or codex). Use --project for project-level install. Accepts a local directory path, OCI layout (oci:/path:tag, or oci:/path@sha256:... for the digest-only form), registry reference (including the digest-only host/repo/name@sha256:... form), git: reference, or GitHub web URL (tree or blob path). For git: references or local directories without artifact.json, --kind selects the artifact kind when it cannot be inferred (a SKILL.md file infers Skill).",
		Example: "  striatum install --target claude localhost:5000/artifacts/my-skill:1.0.0\n  striatum install --target claude oci:/path/to/layout:my-skill:1.0.0\n  striatum install --target claude .\n  striatum install --target claude --kind Skill git:https://github.com/org/skills.git@main#skills/my-skill",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if reinstallAll {
				return runReinstallAll(cmd)
			}
			if len(args) == 0 {
				return fmt.Errorf("install requires a reference (e.g. host/repo/name:tag, oci:/path:tag, or local directory path)")
			}
			reference := args[0]
			var err error
			target, err = validateTarget(target)
			if err != nil {
				return err
			}
			return runInstall(cmd, reference, target, strings.TrimSpace(projectPath), force, allExistingProjects, strings.TrimSpace(kind))
		},
	}
	cmd.Flags().StringVarP(&target, "target", "t", "", "Install target: cursor, claude, or codex (required)")
	cmd.Flags().StringVar(&projectPath, "project", "", "Project path for project-level install (e.g. .)")
	cmd.Flags().StringVar(&kind, "kind", "", "Artifact kind for manifestless installs when inference fails (Skill, Prompt, or Workflow for git: references; local directories support Skill only, since only Skill has an inferable entrypoint)")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite conflicting versions")
	cmd.Flags().BoolVar(&reinstallAll, "reinstall-all", false, "Replay all entries from install DB")
	cmd.Flags().BoolVar(&allExistingProjects, "all-existing-projects", false, "Install Memory artifacts to all existing Claude Code project directories")
	return cmd
}

func runReinstallAll(cmd *cobra.Command) error {
	entries, err := installer.LoadInstalled()
	if err != nil {
		return fmt.Errorf("load installed: %w", err)
	}
	if entries == nil {
		entries = []installer.InstalledEntry{}
	}
	for i := range entries {
		e := &entries[i]
		if err := reinstallEntry(cmd, e, entries); err != nil {
			return err
		}
	}
	if err := installer.SaveInstalled(entries); err != nil {
		return fmt.Errorf("save installed: %w", err)
	}
	return nil
}

func reinstallTargetDir(e *installer.InstalledEntry) (string, error) {
	if e.Kind == "Memory" {
		return installer.MemoryTargetDir(e.ProjectPath)
	}
	return installer.Targets(e.Target, e.ProjectPath, e.Kind)
}

func reinstallEntry(cmd *cobra.Command, e *installer.InstalledEntry, entries []installer.InstalledEntry) error {
	targetDir, err := reinstallTargetDir(e)
	if err != nil {
		return reinstallError(e, entries, err)
	}
	cacheDir := installer.CacheDir(e.Kind, e.Name, e.Version)
	if e.SelfContained {
		// Self-contained payloads live in the isolated cache keyed by
		// name@version, which multiple installs pinned to different digests
		// can share. Verify the cached digest against this entry's immutable
		// reference and only re-pull on a mismatch; when the cache already
		// holds the pinned image, reinstall works even if the original
		// source (e.g. a deleted local layout) is gone.
		cacheDir = installer.SelfContainedCacheDir(e.Name, e.Version)
		if strings.TrimSpace(e.Registry) == "" {
			e.LastError = "cannot re-pull: no source ref stored; re-install from original source"
			return reinstallError(e, entries, fmt.Errorf("%s@%s: %s", e.Name, e.Version, e.LastError))
		}
		pinnedDigest := e.Registry[strings.LastIndex(e.Registry, "@")+1:]
		cachedDigest, digestErr := installer.ReadDigest(cacheDir)
		_, manifestStatErr := os.Stat(filepath.Join(cacheDir, "artifact.json"))
		if manifestStatErr != nil || digestErr != nil || cachedDigest != pinnedDigest {
			if err := repullSelfContainedToCache(cmd.Context(), e.Registry, cacheDir, e.Name); err != nil {
				return reinstallError(e, entries, err)
			}
		}
	} else if _, statErr := os.Stat(filepath.Join(cacheDir, "artifact.json")); statErr != nil {
		if !os.IsNotExist(statErr) {
			return fmt.Errorf("check cache for %s@%s: %w", e.Name, e.Version, statErr)
		}
		if strings.TrimSpace(e.Registry) == "" {
			e.LastError = "cannot re-pull: no source ref stored; re-install from original source"
			return reinstallError(e, entries, fmt.Errorf("%s@%s: %s", e.Name, e.Version, e.LastError))
		}
		if err := repullToCache(cmd.Context(), e.Registry, cacheDir, e.Name); err != nil {
			return reinstallError(e, entries, err)
		}
	}
	if err := reinstallToTarget(cmd, e, cacheDir, targetDir); err != nil {
		return reinstallError(e, entries, err)
	}
	e.Status = "ok"
	e.LastError = ""
	e.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return nil
}

func reinstallError(e *installer.InstalledEntry, entries []installer.InstalledEntry, err error) error {
	e.Status = "error"
	e.LastError = err.Error()
	e.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if saveErr := installer.SaveInstalled(entries); saveErr != nil {
		return fmt.Errorf("%w (also failed to persist state: %v)", err, saveErr)
	}
	return err
}

func reinstallToTarget(cmd *cobra.Command, e *installer.InstalledEntry, cacheDir, targetDir string) error {
	if e.Kind == "Memory" {
		return reinstallMemoryToTarget(cmd, e, cacheDir, targetDir)
	}
	if err := installer.InstallToTarget(cacheDir, targetDir, e.Name); err != nil {
		return err
	}
	if e.Kind == "Workflow" {
		return reinstallWorkflowExtras(cmd, e, cacheDir, targetDir)
	}
	return nil
}

func reinstallMemoryToTarget(cmd *cobra.Command, e *installer.InstalledEntry, cacheDir, targetDir string) error {
	m, err := artifact.Load(filepath.Join(cacheDir, "artifact.json"))
	if err != nil {
		return fmt.Errorf("load manifest for memory reinstall %s: %w", e.Name, err)
	}
	if err := installer.InstallMemoryToTarget(cacheDir, targetDir, e.Name, m.Spec.Files); err != nil {
		return err
	}
	indexEntries := installer.BuildMemoryIndexEntries(cacheDir, e.Name, m.Spec.Files)
	memoryMDPath := filepath.Join(targetDir, "MEMORY.md")
	if mdErr := installer.AddMemoryIndexEntries(memoryMDPath, e.Name, indexEntries); mdErr != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: could not update MEMORY.md: %v\n", mdErr)
	}
	return nil
}

func reinstallWorkflowExtras(cmd *cobra.Command, e *installer.InstalledEntry, cacheDir, targetDir string) error {
	m, err := artifact.Load(filepath.Join(cacheDir, "artifact.json"))
	if err != nil {
		return fmt.Errorf("load manifest for workflow symlink %s: %w", e.Name, err)
	}
	if err := installer.CreateWorkflowSymlink(targetDir, e.Name, m.Spec.Entrypoint); err != nil {
		return fmt.Errorf("create workflow symlink for %s: %w", e.Name, err)
	}
	if len(m.Dependencies) > 0 {
		restoreWorkflowPromptDeps(cmd, e, targetDir, m)
	}
	return nil
}

func restoreWorkflowPromptDeps(cmd *cobra.Command, e *installer.InstalledEntry, targetDir string, m *artifact.Manifest) {
	workflowDepsDir := filepath.Join(targetDir, e.Name, "deps")
	for _, dep := range m.Dependencies {
		depName, depVersion := depNameVersion(dep)
		if depName == "" || depVersion == "" {
			continue
		}
		depCacheDir, found, findErr := installer.FindCacheDir(depName, depVersion)
		if findErr != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: could not locate %s@%s in cache: %v\n", depName, depVersion, findErr)
			continue
		}
		if !found {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s@%s not in cache, skipping embedded dep restore\n", depName, depVersion)
			continue
		}
		depManifest, loadErr := artifact.Load(filepath.Join(depCacheDir, "artifact.json"))
		if loadErr != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: could not load manifest for %s@%s: %v\n", depName, depVersion, loadErr)
			continue
		}
		if depManifest.Kind != "Prompt" {
			continue
		}
		if installErr := installer.InstallToTarget(depCacheDir, workflowDepsDir, depName); installErr != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: could not restore embedded dep %s: %v\n", depName, installErr)
		}
	}
}

// refToCacheCandidate derives a cache key (name, version) from a reference when possible.
// Registry refs (host/repo/path:tag) use the last path segment as name and tag as version.
// OCI refs (oci:/path:tag) use tag; if tag contains ":", split on last ":" for name and version.
// Returns ok=false when the reference cannot be mapped to name@version.
func refToCacheCandidate(reference string) (name, version string, ok bool) {
	if strings.HasPrefix(reference, "git:") {
		return "", "", false
	}
	if strings.HasPrefix(reference, "oci:") {
		_, tag, _, err := oci.SplitReference(reference)
		if err != nil {
			return "", "", false
		}
		i := strings.LastIndex(tag, ":")
		if i <= 0 || i == len(tag)-1 {
			return "", "", false
		}
		name = strings.TrimSpace(tag[:i])
		version = strings.TrimSpace(tag[i+1:])
		if name == "" || version == "" {
			return "", "", false
		}
		return name, version, true
	}
	repo, tag, _, err := oci.SplitReference(reference)
	if err != nil {
		return "", "", false
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return "", "", false
	}
	name = repo
	if i := strings.LastIndex(repo, "/"); i >= 0 {
		name = repo[i+1:]
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", false
	}
	return name, tag, true
}

func validateResolvedPaths(resolved []resolver.ResolvedArtifact) error {
	for _, r := range resolved {
		if strings.ContainsAny(r.Name, "/\\") || strings.Contains(r.Name, "..") ||
			strings.ContainsAny(r.Version, "/\\") || strings.Contains(r.Version, "..") {
			return fmt.Errorf("unsafe artifact name or version %q / %q: must not contain path separators or '..'", r.Name, r.Version)
		}
	}
	return nil
}

func isLocalDirRef(reference string) bool {
	abs, err := filepath.Abs(reference)
	if err != nil {
		return false
	}
	info, err := os.Stat(abs)
	return err == nil && info.IsDir()
}

// normalizeReference converts forge web URLs (GitHub, GitLab, Bitbucket;
// bare repo, tree, or blob paths) to git: references. All other references
// pass through unchanged. install and inspect share it.
func normalizeReference(reference string) string {
	if normalized, ok := registry.NormalizeForgeURL(reference); ok {
		return normalized
	}
	return reference
}

func runInstall(cmd *cobra.Command, reference, target, projectPath string, force, allExistingProjects bool, kind string) error {
	reference = normalizeReference(reference)
	if isLocalDirRef(reference) {
		return runLocalInstall(cmd, reference, target, projectPath, force, allExistingProjects, kind)
	}

	ctx := cmd.Context()
	var targetObj oras.ReadOnlyTarget
	var ref string
	var rootManifest *artifact.Manifest
	var gitSourceRef string

	if name, version, ok := refToCacheCandidate(reference); ok {
		m, err := loadCachedManifest(name, version)
		if err != nil {
			return err
		}
		rootManifest = m
		// A cached ordinary entry must never shadow a self-contained image
		// published under the same name@version, and a self-contained image must never be
		// pulled into the ordinary cache. Check the referenced image for the
		// self-contained marker before trusting the cache — regardless of the
		// cached entry's kind, since an ordinary entry of any kind can share
		// the name@version. For remote references the check is best-effort so
		// offline installs keep working.
		if rootManifest != nil && mayReferenceSelfContained(reference) {
			if t, r, refDigest, resolveErr := resolveTargetAndRef(reference); resolveErr == nil {
				if _, _, cfg, loadErr := oci.LoadImage(ctx, t, r); loadErr == nil && selfcontained.IsMarked(cfg) {
					return runSelfContainedInstall(cmd, reference, t, r, refDigest, target, projectPath, force)
				}
			}
		}
	}
	if rootManifest == nil {
		if strings.HasPrefix(reference, "git:") {
			gitDep, err := parseGitDependency(reference)
			if err != nil {
				return err
			}
			if kind != "" {
				if !artifact.IsSupportedKind(kind) {
					return fmt.Errorf("unsupported kind %q; supported: %s", kind, strings.Join(artifact.SupportedKinds(), ", "))
				}
				gitDep.Kind = kind
			}
			// Persist the canonical ref (which encodes kind) so reinstall-all
			// and update can re-pull manifestless repos after cache eviction.
			gitSourceRef = gitDep.CanonicalRef()
			cacheRoot := filepath.Join(installer.CacheRoot(), "cache")
			if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
				return fmt.Errorf("create cache root: %w", err)
			}
			stagingDir, err := os.MkdirTemp(cacheRoot, ".staging-git-root-*")
			if err != nil {
				return fmt.Errorf("create staging dir: %w", err)
			}
			if err := defaultRouter().Pull(ctx, gitDep, stagingDir); err != nil {
				_ = os.RemoveAll(stagingDir)
				return fmt.Errorf("pull git artifact: %w", err)
			}
			entries, err := os.ReadDir(stagingDir)
			if err != nil {
				_ = os.RemoveAll(stagingDir)
				return fmt.Errorf("read staging dir after git pull: %w", err)
			}
			if len(entries) == 0 {
				_ = os.RemoveAll(stagingDir)
				return fmt.Errorf("no artifact found after git pull")
			}
			pulledDir := filepath.Join(stagingDir, entries[0].Name())
			rootManifest, err = artifact.Load(filepath.Join(pulledDir, "artifact.json"))
			if err != nil {
				_ = os.RemoveAll(stagingDir)
				return fmt.Errorf("read artifact manifest from git pull: %w", err)
			}
			name := rootManifest.Metadata.Name
			version := rootManifest.Metadata.Version
			if strings.TrimSpace(name) == "" || strings.TrimSpace(version) == "" ||
				name == "." || version == "." ||
				name != strings.TrimSpace(name) || version != strings.TrimSpace(version) ||
				strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") ||
				strings.ContainsAny(version, "/\\") || strings.Contains(version, "..") {
				_ = os.RemoveAll(stagingDir)
				return fmt.Errorf("unsafe artifact name or version %q / %q", name, version)
			}
			cacheDir := installer.CacheDir(rootManifest.Kind, name, version)
			if err := atomicReplaceCacheDir(pulledDir, cacheDir); err != nil {
				_ = os.RemoveAll(stagingDir)
				return fmt.Errorf("cache git artifact: %w", err)
			}
			_ = os.RemoveAll(stagingDir)
			if err := writeGitCacheDigest(ctx, gitDep, cacheDir); err != nil {
				return err
			}
		} else {
			if !strings.Contains(reference, "/") && !strings.HasPrefix(reference, "oci:") {
				return fmt.Errorf("short ref %q is not in cache (cache-only); use a full reference (host/repo/name:version or oci:/path:name:version) to pull from a registry", reference)
			}
			var err error
			var refDigest string
			targetObj, ref, refDigest, err = resolveTargetAndRef(reference)
			if err != nil {
				return fmt.Errorf("resolve reference: %w", err)
			}
			var configBytes []byte
			rootManifest, configBytes, err = oci.InspectWithConfig(ctx, targetObj, ref)
			if err != nil {
				return fmt.Errorf("read artifact manifest: %w", err)
			}
			// Self-contained images install as one unit without external
			// dependency resolution.
			if selfcontained.IsMarked(configBytes) {
				return runSelfContainedInstall(cmd, reference, targetObj, ref, refDigest, target, projectPath, force)
			}
		}
	}

	if err := artifact.Validate(rootManifest); err != nil {
		return fmt.Errorf("invalid manifest: %w", err)
	}
	if err := validateInstallableKind(rootManifest.Kind, target); err != nil {
		return err
	}
	if err := validateMemoryFlags(rootManifest.Kind, projectPath, allExistingProjects); err != nil {
		return err
	}

	var resolved []resolver.ResolvedArtifact
	if len(rootManifest.Dependencies) == 0 {
		resolved = rootAsResolved(rootManifest)
	} else {
		fetcher := NewCacheFirstFetcher(NewRemoteFetcher())
		var err error
		resolved, err = resolver.Resolve(ctx, rootManifest, fetcher)
		if err != nil {
			return fmt.Errorf("resolving dependencies: %w", err)
		}
	}

	if err := validateResolvedPaths(resolved); err != nil {
		return err
	}
	if err := ensureArtifactsInCache(ctx, reference, kind, targetObj, ref, resolved); err != nil {
		return err
	}

	rootSourceRef := reference
	if gitSourceRef != "" {
		rootSourceRef = gitSourceRef
	}
	isShortRef := !strings.Contains(reference, "/") && !strings.HasPrefix(reference, "oci:")
	if isShortRef {
		rootSourceRef = ""
	}
	return installResolvedArtifacts(cmd, resolved, rootManifest, target, projectPath, rootSourceRef, force, allExistingProjects)
}

func runLocalInstall(cmd *cobra.Command, reference, target, projectPath string, force, allExistingProjects bool, kind string) error {
	absPath, err := filepath.Abs(reference)
	if err != nil {
		return fmt.Errorf("resolve local path %q: %w", reference, err)
	}
	// Install the real directory regardless of symlinked path, so name
	// (basename) and version (path hash) are stable across path aliases.
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		absPath = resolved
	}

	rootManifest, err := loadOrSynthesizeLocalManifest(cmd.Context(), absPath, kind)
	if err != nil {
		return err
	}
	if err := artifact.Validate(rootManifest); err != nil {
		return fmt.Errorf("invalid manifest: %w", err)
	}
	if err := artifact.ValidateLocal(rootManifest, absPath); err != nil {
		return fmt.Errorf("validate local files: %w", err)
	}
	if err := validateInstallableKind(rootManifest.Kind, target); err != nil {
		return err
	}
	if err := validateMemoryFlags(rootManifest.Kind, projectPath, allExistingProjects); err != nil {
		return err
	}

	name := rootManifest.Metadata.Name
	version := rootManifest.Metadata.Version

	ctx := cmd.Context()
	var resolved []resolver.ResolvedArtifact
	if len(rootManifest.Dependencies) == 0 {
		resolved = []resolver.ResolvedArtifact{{
			Name:     name,
			Version:  version,
			Manifest: rootManifest,
		}}
	} else {
		fetcher := NewCacheFirstFetcher(NewRemoteFetcher())
		resolved, err = resolver.Resolve(ctx, rootManifest, fetcher)
		if err != nil {
			return fmt.Errorf("resolving dependencies: %w", err)
		}
	}

	if err := validateResolvedPaths(resolved); err != nil {
		return err
	}

	cacheDir := installer.CacheDir(rootManifest.Kind, name, version)
	if err := os.RemoveAll(cacheDir); err != nil {
		return fmt.Errorf("clean cache dir: %w", err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return fmt.Errorf("create cache dir: %w", err)
	}
	if err := copyLocalToCache(absPath, cacheDir, rootManifest); err != nil {
		_ = os.RemoveAll(cacheDir)
		return fmt.Errorf("cache local artifact: %w", err)
	}

	if len(resolved) > 1 {
		cacheRoot := filepath.Join(installer.CacheRoot(), "cache")
		for _, r := range resolved[1:] {
			res := r
			depCacheDir := installer.CacheDir(resolvedKind(res), res.Name, res.Version)
			pullFn := func(ctx context.Context, _ string) error {
				created, cleanup, err := pullToStagingDir(cacheRoot, res.Name, func(stagingDir string) error {
					return pullDependency(ctx, res.Dependency, stagingDir)
				})
				if err != nil {
					cleanup()
					return err
				}
				defer cleanup()
				return atomicReplaceCacheDir(created, depCacheDir)
			}
			digestFn := dependencyDigestFn(res.Dependency)
			if err := installer.EnsureInCache(ctx, depCacheDir, pullFn, digestFn); err != nil {
				return fmt.Errorf("pull %s@%s: %w", res.Name, res.Version, err)
			}
		}
	}

	return installResolvedArtifacts(cmd, resolved, rootManifest, target, projectPath, "", force, allExistingProjects)
}

// loadOrSynthesizeLocalManifest loads artifact.json from the local directory,
// or synthesizes a manifest for manifestless directories (kind inferred from
// SKILL.md or taken from --kind, name from the directory basename, version
// from localVersionFor since no commit exists to pin).
func loadOrSynthesizeLocalManifest(ctx context.Context, absPath, kind string) (*artifact.Manifest, error) {
	manifestPath := filepath.Join(absPath, "artifact.json")
	if _, err := os.Stat(manifestPath); err == nil {
		m, err := artifact.Load(manifestPath)
		if err != nil {
			return nil, fmt.Errorf("load manifest: %w", err)
		}
		return m, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("stat manifest: %w", err)
	}

	files, err := collectLocalFiles(ctx, absPath)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no files found under %q", absPath)
	}
	m, err := artifact.SynthesizeManifest(kind, filepath.Base(absPath), localVersionFor(absPath), "", files)
	if err != nil {
		return nil, fmt.Errorf("directory %q: %w", absPath, err)
	}
	return m, nil
}

// localVersionFor derives a stable version for a manifestless local
// directory. The resolved path hash keeps two different directories that
// share a basename from colliding in the cache, while re-installing the
// same directory reuses the same version regardless of whether it was
// reached through a symlinked path.
func localVersionFor(absPath string) string {
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		absPath = resolved
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(absPath))
	return fmt.Sprintf("local-%08x", h.Sum32())
}

// collectLocalFiles lists files under dir as slash-relative paths. Inside a
// git repository it mirrors the git install path: tracked plus untracked
// non-ignored files (git ls-files), so ignored environment dirs (.venv,
// caches) stay out of the artifact; if git runs successfully but nothing is
// installable, that is an error rather than a fallback to walking (which
// would ignore .gitignore). When git cannot run (missing binary, not a
// repository, timeout) it walks the directory, skipping .git dirs and
// symlinked directories.
func collectLocalFiles(ctx context.Context, dir string) ([]string, error) {
	if files, ran, err := gitListFiles(ctx, dir); err != nil {
		return nil, err
	} else if ran {
		if len(files) == 0 {
			return nil, fmt.Errorf("no installable files under %q (git reports only ignored or deleted files)", dir)
		}
		return files, nil
	}
	return walkLocalFiles(dir)
}

// gitListTimeout bounds a single git ls-files call; a package-level var so
// tests can run the timeout branch quickly.
var gitListTimeout = 10 * time.Second

func gitListFiles(ctx context.Context, dir string) (files []string, ran bool, err error) {
	if _, lookErr := exec.LookPath("git"); lookErr != nil {
		// No git binary: fall back to walking.
		return nil, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, gitListTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	// Pin the locale so the "not a git repository" fallback detection does not
	// depend on git's localization, and strip inherited locale and GIT_* vars:
	// with duplicate keys, getenv returns the first occurrence, so a plain
	// append would keep the inherited locale; an exported GIT_DIR/GIT_WORK_TREE
	// would make ls-files run against a foreign repository.
	env := os.Environ()
	filtered := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, "LC_ALL=") || strings.HasPrefix(kv, "LC_MESSAGES=") ||
			strings.HasPrefix(kv, "GIT_") {
			continue
		}
		filtered = append(filtered, kv)
	}
	filtered = append(filtered, "LC_ALL=C")
	cmd.Env = filtered
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, fmt.Errorf("git ls-files: timed out after %s", gitListTimeout)
		}
		// Outside any repository is expected for plain directories: fall back
		// to walking. An unusable repo (broken .git gitfile) is equally
		// non-repo for our purposes. Any other git failure (e.g. dubious
		// ownership) must surface, or a walk that ignores .gitignore would
		// silently bundle environment dirs into the artifact.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.Stderr != nil &&
			(bytes.Contains(exitErr.Stderr, []byte("not a git repository")) ||
				bytes.Contains(exitErr.Stderr, []byte("does not point to a valid repository")) ||
				bytes.Contains(exitErr.Stderr, []byte("invalid gitfile format"))) {
			return nil, false, nil
		}
		stderr := "git failed"
		if errors.As(err, &exitErr) && exitErr.Stderr != nil {
			stderr = string(bytes.TrimSpace(exitErr.Stderr))
		}
		return nil, false, fmt.Errorf("git ls-files: %s", stderr)
	}
	for name := range strings.SplitSeq(strings.TrimRight(string(out), "\x00"), "\x00") {
		if name == "" {
			continue
		}
		// ls-files --cached lists index entries: drop files deleted from the
		// working tree and submodule gitlinks so the manifest never references
		// missing or non-regular files. Other stat failures must surface, not
		// silently drop a valid tracked file.
		info, statErr := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			return nil, false, fmt.Errorf("stat %q: %w", name, statErr)
		}
		if info.IsDir() {
			continue
		}
		files = append(files, filepath.ToSlash(name))
	}
	sort.Strings(files)
	return files, true, nil
}

func walkLocalFiles(dir string) ([]string, error) {
	// WalkDir does not follow a symlinked root; resolve it so a directory
	// installed through a symlinked path lists the real contents.
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// .git can be a worktree pointer file as well as a directory: never
		// ship either flavor.
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		// A symlink to a directory is not a copyable file; skip it instead of
		// failing the copy later with "is a directory". Broken symlinks are
		// environment noise; skip them too.
		if d.Type()&fs.ModeSymlink != 0 {
			info, statErr := os.Stat(path)
			if statErr != nil || info.IsDir() {
				return nil
			}
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %q: %w", dir, err)
	}
	sort.Strings(files)
	return files, nil
}

func copyLocalToCache(srcDir, cacheDir string, m *artifact.Manifest) error {
	realSrcDir, err := filepath.EvalSymlinks(srcDir)
	if err != nil {
		return fmt.Errorf("resolve source dir: %w", err)
	}
	srcPrefix := realSrcDir + string(filepath.Separator)

	manifestSrc := filepath.Join(srcDir, "artifact.json")
	if _, statErr := os.Stat(manifestSrc); statErr == nil {
		realManifest, err := filepath.EvalSymlinks(manifestSrc)
		if err != nil {
			return fmt.Errorf("resolve artifact.json: %w", err)
		}
		if realManifest != realSrcDir && !strings.HasPrefix(realManifest, srcPrefix) {
			return fmt.Errorf("artifact.json resolves outside artifact directory via symlink")
		}
		data, err := os.ReadFile(manifestSrc)
		if err != nil {
			return fmt.Errorf("read artifact.json: %w", err)
		}
		manifestInfo, err := os.Stat(manifestSrc)
		if err != nil {
			return fmt.Errorf("stat artifact.json: %w", err)
		}
		if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), data, manifestInfo.Mode().Perm()&0o755); err != nil {
			return fmt.Errorf("write artifact.json: %w", err)
		}
	} else if errors.Is(statErr, os.ErrNotExist) {
		// Manifestless source: persist the synthesized manifest so the cache
		// entry stays self-describing for reinstall/uninstall.
		data, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return fmt.Errorf("serialize synthesized manifest: %w", err)
		}
		if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), data, 0o644); err != nil {
			return fmt.Errorf("write artifact.json: %w", err)
		}
	} else {
		return fmt.Errorf("stat artifact.json: %w", statErr)
	}

	for _, f := range m.Spec.Files {
		src := filepath.Join(srcDir, filepath.FromSlash(f))
		realSrc, err := filepath.EvalSymlinks(src)
		if err != nil {
			return fmt.Errorf("resolve %s: %w", f, err)
		}
		if realSrc != realSrcDir && !strings.HasPrefix(realSrc, srcPrefix) {
			return fmt.Errorf("file %q resolves outside artifact directory via symlink", f)
		}

		dst := filepath.Join(cacheDir, filepath.FromSlash(f))
		if dir := filepath.Dir(dst); dir != cacheDir {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("create dir for %s: %w", f, err)
			}
		}
		// jscpd:ignore-start
		// Trivial file copy; a shared helper is not worth a cross-package API.
		srcData, err := os.ReadFile(src)
		if err != nil {
			return fmt.Errorf("read %s: %w", f, err)
		}
		info, err := os.Stat(src)
		if err != nil {
			return fmt.Errorf("stat %s: %w", f, err)
		}
		if err := os.WriteFile(dst, srcData, info.Mode().Perm()&0o755); err != nil {
			return fmt.Errorf("write %s: %w", f, err)
		}
		// jscpd:ignore-end
	}
	return nil
}

func installResolvedArtifacts(cmd *cobra.Command, resolved []resolver.ResolvedArtifact, rootManifest *artifact.Manifest, target, projectPath, rootSourceRef string, force, allExistingProjects bool) error {
	if rootManifest.Kind == "Memory" {
		return installMemoryArtifacts(cmd, resolved, rootManifest, target, projectPath, rootSourceRef, force, allExistingProjects)
	}

	normProject, err := normalizeProjectPath(projectPath)
	if err != nil {
		return err
	}

	existing, err := loadInstalledEntries()
	if err != nil {
		return err
	}

	rootName := rootManifest.Metadata.Name
	isEmbeddedDep := func(r resolver.ResolvedArtifact) bool {
		return rootManifest.Kind == "Workflow" && resolvedKind(r) == "Prompt"
	}

	required := buildRequired(existing, normProject, target)
	for _, r := range resolved {
		if isEmbeddedDep(r) {
			continue
		}
		kind := resolvedKind(r)
		rKey := kind + "|" + r.Name
		if v, ok := required[rKey]; ok && v != r.Version && !force {
			return fmt.Errorf("%s %s@%s conflicts with installed %s@%s (use --force to override)", kind, r.Name, r.Version, r.Name, v)
		}
	}

	var workflowDepsDir string
	if rootManifest.Kind == "Workflow" {
		wfTarget, err := installer.Targets(target, projectPath, "Workflow")
		if err != nil {
			return fmt.Errorf("resolve workflow target dir: %w", err)
		}
		workflowDepsDir = filepath.Join(wfTarget, rootName, "deps")
	}

	for _, r := range resolved {
		kind := resolvedKind(r)
		cd := installer.CacheDir(kind, r.Name, r.Version)
		if isEmbeddedDep(r) {
			if err := installer.InstallToTarget(cd, workflowDepsDir, r.Name); err != nil {
				return fmt.Errorf("install dep %s to workflow deps: %w", r.Name, err)
			}
			continue
		}
		td, err := installer.Targets(target, projectPath, kind)
		if err != nil {
			return fmt.Errorf("resolve target dir for %s: %w", r.Name, err)
		}
		if err := installer.InstallToTarget(cd, td, r.Name); err != nil {
			return fmt.Errorf("install %s to target: %w", r.Name, err)
		}
	}

	if rootManifest.Kind == "Workflow" {
		wfTarget, err := installer.Targets(target, projectPath, "Workflow")
		if err != nil {
			return fmt.Errorf("resolve workflow target for symlink: %w", err)
		}
		if err := installer.CreateWorkflowSymlink(wfTarget, rootName, rootManifest.Spec.Entrypoint); err != nil {
			return fmt.Errorf("create workflow symlink: %w", err)
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	byKey := indexInstalledByKey(existing)
	for _, r := range resolved {
		if isEmbeddedDep(r) {
			continue
		}
		kind := resolvedKind(r)
		installedWith := rootName
		if r.Name == rootName && r.Version == rootManifest.Metadata.Version {
			installedWith = ""
		}
		reg := sourceRefForDB(r.Dependency)
		if installedWith == "" {
			reg = rootSourceRef
		}
		key := kind + "|" + r.Name + "|" + target + "|" + normProject
		if prev, ok := byKey[key]; ok && installedWith != "" {
			installedWith = mergeInstalledWith(prev.InstalledWith, installedWith)
		}
		byKey[key] = &installer.InstalledEntry{
			Name:          r.Name,
			Kind:          kind,
			Version:       r.Version,
			Registry:      reg,
			Target:        target,
			ProjectPath:   normProject,
			InstalledWith: installedWith,
			Status:        "ok",
			UpdatedAt:     now,
		}
	}
	if err := saveInstalledFromIndex(byKey); err != nil {
		return fmt.Errorf("save installed: %w", err)
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Installed", len(resolved), "artifact(s)")
	return nil
}

func installMemoryArtifacts(cmd *cobra.Command, _ []resolver.ResolvedArtifact, rootManifest *artifact.Manifest, target, projectPath, rootSourceRef string, _ bool, allExistingProjects bool) error {
	rootName := rootManifest.Metadata.Name
	rootVersion := rootManifest.Metadata.Version
	cacheDir := installer.CacheDir("Memory", rootName, rootVersion)

	memoryTargetDirs, projectPaths, err := resolveMemoryTargets(cmd, projectPath, allExistingProjects)
	if err != nil {
		return err
	}
	if memoryTargetDirs == nil {
		return nil
	}

	for _, td := range memoryTargetDirs {
		if err := installMemoryToDir(cmd, cacheDir, td, rootName, rootManifest.Spec.Files); err != nil {
			return err
		}
	}

	return saveMemoryDBEntries(rootName, rootVersion, target, rootSourceRef, projectPaths)
}

func resolveMemoryTargets(cmd *cobra.Command, projectPath string, allExistingProjects bool) (memoryTargetDirs, projectPaths []string, err error) {
	if allExistingProjects {
		dirs, err := installer.AllMemoryTargetDirs()
		if err != nil {
			return nil, nil, fmt.Errorf("scan existing projects: %w", err)
		}
		if len(dirs) == 0 {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No existing Claude Code project directories found.")
			return nil, nil, nil
		}
		for _, d := range dirs {
			slug := filepath.Base(filepath.Dir(d))
			realPath, err := installer.SlugToPath(slug)
			if err != nil {
				return nil, nil, fmt.Errorf("reconstruct path for slug %q: %w", slug, err)
			}
			projectPaths = append(projectPaths, realPath)
		}
		return dirs, projectPaths, nil
	}
	td, err := installer.MemoryTargetDir(projectPath)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve memory target dir: %w", err)
	}
	root, err := installer.ResolveProjectRoot(projectPath)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve project root: %w", err)
	}
	return []string{td}, []string{root}, nil
}

func installMemoryToDir(cmd *cobra.Command, cacheDir, targetDir, artifactName string, specFiles []string) error {
	if err := installer.InstallMemoryToTarget(cacheDir, targetDir, artifactName, specFiles); err != nil {
		return fmt.Errorf("install memory to %s: %w", targetDir, err)
	}
	indexEntries := installer.BuildMemoryIndexEntries(cacheDir, artifactName, specFiles)
	memoryMDPath := filepath.Join(targetDir, "MEMORY.md")
	if err := installer.AddMemoryIndexEntries(memoryMDPath, artifactName, indexEntries); err != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: could not update MEMORY.md at %s: %v\n", targetDir, err)
	}
	warnings := installer.ValidateMemoryLinks(targetDir, artifactName)
	for _, w := range warnings {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Installed memory to %s\n", targetDir)
	return nil
}

func saveMemoryDBEntries(rootName, rootVersion, target, rootSourceRef string, projectPaths []string) error {
	existing, err := loadInstalledEntries()
	if err != nil {
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	byKey := indexInstalledByKey(existing)

	for _, pp := range projectPaths {
		key := "Memory|" + rootName + "|" + target + "|" + pp
		byKey[key] = &installer.InstalledEntry{
			Name:        rootName,
			Kind:        "Memory",
			Version:     rootVersion,
			Registry:    rootSourceRef,
			Target:      target,
			ProjectPath: pp,
			Status:      "ok",
			UpdatedAt:   now,
		}
	}

	return saveInstalledFromIndex(byKey)
}

// normalizeProjectPath returns the absolute project path, or "" when unset.
func normalizeProjectPath(projectPath string) (string, error) {
	if projectPath == "" {
		return "", nil
	}
	abs, err := filepath.Abs(projectPath)
	if err != nil {
		return "", fmt.Errorf("resolve project path %q: %w", projectPath, err)
	}
	return abs, nil
}

// loadInstalledEntries loads the installed-entries DB, guaranteeing a non-nil
// slice.
func loadInstalledEntries() ([]installer.InstalledEntry, error) {
	existing, err := installer.LoadInstalled()
	if err != nil {
		return nil, fmt.Errorf("load installed: %w", err)
	}
	if existing == nil {
		existing = []installer.InstalledEntry{}
	}
	return existing, nil
}

// indexInstalledByKey indexes installed entries by kind|name|target|project.
func indexInstalledByKey(existing []installer.InstalledEntry) map[string]*installer.InstalledEntry {
	byKey := make(map[string]*installer.InstalledEntry)
	for i := range existing {
		e := &existing[i]
		key := e.Kind + "|" + e.Name + "|" + e.Target + "|" + e.ProjectPath
		byKey[key] = e
	}
	return byKey
}

// dependencyDigestFn builds a DigestFunc for an OCI or git dependency (nil for
// other dependency types).
func dependencyDigestFn(dep artifact.Dependency) installer.DigestFunc {
	if ociDep, ok := dep.(*artifact.OCIDependency); ok {
		return ociDependencyDigestFn(ociDep)
	}
	if gitDep, ok := dep.(*artifact.GitDependency); ok {
		return gitCommitDigestFn(gitDep)
	}
	return nil
}

// saveInstalledFromIndex flattens a by-key index of installed entries back
// into the installed-entries DB, sorted deterministically.
func saveInstalledFromIndex(byKey map[string]*installer.InstalledEntry) error {
	newEntries := make([]installer.InstalledEntry, 0, len(byKey))
	for _, e := range byKey {
		newEntries = append(newEntries, *e)
	}
	sortInstalledEntries(newEntries)
	return installer.SaveInstalled(newEntries)
}

// gitCommitDigestFn builds a DigestFunc resolving a git dependency to its commit SHA.
func gitCommitDigestFn(dep *artifact.GitDependency) installer.DigestFunc {
	backend := &gitbackend.Backend{}
	return func(ctx context.Context) (string, error) {
		return backend.ResolveCommit(ctx, dep)
	}
}

// parseGitDependency parses a git: reference and asserts it yields a git dependency.
func parseGitDependency(reference string) (*artifact.GitDependency, error) {
	loc, err := registry.ParseReference(reference)
	if err != nil {
		return nil, fmt.Errorf("parse git reference: %w", err)
	}
	gitDep, ok := loc.(*artifact.GitDependency)
	if !ok {
		return nil, fmt.Errorf("expected git dependency from %q", reference)
	}
	return gitDep, nil
}

// rootAsResolved wraps a dependency-less root manifest as the resolved set.
func rootAsResolved(rootManifest *artifact.Manifest) []resolver.ResolvedArtifact {
	return []resolver.ResolvedArtifact{{
		Name:     rootManifest.Metadata.Name,
		Version:  rootManifest.Metadata.Version,
		Manifest: rootManifest,
	}}
}

func sortInstalledEntries(entries []installer.InstalledEntry) {
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		return a.ProjectPath < b.ProjectPath
	})
}

func resolvedKind(r resolver.ResolvedArtifact) string {
	if r.Manifest != nil {
		return r.Manifest.Kind
	}
	return ""
}

// depNameVersion extracts the artifact name and version from a dependency reference.
// For OCI dependencies, name is Repository and version is Tag.
// For Git dependencies, name is derived from Path (last segment) or fallback, version is Ref.
// Returns empty strings if the dependency type is unrecognized.
func depNameVersion(dep artifact.Dependency) (string, string) {
	switch d := dep.(type) {
	case *artifact.OCIDependency:
		return d.Repository, d.Tag
	case *artifact.GitDependency:
		name := d.Path
		if name != "" {
			if i := strings.LastIndex(name, "/"); i >= 0 {
				name = name[i+1:]
			}
		}
		if name == "" {
			if i := strings.LastIndex(d.URL, "/"); i >= 0 {
				name = d.URL[i+1:]
			} else {
				name = d.URL
			}
		}
		return name, d.Ref
	default:
		return "", ""
	}
}

// mergeInstalledWith adds rootName to the space-separated list in existing,
// deduplicating so uninstall can track multiple parent roots for one dep.
func mergeInstalledWith(existing, rootName string) string {
	if existing == "" {
		return rootName
	}
	for _, tok := range strings.Fields(existing) {
		if tok == rootName {
			return existing
		}
	}
	return existing + " " + rootName
}

func validateInstallableKind(kind, target string) error {
	if kind == "Workflow" && target != "claude" {
		return fmt.Errorf("workflow artifacts only support --target claude")
	}
	if kind == "Memory" && target != "claude" {
		return fmt.Errorf("memory artifacts only support --target claude")
	}
	return nil
}

func validateMemoryFlags(kind, projectPath string, allExistingProjects bool) error {
	if kind != "Memory" {
		return nil
	}
	if projectPath == "" && !allExistingProjects {
		return fmt.Errorf("memory artifacts require --project or --all-existing-projects")
	}
	if projectPath != "" && allExistingProjects {
		return fmt.Errorf("--project and --all-existing-projects are mutually exclusive")
	}
	return nil
}

// sourceRefForDB returns the canonical reference string to persist in installed.yaml.
// reinstall-all uses this value directly to re-pull when cache is missing.
func sourceRefForDB(dep artifact.Dependency) string {
	if dep == nil {
		return ""
	}
	return dep.CanonicalRef()
}

// repullToCache re-downloads an artifact using a stored source ref.
// The ref is parsed into a Locator and dispatched via the Router.
func repullToCache(ctx context.Context, sourceRef, cacheDir, name string) error {
	loc, err := registry.ParseReference(sourceRef)
	if err != nil {
		return fmt.Errorf("parse reference %q: %w", sourceRef, err)
	}
	cacheRoot := filepath.Join(installer.CacheRoot(), "cache")
	created, cleanup, err := pullToStagingDir(cacheRoot, name, func(stagingDir string) error {
		return defaultRouter().Pull(ctx, loc, stagingDir)
	})
	if err != nil {
		cleanup()
		return fmt.Errorf("pull artifact %q: %w", sourceRef, err)
	}
	defer cleanup()
	if _, err := os.Stat(created); err != nil {
		return fmt.Errorf("expected artifact directory %q after pull (artifact metadata.name may differ from installed name %q): %w", created, name, err)
	}
	if err := atomicReplaceCacheDir(created, cacheDir); err != nil {
		return err
	}
	// The install path writes the cache digest right after pulling; a
	// re-pull must too, or later digest checks see a missing digest file.
	// Git only: an OCI locator re-pulled here goes through the cache-first
	// digest logic elsewhere, and ResolveDigest needs the live target.
	if gitDep, ok := loc.(*artifact.GitDependency); ok {
		return writeGitCacheDigest(ctx, gitDep, cacheDir)
	}
	return nil
}

// writeGitCacheDigest resolves the dependency's commit and stores it as the
// cache digest, so later digest checks can compare against the remote.
func writeGitCacheDigest(ctx context.Context, gitDep *artifact.GitDependency, cacheDir string) error {
	commit, err := (&gitbackend.Backend{}).ResolveCommit(ctx, gitDep)
	if err != nil {
		return fmt.Errorf("resolve git commit for cache digest: %w", err)
	}
	if err := installer.WriteDigest(cacheDir, commit); err != nil {
		return fmt.Errorf("write cache digest: %w", err)
	}
	return nil
}

// buildRequired returns a map of kind|name -> version for installed entries in the given scope.
// Filters to entries matching projectPath and target to enable per-scope conflict detection.
// Keys include kind so that a Skill and Prompt with the same name don't conflict.
func buildRequired(entries []installer.InstalledEntry, projectPath, target string) map[string]string {
	required := make(map[string]string)
	for _, e := range entries {
		if e.ProjectPath != projectPath {
			continue
		}
		if e.Target != target {
			continue
		}
		required[e.Kind+"|"+e.Name] = e.Version
	}
	return required
}

// ensureArtifactsInCache pulls each resolved artifact into the Striatum cache when missing.
// rootTarget and rootRef apply to resolved[0]; rootTarget may be nil when the root manifest
// was loaded from cache and re-pull lazy-resolves via reference.
func ensureArtifactsInCache(ctx context.Context, reference, kind string, rootTarget oras.ReadOnlyTarget, rootRef string, resolved []resolver.ResolvedArtifact) error {
	cacheRoot := filepath.Join(installer.CacheRoot(), "cache")
	for i, r := range resolved {
		idx, res := i, r
		cacheDir := installer.CacheDir(resolvedKind(res), res.Name, res.Version)

		// Construct DigestFunc based on artifact type
		var digestFn installer.DigestFunc
		if idx == 0 {
			// Root artifact: use rootTarget/rootRef if available
			if rootTarget != nil && !strings.HasPrefix(reference, "git:") {
				capturedTarget, capturedRef := rootTarget, rootRef
				digestFn = func(ctx context.Context) (string, error) {
					return oci.ResolveDigest(ctx, capturedTarget, capturedRef)
				}
			} else if rootTarget == nil && !strings.HasPrefix(reference, "git:") && (strings.Contains(reference, "/") || strings.HasPrefix(reference, "oci:")) {
				// Root was loaded from cache; lazy-resolve target for digest (only if not short ref)
				capturedRef := reference
				digestFn = func(ctx context.Context) (string, error) {
					t, ref, _, err := resolveTargetAndRef(capturedRef)
					if err != nil {
						return "", err
					}
					return oci.ResolveDigest(ctx, t, ref)
				}
			}
			if strings.HasPrefix(reference, "git:") {
				loc, err := registry.ParseReference(reference)
				if err != nil {
					return fmt.Errorf("parse git reference %q: %w", reference, err)
				}
				if gitDep, ok := loc.(*artifact.GitDependency); ok {
					if kind != "" {
						gitDep.Kind = kind
					}
					digestFn = gitCommitDigestFn(gitDep)
				}
			}
		} else {
			// Dependency: check if it's an OCI dependency
			digestFn = dependencyDigestFn(res.Dependency)
		}

		pullFn := func(ctx context.Context, _ string) error {
			created, cleanup, err := pullToStagingDir(cacheRoot, res.Name, func(stagingDir string) error {
				if idx == 0 {
					if strings.HasPrefix(reference, "git:") {
						loc, err := registry.ParseReference(reference)
						if err != nil {
							return fmt.Errorf("parse git reference: %w", err)
						}
						if gitDep, ok := loc.(*artifact.GitDependency); ok && kind != "" {
							gitDep.Kind = kind
						}
						if err := defaultRouter().Pull(ctx, loc, stagingDir); err != nil {
							return fmt.Errorf("download git artifact: %w", err)
						}
					} else {
						pullTarget := rootTarget
						pullRef := rootRef
						if pullTarget == nil {
							resolvedTarget, resolvedRef, _, err := resolveTargetAndRef(reference)
							if err != nil {
								return fmt.Errorf("root was loaded from cache but cache is no longer present; cannot re-pull: %w", err)
							}
							pullTarget, pullRef = resolvedTarget, resolvedRef
						}
						if err := oci.Pull(ctx, pullTarget, pullRef, stagingDir); err != nil {
							return fmt.Errorf("download OCI artifact: %w", err)
						}
					}
				} else {
					if err := pullDependency(ctx, res.Dependency, stagingDir); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				cleanup()
				return err
			}
			defer cleanup()
			if err := atomicReplaceCacheDir(created, cacheDir); err != nil {
				return fmt.Errorf("finalize cache directory: %w", err)
			}
			return nil
		}
		if err := installer.EnsureInCache(ctx, cacheDir, pullFn, digestFn); err != nil {
			return fmt.Errorf("pull %s@%s: %w", res.Name, res.Version, err)
		}
	}
	return nil
}

// pullDependency dispatches a pull to the correct backend via the Router.
// ociDependencyDigestFn returns the cache-identity function for an OCI
// dependency. A pinned dependency is immutable: its cache identity is the
// declared digest, not whatever the tag points at now.
func ociDependencyDigestFn(dep *artifact.OCIDependency) installer.DigestFunc {
	capturedDep := dep
	return func(ctx context.Context) (string, error) {
		if capturedDep.Digest != "" {
			return capturedDep.Digest, nil
		}
		repoPath := capturedDep.RegistryHost + "/" + capturedDep.Repository
		reg, err := oci.NewRepository(repoPath)
		if err != nil {
			return "", err
		}
		return oci.ResolveDigest(ctx, reg, capturedDep.Tag)
	}
}

func pullDependency(ctx context.Context, dep artifact.Dependency, outputDir string) error {
	if dep == nil {
		return fmt.Errorf("nil dependency")
	}
	return defaultRouter().Pull(ctx, dep, outputDir)
}

// pullToStagingDir creates a unique temporary directory under parentDir,
// calls pullFn with it, and returns the path to the artifact subdirectory
// (tmpDir/<artifactName>). The caller MUST call cleanup when done.
func pullToStagingDir(parentDir, artifactName string, pullFn func(stagingDir string) error) (artifactDir string, cleanup func(), err error) {
	if strings.ContainsAny(artifactName, "/\\") || strings.Contains(artifactName, "..") {
		return "", func() {}, fmt.Errorf("unsafe artifact name %q", artifactName)
	}
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return "", func() {}, fmt.Errorf("create parent dir: %w", err)
	}
	tmpDir, err := os.MkdirTemp(parentDir, ".staging-"+artifactName+"-*")
	if err != nil {
		return "", func() {}, fmt.Errorf("create staging dir: %w", err)
	}
	cleanupFn := func() { _ = os.RemoveAll(tmpDir) }
	if err := pullFn(tmpDir); err != nil {
		return "", cleanupFn, err
	}
	return filepath.Join(tmpDir, artifactName), cleanupFn, nil
}

// atomicReplaceCacheDir moves created (fresh pull) to cacheDir, removing cacheDir first if it exists
// (e.g. partial/corrupt cache missing artifact.json) so Rename succeeds.
func atomicReplaceCacheDir(created, cacheDir string) error {
	if err := os.RemoveAll(cacheDir); err != nil {
		return fmt.Errorf("remove existing cache dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(cacheDir), 0o755); err != nil {
		return fmt.Errorf("create cache parent dir: %w", err)
	}
	if err := os.Rename(created, cacheDir); err != nil {
		if rmErr := os.RemoveAll(created); rmErr != nil {
			return fmt.Errorf("rename to cache dir: %w (cleanup of %q failed: %v)", err, created, rmErr)
		}
		return fmt.Errorf("rename to cache dir: %w", err)
	}
	return nil
}
