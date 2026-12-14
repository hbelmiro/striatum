package cli

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hbelmiro/striatum/pkg/artifact"
	"github.com/hbelmiro/striatum/pkg/installer"
	"github.com/hbelmiro/striatum/pkg/oci"
)

func TestPull_FromOCILayoutSucceeds(t *testing.T) {
	t.Setenv("STRIATUM_HOME", t.TempDir())
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	outDir := t.TempDir()

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "cli-pull", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "SKILL.md"), []byte("# content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"pull", "oci:" + layoutDir + ":cli-pull:1.0.0", "--output", outDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if !strings.Contains(out.String(), "Pulled") {
		t.Errorf("output %q does not contain Pulled", out.String())
	}
	if _, err := os.Stat(filepath.Join(outDir, "cli-pull", "artifact.json")); err != nil {
		t.Errorf("pulled artifact.json missing: %v", err)
	}
	cacheArtifact := filepath.Join(installer.CacheDir("Skill", "cli-pull", "1.0.0"), "artifact.json")
	if _, err := os.Stat(cacheArtifact); err != nil {
		t.Errorf("expected default pull to populate Striatum cache at %s: %v", cacheArtifact, err)
	}
}

func TestPull_OCILayoutWithDeps_TriesResolve(t *testing.T) {
	baseDir := t.TempDir()
	layoutDir := t.TempDir()

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "root", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
		Dependencies: []artifact.Dependency{&artifact.OCIDependency{
			RegistryHost: "localhost:9999",
			Repository:   "skills/dep",
			Tag:          "1.0.0",
		}},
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

	root := NewRootCommand()
	root.SetArgs([]string{"pull", "oci:" + layoutDir + ":root:1.0.0"})
	err = root.Execute()
	if err == nil {
		t.Fatal("pull oci: with unreachable dep source: expected error, got nil")
	}
}

