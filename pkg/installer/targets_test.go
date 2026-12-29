package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hbelmiro/striatum/internal/testsys"
)

func TestTargets_CursorEmptyProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err := Targets("cursor", "", "Skill")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(home, ".cursor", "skills")
	if got != want {
		t.Errorf("Targets(cursor, \"\", Skill) = %q, want %q", got, want)
	}
}

func TestTargets_ClaudeEmptyProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err := Targets("claude", "", "Skill")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(home, ".claude", "skills")
	if got != want {
		t.Errorf("Targets(claude, \"\", Skill) = %q, want %q", got, want)
	}
}

func TestTargets_CursorWithProject(t *testing.T) {
	proj := t.TempDir()
	got, err := Targets("cursor", proj, "Skill")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(proj, ".cursor", "skills")
	if got != want {
		t.Errorf("Targets(cursor, proj, Skill) = %q, want %q", got, want)
	}
}

func TestTargets_ClaudeWithProject(t *testing.T) {
	proj := t.TempDir()
	got, err := Targets("claude", proj, "Skill")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(proj, ".claude", "skills")
	if got != want {
		t.Errorf("Targets(claude, proj, Skill) = %q, want %q", got, want)
	}
}

func TestTargets_PromptKind_ReturnsPromptsDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err := Targets("claude", "", "Prompt")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(home, ".claude", "prompts")
	if got != want {
		t.Errorf("Targets(claude, \"\", Prompt) = %q, want %q", got, want)
	}
}

func TestTargets_PromptKind_CursorWithProject(t *testing.T) {
	proj := t.TempDir()
	got, err := Targets("cursor", proj, "Prompt")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(proj, ".cursor", "prompts")
	if got != want {
		t.Errorf("Targets(cursor, proj, Prompt) = %q, want %q", got, want)
	}
}

func TestTargets_EmptyKind_ReturnsError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	_, err := Targets("claude", "", "")
	if err == nil {
		t.Fatal("Targets(claude, \"\", \"\") want error for empty kind")
	}
}

func TestTargets_InvalidTarget(t *testing.T) {
	_, err := Targets("all", "", "Skill")
	if err == nil {
		t.Error("Targets(all) want error")
	}
	_, err = Targets("", "", "Skill")
	if err == nil {
		t.Error("Targets(empty) want error")
	}
}

func TestTargets_WorkflowClaudeEmptyProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err := Targets("claude", "", "Workflow")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(home, ".claude", "workflows")
	if got != want {
		t.Errorf("Targets(claude, \"\", Workflow) = %q, want %q", got, want)
	}
}

func TestTargets_WorkflowClaudeWithProject(t *testing.T) {
	proj := t.TempDir()
	got, err := Targets("claude", proj, "Workflow")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(proj, ".claude", "workflows")
	if got != want {
		t.Errorf("Targets(claude, proj, Workflow) = %q, want %q", got, want)
	}
}

func TestTargets_CodexEmptyProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err := Targets("codex", "", "Skill")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(home, ".codex", "skills")
	if got != want {
		t.Errorf("Targets(codex, \"\", Skill) = %q, want %q", got, want)
	}
}

func TestTargets_CodexWithProject(t *testing.T) {
	proj := t.TempDir()
	got, err := Targets("codex", proj, "Skill")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(proj, ".codex", "skills")
	if got != want {
		t.Errorf("Targets(codex, proj, Skill) = %q, want %q", got, want)
	}
}

func TestTargets_CodexPromptEmptyProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err := Targets("codex", "", "Prompt")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(home, ".codex", "prompts")
	if got != want {
		t.Errorf("Targets(codex, \"\", Prompt) = %q, want %q", got, want)
	}
}

func TestTargets_CodexPromptWithProject(t *testing.T) {
	proj := t.TempDir()
	got, err := Targets("codex", proj, "Prompt")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	want := filepath.Join(proj, ".codex", "prompts")
	if got != want {
		t.Errorf("Targets(codex, proj, Prompt) = %q, want %q", got, want)
	}
}

func TestTargets_WorkflowCodexRejected(t *testing.T) {
	_, err := Targets("codex", "", "Workflow")
	if err == nil {
		t.Fatal("Targets(codex, \"\", Workflow) want error, got nil")
	}
	if !strings.Contains(err.Error(), "claude") {
		t.Errorf("error should mention claude, got %q", err.Error())
	}
}

