package cli

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hbelmiro/striatum/internal/testsys"
	"github.com/hbelmiro/striatum/pkg/artifact"
	"github.com/hbelmiro/striatum/pkg/installer"
	"github.com/hbelmiro/striatum/pkg/oci"
	"github.com/hbelmiro/striatum/pkg/resolver"
)

func TestInstall_MissingTargetErrors(t *testing.T) {
	root := NewRootCommand()
	root.SetArgs([]string{"install", "localhost:5000/skills/foo:1.0.0"})
	err := root.Execute()
	if err == nil {
		t.Error("install without --target: expected error")
	}
	if err != nil && !strings.Contains(err.Error(), "target") {
		t.Errorf("error should mention target: %v", err)
	}
}

func TestInstall_InvalidTargetErrors(t *testing.T) {
	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "all", "localhost:5000/skills/foo:1.0.0"})
	err := root.Execute()
	if err == nil {
		t.Error("install --target all: expected error")
	}
}

func TestInstall_HappyPathNoDeps(t *testing.T) {
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "install-test", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "SKILL.md"), []byte("# x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "cursor", "oci:" + layoutDir + ":install-test:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("output %q", out.String())
	}
	cursorSkills := filepath.Join(home, ".cursor", "skills", "install-test")
	if _, err := os.Stat(filepath.Join(cursorSkills, "artifact.json")); err != nil {
		t.Errorf("artifact not installed: %v", err)
	}
}

func TestRefToCacheCandidate(t *testing.T) {
	tests := []struct {
		name      string
		reference string
		wantName  string
		wantVer   string
		wantOK    bool
	}{
		{"registry ref", "localhost:5000/skills/foo:1.0.0", "foo", "1.0.0", true},
		{"registry ref path", "host/a/b/c:2.0.0", "c", "2.0.0", true},
		{"dep ref (registry/name:version)", "example-skill/example-helper-a:1.0.0", "example-helper-a", "1.0.0", true},
		{"oci ref name:version", "oci:/path/layout:my-skill:1.0.0", "my-skill", "1.0.0", true},
		{"oci ref tag only", "oci:/path:1.0.0", "", "", false},
		{"oci ref empty name", "oci:/path: :1.0.0", "", "", false},
		{"oci ref empty version", "oci:/path:foo: ", "", "", false},
		{"invalid no colon", "no-colon-at-all", "", "", false},
		{"git ref rejected", "git:https://github.com/org/repo@v1.0.0", "", "", false},
		{"git ref with path rejected", "git:https://github.com/org/repo@main#skills/foo", "", "", false},
		{"registry ref with digest", "localhost:5000/skills/foo:1.0.0@sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", "foo", "1.0.0", true},
		{"registry ref deep path with digest", "host/a/b/c:2.0.0@sha256:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789", "c", "2.0.0", true},
		{"git ref with commit rejected", "git:https://github.com/org/repo@main!abcdef0123456789abcdef0123456789abcdef01", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotName, gotVer, gotOK := refToCacheCandidate(tt.reference)
			if gotOK != tt.wantOK || gotName != tt.wantName || gotVer != tt.wantVer {
				t.Errorf("refToCacheCandidate(%q) = %q, %q, %v; want %q, %q, %v",
					tt.reference, gotName, gotVer, gotOK, tt.wantName, tt.wantVer, tt.wantOK)
			}
		})
	}
}

func TestAtomicReplaceCacheDir_Success(t *testing.T) {
	baseDir := t.TempDir()
	created := filepath.Join(baseDir, "source")
	cacheDir := filepath.Join(baseDir, "dest")

	if err := os.Mkdir(created, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(created, "file.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := atomicReplaceCacheDir(created, cacheDir); err != nil {
		t.Fatalf("atomicReplaceCacheDir: %v", err)
	}

	if _, err := os.Stat(filepath.Join(cacheDir, "file.txt")); err != nil {
		t.Errorf("file should exist in dest: %v", err)
	}
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Error("source should no longer exist after rename")
	}
}

func TestAtomicReplaceCacheDir_OverwritesExisting(t *testing.T) {
	baseDir := t.TempDir()
	created := filepath.Join(baseDir, "source")
	cacheDir := filepath.Join(baseDir, "dest")

	if err := os.Mkdir(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "old.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(created, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(created, "new.txt"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := atomicReplaceCacheDir(created, cacheDir); err != nil {
		t.Fatalf("atomicReplaceCacheDir: %v", err)
	}

	if _, err := os.Stat(filepath.Join(cacheDir, "new.txt")); err != nil {
		t.Errorf("new file should exist in dest: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "old.txt")); !os.IsNotExist(err) {
		t.Error("old file should not exist after replace")
	}
}

func TestAtomicReplaceCacheDir_SourceMissing_ClearError(t *testing.T) {
	baseDir := t.TempDir()
	created := filepath.Join(baseDir, "nonexistent-source")
	cacheDir := filepath.Join(baseDir, "dest")

	err := atomicReplaceCacheDir(created, cacheDir)
	if err == nil {
		t.Fatal("atomicReplaceCacheDir with missing source: expected error")
	}
	if !strings.Contains(err.Error(), "nonexistent-source") {
		t.Errorf("error should mention the missing source path: %v", err)
	}
}

func TestPullDependency_NilDep(t *testing.T) {
	err := pullDependency(context.Background(), nil, t.TempDir())
	if err == nil {
		t.Fatal("pullDependency(nil) should error")
	}
	if !strings.Contains(err.Error(), "nil") {
		t.Errorf("error should mention nil: %v", err)
	}
}

func TestPullDependency_UnsupportedType(t *testing.T) {
	err := pullDependency(context.Background(), &customDepType{}, t.TempDir())
	if err == nil {
		t.Fatal("pullDependency(unsupported) should error")
	}
	if !strings.Contains(err.Error(), "unsupported") {
		t.Errorf("error should mention unsupported: %v", err)
	}
}

type customDepType struct{}

func (d *customDepType) Source() string       { return "custom" }
func (d *customDepType) CanonicalRef() string { return "custom:x" }
func (d *customDepType) Validate() error      { return nil }

func TestInstall_FromCache_WhenRefMapsToCachedSkill_SucceedsWithoutInspect(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	cacheDir := installer.CacheDir("Skill", "foo", "1.0.0")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "foo", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("# foo"), 0o600); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "cursor", "foo:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install from cache: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("output %q", out.String())
	}
	cursorSkills := filepath.Join(home, ".cursor", "skills", "foo")
	if _, err := os.Stat(filepath.Join(cursorSkills, "artifact.json")); err != nil {
		t.Errorf("artifact not installed: %v", err)
	}
}

func TestMergeInstalledWith(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		root     string
		want     string
	}{
		{"empty existing", "", "skill-a", "skill-a"},
		{"add new root", "skill-a", "skill-b", "skill-a skill-b"},
		{"duplicate root", "skill-a skill-b", "skill-a", "skill-a skill-b"},
		{"third root", "skill-a skill-b", "skill-c", "skill-a skill-b skill-c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergeInstalledWith(tt.existing, tt.root)
			if got != tt.want {
				t.Errorf("mergeInstalledWith(%q, %q) = %q, want %q", tt.existing, tt.root, got, tt.want)
			}
		})
	}
}

func TestInstall_ShortRefNotInCache_Errors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "not-cached:1.0.0"})
	err := root.Execute()
	if err == nil {
		t.Fatal("install short ref not in cache: expected error")
	}
	if !strings.Contains(err.Error(), "cache-only") {
		t.Errorf("error should mention cache-only: %v", err)
	}
}

func TestInstall_ConflictWithoutForce_Errors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	for _, ent := range []struct{ name, version string }{
		{"conflict-skill", "1.0.0"},
		{"conflict-skill", "2.0.0"},
	} {
		cacheDir := installer.CacheDir("Skill", ent.name, ent.version)
		if err := os.MkdirAll(cacheDir, 0o755); err != nil {
			t.Fatal(err)
		}
		m := &artifact.Manifest{
			APIVersion: "striatum.dev/v1alpha2",
			Kind:       "Skill",
			Metadata:   artifact.Metadata{Name: ent.name, Version: ent.version},
			Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
		}
		data, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("# x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Install v1 first
	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "conflict-skill:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("first install: %v", err)
	}

	// Try to install v2 without --force
	root2 := NewRootCommand()
	root2.SetArgs([]string{"install", "--target", "cursor", "conflict-skill:2.0.0"})
	err := root2.Execute()
	if err == nil {
		t.Fatal("install conflicting version without --force: expected error")
	}
	if !strings.Contains(err.Error(), "conflicts") {
		t.Errorf("error should mention conflicts: %v", err)
	}
}

