package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hbelmiro/striatum/pkg/artifact"
)

func fileURL(path string) string {
	p := filepath.ToSlash(path)
	if len(p) > 0 && p[0] != '/' {
		p = "/" + p
	}
	return "file://" + p
}

// runGit runs a git command with an isolated environment, failing the test
// on error. All git fixtures in this package use it.
func runGit(t *testing.T, wd string, args ...string) {
	t.Helper()
	runGitOut(t, wd, args...)
}

// runGitOut is runGit returning the command's trimmed stdout.
func runGitOut(t *testing.T, wd string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = wd
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v failed: %s\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// setupLocalRepo creates a bare git repo with an artifact.json and skill file
// at the given subPath (empty string = repo root), tagged with tagName.
// Returns the file:// URL to the bare repo.
func setupLocalRepo(t *testing.T, subPath, tagName string) string {
	t.Helper()
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	run := func(wd string, args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wd
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %s\n%s", args, err, out)
		}
	}

	run(dir, "git", "init", "--bare", "-b", "master", bareDir)
	run(dir, "git", "clone", bareDir, workDir)

	artifactDir := workDir
	if subPath != "" {
		artifactDir = filepath.Join(workDir, subPath)
		if err := os.MkdirAll(artifactDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	manifest := `{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {"name": "test-skill", "version": "1.0.0"},
  "spec": {"entrypoint": "SKILL.md", "files": ["SKILL.md"]}
}`
	if err := os.WriteFile(filepath.Join(artifactDir, "artifact.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(artifactDir, "SKILL.md"), []byte("# Test Skill"), 0o644); err != nil {
		t.Fatal(err)
	}

	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "init")
	run(workDir, "git", "tag", tagName)
	run(workDir, "git", "push", "origin", "HEAD", "--tags")

	return fileURL(bareDir)
}

func TestBackend_Inspect_RootPath(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}
	m, err := b.Inspect(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "v1.0.0",
	})
	if err != nil {
		t.Fatalf("Inspect() err = %v", err)
	}
	if m.Metadata.Name != "test-skill" || m.Metadata.Version != "1.0.0" {
		t.Errorf("manifest = %+v", m.Metadata)
	}
}

func TestBackend_Inspect_SubPath(t *testing.T) {
	url := setupLocalRepo(t, "packages/skill", "v2.0.0")
	b := &Backend{}
	m, err := b.Inspect(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "v2.0.0", Path: "packages/skill",
	})
	if err != nil {
		t.Fatalf("Inspect() err = %v", err)
	}
	if m.Metadata.Name != "test-skill" {
		t.Errorf("name = %q", m.Metadata.Name)
	}
}

func TestBackend_Inspect_InvalidRef(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}
	_, err := b.Inspect(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "nonexistent-tag",
	})
	if err == nil {
		t.Fatal("Inspect() err = nil, want error for bad ref")
	}
}

func TestBackend_Inspect_InvalidURL(t *testing.T) {
	b := &Backend{}
	_, err := b.Inspect(context.Background(), &artifact.GitDependency{
		URL: "file:///nonexistent/repo.git", Ref: "v1",
	})
	if err == nil {
		t.Fatal("Inspect() err = nil, want error for bad URL")
	}
}

func TestBackend_Pull_RootPath(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}
	outDir := t.TempDir()
	err := b.Pull(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "v1.0.0",
	}, outDir)
	if err != nil {
		t.Fatalf("Pull() err = %v", err)
	}

	skillDir := filepath.Join(outDir, "test-skill")
	if _, err := os.Stat(filepath.Join(skillDir, "artifact.json")); err != nil {
		t.Errorf("artifact.json missing: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(skillDir, "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	if !strings.Contains(string(data), "Test Skill") {
		t.Errorf("SKILL.md content = %q", data)
	}
}

func TestBackend_Pull_SubPath(t *testing.T) {
	url := setupLocalRepo(t, "packages/skill", "v1.0.0")
	b := &Backend{}
	outDir := t.TempDir()
	err := b.Pull(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "v1.0.0", Path: "packages/skill",
	}, outDir)
	if err != nil {
		t.Fatalf("Pull() err = %v", err)
	}

	if _, err := os.Stat(filepath.Join(outDir, "test-skill", "SKILL.md")); err != nil {
		t.Errorf("SKILL.md missing: %v", err)
	}
}