func TestTargets_WorkflowCursorRejected(t *testing.T) {
	_, err := Targets("cursor", "", "Workflow")
	if err == nil {
		t.Fatal("Targets(cursor, \"\", Workflow) want error, got nil")
	}
	if !strings.Contains(err.Error(), "claude") {
		t.Errorf("error should mention claude, got %q", err.Error())
	}
}

func TestTargets_UnsupportedKindRejected(t *testing.T) {
	_, err := Targets("claude", "", "Unknown")
	if err == nil {
		t.Fatal("Targets(claude, \"\", Unknown) want error, got nil")
	}
}

func TestTargets_MemoryKindRejected(t *testing.T) {
	_, err := Targets("claude", "", "Memory")
	if err == nil {
		t.Fatal("Targets(claude, \"\", Memory) want error, got nil")
	}
}

func TestInstallToTarget_CreatesCopy(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("# x"), 0o600); err != nil {
		t.Fatal(err)
	}
	targetDir := t.TempDir()
	err := InstallToTarget(cacheDir, targetDir, "my-skill")
	if err != nil {
		t.Fatalf("InstallToTarget: %v", err)
	}
	dest := filepath.Join(targetDir, "my-skill")
	if _, err := os.Stat(filepath.Join(dest, "artifact.json")); err != nil {
		t.Errorf("artifact.json not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not copied: %v", err)
	}
	destInfo, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if perm := destInfo.Mode().Perm(); perm != 0o755 {
		t.Errorf("installed dir mode = %o, want 755", perm)
	}
}