func TestInstall_ConflictWithForce_Succeeds(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	for _, ent := range []struct{ name, version string }{
		{"force-skill", "1.0.0"},
		{"force-skill", "2.0.0"},
	} {
		cacheDir := installer.CacheDir("Skill", ent.name, ent.version)
		if err := os.MkdirAll(cacheDir, 0o755); err != nil {
			t.Fatal(err)
		}
		m := &artifact.Manifest{
			APIVersion: "striatum.dev/v1alpha2",
			Kind:       "Skill",
			Metadata:   artifact.Metadata{Name: ent.name, Version: ent.version},
			Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
		}
		data, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("# x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "force-skill:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("first install: %v", err)
	}

	out := &strings.Builder{}
	root2 := NewRootCommand()
	root2.SetOut(out)
	root2.SetArgs([]string{"install", "--target", "cursor", "--force", "force-skill:2.0.0"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("install with --force: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("output %q missing Installed", out.String())
	}
}

func TestInstall_ReinstallAll_EmptyRegistry_Errors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	targetDir, _ := installer.Targets("cursor", "", "Skill")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := installer.SaveInstalled([]installer.InstalledEntry{
		{Name: "orphan", Kind: "Skill", Version: "1.0.0", Registry: "", Target: "cursor", Status: "ok", UpdatedAt: "2026-01-01T00:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--reinstall-all"})
	err := root.Execute()
	if err == nil {
		t.Fatal("reinstall-all with empty registry: expected error")
	}
	if !strings.Contains(err.Error(), "no source ref stored") {
		t.Errorf("error should mention no source ref: %v", err)
	}

	entries, _ := installer.LoadInstalled()
	for _, e := range entries {
		if e.Name == "orphan" && e.Status != "error" {
			t.Errorf("orphan entry should be marked error, got %q", e.Status)
		}
	}
}

func TestInstall_ReinstallAll_RoutesPromptToPromptsDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	skillCache := installer.CacheDir("Skill", "my-skill", "1.0.0")
	promptCache := installer.CacheDir("Prompt", "my-prompt", "1.0.0")
	if err := os.MkdirAll(skillCache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(promptCache, 0o755); err != nil {
		t.Fatal(err)
	}
	writeArtifact(t, skillCache, &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2", Kind: "Skill",
		Metadata: artifact.Metadata{Name: "my-skill", Version: "1.0.0"},
		Spec:     artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	})
	if err := os.WriteFile(filepath.Join(promptCache, "artifact.json"), []byte(`{"apiVersion":"striatum.dev/v1alpha2","kind":"Prompt","metadata":{"name":"my-prompt","version":"1.0.0"},"spec":{"entrypoint":"prompt.md","files":["prompt.md"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(promptCache, "prompt.md"), []byte("# prompt"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := installer.SaveInstalled([]installer.InstalledEntry{
		{Name: "my-skill", Kind: "Skill", Version: "1.0.0", Registry: "reg", Target: "cursor", InstalledWith: "", Status: "ok", UpdatedAt: "2026-01-01T00:00:00Z"},
		{Name: "my-prompt", Kind: "Prompt", Version: "1.0.0", Registry: "reg", Target: "cursor", InstalledWith: "my-skill", Status: "ok", UpdatedAt: "2026-01-01T00:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--reinstall-all"})
	if err := root.Execute(); err != nil {
		t.Fatalf("reinstall-all: %v", err)
	}

	skillsDir, _ := installer.Targets("cursor", "", "Skill")
	promptsDir, _ := installer.Targets("cursor", "", "Prompt")

	if _, err := os.Stat(filepath.Join(skillsDir, "my-skill", "SKILL.md")); err != nil {
		t.Errorf("my-skill should be reinstalled to skills/: %v", err)
	}
	if _, err := os.Stat(filepath.Join(promptsDir, "my-prompt", "prompt.md")); err != nil {
		t.Errorf("my-prompt should be reinstalled to prompts/: %v", err)
	}
	if _, err := os.Stat(filepath.Join(skillsDir, "my-prompt")); err == nil {
		t.Error("my-prompt should NOT be in skills/ dir")
	}
}

func TestInstall_OCI_DigestCacheHit_SkipsPull(t *testing.T) {
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "digest-cache-hit", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "SKILL.md"), []byte("# v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "oci:" + layoutDir + ":digest-cache-hit:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("first install: %v", err)
	}

	cacheDir := installer.CacheDir("Skill", "digest-cache-hit", "1.0.0")
	digestPath := filepath.Join(cacheDir, ".oci-digest")
	digestBytes, err := os.ReadFile(digestPath)
	if err != nil {
		t.Fatalf("read .oci-digest: %v", err)
	}
	digest := strings.TrimSpace(string(digestBytes))
	if !strings.HasPrefix(digest, "sha256:") {
		t.Errorf("digest %q should start with sha256:", digest)
	}

	out := &strings.Builder{}
	root2 := NewRootCommand()
	root2.SetOut(out)
	root2.SetArgs([]string{"install", "--target", "cursor", "oci:" + layoutDir + ":digest-cache-hit:1.0.0"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("second install (cache hit): %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("output %q missing Installed", out.String())
	}
}

func TestInstall_OCI_DigestMismatch_Repulls(t *testing.T) {
	layoutDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	manifest1 := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "digest-mismatch", Version: "1.0.0", Description: "v1"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}

	baseDir1 := t.TempDir()
	data1, err := json.Marshal(manifest1)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir1, "artifact.json"), data1, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir1, "SKILL.md"), []byte("# v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest1, baseDir1, layoutDir); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "oci:" + layoutDir + ":digest-mismatch:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("first install: %v", err)
	}

	manifest2 := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "digest-mismatch", Version: "1.0.0", Description: "v2"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	baseDir2 := t.TempDir()
	data2, err := json.Marshal(manifest2)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir2, "artifact.json"), data2, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir2, "SKILL.md"), []byte("# v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest2, baseDir2, layoutDir); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root2 := NewRootCommand()
	root2.SetOut(out)
	root2.SetArgs([]string{"install", "--target", "cursor", "oci:" + layoutDir + ":digest-mismatch:1.0.0"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("second install (digest mismatch): %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("output %q missing Installed", out.String())
	}

	installedSkill := filepath.Join(home, ".cursor", "skills", "digest-mismatch", "SKILL.md")
	content, err := os.ReadFile(installedSkill)
	if err != nil {
		t.Fatalf("read installed SKILL.md: %v", err)
	}
	if got := string(content); got != "# v2" {
		t.Errorf("installed content = %q, want \"# v2\"", got)
	}
}

func TestBuildRequired_FiltersToCurrentScope(t *testing.T) {
	entries := []installer.InstalledEntry{
		{Name: "skill-a", Kind: "Skill", Version: "1.0.0", Target: "cursor", ProjectPath: ""},
		{Name: "skill-a", Kind: "Skill", Version: "2.0.0", Target: "cursor", ProjectPath: "/proj"},
		{Name: "skill-b", Kind: "Skill", Version: "1.0.0", Target: "cursor", ProjectPath: ""},
	}

	got := buildRequired(entries, "", "cursor")
	if got["Skill|skill-a"] != "1.0.0" {
		t.Errorf("global scope: skill-a = %q, want 1.0.0", got["Skill|skill-a"])
	}
	if got["Skill|skill-b"] != "1.0.0" {
		t.Errorf("global scope: skill-b = %q, want 1.0.0", got["Skill|skill-b"])
	}
	if len(got) != 2 {
		t.Errorf("global scope: len(required) = %d, want 2", len(got))
	}
}

func TestBuildRequired_ProjectScope(t *testing.T) {
	entries := []installer.InstalledEntry{
		{Name: "skill-a", Kind: "Skill", Version: "1.0.0", Target: "cursor", ProjectPath: ""},
		{Name: "skill-a", Kind: "Skill", Version: "2.0.0", Target: "cursor", ProjectPath: "/proj/a"},
		{Name: "skill-b", Kind: "Skill", Version: "1.0.0", Target: "cursor", ProjectPath: "/proj/a"},
		{Name: "skill-c", Kind: "Skill", Version: "1.0.0", Target: "cursor", ProjectPath: "/proj/b"},
	}

	got := buildRequired(entries, "/proj/a", "cursor")
	if got["Skill|skill-a"] != "2.0.0" {
		t.Errorf("project /proj/a: skill-a = %q, want 2.0.0", got["Skill|skill-a"])
	}
	if got["Skill|skill-b"] != "1.0.0" {
		t.Errorf("project /proj/a: skill-b = %q, want 1.0.0", got["Skill|skill-b"])
	}
	if _, hasC := got["Skill|skill-c"]; hasC {
		t.Errorf("project /proj/a: should NOT have skill-c (it's in /proj/b)")
	}
	if len(got) != 2 {
		t.Errorf("project /proj/a: len(required) = %d, want 2", len(got))
	}
}

func TestBuildRequired_FiltersToCurrentTarget(t *testing.T) {
	entries := []installer.InstalledEntry{
		{Name: "skill-a", Kind: "Skill", Version: "1.0.0", Target: "cursor", ProjectPath: ""},
		{Name: "skill-a", Kind: "Skill", Version: "2.0.0", Target: "claude", ProjectPath: ""},
		{Name: "skill-b", Kind: "Skill", Version: "1.0.0", Target: "cursor", ProjectPath: ""},
	}

	got := buildRequired(entries, "", "cursor")
	if got["Skill|skill-a"] != "1.0.0" {
		t.Errorf("cursor target: skill-a = %q, want 1.0.0", got["Skill|skill-a"])
	}
	if got["Skill|skill-b"] != "1.0.0" {
		t.Errorf("cursor target: skill-b = %q, want 1.0.0", got["Skill|skill-b"])
	}
	if len(got) != 2 {
		t.Errorf("cursor target: len(required) = %d, want 2", len(got))
	}

	got2 := buildRequired(entries, "", "claude")
	if got2["Skill|skill-a"] != "2.0.0" {
		t.Errorf("claude target: skill-a = %q, want 2.0.0", got2["Skill|skill-a"])
	}
	if len(got2) != 1 {
		t.Errorf("claude target: len(required) = %d, want 1", len(got2))
	}
}

func TestBuildRequired_EmptyEntries(t *testing.T) {
	got := buildRequired(nil, "", "cursor")
	if len(got) != 0 {
		t.Errorf("buildRequired(nil) = %v, want empty map", got)
	}

	got2 := buildRequired([]installer.InstalledEntry{}, "/proj", "cursor")
	if len(got2) != 0 {
		t.Errorf("buildRequired(empty slice) = %v, want empty map", got2)
	}
}

func TestInstall_CrossScopeNoConflict(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	// Setup: cache skill-a@1.0.0 and skill-a@2.0.0
	for _, ent := range []struct{ name, version string }{
		{"skill-a", "1.0.0"},
		{"skill-a", "2.0.0"},
	} {
		cacheDir := installer.CacheDir("Skill", ent.name, ent.version)
		if err := os.MkdirAll(cacheDir, 0o755); err != nil {
			t.Fatal(err)
		}
		m := &artifact.Manifest{
			APIVersion: "striatum.dev/v1alpha2",
			Kind:       "Skill",
			Metadata:   artifact.Metadata{Name: ent.name, Version: ent.version},
			Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
		}
		data, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("# x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Install skill-a@1.0.0 globally
	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "skill-a:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install global: %v", err)
	}

	// Setup project directory
	projectDir := t.TempDir()

	// Install skill-a@2.0.0 for project (different scope)
	// This should succeed WITHOUT --force because it's a different scope
	root2 := NewRootCommand()
	root2.SetArgs([]string{"install", "--target", "cursor", "--project", projectDir, "skill-a:2.0.0"})
	err := root2.Execute()
	if err != nil {
		t.Fatalf("install project (cross-scope): expected success, got error: %v", err)
	}

	// Verify both entries exist in DB
	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("LoadInstalled: %v", err)
	}

	var globalEntry, projectEntry *installer.InstalledEntry
	for i := range entries {
		e := &entries[i]
		if e.Name == "skill-a" && e.ProjectPath == "" {
			globalEntry = e
		} else if e.Name == "skill-a" && e.ProjectPath == projectDir {
			projectEntry = e
		}
	}

	if globalEntry == nil {
		t.Error("global entry for skill-a not found")
	} else if globalEntry.Version != "1.0.0" {
		t.Errorf("global entry version = %q, want 1.0.0", globalEntry.Version)
	}

	if projectEntry == nil {
		t.Error("project entry for skill-a not found")
	} else if projectEntry.Version != "2.0.0" {
		t.Errorf("project entry version = %q, want 2.0.0", projectEntry.Version)
	}
}

func TestInstall_SameScopeConflict(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	// Setup: cache skill-a@1.0.0 and skill-a@2.0.0
	for _, ent := range []struct{ name, version string }{
		{"skill-a", "1.0.0"},
		{"skill-a", "2.0.0"},
	} {
		cacheDir := installer.CacheDir("Skill", ent.name, ent.version)
		if err := os.MkdirAll(cacheDir, 0o755); err != nil {
			t.Fatal(err)
		}
		m := &artifact.Manifest{
			APIVersion: "striatum.dev/v1alpha2",
			Kind:       "Skill",
			Metadata:   artifact.Metadata{Name: ent.name, Version: ent.version},
			Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
		}
		data, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("# x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Install skill-a@1.0.0 globally
	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "skill-a:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install global v1.0.0: %v", err)
	}

	// Try to install skill-a@2.0.0 globally (same scope)
	// This should FAIL without --force
	root2 := NewRootCommand()
	root2.SetArgs([]string{"install", "--target", "cursor", "skill-a:2.0.0"})
	err := root2.Execute()
	if err == nil {
		t.Fatal("install same scope different version: expected error without --force")
	}
	if !strings.Contains(err.Error(), "conflicts") {
		t.Errorf("error should mention conflicts: %v", err)
	}
}

// --- Local directory install tests ---

func writeLocalArtifact(t *testing.T, dir, kind, name, version, entrypoint string, files map[string]string) *artifact.Manifest {
	t.Helper()
	fileNames := make([]string, 0, len(files))
	for f := range files {
		fileNames = append(fileNames, f)
	}
	sort.Strings(fileNames)
	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       kind,
		Metadata:   artifact.Metadata{Name: name, Version: version},
		Spec:       artifact.Spec{Entrypoint: entrypoint, Files: fileNames},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	for f, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return manifest
}

func writeLocalSkill(t *testing.T, dir, name, version, entrypoint string, files map[string]string) *artifact.Manifest {
	t.Helper()
	fileNames := make([]string, 0, len(files))
	for f := range files {
		fileNames = append(fileNames, f)
	}
	sort.Strings(fileNames)
	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: name, Version: version},
		Spec:       artifact.Spec{Entrypoint: entrypoint, Files: fileNames},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	for f, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return manifest
}

func TestInstall_LocalDir_HappyPath(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalSkill(t, skillDir, "local-skill", "1.0.0", "SKILL.md", map[string]string{
		"SKILL.md": "# Local Skill",
	})

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install from local dir: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("expected Installed in output, got %q", out.String())
	}
	installed := filepath.Join(home, ".cursor", "skills", "local-skill")
	if _, err := os.Stat(filepath.Join(installed, "artifact.json")); err != nil {
		t.Errorf("artifact.json not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed: %v", err)
	}
}

func TestInstall_LocalDir_DotReference(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)
	t.Chdir(skillDir)

	writeLocalSkill(t, skillDir, "dot-skill", "0.1.0", "SKILL.md", map[string]string{
		"SKILL.md": "# Dot",
	})

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", "."})
	if err := root.Execute(); err != nil {
		t.Fatalf("install from '.': %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("expected Installed in output, got %q", out.String())
	}
	installed := filepath.Join(home, ".claude", "skills", "dot-skill")
	if _, err := os.Stat(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessSkill(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(skillDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Triage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "scripts", "triage.py"), []byte("print('triage')"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install manifestless local dir: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("expected Installed in output, got %q", out.String())
	}
	name := filepath.Base(skillDir)
	installed := filepath.Join(home, ".claude", "skills", name)
	data, err := os.ReadFile(filepath.Join(installed, "SKILL.md"))
	if err != nil {
		t.Fatalf("SKILL.md not installed: %v", err)
	}
	if string(data) != "# Triage" {
		t.Errorf("unexpected SKILL.md content: %q", string(data))
	}
	if _, err := os.Stat(filepath.Join(installed, "scripts", "triage.py")); err != nil {
		t.Errorf("scripts/triage.py not installed: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessKindWithoutEntrypoint(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.WriteFile(filepath.Join(skillDir, "notes.md"), []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", "--kind", "Skill", skillDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error: Skill kind without SKILL.md has no inferable entrypoint")
	}
	if !strings.Contains(err.Error(), "entrypoint is required") {
		t.Errorf("error should mention entrypoint is required, got: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessNoKind(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.WriteFile(filepath.Join(skillDir, "notes.md"), []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for manifestless dir without kind")
	}
	if !strings.Contains(err.Error(), "kind is required") {
		t.Errorf("error should mention kind is required, got: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessGitRepoRespectsGitignore(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	for _, args := range [][]string{
		{"init", "--quiet"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "test"},
	} {
		cmd := exec.Command("git", append([]string{"-C", skillDir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", args[0], err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Repo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, ".gitignore"), []byte(".venv\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(skillDir, ".venv"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Symlink in an ignored dir: must not be walked or copied.
	if err := os.Symlink("/bin/sh", filepath.Join(skillDir, ".venv", "sh")); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install manifestless git repo dir: %v", err)
	}
	name := filepath.Base(skillDir)
	installed := filepath.Join(home, ".claude", "skills", name)
	if _, err := os.Stat(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installed, ".venv")); !os.IsNotExist(err) {
		t.Errorf("ignored .venv must not be installed, stat err: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessDeletedTrackedFile(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Repo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "extra.md"), []byte("extra"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", skillDir, "init", "--quiet")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	cmd = exec.Command("git", "-C", skillDir, "add", "-A")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v: %s", err, out)
	}
	// Tracked file deleted from working tree, deletion not committed.
	if err := os.Remove(filepath.Join(skillDir, "extra.md")); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install with deleted tracked file: %v", err)
	}
	name := filepath.Base(skillDir)
	installed := filepath.Join(home, ".claude", "skills", name)
	if _, err := os.Stat(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installed, "extra.md")); !os.IsNotExist(err) {
		t.Errorf("deleted tracked file must not be installed, stat err: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessAllFilesIgnored(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Repo"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", skillDir, "init", "--quiet")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(skillDir, ".gitignore"), []byte("SKILL.md\n.gitignore\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error when all repo files are gitignored")
	}
	if !strings.Contains(err.Error(), "no installable files") {
		t.Errorf("error should mention no installable files, got: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessNoGitWalkFallback(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())

	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Plain"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install without git binary: %v", err)
	}
	name := filepath.Base(skillDir)
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", name, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessWalkSkipsSymlinkedDir(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	skillDir := filepath.Join(dir, "skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Linked"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkTarget := t.TempDir()
	if err := os.WriteFile(filepath.Join(linkTarget, "junk.txt"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linkTarget, filepath.Join(skillDir, "linked")); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install with symlinked dir: %v", err)
	}
	installed := filepath.Join(home, ".claude", "skills", "skill")
	if _, err := os.Stat(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installed, "linked")); !os.IsNotExist(err) {
		t.Errorf("symlinked dir must not be installed, stat err: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessGitFailureSurfaces(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	skillDir := filepath.Join(dir, "skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Shadow git with a script that fails with an error other than
	// "not a git repository" (e.g. dubious ownership, timeout kill). Must not
	// silently fall back to the gitignore-ignoring walk.
	fakeBin := t.TempDir()
	script := "#!/bin/sh\nexec >&2; echo 'fatal: detected dubious ownership in repository'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(fakeBin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin)

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected git failure to surface, got silent fallback")
	}
	if !strings.Contains(err.Error(), "dubious ownership") {
		t.Errorf("error should surface git's stderr, got: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessSymlinkedInstallPathSameVersion(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	skillDir := filepath.Join(dir, "real-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Real"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "linked-skill")
	if err := os.Symlink(skillDir, linkPath); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install real path: %v", err)
	}
	// Same directory installed via a symlinked path must resolve to the same
	// version: reinstall, not conflict requiring --force.
	root = NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", linkPath})
	if err := root.Execute(); err != nil {
		t.Fatalf("reinstall via symlinked path: %v", err)
	}

	skillCache := filepath.Join(home, "cache", "Skill")
	entries, err := os.ReadDir(skillCache)
	if err != nil {
		t.Fatal(err)
	}
	var versions []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "real-skill@") {
			versions = append(versions, e.Name())
		}
	}
	if len(versions) != 1 {
		t.Errorf("expected 1 cache version (same dir, resolved path), got %d: %v", len(versions), versions)
	}
}

func TestInstall_LocalDir_ManifestlessWalkSkipsGitFile(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	skillDir := filepath.Join(dir, "skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Worktree"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Worktree-style .git pointer file (not a directory).
	if err := os.WriteFile(filepath.Join(skillDir, ".git"), []byte("gitdir: /somewhere/main/.git/worktrees/w"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install with .git pointer file: %v", err)
	}
	installed := filepath.Join(home, ".claude", "skills", "skill")
	if _, err := os.Stat(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installed, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git pointer file must not be installed, stat err: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessWalkSkipsBrokenSymlink(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	skillDir := filepath.Join(dir, "skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "missing-target"), filepath.Join(skillDir, "dangling")); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install with broken symlink: %v", err)
	}
	installed := filepath.Join(home, ".claude", "skills", "skill")
	if _, err := os.Stat(filepath.Join(installed, "dangling")); !os.IsNotExist(err) {
		t.Errorf("broken symlink must not be installed, stat err: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	skillDir := filepath.Join(dir, "skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(skillDir, "secret.txt")); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for symlink escaping artifact dir")
	}
	if !strings.Contains(err.Error(), "resolves outside artifact directory") {
		t.Errorf("error should mention symlink escape, got: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessSameBasenameNoCacheCollision(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	for _, sub := range []string{"a", "b"} {
		parent := filepath.Join(dir, sub)
		if err := os.MkdirAll(filepath.Join(parent, "translator"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(parent, "translator", "SKILL.md"), []byte("# "+sub), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// First install succeeds.
	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", filepath.Join(dir, "a", "translator")})
	if err := root.Execute(); err != nil {
		t.Fatalf("install a/translator: %v", err)
	}

	// Distinct dir, same basename: distinct version, so the conflict guard
	// rejects the silent clobber and requires --force.
	root = NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", filepath.Join(dir, "b", "translator")})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "conflicts with installed") {
		t.Fatalf("want conflict error for same-basename dir, got: %v", err)
	}

	// Forced overwrite of a distinct same-basename dir still works...
	root = NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", "--force", filepath.Join(dir, "b", "translator")})
	if err := root.Execute(); err != nil {
		t.Fatalf("install b/translator with --force: %v", err)
	}

	// ...but re-installing the SAME directory must not need --force.
	root = NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", filepath.Join(dir, "b", "translator")})
	if err := root.Execute(); err != nil {
		t.Fatalf("reinstall b/translator (same dir, same version): %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessUninstallRoundTrip(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	skillDir := filepath.Join(dir, "roundtrip-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Roundtrip"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install: %v", err)
	}
	installed := filepath.Join(home, ".claude", "skills", "roundtrip-skill")

	// Synthesized artifact.json in cache must be parseable by uninstall.
	root = NewRootCommand()
	root.SetArgs([]string{"uninstall", "roundtrip-skill", "--target", "claude"})
	if err := root.Execute(); err != nil {
		t.Fatalf("uninstall manifestless install: %v", err)
	}
	if _, err := os.Stat(installed); !os.IsNotExist(err) {
		t.Errorf("installed dir should be removed after uninstall, stat err: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessGitDirEnvIgnored(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	// A foreign repository whose tracked files must not leak into the install.
	foreign := t.TempDir()
	if err := os.WriteFile(filepath.Join(foreign, "SKILL.md"), []byte("# Foreign"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", foreign}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	runGit("init", "--quiet")
	runGit("add", "-A")

	skillDir := filepath.Join(dir, "plain-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "helper.py"), []byte("print('ok')"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "-A"}} {
		cmd := exec.Command("git", append([]string{"-C", skillDir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	// Poison the environment: without stripping GIT_* vars, ls-files runs
	// against the foreign repository. The foreign index does not track
	// helper.py, so the listing would drop it from the artifact.
	t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
	t.Setenv("GIT_WORK_TREE", foreign)

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install with GIT_DIR set: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "plain-skill", "helper.py")); err != nil {
		t.Errorf("helper.py missing from install (foreign repo stole the ls-files): %v", err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude", "skills", "plain-skill", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "# Plain" {
		t.Errorf("expected Plain skill content, got %q", string(data))
	}
}

func TestInstall_LocalDir_ManifestlessMonorepoSubdir(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	// Repository root contains tracked files outside the skill subdir.
	if err := os.MkdirAll(filepath.Join(dir, "skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other.txt"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skill", "SKILL.md"), []byte("# Sub"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	runGit("init", "--quiet")
	runGit("add", "-A")

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", filepath.Join(dir, "skill")})
	if err := root.Execute(); err != nil {
		t.Fatalf("install subdir of monorepo: %v", err)
	}
	installed := filepath.Join(home, ".claude", "skills", "skill")
	if _, err := os.Stat(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed at expected relative path: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installed, "other.txt")); !os.IsNotExist(err) {
		t.Errorf("file outside installed subdir must not be installed, stat err: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessGitListTimeout(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	skillDir := filepath.Join(dir, "skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeBin := t.TempDir()
	script := "#!/bin/sh\nexec /bin/sleep 60\n"
	if err := os.WriteFile(filepath.Join(fakeBin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin)
	oldTimeout := gitListTimeout
	gitListTimeout = 100 * time.Millisecond
	t.Cleanup(func() { gitListTimeout = oldTimeout })

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected timeout error from hung git ls-files, got silent fallback")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Errorf("error should mention timeout, got: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessWalkEmptyDirErrors(t *testing.T) {
	emptyDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", emptyDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for empty dir without git")
	}
	if !strings.Contains(err.Error(), "no files found") {
		t.Errorf("error should mention no files found, got: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessExoticFilenames(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	skillDir := filepath.Join(dir, "exotic-skill")
	subdir := filepath.Join(skillDir, "no tes")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Exotic"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subdir, "file ä.md"), []byte("exotic"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", skillDir, "init", "--quiet")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	cmd = exec.Command("git", "-C", skillDir, "add", "-A")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v: %s", err, out)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install with exotic filenames: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude", "skills", "exotic-skill", "no tes", "file ä.md"))
	if err != nil {
		t.Fatalf("exotic file not installed: %v", err)
	}
	if string(data) != "exotic" {
		t.Errorf("unexpected content: %q", string(data))
	}
}

func TestInstall_LocalDir_ManifestlessWalkSkipsGitDir(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())

	skillDir := filepath.Join(dir, "skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A .git directory (not a repo init; just junk contents) must never ship.
	gitDir := filepath.Join(skillDir, ".git", "objects")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "pack.dat"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install with .git dir in walk mode: %v", err)
	}
	installed := filepath.Join(home, ".claude", "skills", "skill")
	if _, err := os.Stat(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installed, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git dir must not be installed, stat err: %v", err)
	}
}

func TestInstall_LocalDir_KindIgnoredWhenManifestPresent(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	// Manifest present: --kind must not override the manifest's own kind
	// (mirrors the pre-existing git-path behavior).
	writeLocalSkill(t, skillDir, "manifested", "1.0.0", "SKILL.md", map[string]string{
		"SKILL.md": "# Manifested",
	})

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", "--kind", "Prompt", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install with --kind and manifest present: %v", err)
	}
	// Prompt would install into prompts/; the manifest's Skill kind must win.
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "manifested", "SKILL.md")); err != nil {
		t.Errorf("skill should install under skills/ per manifest kind: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "prompts", "manifested")); !os.IsNotExist(err) {
		t.Errorf("must not install under prompts/, stat err: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessUnsupportedKind(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", "--kind", "Bogus", skillDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for unsupported kind")
	}
	if !strings.Contains(err.Error(), "unsupported kind") {
		t.Errorf("error should mention unsupported kind, got: %v", err)
	}
}

func TestInstall_LocalDir_ManifestlessWorkflowWrongTarget(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.WriteFile(filepath.Join(skillDir, "flow.js"), []byte("// flow"), 0o644); err != nil {
		t.Fatal(err)
	}

	// A manifestless local dir has no way to supply a Workflow entrypoint
	// (no --entrypoint flag); the install must say so rather than fail on
	// target validation for an unrelated reason.
	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "--kind", "Workflow", skillDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for manifestless Workflow install")
	}
	if !strings.Contains(err.Error(), "entrypoint is required") {
		t.Errorf("error should mention entrypoint is required, got: %v", err)
	}
}

func TestInstall_LocalDir_InvalidManifest(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	bad := &artifact.Manifest{
		APIVersion: "wrong/v1",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "bad", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(bad)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Bad"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	err = root.Execute()
	if err == nil {
		t.Fatal("expected error for invalid manifest")
	}
	if !strings.Contains(err.Error(), "apiVersion") {
		t.Errorf("error should mention apiVersion, got: %v", err)
	}
}

func TestInstall_LocalDir_MissingSpecFile(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	m := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "missing-file", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md", "missing.md"}},
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Skill"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	err = root.Execute()
	if err == nil {
		t.Fatal("expected error for missing spec file")
	}
	if !strings.Contains(err.Error(), "missing.md") {
		t.Errorf("error should mention missing file, got: %v", err)
	}
}

func TestInstall_LocalDir_CacheCorrectness(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalSkill(t, skillDir, "cache-test", "1.0.0", "SKILL.md", map[string]string{
		"SKILL.md": "# Cache Test",
	})
	if err := os.WriteFile(filepath.Join(skillDir, "README.md"), []byte("# Ignore me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(skillDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, ".git", "config"), []byte("[core]"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install: %v", err)
	}

	cacheDir := installer.CacheDir("Skill", "cache-test", "1.0.0")
	if _, err := os.Stat(filepath.Join(cacheDir, "artifact.json")); err != nil {
		t.Errorf("artifact.json missing from cache: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md missing from cache: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "README.md")); !os.IsNotExist(err) {
		t.Errorf("README.md should not be in cache (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git should not be in cache (err=%v)", err)
	}
}

func TestInstall_LocalDir_DBEntry(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalSkill(t, skillDir, "db-test", "2.0.0", "SKILL.md", map[string]string{
		"SKILL.md": "# DB",
	})

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install: %v", err)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	e := entries[0]
	if e.Name != "db-test" {
		t.Errorf("Name = %q, want db-test", e.Name)
	}
	if e.Version != "2.0.0" {
		t.Errorf("Version = %q, want 2.0.0", e.Version)
	}
	if e.Target != "claude" {
		t.Errorf("Target = %q, want claude", e.Target)
	}
	if e.Registry != "" {
		t.Errorf("Registry = %q, want empty for local install", e.Registry)
	}
	if e.InstalledWith != "" {
		t.Errorf("InstalledWith = %q, want empty (root install)", e.InstalledWith)
	}
	if e.Status != "ok" {
		t.Errorf("Status = %q, want ok", e.Status)
	}
}

func TestInstall_LocalDir_MultipleFiles(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalSkill(t, skillDir, "multi-file", "1.0.0", "SKILL.md", map[string]string{
		"SKILL.md":          "# Main",
		"lib/helper.md":     "# Helper",
		"prompts/system.md": "# System Prompt",
	})

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install: %v", err)
	}

	cacheDir := installer.CacheDir("Skill", "multi-file", "1.0.0")
	for _, f := range []string{"SKILL.md", "lib/helper.md", "prompts/system.md"} {
		if _, err := os.Stat(filepath.Join(cacheDir, filepath.FromSlash(f))); err != nil {
			t.Errorf("%s missing from cache: %v", f, err)
		}
	}

	targetDir := filepath.Join(home, ".cursor", "skills", "multi-file")
	for _, f := range []string{"SKILL.md", "lib/helper.md", "prompts/system.md"} {
		if _, err := os.Stat(filepath.Join(targetDir, filepath.FromSlash(f))); err != nil {
			t.Errorf("%s missing from target: %v", f, err)
		}
	}
}

func TestInstall_LocalDir_ProjectPath(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	projectDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalSkill(t, skillDir, "proj-skill", "1.0.0", "SKILL.md", map[string]string{
		"SKILL.md": "# Project",
	})

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "cursor", "--project", projectDir, skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install: %v", err)
	}

	installed := filepath.Join(projectDir, ".cursor", "skills", "proj-skill")
	if _, err := os.Stat(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed to project path: %v", err)
	}
}

func TestInstall_LocalDir_AlwaysCopiesFresh(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalSkill(t, skillDir, "fresh-test", "1.0.0", "SKILL.md", map[string]string{
		"SKILL.md": "# Version 1",
	})

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("first install: %v", err)
	}

	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Version 2"), 0o644); err != nil {
		t.Fatal(err)
	}

	root2 := NewRootCommand()
	root2.SetOut(&strings.Builder{})
	root2.SetArgs([]string{"install", "--target", "cursor", skillDir})
	if err := root2.Execute(); err != nil {
		t.Fatalf("second install: %v", err)
	}

	targetFile := filepath.Join(home, ".cursor", "skills", "fresh-test", "SKILL.md")
	data, err := os.ReadFile(targetFile)
	if err != nil {
		t.Fatalf("read installed file: %v", err)
	}
	if !strings.Contains(string(data), "Version 2") {
		t.Errorf("installed file should have updated content, got: %s", data)
	}
}

func TestValidateResolvedPaths(t *testing.T) {
	tests := []struct {
		name    string
		arts    []resolver.ResolvedArtifact
		wantErr string
	}{
		{"safe", []resolver.ResolvedArtifact{{Name: "my-skill", Version: "1.0.0"}}, ""},
		{"slash in name", []resolver.ResolvedArtifact{{Name: "a/b", Version: "1.0.0"}}, "unsafe"},
		{"backslash in version", []resolver.ResolvedArtifact{{Name: "ok", Version: "1\\2"}}, "unsafe"},
		{"dotdot in name", []resolver.ResolvedArtifact{{Name: "..", Version: "1.0.0"}}, "unsafe"},
		{"dotdot in version", []resolver.ResolvedArtifact{{Name: "ok", Version: "../../x"}}, "unsafe"},
		{"second artifact unsafe", []resolver.ResolvedArtifact{
			{Name: "safe", Version: "1.0.0"},
			{Name: "../evil", Version: "1.0.0"},
		}, "unsafe"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateResolvedPaths(tt.arts)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q should contain %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestInstall_LocalDir_PathTraversalName(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	m := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "../escape", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# X"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	err = root.Execute()
	if err == nil {
		t.Fatal("expected error for path traversal in name")
	}
	if !strings.Contains(err.Error(), "unsafe") {
		t.Errorf("error should mention unsafe: %v", err)
	}
}

func TestInstall_LocalDir_PathTraversalVersion(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	m := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "ok-name", Version: "../../etc"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# X"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	err = root.Execute()
	if err == nil {
		t.Fatal("expected error for path traversal in version")
	}
	if !strings.Contains(err.Error(), "unsafe") {
		t.Errorf("error should mention unsafe: %v", err)
	}
}

func TestInstall_LocalDir_SymlinkEscape(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	secretDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.WriteFile(filepath.Join(secretDir, "secret.txt"), []byte("sensitive"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(secretDir, "secret.txt"), filepath.Join(skillDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}

	m := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "symlink-test", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	err = root.Execute()
	if err == nil {
		t.Fatal("expected error for symlink escape")
	}
	if !strings.Contains(err.Error(), "symlink") || !strings.Contains(err.Error(), "outside") {
		t.Errorf("error should mention symlink escape: %v", err)
	}
}

func TestInstall_LocalDir_PartialCopyCleanup(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	// Create a spec file that passes ValidateLocal (os.Stat succeeds for dirs)
	// but fails during copyLocalToCache (os.ReadFile fails on a directory).
	if err := os.MkdirAll(filepath.Join(skillDir, "bad-file.md"), 0o755); err != nil {
		t.Fatal(err)
	}

	m := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "partial-copy", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md", "bad-file.md"}},
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# OK"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	err = root.Execute()
	if err == nil {
		t.Fatal("expected error for unreadable spec file during copy")
	}

	cacheDir := installer.CacheDir("Skill", "partial-copy", "1.0.0")
	if _, statErr := os.Stat(cacheDir); !os.IsNotExist(statErr) {
		t.Errorf("cache dir should be removed after partial copy failure, stat err: %v", statErr)
	}
}

func TestInstall_LocalDir_DirWithoutManifest(t *testing.T) {
	emptyDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", emptyDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for empty directory without artifact.json")
	}
	if !strings.Contains(err.Error(), "no files found") && !strings.Contains(err.Error(), "kind is required") {
		t.Errorf("error should mention no files found or kind is required, got: %v", err)
	}
}

func TestInstall_LocalDir_WithDeps(t *testing.T) {
	home := t.TempDir()
	skillDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	const depDigest = "sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"

	depName := "dep-a"
	depVersion := "1.0.0"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && strings.Contains(r.URL.Path, "/manifests/") {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Content-Length", "512")
			w.Header().Set("Docker-Content-Digest", depDigest)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	srvHost := strings.TrimPrefix(srv.URL, "http://")

	dockerDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dockerDir, "config.json"), []byte(`{"auths":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", dockerDir)

	rootManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "root-with-dep", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
		Dependencies: []artifact.Dependency{
			&artifact.OCIDependency{
				RegistryHost: srvHost,
				Repository:   depName,
				Tag:          depVersion,
			},
		},
	}
	data, err := json.Marshal(rootManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Root"), 0o644); err != nil {
		t.Fatal(err)
	}

	depCacheDir := installer.CacheDir("Skill", depName, depVersion)
	if err := os.MkdirAll(depCacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	depManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: depName, Version: depVersion},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	depData, err := json.Marshal(depManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCacheDir, "artifact.json"), depData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCacheDir, "SKILL.md"), []byte("# Dep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installer.WriteDigest(depCacheDir, depDigest); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install: %v", err)
	}
	if !strings.Contains(out.String(), "Installed 2") {
		t.Errorf("expected 2 artifacts installed, got %q", out.String())
	}

	rootTarget := filepath.Join(home, ".cursor", "skills", "root-with-dep")
	if _, err := os.Stat(filepath.Join(rootTarget, "SKILL.md")); err != nil {
		t.Errorf("root SKILL.md not installed: %v", err)
	}
	depTarget := filepath.Join(home, ".cursor", "skills", depName)
	if _, err := os.Stat(filepath.Join(depTarget, "SKILL.md")); err != nil {
		t.Errorf("dep SKILL.md not installed: %v", err)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 DB entries, got %d", len(entries))
	}
}

func TestInstall_LocalDir_SkillWithPromptDep(t *testing.T) {
	home := t.TempDir()
	skillDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	const depDigest = "sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"

	depName := "severity-rubric"
	depVersion := "1.0.0"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && strings.Contains(r.URL.Path, "/manifests/") {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Content-Length", "512")
			w.Header().Set("Docker-Content-Digest", depDigest)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	srvHost := strings.TrimPrefix(srv.URL, "http://")

	dockerDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dockerDir, "config.json"), []byte(`{"auths":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", dockerDir)

	rootManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "skill-with-prompt", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
		Dependencies: []artifact.Dependency{
			&artifact.OCIDependency{
				RegistryHost: srvHost,
				Repository:   depName,
				Tag:          depVersion,
			},
		},
	}
	data, err := json.Marshal(rootManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Skill with Prompt dep"), 0o644); err != nil {
		t.Fatal(err)
	}

	depCacheDir := installer.CacheDir("Prompt", depName, depVersion)
	if err := os.MkdirAll(depCacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	depManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Prompt",
		Metadata:   artifact.Metadata{Name: depName, Version: depVersion},
		Spec:       artifact.Spec{Entrypoint: "severity-rubric.md", Files: []string{"severity-rubric.md"}},
	}
	depData, err := json.Marshal(depManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCacheDir, "artifact.json"), depData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCacheDir, "severity-rubric.md"), []byte("# Severity Rubric"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installer.WriteDigest(depCacheDir, depDigest); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install skill with prompt dep: %v", err)
	}
	if !strings.Contains(out.String(), "Installed 2") {
		t.Errorf("expected 2 artifacts installed (Skill + Prompt dep), got %q", out.String())
	}

	rootTarget := filepath.Join(home, ".cursor", "skills", "skill-with-prompt")
	if _, err := os.Stat(filepath.Join(rootTarget, "SKILL.md")); err != nil {
		t.Errorf("root SKILL.md not installed to skills/: %v", err)
	}
	promptTarget := filepath.Join(home, ".cursor", "prompts", depName)
	if _, err := os.Stat(filepath.Join(promptTarget, "severity-rubric.md")); err != nil {
		t.Errorf("prompt dep should be installed to prompts/ dir: %v", err)
	}
	skillsDirPrompt := filepath.Join(home, ".cursor", "skills", depName)
	if _, err := os.Stat(skillsDirPrompt); err == nil {
		t.Errorf("prompt dep should NOT be in skills/ dir, but %s exists", skillsDirPrompt)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 DB entries, got %d", len(entries))
	}
	for _, e := range entries {
		if e.Name == "skill-with-prompt" && e.Kind != "Skill" {
			t.Errorf("root entry Kind = %q, want Skill", e.Kind)
		}
		if e.Name == depName && e.Kind != "Prompt" {
			t.Errorf("prompt dep entry Kind = %q, want Prompt", e.Kind)
		}
	}
}

func TestInstall_LocalDir_CrossKindSameNameNoConflict(t *testing.T) {
	home := t.TempDir()
	skillDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	const depDigest = "sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"

	depName := "shared-name"
	depVersion := "2.0.0"

	if err := installer.SaveInstalled([]installer.InstalledEntry{{
		Name:    depName,
		Kind:    "Skill",
		Version: "1.0.0",
		Target:  "cursor",
		Status:  "ok",
	}}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && strings.Contains(r.URL.Path, "/manifests/") {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Content-Length", "512")
			w.Header().Set("Docker-Content-Digest", depDigest)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	srvHost := strings.TrimPrefix(srv.URL, "http://")

	dockerDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dockerDir, "config.json"), []byte(`{"auths":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", dockerDir)

	rootManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "my-skill", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
		Dependencies: []artifact.Dependency{
			&artifact.OCIDependency{
				RegistryHost: srvHost,
				Repository:   depName,
				Tag:          depVersion,
			},
		},
	}
	data, err := json.Marshal(rootManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# My Skill"), 0o644); err != nil {
		t.Fatal(err)
	}

	depCacheDir := installer.CacheDir("Prompt", depName, depVersion)
	if err := os.MkdirAll(depCacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	depManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Prompt",
		Metadata:   artifact.Metadata{Name: depName, Version: depVersion},
		Spec:       artifact.Spec{Entrypoint: "prompt.md", Files: []string{"prompt.md"}},
	}
	depData, err := json.Marshal(depManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCacheDir, "artifact.json"), depData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCacheDir, "prompt.md"), []byte("# Prompt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installer.WriteDigest(depCacheDir, depDigest); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "cursor", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("cross-kind same name should not conflict (different dirs): %v", err)
	}

	skillsDir := filepath.Join(home, ".cursor", "skills", depName)
	promptsDir := filepath.Join(home, ".cursor", "prompts", depName)
	if _, err := os.Stat(skillsDir); err == nil {
		t.Errorf("prompt dep should NOT be in skills/ dir")
	}
	if _, err := os.Stat(filepath.Join(promptsDir, "prompt.md")); err != nil {
		t.Errorf("prompt dep should be in prompts/ dir: %v", err)
	}
}

func TestPullToStagingDir_CreatesIsolatedDir(t *testing.T) {
	parentDir := t.TempDir()

	var capturedStagingDir string
	artifactDir, cleanup, err := pullToStagingDir(parentDir, "my-artifact", func(stagingDir string) error {
		capturedStagingDir = stagingDir

		if !strings.HasPrefix(filepath.Base(stagingDir), ".staging-my-artifact-") {
			t.Errorf("staging dir name should start with .staging-my-artifact-, got %q", filepath.Base(stagingDir))
		}

		rel, relErr := filepath.Rel(parentDir, stagingDir)
		if relErr != nil || strings.HasPrefix(rel, "..") {
			t.Errorf("staging dir should be under parentDir, got %q", stagingDir)
		}

		entries, readErr := os.ReadDir(stagingDir)
		if readErr != nil {
			t.Fatalf("read staging dir: %v", readErr)
		}
		if len(entries) != 0 {
			t.Errorf("staging dir should start empty, got %d entries", len(entries))
		}

		if err := os.MkdirAll(filepath.Join(stagingDir, "my-artifact"), 0o755); err != nil {
			t.Fatal(err)
		}
		return os.WriteFile(filepath.Join(stagingDir, "my-artifact", "test.txt"), []byte("data"), 0o600)
	})
	if err != nil {
		t.Fatalf("pullToStagingDir: %v", err)
	}
	defer cleanup()

	expectedArtifactDir := filepath.Join(capturedStagingDir, "my-artifact")
	if artifactDir != expectedArtifactDir {
		t.Errorf("artifactDir = %q, want %q", artifactDir, expectedArtifactDir)
	}
	if _, err := os.Stat(filepath.Join(artifactDir, "test.txt")); err != nil {
		t.Errorf("test.txt should exist in artifactDir: %v", err)
	}
}

func TestPullToStagingDir_CleanupRemovesTempDir(t *testing.T) {
	parentDir := t.TempDir()

	var capturedStagingDir string
	_, cleanup, err := pullToStagingDir(parentDir, "cleanup-test", func(stagingDir string) error {
		capturedStagingDir = stagingDir
		return os.MkdirAll(filepath.Join(stagingDir, "cleanup-test"), 0o755)
	})
	if err != nil {
		t.Fatalf("pullToStagingDir: %v", err)
	}

	cleanup()

	if _, err := os.Stat(capturedStagingDir); !os.IsNotExist(err) {
		t.Errorf("staging dir should be removed after cleanup, stat err = %v", err)
	}
}

func TestPullToStagingDir_CleanupOnPullFailure(t *testing.T) {
	parentDir := t.TempDir()

	_, cleanup, err := pullToStagingDir(parentDir, "fail-test", func(stagingDir string) error {
		if err := os.WriteFile(filepath.Join(stagingDir, "partial.txt"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return fmt.Errorf("simulated pull failure")
	})
	if err == nil {
		t.Fatal("expected error from failing pullFn")
	}
	if !strings.Contains(err.Error(), "simulated pull failure") {
		t.Errorf("error should propagate: %v", err)
	}

	cleanup()

	entries, readErr := os.ReadDir(parentDir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".staging-") {
			t.Errorf("leftover staging dir after cleanup: %s", e.Name())
		}
	}
}

func TestPullToStagingDir_StaleFilesNotCarriedForward(t *testing.T) {
	parentDir := t.TempDir()

	staleDir := filepath.Join(parentDir, "my-artifact")
	if err := os.MkdirAll(staleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staleDir, "stale.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	artifactDir, cleanup, err := pullToStagingDir(parentDir, "my-artifact", func(stagingDir string) error {
		dest := filepath.Join(stagingDir, "my-artifact")
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dest, "fresh.txt"), []byte("new"), 0o600)
	})
	if err != nil {
		t.Fatalf("pullToStagingDir: %v", err)
	}
	defer cleanup()

	if _, err := os.Stat(filepath.Join(artifactDir, "fresh.txt")); err != nil {
		t.Errorf("fresh.txt should exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(artifactDir, "stale.txt")); !os.IsNotExist(err) {
		t.Errorf("stale.txt should NOT exist in staging dir, stat err = %v", err)
	}
}

func TestPullToStagingDir_CreatesParentDirIfMissing(t *testing.T) {
	parentDir := filepath.Join(t.TempDir(), "nested", "cache")

	artifactDir, cleanup, err := pullToStagingDir(parentDir, "new-dir-test", func(stagingDir string) error {
		dest := filepath.Join(stagingDir, "new-dir-test")
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dest, "file.txt"), []byte("ok"), 0o600)
	})
	if err != nil {
		t.Fatalf("pullToStagingDir with missing parent: %v", err)
	}
	defer cleanup()

	if _, err := os.Stat(filepath.Join(artifactDir, "file.txt")); err != nil {
		t.Errorf("file.txt should exist: %v", err)
	}
}