func TestPull_WhitespaceOnlyOutputFallsBackToDefault(t *testing.T) {
	t.Setenv("STRIATUM_HOME", t.TempDir())
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	cwd := t.TempDir()
	t.Chdir(cwd)

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "ws-pull", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "SKILL.md"), []byte("# ws"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"pull", "oci:" + layoutDir + ":ws-pull:1.0.0", "--output", "   "})
	if err := root.Execute(); err != nil {
		t.Fatalf("pull with whitespace-only output: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "ws-pull", "artifact.json")); err != nil {
		t.Errorf("expected artifact at <cwd>/<name>/artifact.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "ws-pull", "ws-pull", "artifact.json")); err == nil {
		t.Error("artifact should not be double-nested at <cwd>/<name>/<name>/")
	}
}

func TestPull_DefaultOutputUsesCurrentDir(t *testing.T) {
	t.Setenv("STRIATUM_HOME", t.TempDir())
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	cwd := t.TempDir()
	t.Chdir(cwd)

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "default-out", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "SKILL.md"), []byte("# default"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	root := NewRootCommand()
	root.SetOut(out)
	root.SetArgs([]string{"pull", "oci:" + layoutDir + ":default-out:1.0.0"})
	if err := root.Execute(); err != nil {
		t.Fatalf("pull with no --output: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "default-out", "artifact.json")); err != nil {
		t.Errorf("expected artifact at <cwd>/<name>/artifact.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "default-out", "default-out", "artifact.json")); err == nil {
		t.Error("artifact should not be double-nested at <cwd>/<name>/<name>/")
	}
}

func TestPull_NoCache_WithDeps_TriesPullDependency(t *testing.T) {
	baseDir := t.TempDir()
	layoutDir := t.TempDir()

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "root-nc", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
		Dependencies: []artifact.Dependency{&artifact.OCIDependency{
			RegistryHost: "localhost:9999",
			Repository:   "skills/dep",
			Tag:          "1.0.0",
		}},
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

	root := NewRootCommand()
	root.SetArgs([]string{"pull", "--no-cache", "oci:" + layoutDir + ":root-nc:1.0.0"})
	err = root.Execute()
	if err == nil {
		t.Fatal("pull --no-cache with unreachable dep: expected error")
	}
	if !strings.Contains(err.Error(), "resolving dependencies") {
		t.Errorf("error should mention resolving dependencies: %v", err)
	}
}

func TestPull_CachedPath_StaleFilesNotInFinalCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STRIATUM_HOME", home)
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	outDir := t.TempDir()

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "stale-cached", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "SKILL.md"), []byte("# content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	cacheRoot := filepath.Join(home, "cache")
	staleDir := filepath.Join(cacheRoot, "stale-cached")
	if err := os.MkdirAll(staleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staleDir, "leftover.txt"), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"pull", "oci:" + layoutDir + ":stale-cached:1.0.0", "--output", outDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("pull: %v", err)
	}

	cacheDir := installer.CacheDir("Skill", "stale-cached", "1.0.0")
	if _, err := os.Stat(filepath.Join(cacheDir, "artifact.json")); err != nil {
		t.Errorf("artifact.json should exist in final cache: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md should exist in final cache: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "leftover.txt")); !os.IsNotExist(err) {
		t.Error("stale leftover.txt should NOT exist in final cache after cached pull")
	}
}

func TestPull_NoCache_CleansStaleFiles(t *testing.T) {
	t.Setenv("STRIATUM_HOME", t.TempDir())
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	outDir := t.TempDir()

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "stale-test", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "SKILL.md"), []byte("# content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"pull", "--no-cache", "oci:" + layoutDir + ":stale-test:1.0.0", "--output", outDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("first pull: %v", err)
	}

	staleFile := filepath.Join(outDir, "stale-test", "leftover.txt")
	if err := os.WriteFile(staleFile, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}

	root2 := NewRootCommand()
	root2.SetArgs([]string{"pull", "--no-cache", "oci:" + layoutDir + ":stale-test:1.0.0", "--output", outDir})
	if err := root2.Execute(); err != nil {
		t.Fatalf("second pull: %v", err)
	}

	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Error("stale file should be removed after re-pull")
	}
	if _, err := os.Stat(filepath.Join(outDir, "stale-test", "artifact.json")); err != nil {
		t.Errorf("artifact.json should exist after re-pull: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "stale-test", "SKILL.md")); err != nil {
		t.Errorf("SKILL.md should exist after re-pull: %v", err)
	}
}

func TestPull_NoCache_OutputOnly(t *testing.T) {
	t.Setenv("STRIATUM_HOME", t.TempDir())
	baseDir := t.TempDir()
	layoutDir := t.TempDir()
	outDir := t.TempDir()

	manifest := &artifact.Manifest{
		APIVersion: "striatum.dev/v1alpha2",
		Kind:       "Skill",
		Metadata:   artifact.Metadata{Name: "no-cache-pull", Version: "1.0.0"},
		Spec:       artifact.Spec{Entrypoint: "SKILL.md", Files: []string{"SKILL.md"}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "artifact.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "SKILL.md"), []byte("# n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := oci.Pack(context.Background(), manifest, baseDir, layoutDir); err != nil {
		t.Fatal(err)
	}

	root := NewRootCommand()
	root.SetArgs([]string{"pull", "--no-cache", "oci:" + layoutDir + ":no-cache-pull:1.0.0", "--output", outDir})
	if err := root.Execute(); err != nil {
		t.Fatalf("pull --no-cache: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "no-cache-pull", "artifact.json")); err != nil {
		t.Fatalf("output artifact.json missing: %v", err)
	}
	cacheArtifact := filepath.Join(installer.CacheDir("Skill", "no-cache-pull", "1.0.0"), "artifact.json")
	if _, err := os.Stat(cacheArtifact); !os.IsNotExist(err) {
		if err == nil {
			t.Fatalf("expected no cache entry at %s with --no-cache", cacheArtifact)
		}
		t.Fatalf("stat cache artifact: %v", err)
	}
}

func TestPull_WebURL_ClearError(t *testing.T) {
	t.Setenv("STRIATUM_HOME", t.TempDir())
	root := NewRootCommand()
	root.SetOut(&strings.Builder{})
	root.SetArgs([]string{"pull", "https://github.com/org/repo/tree/main/skills/my-skill"})
	err := root.Execute()
	if err == nil {
		t.Fatal("pull err = nil, want rejection for web URL")
	}
	if !strings.Contains(err.Error(), "pull does not support forge web URLs") {
		t.Errorf("error should explain pull does not support web URLs, got: %v", err)
	}
	if !strings.Contains(err.Error(), "install") {
		t.Errorf("error should point at install/inspect, got: %v", err)
	}
}