// setupMultiBranchRepo creates a bare git repo whose default branch is
// master, with a second branch main carrying different content, and an
// annotated tag v2.0.0 pointing at main's commit. Returns the file:// URL
// and the SHA of the main branch commit.
func setupMultiBranchRepo(t *testing.T) (url, mainSHA string) {
	t.Helper()
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	manifest := `{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {"name": "test-skill", "version": "1.0.0"},
  "spec": {"entrypoint": "SKILL.md", "files": ["SKILL.md"]}
}`

	runGit(t, dir, "git", "init", "--bare", "-b", "master", bareDir)
	runGit(t, dir, "git", "clone", bareDir, workDir)
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "SKILL.md"), []byte("# Default"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "git", "add", "-A")
	runGit(t, workDir, "git", "commit", "-m", "init")
	runGit(t, workDir, "git", "push", "origin", "HEAD")

	runGit(t, workDir, "git", "checkout", "-b", "main")
	if err := os.WriteFile(filepath.Join(workDir, "SKILL.md"), []byte("# Main Branch"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "git", "add", "-A")
	runGit(t, workDir, "git", "commit", "-m", "main branch commit")
	sha := runGitOut(t, workDir, "git", "rev-parse", "HEAD")
	runGit(t, workDir, "git", "tag", "-a", "v2.0.0", "-m", "annotated tag on main")
	runGit(t, workDir, "git", "push", "origin", "main", "--tags")

	return fileURL(bareDir), sha
}

// TestBackend_RefResolution covers issue #193 for both Inspect and Pull:
// after a clone, only the default branch exists as a local ref; every other
// ref must resolve via the refs/remotes/origin fallback, fully-qualified
// refs, tags, SHAs, and pinned commits alike. Each case pins the exact
// SKILL.md content, so a wrong-ref resolution fails the test.
func TestBackend_RefResolution(t *testing.T) {
	url, mainSHA := setupMultiBranchRepo(t)

	tests := []struct {
		name      string
		ref       string
		commit    string
		wantSkill string
	}{
		{"non-default branch", "main", "", "# Main Branch"},
		{"HEAD ref", "HEAD", "", "# Default"},
		{"fully-qualified branch", "refs/heads/main", "", "# Main Branch"},
		{"fully-qualified tag", "refs/tags/v2.0.0", "", "# Main Branch"},
		{"annotated tag", "v2.0.0", "", "# Main Branch"},
		{"bare SHA of non-default branch commit", mainSHA, "", "# Main Branch"},
		// Commit pins the tree; Ref is ignored for resolution.
		{"HEAD ref with pinned commit", "HEAD", mainSHA, "# Main Branch"},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/Pull", func(t *testing.T) {
			b := &Backend{}
			outDir := t.TempDir()
			err := b.Pull(context.Background(), &artifact.GitDependency{
				URL: url, Ref: tt.ref, Commit: tt.commit,
			}, outDir)
			if err != nil {
				t.Fatalf("Pull() err = %v", err)
			}
			data, err := os.ReadFile(filepath.Join(outDir, "test-skill", "SKILL.md"))
			if err != nil {
				t.Fatalf("read SKILL.md: %v", err)
			}
			if got := strings.TrimSpace(string(data)); got != tt.wantSkill {
				t.Errorf("SKILL.md = %q, want %q", got, tt.wantSkill)
			}
		})
		t.Run(tt.name+"/Inspect", func(t *testing.T) {
			b := &Backend{}
			m, err := b.Inspect(context.Background(), &artifact.GitDependency{
				URL: url, Ref: tt.ref, Commit: tt.commit,
			})
			if err != nil {
				t.Fatalf("Inspect() err = %v", err)
			}
			if m.Metadata.Name != "test-skill" || m.Spec.Entrypoint != "SKILL.md" {
				t.Errorf("manifest = %+v", m)
			}
		})
	}
}