func TestPullToStagingDir_ConcurrentPullsGetSeparateDirs(t *testing.T) {
	parentDir := t.TempDir()

	type result struct {
		artifactDir string
		cleanup     func()
		err         error
	}

	ch := make(chan result, 2)
	for i := 0; i < 2; i++ {
		marker := fmt.Sprintf("marker-%d", i)
		go func() {
			ad, cl, err := pullToStagingDir(parentDir, "concurrent", func(stagingDir string) error {
				dest := filepath.Join(stagingDir, "concurrent")
				if err := os.MkdirAll(dest, 0o755); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(dest, marker+".txt"), []byte(marker), 0o600)
			})
			ch <- result{ad, cl, err}
		}()
	}

	var results []result
	for i := 0; i < 2; i++ {
		results = append(results, <-ch)
	}
	for _, r := range results {
		if r.err != nil {
			t.Fatalf("concurrent pullToStagingDir failed: %v", r.err)
		}
		defer r.cleanup()
	}

	if results[0].artifactDir == results[1].artifactDir {
		t.Error("concurrent pulls should use different staging directories")
	}

	for i, r := range results {
		entries, err := os.ReadDir(r.artifactDir)
		if err != nil {
			t.Fatalf("read artifactDir %d: %v", i, err)
		}
		if len(entries) != 1 {
			t.Errorf("artifactDir %d should have exactly 1 file, got %d", i, len(entries))
		}
	}
}