func TestInstallToTarget_OverwritesExisting(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "artifact.json"), []byte(`{"version":"2.0.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	targetDir := t.TempDir()
	existing := filepath.Join(targetDir, "my-skill")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existing, "old"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := InstallToTarget(cacheDir, targetDir, "my-skill")
	if err != nil {
		t.Fatalf("InstallToTarget: %v", err)
	}
	if _, err := os.Stat(filepath.Join(targetDir, "my-skill", "old")); err == nil {
		t.Error("old file should be gone after overwrite")
	}
	if _, err := os.Stat(filepath.Join(targetDir, "my-skill", "artifact.json")); err != nil {
		t.Errorf("artifact.json not present: %v", err)
	}
}

func TestInstallToTarget_RejectsSymlink(t *testing.T) {
	cacheDir := t.TempDir()
	outsideDir := t.TempDir()
	secretPath := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("# x"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(cacheDir, "leak.txt")
	if err := os.Symlink(secretPath, linkPath); err != nil {
		t.Fatal(err)
	}

	targetDir := t.TempDir()
	err := InstallToTarget(cacheDir, targetDir, "my-skill")
	if err == nil {
		t.Fatal("InstallToTarget with symlink in cache want error, got nil")
	}
	if !strings.Contains(err.Error(), "leak.txt") {
		t.Errorf("error should name the offending path, got %q", err.Error())
	}
	data, readErr := os.ReadFile(filepath.Join(targetDir, "my-skill", "leak.txt"))
	if readErr == nil {
		t.Fatalf("symlink target contents must not be copied; got %q", string(data))
	}
}

func TestInstallToTarget_RejectsNestedSymlink(t *testing.T) {
	cacheDir := t.TempDir()
	subDir := filepath.Join(cacheDir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()
	secretPath := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(subDir, "leak.txt")); err != nil {
		t.Fatal(err)
	}

	targetDir := t.TempDir()
	err := InstallToTarget(cacheDir, targetDir, "my-skill")
	if err == nil {
		t.Fatal("InstallToTarget with nested symlink want error, got nil")
	}
	if _, statErr := os.Lstat(filepath.Join(targetDir, "my-skill", "sub", "leak.txt")); statErr == nil {
		t.Error("symlink target contents must not land in install dir")
	}
}

func TestInstallToTarget_RejectsFIFO(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("# x"), 0o600); err != nil {
		t.Fatal(err)
	}
	fifoPath := filepath.Join(cacheDir, "pipe")
	if err := testsys.Mkfifo(fifoPath); err != nil {
		t.Skipf("cannot create FIFO: %v", err)
	}

	targetDir := t.TempDir()
	done := make(chan error, 1)
	go func() { done <- InstallToTarget(cacheDir, targetDir, "my-skill") }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("InstallToTarget with FIFO in cache want error, got nil")
		}
		if !strings.Contains(err.Error(), "pipe") {
			t.Errorf("error should name the offending path, got %q", err.Error())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("InstallToTarget hung on FIFO; copyDir must reject non-regular files")
	}
}

func TestRemoveFromTarget_RemovesDir(t *testing.T) {
	targetDir := t.TempDir()
	skillDir := filepath.Join(targetDir, "my-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	err := RemoveFromTarget(targetDir, "my-skill")
	if err != nil {
		t.Fatalf("RemoveFromTarget: %v", err)
	}
	if _, err := os.Stat(skillDir); !os.IsNotExist(err) {
		t.Errorf("skill dir should be removed: %v", err)
	}
}

func TestRemoveFromTarget_NoOpWhenMissing(t *testing.T) {
	targetDir := t.TempDir()
	err := RemoveFromTarget(targetDir, "nonexistent")
	if err != nil {
		t.Fatalf("RemoveFromTarget(missing): %v", err)
	}
}

func TestRemoveFromTarget_ErrorWhenNotDir(t *testing.T) {
	targetDir := t.TempDir()
	filePath := filepath.Join(targetDir, "file-skill")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := RemoveFromTarget(targetDir, "file-skill")
	if err == nil {
		t.Error("RemoveFromTarget(file) want error")
	}
}

func TestCreateWorkflowSymlink_CreatesRelativeSymlink(t *testing.T) {
	targetDir := t.TempDir()
	wfDir := filepath.Join(targetDir, "my-workflow")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "run.js"), []byte("// script"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CreateWorkflowSymlink(targetDir, "my-workflow", "run.js"); err != nil {
		t.Fatalf("CreateWorkflowSymlink: %v", err)
	}

	linkPath := filepath.Join(targetDir, "my-workflow.js")
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("Readlink: %v", err)
	}
	want := filepath.Join("my-workflow", "run.js")
	if target != want {
		t.Errorf("symlink target = %q, want %q", target, want)
	}
	if _, err := os.Stat(linkPath); err != nil {
		t.Errorf("symlink does not resolve: %v", err)
	}
}

func TestCreateWorkflowSymlink_OverwritesExistingSymlink(t *testing.T) {
	targetDir := t.TempDir()
	wfDir := filepath.Join(targetDir, "my-workflow")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "v1.js"), []byte("// v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "v2.js"), []byte("// v2"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CreateWorkflowSymlink(targetDir, "my-workflow", "v1.js"); err != nil {
		t.Fatalf("first CreateWorkflowSymlink: %v", err)
	}
	if err := CreateWorkflowSymlink(targetDir, "my-workflow", "v2.js"); err != nil {
		t.Fatalf("second CreateWorkflowSymlink: %v", err)
	}

	target, err := os.Readlink(filepath.Join(targetDir, "my-workflow.js"))
	if err != nil {
		t.Fatalf("Readlink: %v", err)
	}
	want := filepath.Join("my-workflow", "v2.js")
	if target != want {
		t.Errorf("symlink target = %q, want %q", target, want)
	}
}

func TestCreateWorkflowSymlink_ErrorsOnRegularFile(t *testing.T) {
	targetDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(targetDir, "my-workflow.js"), []byte("// user file"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := CreateWorkflowSymlink(targetDir, "my-workflow", "run.js")
	if err == nil {
		t.Fatal("want error when regular file blocks symlink path, got nil")
	}
}

func TestCreateWorkflowSymlink_ErrorsOnExistingDirectory(t *testing.T) {
	targetDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(targetDir, "my-workflow.js"), 0o755); err != nil {
		t.Fatal(err)
	}

	err := CreateWorkflowSymlink(targetDir, "my-workflow", "run.js")
	if err == nil {
		t.Fatal("want error when directory blocks symlink path, got nil")
	}
}

func TestRemoveWorkflowSymlink_RemovesSymlink(t *testing.T) {
	targetDir := t.TempDir()
	linkPath := filepath.Join(targetDir, "my-workflow.js")
	if err := os.Symlink(filepath.Join("my-workflow", "run.js"), linkPath); err != nil {
		t.Fatal(err)
	}

	if err := RemoveWorkflowSymlink(targetDir, "my-workflow"); err != nil {
		t.Fatalf("RemoveWorkflowSymlink: %v", err)
	}
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Error("symlink should be removed")
	}
}

func TestRemoveWorkflowSymlink_NoOpWhenMissing(t *testing.T) {
	targetDir := t.TempDir()
	if err := RemoveWorkflowSymlink(targetDir, "nonexistent"); err != nil {
		t.Fatalf("RemoveWorkflowSymlink(missing): %v", err)
	}
}

func TestRemoveWorkflowSymlink_SkipsRegularFile(t *testing.T) {
	targetDir := t.TempDir()
	filePath := filepath.Join(targetDir, "my-workflow.js")
	if err := os.WriteFile(filePath, []byte("// user file"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := RemoveWorkflowSymlink(targetDir, "my-workflow"); err != nil {
		t.Fatalf("RemoveWorkflowSymlink(regular file): %v", err)
	}
	if _, err := os.Stat(filePath); err != nil {
		t.Error("regular file should not be removed")
	}
}

func TestCreateWorkflowSymlink_EntrypointInSubdirectory(t *testing.T) {
	targetDir := t.TempDir()
	wfDir := filepath.Join(targetDir, "my-wf")
	if err := os.MkdirAll(filepath.Join(wfDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "src", "main.js"), []byte("// script"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CreateWorkflowSymlink(targetDir, "my-wf", "src/main.js"); err != nil {
		t.Fatalf("CreateWorkflowSymlink with subdir entrypoint: %v", err)
	}

	linkPath := filepath.Join(targetDir, "my-wf.js")
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("Readlink: %v", err)
	}
	want := filepath.Join("my-wf", "src", "main.js")
	if target != want {
		t.Errorf("symlink target = %q, want %q", target, want)
	}
	if _, err := os.Stat(linkPath); err != nil {
		t.Errorf("symlink does not resolve: %v", err)
	}
}

func TestCreateWorkflowSymlink_CreatesParentDirectoryIfMissing(t *testing.T) {
	home := t.TempDir()
	workflowsDir := filepath.Join(home, ".claude", "workflows")

	if err := CreateWorkflowSymlink(workflowsDir, "my-workflow", "run.js"); err != nil {
		t.Fatalf("CreateWorkflowSymlink should create parent dir, got: %v", err)
	}

	linkPath := filepath.Join(workflowsDir, "my-workflow.js")
	if _, err := os.Lstat(linkPath); err != nil {
		t.Fatalf("symlink not created: %v", err)
	}
}

// A failed install must leave a previously installed artifact intact and no
// staging directory behind.
func TestInstallToTarget_FailurePreservesExistingInstall(t *testing.T) {
	targetDir := t.TempDir()
	dest := filepath.Join(targetDir, "my-skill")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "SKILL.md"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretPath := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secretPath, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(cacheDir, "leak.txt")); err != nil {
		t.Fatal(err)
	}

	if err := InstallToTarget(cacheDir, targetDir, "my-skill"); err == nil {
		t.Fatal("InstallToTarget want error for symlink in cache, got nil")
	}
	data, err := os.ReadFile(filepath.Join(dest, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "old" {
		t.Errorf("existing install was destroyed by failed install; SKILL.md = %q", data)
	}
	entries, err := os.ReadDir(targetDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "my-skill" {
			t.Errorf("leftover staging dir %q after failed install", e.Name())
		}
	}
}

// The staging directory must not collide with a legitimately installed
// artifact named "<name>.staging".
func TestInstallToTarget_StagingDoesNotClobberSibling(t *testing.T) {
	targetDir := t.TempDir()
	sibling := filepath.Join(targetDir, "my-skill.staging")
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sibling, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "SKILL.md"), []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InstallToTarget(cacheDir, targetDir, "my-skill"); err != nil {
		t.Fatalf("InstallToTarget: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(sibling, "keep.txt"))
	if err != nil {
		t.Fatalf("sibling artifact my-skill.staging was clobbered: %v", err)
	}
	if string(data) != "keep" {
		t.Errorf("sibling content = %q, want %q", data, "keep")
	}
}