func TestBackend_Pull_MissingRefErrorMentionsRefAndURL(t *testing.T) {
	url, _ := setupMultiBranchRepo(t)
	for _, ref := range []string{"no-such-branch", "refs/heads/no-such-branch"} {
		t.Run(ref, func(t *testing.T) {
			b := &Backend{}
			err := b.Pull(context.Background(), &artifact.GitDependency{
				URL: url, Ref: ref,
			}, t.TempDir())
			if err == nil {
				t.Fatal("Pull() err = nil, want error")
			}
			if !strings.Contains(err.Error(), "no-such-branch") || !strings.Contains(err.Error(), url) {
				t.Errorf("error should name ref and URL, got: %v", err)
			}
		})
	}
}

// setupAmbiguousRepo creates a bare repo where the short name "release"
// matches both a branch and a tag pointing at different commits, plus a
// "aligned" branch and tag pair pointing at the same commit.
func setupAmbiguousRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	writeSkill := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(workDir, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, workDir, "git", "add", "-A")
		runGit(t, workDir, "git", "commit", "-m", content)
	}

	runGit(t, dir, "git", "init", "--bare", "-b", "master", bareDir)
	runGit(t, dir, "git", "clone", bareDir, workDir)
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte(`{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {"name": "test-skill", "version": "1.0.0"},
  "spec": {"entrypoint": "SKILL.md", "files": ["SKILL.md"]}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSkill("# First")
	runGit(t, workDir, "git", "tag", "release")
	runGit(t, workDir, "git", "tag", "aligned")
	runGit(t, workDir, "git", "push", "origin", "HEAD", "--tags")

	runGit(t, workDir, "git", "checkout", "-b", "release")
	writeSkill("# Second")
	runGit(t, workDir, "git", "push", "origin", "refs/heads/release:refs/heads/release")

	runGit(t, workDir, "git", "checkout", "-b", "aligned", "master")
	runGit(t, workDir, "git", "push", "origin", "refs/heads/aligned:refs/heads/aligned")

	return fileURL(bareDir)
}

// TestBackend_Pull_AmbiguousRef pins that withTree errors on a short name
// matching both a branch and a tag with different commits, exactly like
// ResolveCommit does — Pull must not install a tree that the later digest
// pinning rejects.
func TestBackend_Pull_AmbiguousRef(t *testing.T) {
	url := setupAmbiguousRepo(t)
	b := &Backend{}
	err := b.Pull(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "release",
	}, t.TempDir())
	if err == nil {
		t.Fatal("Pull() err = nil, want ambiguity error")
	}
	if !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("error should mention ambiguous, got: %v", err)
	}
}

func TestBackend_Pull_BranchAndTagSameCommit(t *testing.T) {
	url := setupAmbiguousRepo(t)
	b := &Backend{}
	outDir := t.TempDir()
	if err := b.Pull(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "aligned",
	}, outDir); err != nil {
		t.Fatalf("Pull() err = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(outDir, "test-skill", "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "# First" {
		t.Errorf("SKILL.md = %q, want %q", got, "# First")
	}
}

func TestBackend_Inspect_InvalidJSON(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	run := func(wd string, args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wd
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %s\n%s", args, err, out)
		}
	}

	run(dir, "git", "init", "--bare", "-b", "master", bareDir)
	run(dir, "git", "clone", bareDir, workDir)
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte("{invalid json"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "init")
	run(workDir, "git", "tag", "v1.0.0")
	run(workDir, "git", "push", "origin", "HEAD", "--tags")

	b := &Backend{}
	_, err := b.Inspect(context.Background(), &artifact.GitDependency{
		URL: fileURL(bareDir), Ref: "v1.0.0",
	})
	if err == nil {
		t.Fatal("Inspect() should fail for invalid JSON in artifact.json")
	}
	if !strings.Contains(err.Error(), "parse artifact.json") {
		t.Errorf("error should mention parse artifact.json: %v", err)
	}
}

func TestBackend_Pull_MissingSpecFile(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	run := func(wd string, args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wd
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %s\n%s", args, err, out)
		}
	}

	run(dir, "git", "init", "--bare", "-b", "master", bareDir)
	run(dir, "git", "clone", bareDir, workDir)

	manifest := `{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {"name": "incomplete", "version": "1.0.0"},
  "spec": {"entrypoint": "SKILL.md", "files": ["SKILL.md", "missing.md"]}
}`
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "SKILL.md"), []byte("# OK"), 0o644); err != nil {
		t.Fatal(err)
	}

	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "init")
	run(workDir, "git", "tag", "v1.0.0")
	run(workDir, "git", "push", "origin", "HEAD", "--tags")

	b := &Backend{}
	outDir := t.TempDir()
	err := b.Pull(context.Background(), &artifact.GitDependency{
		URL: fileURL(bareDir), Ref: "v1.0.0",
	}, outDir)
	if err == nil {
		t.Fatal("Pull() should fail when spec.files lists a missing file")
	}
	if !strings.Contains(err.Error(), "missing.md") {
		t.Errorf("error should mention the missing file: %v", err)
	}
}

func TestBackend_Pull_RejectsPathTraversal(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	run := func(wd string, args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wd
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %s\n%s", args, err, out)
		}
	}

	run(dir, "git", "init", "--bare", "-b", "master", bareDir)
	run(dir, "git", "clone", bareDir, workDir)

	manifest := `{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {"name": "evil-skill", "version": "1.0.0"},
  "spec": {"entrypoint": "SKILL.md", "files": ["SKILL.md", "../../../etc/passwd"]}
}`
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "SKILL.md"), []byte("# Evil"), 0o644); err != nil {
		t.Fatal(err)
	}

	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "init")
	run(workDir, "git", "tag", "v1.0.0")
	run(workDir, "git", "push", "origin", "HEAD", "--tags")

	repoURL := fileURL(bareDir)
	b := &Backend{}
	outDir := t.TempDir()
	err := b.Pull(context.Background(), &artifact.GitDependency{
		URL: repoURL, Ref: "v1.0.0",
	}, outDir)
	if err == nil {
		t.Fatal("Pull() should reject path traversal in spec.files")
	}
	if !strings.Contains(err.Error(), "unsafe file path") {
		t.Errorf("error should mention unsafe file path, got: %v", err)
	}
}

func TestBackend_Pull_RejectsUnsafeMetadataName(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	run := func(wd string, args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wd
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %s\n%s", args, err, out)
		}
	}

	run(dir, "git", "init", "--bare", "-b", "master", bareDir)
	run(dir, "git", "clone", bareDir, workDir)

	manifest := `{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {"name": "../../escape", "version": "1.0.0"},
  "spec": {"entrypoint": "SKILL.md", "files": ["SKILL.md"]}
}`
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "SKILL.md"), []byte("# Evil"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "init")
	run(workDir, "git", "tag", "v1.0.0")
	run(workDir, "git", "push", "origin", "HEAD", "--tags")

	b := &Backend{}
	outDir := t.TempDir()
	err := b.Pull(context.Background(), &artifact.GitDependency{
		URL: fileURL(bareDir), Ref: "v1.0.0",
	}, outDir)
	if err == nil {
		t.Fatal("Pull() should reject unsafe metadata.name")
	}
	if !strings.Contains(err.Error(), "unsafe") {
		t.Errorf("error should mention unsafe, got: %v", err)
	}
}

// --- ResolveCommit ---

func TestResolveCommit_PinnedCommit(t *testing.T) {
	b := &Backend{}
	commit := "abcdef0123456789abcdef0123456789abcdef01"
	got, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: "https://example.com/repo.git", Ref: "main", Commit: commit,
	})
	if err != nil {
		t.Fatalf("ResolveCommit() err = %v", err)
	}
	if got != commit {
		t.Errorf("got %q, want %q", got, commit)
	}
}

func TestResolveCommit_BareSHARef(t *testing.T) {
	b := &Backend{}
	sha := "abcdef0123456789abcdef0123456789abcdef01"
	got, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: "https://example.com/repo.git", Ref: sha,
	})
	if err != nil {
		t.Fatalf("ResolveCommit() err = %v", err)
	}
	if got != sha {
		t.Errorf("got %q, want %q", got, sha)
	}
}

func TestResolveCommit_BranchRef(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}
	got, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "master",
	})
	if err != nil {
		t.Fatalf("ResolveCommit() err = %v", err)
	}
	if len(got) != 40 {
		t.Errorf("expected 40-char SHA, got %q (len %d)", got, len(got))
	}
}

func TestResolveCommit_TagRef(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}
	got, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "v1.0.0",
	})
	if err != nil {
		t.Fatalf("ResolveCommit() err = %v", err)
	}
	if len(got) != 40 {
		t.Errorf("expected 40-char SHA, got %q (len %d)", got, len(got))
	}
}

func TestResolveCommit_TagAndBranchAgree(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}
	tagSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "v1.0.0",
	})
	if err != nil {
		t.Fatalf("tag: %v", err)
	}
	branchSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "master",
	})
	if err != nil {
		t.Fatalf("branch: %v", err)
	}
	if tagSHA != branchSHA {
		t.Errorf("tag SHA %q != branch SHA %q (same commit)", tagSHA, branchSHA)
	}
}

func TestResolveCommit_AnnotatedTag(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	run := func(wd string, args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wd
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %s\n%s", args, err, out)
		}
	}

	run(dir, "git", "init", "--bare", "-b", "master", bareDir)
	run(dir, "git", "clone", bareDir, workDir)
	if err := os.WriteFile(filepath.Join(workDir, "file.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "init")
	run(workDir, "git", "tag", "-a", "v2.0.0", "-m", "annotated tag")
	run(workDir, "git", "push", "origin", "HEAD", "--tags")

	b := &Backend{}
	repoURL := fileURL(bareDir)

	tagSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: repoURL, Ref: "v2.0.0",
	})
	if err != nil {
		t.Fatalf("ResolveCommit() err = %v", err)
	}
	if len(tagSHA) != 40 {
		t.Errorf("expected 40-char SHA, got %q (len %d)", tagSHA, len(tagSHA))
	}

	branchSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: repoURL, Ref: "master",
	})
	if err != nil {
		t.Fatalf("branch resolve err = %v", err)
	}
	if tagSHA != branchSHA {
		t.Errorf("annotated tag SHA %q != branch SHA %q (should dereference to commit)", tagSHA, branchSHA)
	}
}

func TestResolveCommit_FullyQualifiedBranchRef(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}

	shortSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "master",
	})
	if err != nil {
		t.Fatalf("short ref: %v", err)
	}

	fullSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "refs/heads/master",
	})
	if err != nil {
		t.Fatalf("fully-qualified ref: %v", err)
	}

	if shortSHA != fullSHA {
		t.Errorf("short %q != full %q", shortSHA, fullSHA)
	}
}

func TestResolveCommit_FullyQualifiedTagRef(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}

	shortSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "v1.0.0",
	})
	if err != nil {
		t.Fatalf("short ref: %v", err)
	}

	fullSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "refs/tags/v1.0.0",
	})
	if err != nil {
		t.Fatalf("fully-qualified ref: %v", err)
	}

	if shortSHA != fullSHA {
		t.Errorf("short %q != full %q", shortSHA, fullSHA)
	}
}

func TestResolveCommit_HEADRef(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}

	headSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "HEAD",
	})
	if err != nil {
		t.Fatalf("ResolveCommit(HEAD) err = %v", err)
	}

	masterSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "master",
	})
	if err != nil {
		t.Fatalf("ResolveCommit(master) err = %v", err)
	}

	if headSHA != masterSHA {
		t.Errorf("HEAD %q != master %q", headSHA, masterSHA)
	}
}

// TestResolveCommit_HEADRef_ChasesSymbolicTarget proves ResolveCommit(HEAD)
// follows the remote's symbolic HEAD to the default branch in a repo where
// other branches carry different commits — distinguishing the target-chase
// from a direct HEAD hash.
func TestResolveCommit_HEADRef_ChasesSymbolicTarget(t *testing.T) {
	url, mainSHA := setupMultiBranchRepo(t)
	b := &Backend{}

	headSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "HEAD",
	})
	if err != nil {
		t.Fatalf("ResolveCommit(HEAD) err = %v", err)
	}

	masterSHA, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "master",
	})
	if err != nil {
		t.Fatalf("ResolveCommit(master) err = %v", err)
	}

	if headSHA != masterSHA {
		t.Errorf("HEAD %q != master %q", headSHA, masterSHA)
	}
	if headSHA == mainSHA {
		t.Errorf("HEAD %q unexpectedly equals main %q; target chase broken", headSHA, mainSHA)
	}
}

// setupDetachedHeadRepo creates a bare repo whose HEAD is a raw SHA (no
// symbolic target): ls-remote advertises HEAD with a direct hash.
func setupDetachedHeadRepo(t *testing.T) (string, string) {
	t.Helper()
	url, _ := setupMultiBranchRepo(t)
	barePath := strings.TrimPrefix(url, "file://")
	masterSHA := runGitOut(t, barePath, "git", "rev-parse", "refs/heads/master")
	if err := os.WriteFile(filepath.Join(barePath, "HEAD"), []byte(masterSHA), 0o644); err != nil {
		t.Fatal(err)
	}
	return url, masterSHA
}

func TestResolveCommit_HeadRef_DetachedHash(t *testing.T) {
	url, sha := setupDetachedHeadRepo(t)
	b := &Backend{}

	got, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "HEAD",
	})
	if err != nil {
		t.Fatalf("ResolveCommit(HEAD) err = %v", err)
	}
	if got != sha {
		t.Errorf("ResolveCommit(HEAD) = %q, want detached SHA %q", got, sha)
	}
}

func TestBackend_Pull_HeadRef_DetachedHash(t *testing.T) {
	url, _ := setupDetachedHeadRepo(t)
	b := &Backend{}
	outDir := t.TempDir()
	if err := b.Pull(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "HEAD",
	}, outDir); err != nil {
		t.Fatalf("Pull() err = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(outDir, "test-skill", "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "# Default" {
		t.Errorf("SKILL.md = %q, want %q", got, "# Default")
	}
}

func TestResolveCommit_AmbiguousBranchAndTag(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	run := func(wd string, args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wd
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %s\n%s", args, err, out)
		}
	}

	run(dir, "git", "init", "--bare", "-b", "master", bareDir)
	run(dir, "git", "clone", bareDir, workDir)
	if err := os.WriteFile(filepath.Join(workDir, "file.txt"), []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "first")
	run(workDir, "git", "tag", "release")
	run(workDir, "git", "push", "origin", "HEAD", "--tags")

	run(workDir, "git", "checkout", "-b", "release")
	if err := os.WriteFile(filepath.Join(workDir, "file.txt"), []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "second")
	run(workDir, "git", "push", "origin", "refs/heads/release:refs/heads/release")

	b := &Backend{}
	_, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: fileURL(bareDir), Ref: "release",
	})
	if err == nil {
		t.Fatal("expected error for ambiguous ref (branch and tag with same name)")
	}
	if !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("error should mention ambiguous, got: %v", err)
	}
}

func TestResolveCommit_InvalidRef(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}
	_, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: url, Ref: "nonexistent-ref",
	})
	if err == nil {
		t.Fatal("expected error for nonexistent ref")
	}
}

func TestResolveCommit_InvalidURL(t *testing.T) {
	b := &Backend{}
	_, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: "file:///nonexistent/repo.git", Ref: "main",
	})
	if err == nil {
		t.Fatal("expected error for invalid URL")
	}
}

func TestResolveCommit_StableWhenUnchanged(t *testing.T) {
	url := setupLocalRepo(t, "", "v1.0.0")
	b := &Backend{}
	dep := &artifact.GitDependency{URL: url, Ref: "v1.0.0"}

	first, err := b.ResolveCommit(context.Background(), dep)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := b.ResolveCommit(context.Background(), dep)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if first != second {
		t.Errorf("same ref returned different SHAs: %q vs %q", first, second)
	}
}

func TestResolveCommit_DetectsNewCommit(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	run := func(wd string, args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wd
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %s\n%s", args, err, out)
		}
	}

	run(dir, "git", "init", "--bare", "-b", "master", bareDir)
	run(dir, "git", "clone", bareDir, workDir)
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "first")
	run(workDir, "git", "push", "origin", "HEAD")

	b := &Backend{}
	repoURL := fileURL(bareDir)
	first, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: repoURL, Ref: "master",
	})
	if err != nil {
		t.Fatalf("first resolve: %v", err)
	}

	if err := os.WriteFile(filepath.Join(workDir, "new-file.txt"), []byte("update"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "second")
	run(workDir, "git", "push", "origin", "HEAD")

	second, err := b.ResolveCommit(context.Background(), &artifact.GitDependency{
		URL: repoURL, Ref: "master",
	})
	if err != nil {
		t.Fatalf("second resolve: %v", err)
	}

	if first == second {
		t.Errorf("expected different SHAs after new commit, both = %q", first)
	}
}

func TestBackend_Pull_UsesPinnedCommit(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	run := func(wd string, args ...string) string {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wd
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %s\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	run(dir, "git", "init", "--bare", "-b", "master", bareDir)
	run(dir, "git", "clone", bareDir, workDir)

	manifest := `{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {"name": "test-skill", "version": "1.0.0"},
  "spec": {"entrypoint": "SKILL.md", "files": ["SKILL.md"]}
}`
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "SKILL.md"), []byte("# Original"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "first")
	firstSHA := run(workDir, "git", "rev-parse", "HEAD")
	run(workDir, "git", "push", "origin", "HEAD")

	if err := os.WriteFile(filepath.Join(workDir, "SKILL.md"), []byte("# Updated"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "second")
	run(workDir, "git", "push", "origin", "HEAD")

	b := &Backend{}
	outDir := t.TempDir()
	err := b.Pull(context.Background(), &artifact.GitDependency{
		URL: fileURL(bareDir), Ref: "master", Commit: firstSHA,
	}, outDir)
	if err != nil {
		t.Fatalf("Pull() err = %v", err)
	}

	data, err := os.ReadFile(filepath.Join(outDir, "test-skill", "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	if !strings.Contains(string(data), "Original") {
		t.Errorf("expected content from pinned commit (Original), got %q", string(data))
	}
	if strings.Contains(string(data), "Updated") {
		t.Errorf("got content from branch HEAD instead of pinned commit: %q", string(data))
	}
}

func TestBackend_Inspect_UsesPinnedCommit(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")

	run := func(wd string, args ...string) string {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wd
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %s\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	run(dir, "git", "init", "--bare", "-b", "master", bareDir)
	run(dir, "git", "clone", bareDir, workDir)

	manifest := `{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {"name": "test-skill", "version": "1.0.0"},
  "spec": {"entrypoint": "SKILL.md", "files": ["SKILL.md"]}
}`
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "SKILL.md"), []byte("# Original"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "first")
	firstSHA := run(workDir, "git", "rev-parse", "HEAD")
	run(workDir, "git", "push", "origin", "HEAD")

	manifest2 := `{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {"name": "test-skill", "version": "2.0.0"},
  "spec": {"entrypoint": "SKILL.md", "files": ["SKILL.md"]}
}`
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte(manifest2), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "second")
	run(workDir, "git", "push", "origin", "HEAD")

	b := &Backend{}
	m, err := b.Inspect(context.Background(), &artifact.GitDependency{
		URL: fileURL(bareDir), Ref: "master", Commit: firstSHA,
	})
	if err != nil {
		t.Fatalf("Inspect() err = %v", err)
	}
	if m.Metadata.Version != "1.0.0" {
		t.Errorf("expected version 1.0.0 from pinned commit, got %q", m.Metadata.Version)
	}
}

func TestValidateFilePaths(t *testing.T) {
	tests := []struct {
		name    string
		files   []string
		wantErr bool
	}{
		{"normal files", []string{"SKILL.md", "lib/helper.py"}, false},
		{"parent traversal", []string{"../etc/passwd"}, true},
		{"absolute path", []string{"/etc/passwd"}, true},
		{"dot-dot in middle", []string{"foo/../../etc/passwd"}, true},
		{"current dir prefix", []string{"./SKILL.md"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateFilePaths(tt.files)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateFilePaths(%v) err = %v, wantErr %v", tt.files, err, tt.wantErr)
			}
		})
	}
}