func TestPullToStagingDir_RejectsUnsafeArtifactNames(t *testing.T) {
	parentDir := t.TempDir()
	noop := func(string) error { return nil }

	cases := []string{
		"../escape",
		"foo/bar",
		"foo\\bar",
		"..\\escape",
		"a/../b",
	}
	for _, name := range cases {
		_, cleanup, err := pullToStagingDir(parentDir, name, noop)
		cleanup()
		if err == nil {
			t.Errorf("expected error for artifact name %q, got nil", name)
		}
		if err != nil && !strings.Contains(err.Error(), "unsafe artifact name") {
			t.Errorf("error for %q should mention unsafe artifact name: %v", name, err)
		}
	}
}

func setupGitRepo(t *testing.T) string {
	return setupLocalGitRepo(t, "", "v1.0.0")
}

func TestInstall_GitRef_HappyPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupGitRepo(t)

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "cursor", "git:" + repoURL + "@v1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install git ref: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("output %q", out.String())
	}

	cursorSkills := filepath.Join(home, ".cursor", "skills", "git-skill")
	if _, err := os.Stat(filepath.Join(cursorSkills, "artifact.json")); err != nil {
		t.Errorf("artifact not installed: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(cursorSkills, "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	if !strings.Contains(string(data), "Git Skill") {
		t.Errorf("SKILL.md = %q, want 'Git Skill'", string(data))
	}
}

func TestInstall_GitRef_WithCommit_HappyPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupGitRepo(t)

	// Extract the bare repo path from the file:// URL to get the commit SHA.
	barePath := strings.TrimPrefix(repoURL, "file://")
	commitOut, err := exec.Command("git", "-C", barePath, "rev-parse", "v1.0.0^{commit}").Output()
	if err != nil {
		t.Fatalf("rev-parse: %v", err)
	}
	commitSHA := strings.TrimSpace(string(commitOut))

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "cursor", "git:" + repoURL + "@v1.0.0!" + commitSHA})
	if err := root.Execute(); err != nil {
		t.Fatalf("install git ref with commit: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("output %q", out.String())
	}

	cursorSkills := filepath.Join(home, ".cursor", "skills", "git-skill")
	if _, err := os.Stat(filepath.Join(cursorSkills, "artifact.json")); err != nil {
		t.Errorf("artifact not installed: %v", err)
	}
}

