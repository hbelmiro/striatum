package artifact

import (
	"strings"
	"testing"
)

func TestSynthesizeManifest_InfersSkillFromSkillMD(t *testing.T) {
	m, err := SynthesizeManifest("", "my-skill", "1.0.0", "", []string{"SKILL.md", "helper.py"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m.Kind != "Skill" {
		t.Errorf("kind = %q, want Skill", m.Kind)
	}
	if m.Spec.Entrypoint != "SKILL.md" {
		t.Errorf("entrypoint = %q, want SKILL.md", m.Spec.Entrypoint)
	}
}

func TestSynthesizeManifest_ExplicitKindWins(t *testing.T) {
	m, err := SynthesizeManifest("Prompt", "p", "1.0.0", "PROMPT.md", []string{"PROMPT.md", "SKILL.md"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m.Kind != "Prompt" {
		t.Errorf("kind = %q, want Prompt", m.Kind)
	}
	if m.Spec.Entrypoint != "PROMPT.md" {
		t.Errorf("entrypoint = %q, want PROMPT.md (explicit)", m.Spec.Entrypoint)
	}
}

func TestSynthesizeManifest_NoKindNoInference(t *testing.T) {
	_, err := SynthesizeManifest("", "x", "1.0.0", "", []string{"notes.md"})
	if err == nil || !strings.Contains(err.Error(), "kind is required") {
		t.Errorf("want kind is required error, got: %v", err)
	}
}

func TestSynthesizeManifest_ExplicitEntrypointMissingFromFiles(t *testing.T) {
	_, err := SynthesizeManifest("Skill", "x", "1.0.0", "MISSING.md", []string{"SKILL.md"})
	if err == nil || !strings.Contains(err.Error(), `entrypoint "MISSING.md" not found`) {
		t.Errorf("want entrypoint not found error, got: %v", err)
	}
}

func TestSynthesizeManifest_SkillWithoutEntrypoint(t *testing.T) {
	_, err := SynthesizeManifest("Skill", "x", "1.0.0", "", []string{"notes.md"})
	if err == nil || !strings.Contains(err.Error(), "entrypoint is required") {
		t.Errorf("want entrypoint required error, got: %v", err)
	}
}

func TestSynthesizeManifest_DoubleDotInsideNameAllowed(t *testing.T) {
	// ".." as a whole component is the traversal threat; a basename like
	// "my..skill" is a legal artifact name.
	m, err := SynthesizeManifest("Skill", "my..skill", "1.0.0", "SKILL.md", []string{"SKILL.md"})
	if err != nil {
		t.Fatalf("name my..skill should be accepted: %v", err)
	}
	if m.Metadata.Name != "my..skill" {
		t.Errorf("name = %q, want my..skill", m.Metadata.Name)
	}
}

func TestSynthesizeManifest_UnsupportedKind(t *testing.T) {
	_, err := SynthesizeManifest("Bogus", "x", "1.0.0", "SKILL.md", []string{"SKILL.md"})
	if err == nil || !strings.Contains(err.Error(), "unsupported kind") {
		t.Errorf("want unsupported kind error, got: %v", err)
	}
}

func TestSynthesizeManifest_UnsafeNameOrVersion(t *testing.T) {
	cases := []struct {
		name, version string
	}{
		{"", "1.0.0"},
		{".", "1.0.0"},
		{"a/b", "1.0.0"},
		{"..", "1.0.0"},
		{"x", ""},
		{"x", "a/b"},
		{"x", ".."},
		{" x ", "1.0.0"}, // trims to "x", valid
	}
	for _, c := range cases {
		m, err := SynthesizeManifest("Skill", c.name, c.version, "SKILL.md", []string{"SKILL.md"})
		trimmedName := strings.TrimSpace(c.name)
		trimmedVersion := strings.TrimSpace(c.version)
		if trimmedName == "x" && trimmedVersion == "1.0.0" {
			if err != nil {
				t.Errorf("name=%q version=%q: unexpected error: %v", c.name, c.version, err)
			} else if m.Metadata.Name != "x" {
				t.Errorf("name should be trimmed to x, got %q", m.Metadata.Name)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "unsafe artifact name or version") {
			t.Errorf("name=%q version=%q: want unsafe error, got: %v", c.name, c.version, err)
		}
	}
}
