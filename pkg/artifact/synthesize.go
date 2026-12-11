package artifact

import (
	"fmt"
	"slices"
	"strings"
)

// SynthesizeManifest builds a manifest for an artifact directory that has no
// artifact.json. Kind is inferred from a SKILL.md file (the agent-skills
// convention) when blank; entrypoint defaults to SKILL.md for Skill kind.
// Explicit kind and entrypoint arguments always win over inference.
func SynthesizeManifest(kind, name, version, entrypoint string, files []string) (*Manifest, error) {
	if kind == "" {
		if slices.Contains(files, "SKILL.md") {
			kind = "Skill"
		} else {
			return nil, fmt.Errorf("kind is required when no artifact.json is present and cannot be inferred (pass --kind or use a path containing SKILL.md)")
		}
	}
	if !IsSupportedKind(kind) {
		return nil, fmt.Errorf("unsupported kind %q; supported: %s", kind, SupportedKindsList())
	}
	if entrypoint == "" && kind == "Skill" && slices.Contains(files, "SKILL.md") {
		entrypoint = "SKILL.md"
	}
	if entrypoint == "" {
		return nil, fmt.Errorf("entrypoint is required when no artifact.json is present and cannot be inferred")
	}
	if !slices.Contains(files, entrypoint) {
		return nil, fmt.Errorf("entrypoint %q not found among files", entrypoint)
	}

	name, version = strings.TrimSpace(name), strings.TrimSpace(version)
	if name == "" || version == "" ||
		name == "." || version == "." ||
		name == ".." || version == ".." ||
		strings.ContainsAny(name, "/\\") || strings.ContainsAny(version, "/\\") {
		return nil, fmt.Errorf("unsafe artifact name or version %q / %q: must be set, must not equal '.' or '..', and must not contain path separators", name, version)
	}

	return &Manifest{
		APIVersion: SupportedAPIVersion,
		Kind:       kind,
		Metadata:   Metadata{Name: name, Version: version},
		Spec:       Spec{Entrypoint: entrypoint, Files: files},
	}, nil
}