func TestInstall_GitRef_HeadRef_HappyPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupGitRepo(t)
	barePath := strings.TrimPrefix(repoURL, "file://")
	commitOut, err := exec.Command("git", "-C", barePath, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse: %v", err)
	}
	headSHA := strings.TrimSpace(string(commitOut))

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "cursor", "git:" + repoURL + "@HEAD"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install git ref with HEAD ref: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("output %q", out.String())
	}

	cursorSkills := filepath.Join(home, ".cursor", "skills", "git-skill")
	data, err := os.ReadFile(filepath.Join(cursorSkills, "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	if !strings.Contains(string(data), "Git Skill") {
		t.Errorf("SKILL.md = %q, want 'Git Skill'", string(data))
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	var found bool
	for _, e := range entries {
		if e.Name == "git-skill" {
			found = true
			if !strings.HasSuffix(e.Registry, "@HEAD") {
				t.Errorf("registry entry = %q, want suffix @HEAD", e.Registry)
			}
		}
	}
	if !found {
		t.Errorf("git-skill not found in installed entries: %+v", entries)
	}

	cacheDir := installer.CacheDir("Skill", "git-skill", "1.0.0")
	digest, err := installer.ReadDigest(cacheDir)
	if err != nil {
		t.Fatalf("read digest: %v", err)
	}
	if digest != headSHA {
		t.Errorf("digest = %q, want HEAD SHA %q", digest, headSHA)
	}
}

func TestInstall_GitRef_HeadRef_ReinstallAfterAdvance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupGitRepo(t)
	barePath := strings.TrimPrefix(repoURL, "file://")

	first := NewRootCommand()
	first.SetOut(&strings.Builder{})
	first.SetArgs([]string{"install", "--target", "cursor", "git:" + repoURL + "@HEAD"})
	if err := first.Execute(); err != nil {
		t.Fatalf("first install: %v", err)
	}

	advanceGitRepo(t, repoURL, map[string]string{"SKILL.md": "# Advanced Skill"})

	second := NewRootCommand()
	second.SetOut(&strings.Builder{})
	second.SetArgs([]string{"install", "--target", "cursor", "git:" + repoURL + "@HEAD"})
	if err := second.Execute(); err != nil {
		t.Fatalf("second install: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(home, ".cursor", "skills", "git-skill", "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	if !strings.Contains(string(data), "Advanced Skill") {
		t.Errorf("SKILL.md = %q, want content from advanced HEAD", string(data))
	}

	digest, err := installer.ReadDigest(installer.CacheDir("Skill", "git-skill", "1.0.0"))
	if err != nil {
		t.Fatalf("read digest: %v", err)
	}
	if want := runGitOut(t, barePath, "git", "rev-parse", "HEAD"); digest != want {
		t.Errorf("digest = %q, want advanced HEAD SHA %q", digest, want)
	}
}

func TestInstall_GitRef_HeadRef_Manifestless_KindPersistence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupManifestlessGitRepo(t, "skills/handoff", map[string]string{
		"SKILL.md": "# Handoff Skill",
	})

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "claude", "--kind", "Skill", "git:" + repoURL + "@HEAD#skills/handoff"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install manifestless HEAD ref: %v", err)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	var found bool
	for _, e := range entries {
		if e.Name == "handoff" {
			found = true
			want := "git:" + repoURL + "@HEAD#skills/handoff?kind=Skill"
			if e.Registry != want {
				t.Errorf("registry entry = %q, want %q", e.Registry, want)
			}
		}
	}
	if !found {
		t.Errorf("handoff not found in installed entries: %+v", entries)
	}
}

func TestInstall_ReinstallAll_Manifestless_HeadRef_AfterAdvance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupManifestlessGitRepo(t, "skills/handoff", map[string]string{
		"SKILL.md": "# Handoff Skill v1",
	})

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "claude", "--kind", "Skill", "git:" + repoURL + "@HEAD#skills/handoff"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install manifestless HEAD ref: %v", err)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("installed entries = %d, want 1", len(entries))
	}
	cacheDir := installer.CacheDir(entries[0].Kind, entries[0].Name, entries[0].Version)
	if err := os.RemoveAll(cacheDir); err != nil {
		t.Fatalf("evict cache: %v", err)
	}

	advanceGitRepo(t, repoURL, map[string]string{"skills/handoff/SKILL.md": "# Handoff Skill v2"})

	out := &strings.Builder{}
	reinstall := NewRootCommand()
	reinstall.SetOut(out)
	reinstall.SetArgs([]string{"install", "--reinstall-all"})
	if err := reinstall.Execute(); err != nil {
		t.Fatalf("reinstall-all: %v\n%s", err, out.String())
	}

	data, err := os.ReadFile(filepath.Join(home, ".claude", "skills", "handoff", "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "# Handoff Skill v2" {
		t.Errorf("SKILL.md = %q, want %q", got, "# Handoff Skill v2")
	}

	// The re-pull must also refresh the cache digest (the install path does;
	// a missing digest breaks later digest checks).
	digest, err := installer.ReadDigest(cacheDir)
	if err != nil {
		t.Fatalf("read digest after reinstall: %v", err)
	}
	barePath := strings.TrimPrefix(repoURL, "file://")
	if want := runGitOut(t, barePath, "git", "rev-parse", "HEAD"); digest != want {
		t.Errorf("digest = %q, want advanced HEAD SHA %q", digest, want)
	}
}

// TestInstall_WebURL_RoutesToGit pins the command-path wiring: a forge web
// URL must reach the git branch of runInstall, not the OCI parser. Offline:
// the repo does not exist, so the git path fails — the assertion is that the
// error is a git error, not "missing tag".
func TestInstall_WebURL_RoutesToGit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "claude", "https://github.com/org/repo/tree/main/skills/my-skill"})
	err := root.Execute()
	if err == nil {
		t.Fatal("install err = nil, want error for nonexistent repo")
	}
	if strings.Contains(err.Error(), "missing tag") {
		t.Errorf("web URL fell through to the OCI parser: %v", err)
	}
	if !strings.Contains(err.Error(), "org/repo.git") {
		t.Errorf("error should surface the normalized git ref, got: %v", err)
	}
}

// TestInstall_RootGitManifestWithHeadDep installs a manifest-bearing root
// whose dependency is a manifestless git repo pinned at HEAD: exercises the
// resolver git path and the refs/remotes/origin fallback end to end.
func TestInstall_RootGitManifestWithHeadDep(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	depURL := setupManifestlessGitRepo(t, "skills/handoff", map[string]string{
		"SKILL.md": "# Handoff Skill",
	})
	barePath := strings.TrimPrefix(depURL, "file://")
	depSHA := runGitOut(t, barePath, "git", "rev-parse", "HEAD")

	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "bare.git")
	runGit(t, dir, "git", "init", "--bare", "-b", "master", bareDir)
	runGit(t, dir, "git", "clone", bareDir, workDir)
	manifest := fmt.Sprintf(`{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {"name": "root-skill", "version": "1.0.0"},
  "spec": {"entrypoint": "SKILL.md", "files": ["SKILL.md"]},
  "dependencies": [
    {"source": "git", "url": %q, "ref": "HEAD", "path": "skills/handoff", "kind": "Skill"}
  ]
}`, depURL)
	if err := os.WriteFile(filepath.Join(workDir, "artifact.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "SKILL.md"), []byte("# Root Skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "git", "add", "-A")
	runGit(t, workDir, "git", "commit", "-m", "init")
	runGit(t, workDir, "git", "push", "origin", "HEAD")

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", "git:" + setupFileURL(bareDir) + "@master"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install root with HEAD git dep: %v\n%s", err, out.String())
	}

	handoff := filepath.Join(home, ".claude", "skills", "handoff", "SKILL.md")
	data, err := os.ReadFile(handoff)
	if err != nil {
		t.Fatalf("read dep SKILL.md: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "# Handoff Skill" {
		t.Errorf("dep SKILL.md = %q, want %q", got, "# Handoff Skill")
	}

	digest, err := installer.ReadDigest(installer.CacheDir("Skill", "handoff", depSHA[:7]))
	if err != nil {
		t.Fatalf("read dep digest: %v", err)
	}
	if digest != depSHA {
		t.Errorf("dep digest = %q, want HEAD SHA %q", digest, depSHA)
	}
}

func TestInstall_Workflow_LocalDir_Claude_HappyPath(t *testing.T) {
	wfDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalArtifact(t, wfDir, "Workflow", "thorough-review", "1.0.0", "review.js", map[string]string{
		"review.js": "// workflow script",
	})

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", wfDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install workflow: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("expected Installed in output, got %q", out.String())
	}
	installed := filepath.Join(home, ".claude", "workflows", "thorough-review")
	if _, err := os.Stat(filepath.Join(installed, "artifact.json")); err != nil {
		t.Errorf("artifact.json not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installed, "review.js")); err != nil {
		t.Errorf("review.js not installed: %v", err)
	}
}

func TestInstall_Workflow_CreatesEntrypointSymlink(t *testing.T) {
	wfDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalArtifact(t, wfDir, "Workflow", "thorough-review", "1.0.0", "review.js", map[string]string{
		"review.js": "// workflow script",
	})

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "claude", wfDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install workflow: %v", err)
	}

	workflowsDir := filepath.Join(home, ".claude", "workflows")
	linkPath := filepath.Join(workflowsDir, "thorough-review.js")
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("symlink not created at %s: %v", linkPath, err)
	}
	wantTarget := filepath.Join("thorough-review", "review.js")
	if target != wantTarget {
		t.Errorf("symlink target = %q, want %q", target, wantTarget)
	}
	if _, err := os.Stat(linkPath); err != nil {
		t.Errorf("symlink does not resolve to a file: %v", err)
	}
}

func TestInstall_Workflow_OCI_CreatesEntrypointSymlink(t *testing.T) {
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Workflow",
		Metadata:   artifact.Metadata{Name: "my-wf", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "run.js", Files: []string{"run.js"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "run.js"), []byte("// wf"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "claude", "oci:" + layoutDir + ":my-wf:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install workflow OCI: %v", err)
	}

	workflowsDir := filepath.Join(home, ".claude", "workflows")
	linkPath := filepath.Join(workflowsDir, "my-wf.js")
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("symlink not created at %s: %v", linkPath, err)
	}
	wantTarget := filepath.Join("my-wf", "run.js")
	if target != wantTarget {
		t.Errorf("symlink target = %q, want %q", target, wantTarget)
	}
}

func TestInstall_ReinstallAll_RecreatesWorkflowSymlink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	wfCache := installer.CacheDir("Workflow", "my-wf", "1.0.0")
	if err := os.MkdirAll(wfCache, 0o755); err != nil {
		t.Fatal(err)
	}
	m := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Workflow",
		Metadata:   artifact.Metadata{Name: "my-wf", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "run.js", Files: []string{"run.js"}},
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfCache, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfCache, "run.js"), []byte("// wf"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := installer.SaveInstalled([]installer.InstalledEntry{
		{Name: "my-wf", Kind: "Workflow", Version: "1.0.0", Registry: "reg", Target: "claude", Status: "ok", UpdatedAt: "2026-01-01T00:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--reinstall-all"})
	if err := root.Execute(); err != nil {
		t.Fatalf("reinstall-all: %v", err)
	}

	workflowsDir := filepath.Join(home, ".claude", "workflows")
	linkPath := filepath.Join(workflowsDir, "my-wf.js")
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("symlink not created at %s: %v", linkPath, err)
	}
	wantTarget := filepath.Join("my-wf", "run.js")
	if target != wantTarget {
		t.Errorf("symlink target = %q, want %q", target, wantTarget)
	}
}

func TestInstall_Workflow_Cursor_Rejected(t *testing.T) {
	wfDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalArtifact(t, wfDir, "Workflow", "thorough-review", "1.0.0", "review.js", map[string]string{
		"review.js": "// workflow script",
	})

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", wfDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("install workflow with --target cursor: expected error, got nil")
	}
	if !strings.Contains(err.Error(), "claude") {
		t.Errorf("error should mention claude, got %q", err.Error())
	}
}

func TestInstall_Workflow_SetsKindInDB(t *testing.T) {
	wfDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalArtifact(t, wfDir, "Workflow", "my-wf", "1.0.0", "review.js", map[string]string{
		"review.js": "// workflow",
	})

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "claude", wfDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install workflow: %v", err)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("LoadInstalled: %v", err)
	}
	found := false
	for _, e := range entries {
		if e.Name == "my-wf" {
			found = true
			if e.Kind != "Workflow" {
				t.Errorf("Kind = %q, want Workflow", e.Kind)
			}
		}
	}
	if !found {
		t.Error("workflow entry not found in installed DB")
	}
}

func TestInstall_Workflow_OCI_Claude_HappyPath(t *testing.T) {
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Workflow",
		Metadata:   artifact.Metadata{Name: "oci-wf", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "run.js", Files: []string{"run.js"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "run.js"), []byte("// workflow"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", "oci:" + layoutDir + ":oci-wf:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install workflow via OCI: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("output %q", out.String())
	}
	installed := filepath.Join(home, ".claude", "workflows", "oci-wf")
	if _, err := os.Stat(filepath.Join(installed, "run.js")); err != nil {
		t.Errorf("workflow not installed to workflows/: %v", err)
	}
}

func TestInstall_Workflow_OCI_Cursor_Rejected(t *testing.T) {
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Workflow",
		Metadata:   artifact.Metadata{Name: "oci-wf", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "run.js", Files: []string{"run.js"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "run.js"), []byte("// workflow"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "oci:" + layoutDir + ":oci-wf:1.0.0"})
	err = root.Execute()
	if err == nil {
		t.Fatal("install workflow via OCI with --target cursor: expected error")
	}
	if !strings.Contains(err.Error(), "claude") {
		t.Errorf("error should mention claude, got %q", err.Error())
	}
}

func TestInstall_Workflow_WithPromptDep_InstallsToDepDir(t *testing.T) {
	home := t.TempDir()
	wfDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	const depDigest = "sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"

	depName := "review-shared"
	depVersion := "1.0.0"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && strings.Contains(r.URL.Path, "/manifests/") {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Content-Length", "512")
			w.Header().Set("Docker-Content-Digest", depDigest)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	srvHost := strings.TrimPrefix(srv.URL, "http://")

	dockerDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dockerDir, "config.json"), []byte(`{"auths":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", dockerDir)

	rootManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Workflow",
		Metadata:   artifact.Metadata{Name: "thorough-review", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "review.js", Files: []string{"review.js"}},
		Dependencies: []artifact.Dependency{
			&artifact.OCIDependency{
				RegistryHost: srvHost,
				Repository:   depName,
				Tag:          depVersion,
			},
		},
	}
	data, err := json.Marshal(rootManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "review.js"), []byte("// workflow script"), 0o644); err != nil {
		t.Fatal(err)
	}

	depCacheDir := installer.CacheDir("Prompt", depName, depVersion)
	if err := os.MkdirAll(depCacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	depManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Prompt",
		Metadata:   artifact.Metadata{Name: depName, Version: depVersion},
		Spec:       artifact.Spec{Entrypoint: "severity-rubric.md", Files: []string{"severity-rubric.md"}},
	}
	depData, err := json.Marshal(depManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCacheDir, "artifact.json"), depData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCacheDir, "severity-rubric.md"), []byte("# Severity Rubric"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installer.WriteDigest(depCacheDir, depDigest); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", wfDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install workflow with prompt dep: %v", err)
	}

	depsDir := filepath.Join(home, ".claude", "workflows", "thorough-review", "deps", depName)
	if _, err := os.Stat(filepath.Join(depsDir, "severity-rubric.md")); err != nil {
		t.Errorf("prompt dep should be in deps/ subdir: %v", err)
	}

	promptsDir := filepath.Join(home, ".claude", "prompts", depName)
	if _, err := os.Stat(promptsDir); err == nil {
		t.Errorf("prompt dep should NOT be installed to prompts/ dir, but %s exists", promptsDir)
	}

	// Symlink must be created even when the workflow has prompt deps
	workflowsDir := filepath.Join(home, ".claude", "workflows")
	linkPath := filepath.Join(workflowsDir, "thorough-review.js")
	if _, err := os.Readlink(linkPath); err != nil {
		t.Errorf("entrypoint symlink not created when workflow has deps: %v", err)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 DB entry (workflow only), got %d", len(entries))
	}
	if entries[0].Name != "thorough-review" || entries[0].Kind != "Workflow" {
		t.Errorf("expected workflow entry, got %s/%s", entries[0].Kind, entries[0].Name)
	}
}

func TestInstall_Workflow_MultiplePromptDeps_AllInDeps(t *testing.T) {
	home := t.TempDir()
	wfDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	const depDigest = "sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"

	deps := []struct {
		name       string
		version    string
		entrypoint string
		file       string
		content    string
	}{
		{"review-shared", "1.0.0", "severity-rubric.md", "severity-rubric.md", "# Severity Rubric"},
		{"go-code-review", "2.0.0", "go-checklist.md", "go-checklist.md", "# Go Checklist"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && strings.Contains(r.URL.Path, "/manifests/") {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Content-Length", "512")
			w.Header().Set("Docker-Content-Digest", depDigest)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	srvHost := strings.TrimPrefix(srv.URL, "http://")

	dockerDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dockerDir, "config.json"), []byte(`{"auths":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", dockerDir)

	var ociDeps []artifact.Dependency
	for _, d := range deps {
		ociDeps = append(ociDeps, &artifact.OCIDependency{
			RegistryHost: srvHost,
			Repository:   d.name,
			Tag:          d.version,
		})
	}

	rootManifest := &artifact.Manifest{
		APIVersion:   "striatum.dev/v1alpha2",
		Kind:         "Workflow",
		Metadata:     artifact.Metadata{Name: "thorough-review", Version: "1.0.0"},
		Spec:         artifact.Spec{Entrypoint: "review.js", Files: []string{"review.js"}},
		Dependencies: ociDeps,
	}
	data, err := json.Marshal(rootManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "review.js"), []byte("// workflow script"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, d := range deps {
		depCacheDir := installer.CacheDir("Prompt", d.name, d.version)
		if err := os.MkdirAll(depCacheDir, 0o755); err != nil {
			t.Fatal(err)
		}
		depManifest := &artifact.Manifest{
			APIVersion: "striatum.dev/v1alpha2",
			Kind:       "Prompt",
			Metadata:   artifact.Metadata{Name: d.name, Version: d.version},
			Spec:       artifact.Spec{Entrypoint: d.entrypoint, Files: []string{d.file}},
		}
		depData, err := json.Marshal(depManifest)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(depCacheDir, "artifact.json"), depData, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(depCacheDir, d.file), []byte(d.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := installer.WriteDigest(depCacheDir, depDigest); err != nil {
			t.Fatal(err)
		}
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", wfDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install workflow with multiple prompt deps: %v", err)
	}

	for _, d := range deps {
		depsPath := filepath.Join(home, ".claude", "workflows", "thorough-review", "deps", d.name, d.file)
		if _, err := os.Stat(depsPath); err != nil {
			t.Errorf("prompt dep %s should be in deps/ subdir: %v", d.name, err)
		}

		promptsPath := filepath.Join(home, ".claude", "prompts", d.name)
		if _, err := os.Stat(promptsPath); err == nil {
			t.Errorf("prompt dep %s should NOT be in prompts/ dir", d.name)
		}
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 DB entry (workflow only), got %d", len(entries))
	}
}

func TestInstall_Workflow_PromptDepDoesNotConflictWithStandalonePrompt(t *testing.T) {
	home := t.TempDir()
	wfDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	const depDigest = "sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"

	depName := "review-shared"
	depVersion := "2.0.0"

	if err := installer.SaveInstalled([]installer.InstalledEntry{{
		Name:    depName,
		Kind:    "Prompt",
		Version: "1.0.0",
		Target:  "claude",
		Status:  "ok",
	}}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && strings.Contains(r.URL.Path, "/manifests/") {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Content-Length", "512")
			w.Header().Set("Docker-Content-Digest", depDigest)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	srvHost := strings.TrimPrefix(srv.URL, "http://")

	dockerDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dockerDir, "config.json"), []byte(`{"auths":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", dockerDir)

	rootManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Workflow",
		Metadata:   artifact.Metadata{Name: "thorough-review", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "review.js", Files: []string{"review.js"}},
		Dependencies: []artifact.Dependency{
			&artifact.OCIDependency{
				RegistryHost: srvHost,
				Repository:   depName,
				Tag:          depVersion,
			},
		},
	}
	data, err := json.Marshal(rootManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "review.js"), []byte("// workflow script"), 0o644); err != nil {
		t.Fatal(err)
	}

	depCacheDir := installer.CacheDir("Prompt", depName, depVersion)
	if err := os.MkdirAll(depCacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	depManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Prompt",
		Metadata:   artifact.Metadata{Name: depName, Version: depVersion},
		Spec:       artifact.Spec{Entrypoint: "severity-rubric.md", Files: []string{"severity-rubric.md"}},
	}
	depData, err := json.Marshal(depManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCacheDir, "artifact.json"), depData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCacheDir, "severity-rubric.md"), []byte("# Severity Rubric v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installer.WriteDigest(depCacheDir, depDigest); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", wfDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("should not conflict with standalone prompt: %v", err)
	}

	depsDir := filepath.Join(home, ".claude", "workflows", "thorough-review", "deps", depName)
	if _, err := os.Stat(filepath.Join(depsDir, "severity-rubric.md")); err != nil {
		t.Errorf("prompt dep should be in deps/ subdir: %v", err)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	foundWorkflow := false
	foundStandalonePrompt := false
	for _, e := range entries {
		if e.Name == "thorough-review" && e.Kind == "Workflow" {
			foundWorkflow = true
		}
		if e.Name == depName && e.Kind == "Prompt" && e.Version == "1.0.0" {
			foundStandalonePrompt = true
		}
	}
	if !foundWorkflow {
		t.Error("workflow DB entry missing")
	}
	if !foundStandalonePrompt {
		t.Error("standalone prompt DB entry should be preserved")
	}
}

func TestInstall_NonWorkflow_DoesNotCreateSymlink(t *testing.T) {
	skillDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeLocalArtifact(t, skillDir, "Skill", "my-skill", "1.0.0", "SKILL.md", map[string]string{
		"SKILL.md": "# skill",
	})

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "claude", skillDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install skill: %v", err)
	}

	skillsDir := filepath.Join(home, ".claude", "skills")
	// No .js symlink should appear alongside the skill directory
	linkPath := filepath.Join(skillsDir, "my-skill.js")
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Errorf("skill install must not create a .js symlink at %s", linkPath)
	}
}

func TestInstall_Workflow_Reinstall_UpdatesSymlink(t *testing.T) {
	wfDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	// First install: entrypoint is v1.js
	writeLocalArtifact(t, wfDir, "Workflow", "my-wf", "1.0.0", "v1.js", map[string]string{
		"v1.js": "// v1",
	})
	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "claude", wfDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("first install: %v", err)
	}

	workflowsDir := filepath.Join(home, ".claude", "workflows")
	linkPath := filepath.Join(workflowsDir, "my-wf.js")
	firstTarget, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("symlink not created after first install: %v", err)
	}
	if want := filepath.Join("my-wf", "v1.js"); firstTarget != want {
		t.Errorf("first symlink target = %q, want %q", firstTarget, want)
	}

	// Second install: entrypoint changed to v2.js (simulates upgrade)
	writeLocalArtifact(t, wfDir, "Workflow", "my-wf", "2.0.0", "v2.js", map[string]string{
		"v2.js": "// v2",
	})
	root2 := NewRootCommand()
	root2.SetOut(&strings.Builder{})
	root2.SetArgs([]string{"install", "--target", "claude", "--force", wfDir})
	if err := root2.Execute(); err != nil {
		t.Fatalf("second install (force): %v", err)
	}

	secondTarget, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("symlink not present after second install: %v", err)
	}
	if want := filepath.Join("my-wf", "v2.js"); secondTarget != want {
		t.Errorf("second symlink target = %q, want %q", secondTarget, want)
	}
}

func TestInstall_ReinstallAll_RestoresWorkflowPromptDeps(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	depName := "review-shared"
	depVersion := "1.0.0"

	// Set up workflow cache with a manifest that declares a Prompt dep
	wfCache := installer.CacheDir("Workflow", "thorough-review", "1.0.0")
	if err := os.MkdirAll(wfCache, 0o755); err != nil {
		t.Fatal(err)
	}
	wfManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Workflow",
		Metadata:   artifact.Metadata{Name: "thorough-review", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "review.js", Files: []string{"review.js"}},
		Dependencies: []artifact.Dependency{
			&artifact.OCIDependency{
				RegistryHost: "reg.example.com",
				Repository:   depName,
				Tag:          depVersion,
			},
		},
	}
	data, err := json.Marshal(wfManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfCache, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfCache, "review.js"), []byte("// workflow"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Set up the prompt dep in cache
	depCache := installer.CacheDir("Prompt", depName, depVersion)
	if err := os.MkdirAll(depCache, 0o755); err != nil {
		t.Fatal(err)
	}
	depManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Prompt",
		Metadata:   artifact.Metadata{Name: depName, Version: depVersion},
		Spec:       artifact.Spec{Entrypoint: "severity-rubric.md", Files: []string{"severity-rubric.md"}},
	}
	depData, err := json.Marshal(depManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCache, "artifact.json"), depData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depCache, "severity-rubric.md"), []byte("# Severity Rubric"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Only the workflow is in the DB (prompt dep is embedded, not tracked)
	if err := installer.SaveInstalled([]installer.InstalledEntry{
		{Name: "thorough-review", Kind: "Workflow", Version: "1.0.0", Registry: "reg", Target: "claude", Status: "ok", UpdatedAt: "2026-01-01T00:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--reinstall-all"})
	if err := root.Execute(); err != nil {
		t.Fatalf("reinstall-all: %v", err)
	}

	// Verify the prompt dep was restored into the workflow's deps/ dir
	workflowsDir := filepath.Join(home, ".claude", "workflows")
	depFile := filepath.Join(workflowsDir, "thorough-review", "deps", depName, "severity-rubric.md")
	if _, err := os.Stat(depFile); err != nil {
		t.Errorf("prompt dep not restored to deps/: %v", err)
	}

	// Verify symlink still exists
	linkPath := filepath.Join(workflowsDir, "thorough-review.js")
	if _, err := os.Readlink(linkPath); err != nil {
		t.Errorf("symlink should still exist: %v", err)
	}
}

func TestInstall_ReinstallAll_WorkflowPromptDepNotInCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	// Workflow manifest declares a Prompt dep, but dep is NOT in cache
	wfCache := installer.CacheDir("Workflow", "my-wf", "1.0.0")
	if err := os.MkdirAll(wfCache, 0o755); err != nil {
		t.Fatal(err)
	}
	wfManifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Workflow",
		Metadata:   artifact.Metadata{Name: "my-wf", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "run.js", Files: []string{"run.js"}},
		Dependencies: []artifact.Dependency{
			&artifact.OCIDependency{
				RegistryHost: "reg.example.com",
				Repository:   "missing-dep",
				Tag:          "1.0.0",
			},
		},
	}
	data, err := json.Marshal(wfManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfCache, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfCache, "run.js"), []byte("// wf"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := installer.SaveInstalled([]installer.InstalledEntry{
		{Name: "my-wf", Kind: "Workflow", Version: "1.0.0", Registry: "reg", Target: "claude", Status: "ok", UpdatedAt: "2026-01-01T00:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	errOut := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetErr(errOut)
	root.SetArgs([]string{"install", "--reinstall-all"})
	if err := root.Execute(); err != nil {
		t.Fatalf("reinstall-all should not fail when dep missing from cache: %v", err)
	}

	// Should log a warning
	if !strings.Contains(errOut.String(), "missing-dep") || !strings.Contains(errOut.String(), "not in cache") {
		t.Errorf("expected warning about missing dep in stderr, got: %q", errOut.String())
	}

	// Workflow itself should still be installed
	workflowsDir := filepath.Join(home, ".claude", "workflows")
	if _, err := os.Stat(filepath.Join(workflowsDir, "my-wf", "run.js")); err != nil {
		t.Errorf("workflow should still be installed: %v", err)
	}
}

// --- Memory install tests ---

func TestValidateMemoryFlags(t *testing.T) {
	tests := []struct {
		name                string
		kind                string
		projectPath         string
		allExistingProjects bool
		wantErr             string
	}{
		{"non-Memory kind bypasses", "Skill", "", false, ""},
		{"Memory with project", "Memory", "/proj", false, ""},
		{"Memory with all-existing-projects", "Memory", "", true, ""},
		{"Memory without either", "Memory", "", false, "require"},
		{"Memory with both", "Memory", "/proj", true, "mutually exclusive"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMemoryFlags(tt.kind, tt.projectPath, tt.allExistingProjects)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error %q should contain %q", err.Error(), tt.wantErr)
				}
			}
		})
	}
}

func TestValidateInstallableKind_Memory(t *testing.T) {
	if err := validateInstallableKind("Memory", "claude"); err != nil {
		t.Errorf("Memory+claude should be valid: %v", err)
	}
	err := validateInstallableKind("Memory", "cursor")
	if err == nil {
		t.Fatal("Memory+cursor should be rejected")
	}
	if !strings.Contains(err.Error(), "claude") {
		t.Errorf("error should mention claude: %v", err)
	}
}

func TestValidateInstallableKind_Codex(t *testing.T) {
	if err := validateInstallableKind("Skill", "codex"); err != nil {
		t.Errorf("Skill+codex should be valid: %v", err)
	}
	if err := validateInstallableKind("Prompt", "codex"); err != nil {
		t.Errorf("Prompt+codex should be valid: %v", err)
	}
	errWf := validateInstallableKind("Workflow", "codex")
	if errWf == nil {
		t.Fatal("Workflow+codex should be rejected")
	}
	if !strings.Contains(errWf.Error(), "claude") {
		t.Errorf("Workflow error should mention claude: %v", errWf)
	}
	errMem := validateInstallableKind("Memory", "codex")
	if errMem == nil {
		t.Fatal("Memory+codex should be rejected")
	}
	if !strings.Contains(errMem.Error(), "claude") {
		t.Errorf("Memory error should mention claude: %v", errMem)
	}
}

func writeMemoryArtifact(t *testing.T, dir, name, version string, files map[string]string) {
	t.Helper()
	fileNames := make([]string, 0, len(files))
	for f := range files {
		fileNames = append(fileNames, f)
	}
	sort.Strings(fileNames)
	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Memory",
		Metadata:   artifact.Metadata{Name: name, Version: version},
		Spec:       artifact.Spec{Entrypoint: fileNames[0], Files: fileNames},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artifact.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	for f, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInstall_Memory_LocalDir_HappyPath(t *testing.T) {
	memDir := t.TempDir()
	home := t.TempDir()
	projectDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(projectDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeMemoryArtifact(t, memDir, "team-conv", "1.0.0", map[string]string{
		"feedback_testing.md": "---\nname: feedback-testing\ndescription: Integration tests must hit a real database\nmetadata:\n  type: feedback\n---\nContent here.",
	})

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", "--project", projectDir, memDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install memory: %v", err)
	}
	if !strings.Contains(out.String(), "Installed memory") {
		t.Errorf("output should mention installed memory, got %q", out.String())
	}

	slug := installer.ProjectPathToSlug(projectDir)
	memoryDir := filepath.Join(home, ".claude", "projects", slug, "memory")
	installed := filepath.Join(memoryDir, "team-conv", "feedback_testing.md")
	if _, err := os.Stat(installed); err != nil {
		t.Errorf("memory file not installed: %v", err)
	}

	memoryMD := filepath.Join(memoryDir, "MEMORY.md")
	data, err := os.ReadFile(memoryMD)
	if err != nil {
		t.Fatalf("MEMORY.md not created: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "Feedback Testing") {
		t.Errorf("MEMORY.md should contain title, got:\n%s", content)
	}
	if !strings.Contains(content, "team-conv/feedback_testing.md") {
		t.Errorf("MEMORY.md should contain relative path, got:\n%s", content)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	e := entries[0]
	if e.Kind != "Memory" {
		t.Errorf("Kind = %q, want Memory", e.Kind)
	}
	if e.ProjectPath != projectDir {
		t.Errorf("ProjectPath = %q, want %q", e.ProjectPath, projectDir)
	}
	if e.Target != "claude" {
		t.Errorf("Target = %q, want claude", e.Target)
	}
}

func TestInstall_Memory_CursorTarget_Rejected(t *testing.T) {
	memDir := t.TempDir()
	home := t.TempDir()
	projectDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeMemoryArtifact(t, memDir, "test-mem", "1.0.0", map[string]string{
		"test.md": "---\nname: test\ndescription: test\n---\nContent.",
	})

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "--project", projectDir, memDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("Memory + cursor should be rejected")
	}
	if !strings.Contains(err.Error(), "claude") {
		t.Errorf("error should mention claude: %v", err)
	}
}

func TestInstall_Memory_MissingProjectFlag(t *testing.T) {
	memDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeMemoryArtifact(t, memDir, "test-mem", "1.0.0", map[string]string{
		"test.md": "---\nname: test\ndescription: test\n---\nContent.",
	})

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", memDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("Memory without --project should be rejected")
	}
	if !strings.Contains(err.Error(), "--project") {
		t.Errorf("error should mention --project: %v", err)
	}
}

func TestInstall_Memory_BothProjectAndAll_Rejected(t *testing.T) {
	memDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	writeMemoryArtifact(t, memDir, "test-mem", "1.0.0", map[string]string{
		"test.md": "---\nname: test\ndescription: test\n---\nContent.",
	})

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", "--project", "/proj", "--all-existing-projects", memDir})
	err := root.Execute()
	if err == nil {
		t.Fatal("both --project and --all-existing-projects should be rejected")
	}
	if !strings.Contains(err.Error(), "mutually exclusive") {
		t.Errorf("error should mention mutually exclusive: %v", err)
	}
}

func TestInstall_Memory_FileWithNoFrontmatter_StillInstalled(t *testing.T) {
	memDir := t.TempDir()
	home := t.TempDir()
	projectDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(projectDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeMemoryArtifact(t, memDir, "plain-mem", "1.0.0", map[string]string{
		"no-frontmatter.md": "Just plain text, no frontmatter here.",
	})

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", "--project", projectDir, memDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install memory: %v", err)
	}

	slug := installer.ProjectPathToSlug(projectDir)
	memoryDir := filepath.Join(home, ".claude", "projects", slug, "memory")
	installed := filepath.Join(memoryDir, "plain-mem", "no-frontmatter.md")
	if _, err := os.Stat(installed); err != nil {
		t.Errorf("file should still be installed even without frontmatter: %v", err)
	}

	memoryMD := filepath.Join(memoryDir, "MEMORY.md")
	data, _ := os.ReadFile(memoryMD)
	if strings.Contains(string(data), "plain-mem") {
		t.Error("files without frontmatter should not be added to MEMORY.md")
	}
}

func TestInstall_Memory_ReinstallAll(t *testing.T) {
	home := t.TempDir()
	projectDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(projectDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	cacheDir := installer.CacheDir("Memory", "team-conv", "1.0.0")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Memory",
		Metadata:   artifact.Metadata{Name: "team-conv", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "fb.md", Files: []string{"fb.md"}},
	}
	data, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "fb.md"), []byte("---\nname: fb\ndescription: test\n---\nContent."), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := installer.SaveInstalled([]installer.InstalledEntry{
		{Name: "team-conv", Kind: "Memory", Version: "1.0.0", Target: "claude", ProjectPath: projectDir, Status: "ok", UpdatedAt: "2026-01-01T00:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--reinstall-all"})
	if err := root.Execute(); err != nil {
		t.Fatalf("reinstall-all: %v", err)
	}

	slug := installer.ProjectPathToSlug(projectDir)
	memoryDir := filepath.Join(home, ".claude", "projects", slug, "memory")
	installed := filepath.Join(memoryDir, "team-conv", "fb.md")
	if _, err := os.Stat(installed); err != nil {
		t.Errorf("memory file not reinstalled: %v", err)
	}

	memoryMD := filepath.Join(memoryDir, "MEMORY.md")
	mdData, err := os.ReadFile(memoryMD)
	if err != nil {
		t.Fatalf("MEMORY.md not created: %v", err)
	}
	if !strings.Contains(string(mdData), "Fb") {
		t.Errorf("MEMORY.md should contain entry, got:\n%s", string(mdData))
	}
}

func TestInstall_Memory_ProjectSubdir_StoresGitRoot(t *testing.T) {
	memDir := t.TempDir()
	home := t.TempDir()
	projectDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(projectDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(projectDir, "src", "pkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeMemoryArtifact(t, memDir, "team-conv", "1.0.0", map[string]string{
		"fb.md": "---\nname: fb\ndescription: test\n---\nContent.",
	})

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"install", "--target", "claude", "--project", subDir, memDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install memory via subdir: %v", err)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].ProjectPath != projectDir {
		t.Errorf("ProjectPath = %q, want git root %q (not subdir)", entries[0].ProjectPath, projectDir)
	}
}

func TestInstall_Memory_ReinstallClearsStaleIndex(t *testing.T) {
	home := t.TempDir()
	projectDir := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(projectDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	cacheDir := installer.CacheDir("Memory", "team-conv", "1.0.0")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Memory",
		Metadata:   artifact.Metadata{Name: "team-conv", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "plain.md", Files: []string{"plain.md"}},
	}
	data, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "plain.md"), []byte("no frontmatter here"), 0o600); err != nil {
		t.Fatal(err)
	}

	slug := installer.ProjectPathToSlug(projectDir)
	memoryDir := filepath.Join(home, ".claude", "projects", slug, "memory")
	if err := os.MkdirAll(memoryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	memoryMD := filepath.Join(memoryDir, "MEMORY.md")
	if err := os.WriteFile(memoryMD, []byte("- [Stale Entry](team-conv/old.md) — should be removed\n- [Other](other/keep.md) — keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := installer.SaveInstalled([]installer.InstalledEntry{
		{Name: "team-conv", Kind: "Memory", Version: "1.0.0", Target: "claude", ProjectPath: projectDir, Status: "ok", UpdatedAt: "2026-01-01T00:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--reinstall-all"})
	if err := root.Execute(); err != nil {
		t.Fatalf("reinstall-all: %v", err)
	}

	mdData, err := os.ReadFile(memoryMD)
	if err != nil {
		t.Fatalf("read MEMORY.md: %v", err)
	}
	content := string(mdData)
	if strings.Contains(content, "Stale Entry") {
		t.Errorf("stale index entry should be removed after reinstall, got:\n%s", content)
	}
	if strings.Contains(content, "team-conv") {
		t.Errorf("no team-conv entries expected (file has no frontmatter), got:\n%s", content)
	}
	if !strings.Contains(content, "Other") {
		t.Errorf("entries from other artifacts should be preserved, got:\n%s", content)
	}
}

func TestInstall_Memory_AllExistingProjects(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	proj1 := t.TempDir()
	proj2 := t.TempDir()
	projectsDir := filepath.Join(home, ".claude", "projects")
	for _, p := range []string{proj1, proj2} {
		if err := os.MkdirAll(filepath.Join(p, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		slug := installer.ProjectPathToSlug(p)
		if err := os.MkdirAll(filepath.Join(projectsDir, slug), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	memDir := t.TempDir()
	writeMemoryArtifact(t, memDir, "team-conv", "1.0.0", map[string]string{
		"fb.md": "---\nname: fb\ndescription: test\n---\nContent.",
	})

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", "--all-existing-projects", memDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("install memory all-existing-projects: %v", err)
	}

	for _, p := range []string{proj1, proj2} {
		slug := installer.ProjectPathToSlug(p)
		installed := filepath.Join(home, ".claude", "projects", slug, "memory", "team-conv", "fb.md")
		if _, err := os.Stat(installed); err != nil {
			t.Errorf("memory file not installed to %s: %v", p, err)
		}
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	if len(entries) != 2 {
		t.Errorf("expected 2 DB entries (one per project), got %d", len(entries))
	}
}

// setupManifestlessGitRepo creates a bare git repo with a skill directory
// (SKILL.md plus files, no artifact.json) at subPath, on branch main.
// Returns the file:// URL to the bare repo.
func setupManifestlessGitRepo(t *testing.T, subPath string, files map[string]string) string {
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

	baseDir := workDir
	if subPath != "" {
		baseDir = filepath.Join(workDir, subPath)
		if err := os.MkdirAll(baseDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range files {
		full := filepath.Join(baseDir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	run(workDir, "git", "add", "-A")
	run(workDir, "git", "commit", "-m", "init")
	run(workDir, "git", "push", "origin", "HEAD")

	p := filepath.ToSlash(bareDir)
	if len(p) > 0 && p[0] != '/' {
		p = "/" + p
	}
	return "file://" + p
}

func TestInstall_GitRef_Manifestless_WithKind_HappyPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupManifestlessGitRepo(t, "skills/handoff", map[string]string{
		"SKILL.md":   "# Handoff Skill",
		"notes.md":   "# Notes",
		"sub/lib.md": "# Lib",
	})

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"install", "--target", "claude", "--kind", "Skill", "git:" + repoURL + "@master#skills/handoff"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install manifestless git ref: %v", err)
	}
	if !strings.Contains(out.String(), "Installed") {
		t.Errorf("output %q", out.String())
	}

	claudeSkills := filepath.Join(home, ".claude", "skills", "handoff")
	data, err := os.ReadFile(filepath.Join(claudeSkills, "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	if !strings.Contains(string(data), "Handoff Skill") {
		t.Errorf("SKILL.md = %q", string(data))
	}
	for _, f := range []string{"notes.md", "sub/lib.md", "artifact.json"} {
		if _, err := os.Stat(filepath.Join(claudeSkills, f)); err != nil {
			t.Errorf("file %s not installed: %v", f, err)
		}
	}

	// Version is the short commit SHA; manifest and DB must agree so list and
	// uninstall work.
	barePath := strings.TrimPrefix(repoURL, "file://")
	commitOut, err := exec.Command("git", "-C", barePath, "rev-parse", "master").Output()
	if err != nil {
		t.Fatalf("rev-parse: %v", err)
	}
	shortSHA := strings.TrimSpace(string(commitOut))[:7]
	m, err := artifact.Load(filepath.Join(claudeSkills, "artifact.json"))
	if err != nil {
		t.Fatalf("load installed manifest: %v", err)
	}
	if m.Metadata.Version != shortSHA {
		t.Errorf("Version = %q, want short SHA %q", m.Metadata.Version, shortSHA)
	}
	if m.Metadata.Name != "handoff" {
		t.Errorf("Name = %q, want handoff", m.Metadata.Name)
	}

	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	found := false
	for _, e := range entries {
		if e.Kind == "Skill" && e.Name == "handoff" && e.Version == shortSHA {
			found = true
		}
	}
	if !found {
		t.Errorf("installed DB entry for handoff@%s not found: %+v", shortSHA, entries)
	}

	// uninstall removes it
	root2 := NewRootCommand()
	root2.SetArgs([]string{"uninstall", "handoff", "--kind", "Skill", "--target", "claude"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("uninstall manifestless skill: %v", err)
	}
	if _, err := os.Stat(filepath.Join(claudeSkills, "SKILL.md")); !os.IsNotExist(err) {
		t.Errorf("skill dir should be removed after uninstall (err=%v)", err)
	}
}

func TestInstall_GitRef_Manifestless_WithoutKind_Errors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupManifestlessGitRepo(t, "skills/handoff", map[string]string{
		"SKILL.md": "# Handoff Skill",
	})

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", "git:" + repoURL + "@master#skills/handoff"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install without --kind should infer Skill from SKILL.md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "handoff", "SKILL.md")); err != nil {
		t.Errorf("skill not installed: %v", err)
	}
}

func TestInstall_GitRef_Manifestless_UnrecognizableStructure_Errors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupManifestlessGitRepo(t, "docs/random", map[string]string{
		"README.md": "# Not a skill",
	})

	// --kind given but structure does not match: entrypoint cannot be inferred
	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", "--kind", "Skill", "git:" + repoURL + "@master#docs/random"})
	err := root.Execute()
	if err == nil {
		t.Fatal("install should error when entrypoint cannot be inferred")
	}
	if !strings.Contains(err.Error(), "entrypoint") {
		t.Errorf("error should mention entrypoint: %v", err)
	}

	// no --kind and unrecognizable structure
	root2 := NewRootCommand()
	root2.SetArgs([]string{"install", "--target", "claude", "git:" + repoURL + "@master#docs/random"})
	err = root2.Execute()
	if err == nil {
		t.Fatal("install should error when kind is neither given nor inferable")
	}
	if !strings.Contains(err.Error(), "--kind") {
		t.Errorf("error should mention --kind: %v", err)
	}
}

func TestInstall_GitRef_Manifestbearing_IgnoresKindFlag(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupLocalGitRepo(t, "", "v1.0.0")

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "cursor", "--kind", "Prompt", "git:" + repoURL + "@v1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install manifest-bearing git ref with --kind: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor", "skills", "git-skill", "SKILL.md")); err != nil {
		t.Errorf("manifest kind should win over --kind: %v", err)
	}
}

func TestInstall_GitRef_Manifestless_InvalidKind_ErrorsBeforePull(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupManifestlessGitRepo(t, "skills/handoff", map[string]string{
		"SKILL.md": "# Handoff Skill",
	})

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", "--kind", "Foo", "git:" + repoURL + "@master#skills/handoff"})
	err := root.Execute()
	if err == nil {
		t.Fatal("install with unsupported --kind should error")
	}
	if !strings.Contains(err.Error(), "unsupported kind") {
		t.Errorf("error should mention unsupported kind: %v", err)
	}
	// No stray cache dir should be created for the invalid kind.
	if _, statErr := os.Stat(filepath.Join(home, ".striatum", "cache", "Foo")); !os.IsNotExist(statErr) {
		t.Errorf("cache dir for invalid kind should not exist (err=%v)", statErr)
	}
}

func TestInstall_ReinstallAll_ManifestlessGitKind_SurvivesCacheEviction(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	t.Setenv("HOME", home)

	repoURL := setupManifestlessGitRepo(t, "skills/handoff", map[string]string{
		"SKILL.md": "# Handoff Skill",
	})

	root := NewRootCommand()
	root.SetArgs([]string{"install", "--target", "claude", "--kind", "Skill", "git:" + repoURL + "@master#skills/handoff"})
	if err := root.Execute(); err != nil {
		t.Fatalf("install manifestless git ref: %v", err)
	}

	// The stored source ref must carry the kind so re-pull works after eviction.
	entries, err := installer.LoadInstalled()
	if err != nil {
		t.Fatalf("load installed: %v", err)
	}
	var reg string
	for _, e := range entries {
		if e.Name == "handoff" {
			reg = e.Registry
		}
	}
	if !strings.Contains(reg, "?kind=Skill") {
		t.Fatalf("stored source ref %q should encode kind", reg)
	}

	// Evict the cache and replay the install DB.
	cacheDir := installer.CacheDir("Skill", "handoff", entries[0].Version)
	if err := os.RemoveAll(cacheDir); err != nil {
		t.Fatalf("evict cache: %v", err)
	}
	root2 := NewRootCommand()
	root2.SetArgs([]string{"install", "--reinstall-all"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("reinstall-all should re-pull manifestless skill from stored ref: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "handoff", "SKILL.md")); err != nil {
		t.Errorf("skill not reinstalled: %v", err)
	}
}

func TestInstall_GitHubWebURL_ReferenceNormalization(t *testing.T) {
	// Offline wiring check: runInstall normalizes forge web URLs to git:
	// references before the git branch runs. Conversion itself is unit-tested
	// in pkg/registry (TestNormalizeForgeURL); a full end-to-end install
	// from a github.com URL needs the network and lives with integration tests.
	tests := []struct {
		in   string
		want string
	}{
		{"https://github.com/mattpocock/skills/tree/main/skills/productivity/handoff", "git:https://github.com/mattpocock/skills.git@main#skills/productivity/handoff"},
		{"https://github.com/mattpocock/skills/blob/main/skills/productivity/handoff/SKILL.md", "git:https://github.com/mattpocock/skills.git@main#skills/productivity/handoff"},
		{"https://github.com/org/repo", "git:https://github.com/org/repo.git@HEAD"},
		{"https://gitlab.com/group/subgroup/repo/-/tree/main/docs", "git:https://gitlab.com/group/subgroup/repo.git@main#docs"},
		{"https://bitbucket.org/org/repo/src/main/docs", "git:https://bitbucket.org/org/repo.git@main#docs"},
		{"git:https://github.com/org/repo.git@main#sub", "git:https://github.com/org/repo.git@main#sub"},
		{"oci:/path:tag", "oci:/path:tag"},
	}
	for _, tt := range tests {
		if got := normalizeReference(tt.in); got != tt.want {
			t.Errorf("normalizeReference(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestCopyLocalToCache_MasksInsecureMode(t *testing.T) {
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "SKILL.md")
	if err := os.WriteFile(srcFile, []byte("# x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(srcFile, 0o7777); err != nil {
		t.Fatal(err)
	}
	restoreUmask := testsys.Umask(0o000)
	defer restoreUmask()

	m := &artifact.Manifest{
		APIVersion: artifact.SupportedAPIVersion,
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "my-skill", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	cacheDir := t.TempDir()
	if err := copyLocalToCache(srcDir, cacheDir, m); err != nil {
		t.Fatalf("copyLocalToCache: %v", err)
	}
	info, err := os.Stat(filepath.Join(cacheDir, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode(); perm&0o7000 != 0 || perm.Perm()&0o022 != 0 {
		t.Errorf("cached mode = %o, want group/world write and set*id bits stripped", perm)
	}
}
