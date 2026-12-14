package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/hbelmiro/striatum/pkg/artifact"
)

// --- Interface conformance ---

var (
	_ Locator = (*artifact.OCIDependency)(nil)
	_ Locator = (*artifact.GitDependency)(nil)
	_ Locator = (*OCILayoutLocator)(nil)

	_ Registry   = (*Router)(nil)
	_ OCIBackend = (*OCIRemoteBackend)(nil)
)

// --- OCILayoutLocator ---

func TestOCILayoutLocator_Source(t *testing.T) {
	l := &OCILayoutLocator{LayoutPath: "./build", Tag: "my-skill:1.0.0"}
	if got := l.Source(); got != "oci-layout" {
		t.Errorf("Source() = %q, want %q", got, "oci-layout")
	}
}

func TestOCILayoutLocator_CanonicalRef(t *testing.T) {
	l := &OCILayoutLocator{LayoutPath: "./build", Tag: "1.0.0"}
	want := "oci:./build:1.0.0"
	if got := l.CanonicalRef(); got != want {
		t.Errorf("CanonicalRef() = %q, want %q", got, want)
	}
}

// --- ParseReference ---

func TestParseReference_RemoteOCI(t *testing.T) {
	tests := []struct {
		name     string
		ref      string
		wantHost string
		wantRepo string
		wantTag  string
	}{
		{"basic", "localhost:5000/skills/my-skill:1.0.0", "localhost:5000", "skills/my-skill", "1.0.0"},
		{"quay", "quay.io/org/skill:v2.1.0", "quay.io", "org/skill", "v2.1.0"},
		{"deep path", "reg.io/a/b/c:latest", "reg.io", "a/b/c", "latest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loc, err := ParseReference(tt.ref)
			if err != nil {
				t.Fatalf("ParseReference(%q) err = %v", tt.ref, err)
			}
			dep, ok := loc.(*artifact.OCIDependency)
			if !ok {
				t.Fatalf("type = %T, want *artifact.OCIDependency", loc)
			}
			if dep.RegistryHost != tt.wantHost {
				t.Errorf("RegistryHost = %q, want %q", dep.RegistryHost, tt.wantHost)
			}
			if dep.Repository != tt.wantRepo {
				t.Errorf("Repository = %q, want %q", dep.Repository, tt.wantRepo)
			}
			if dep.Tag != tt.wantTag {
				t.Errorf("Tag = %q, want %q", dep.Tag, tt.wantTag)
			}
		})
	}
}

func TestParseReference_OCILayout(t *testing.T) {
	tests := []struct {
		name     string
		ref      string
		wantPath string
		wantTag  string
	}{
		{"basic", "oci:./build:1.0.0", "./build", "1.0.0"},
		{"absolute", "oci:/tmp/layout:latest", "/tmp/layout", "latest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loc, err := ParseReference(tt.ref)
			if err != nil {
				t.Fatalf("ParseReference(%q) err = %v", tt.ref, err)
			}
			layout, ok := loc.(*OCILayoutLocator)
			if !ok {
				t.Fatalf("type = %T, want *OCILayoutLocator", loc)
			}
			if layout.LayoutPath != tt.wantPath {
				t.Errorf("LayoutPath = %q, want %q", layout.LayoutPath, tt.wantPath)
			}
			if layout.Tag != tt.wantTag {
				t.Errorf("Tag = %q, want %q", layout.Tag, tt.wantTag)
			}
		})
	}
}

func TestParseReference_Git(t *testing.T) {
	tests := []struct {
		name     string
		ref      string
		wantURL  string
		wantRef  string
		wantPath string
	}{
		{
			name:    "https",
			ref:     "git:https://github.com/org/repo.git@v1.0.0",
			wantURL: "https://github.com/org/repo.git", wantRef: "v1.0.0",
		},
		{
			name:    "ssh",
			ref:     "git:git@github.com:org/repo.git@v2.0.0",
			wantURL: "git@github.com:org/repo.git", wantRef: "v2.0.0",
		},
		{
			name:    "with path",
			ref:     "git:https://github.com/org/mono.git@main#packages/skill",
			wantURL: "https://github.com/org/mono.git", wantRef: "main",
			wantPath: "packages/skill",
		},
		{
			name:    "commit sha",
			ref:     "git:https://github.com/org/repo.git@abc123def",
			wantURL: "https://github.com/org/repo.git", wantRef: "abc123def",
		},
		{
			name:    "trims whitespace from segments",
			ref:     "git: https://github.com/org/repo.git @ main # sub ",
			wantURL: "https://github.com/org/repo.git", wantRef: "main",
			wantPath: "sub",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loc, err := ParseReference(tt.ref)
			if err != nil {
				t.Fatalf("ParseReference(%q) err = %v", tt.ref, err)
			}
			dep, ok := loc.(*artifact.GitDependency)
			if !ok {
				t.Fatalf("type = %T, want *artifact.GitDependency", loc)
			}
			if dep.URL != tt.wantURL {
				t.Errorf("URL = %q, want %q", dep.URL, tt.wantURL)
			}
			if dep.Ref != tt.wantRef {
				t.Errorf("Ref = %q, want %q", dep.Ref, tt.wantRef)
			}
			if dep.Path != tt.wantPath {
				t.Errorf("Path = %q, want %q", dep.Path, tt.wantPath)
			}
		})
	}
}

func TestParseReference_OCILayout_WindowsDriveLetter(t *testing.T) {
	loc, err := ParseReference(`oci:C:\Users\me\build:1.0.0`)
	if err != nil {
		t.Fatalf("ParseReference() err = %v", err)
	}
	layout, ok := loc.(*OCILayoutLocator)
	if !ok {
		t.Fatalf("type = %T, want *OCILayoutLocator", loc)
	}
	if layout.LayoutPath != `C:\Users\me\build` {
		t.Errorf("LayoutPath = %q, want %q", layout.LayoutPath, `C:\Users\me\build`)
	}
	if layout.Tag != "1.0.0" {
		t.Errorf("Tag = %q, want %q", layout.Tag, "1.0.0")
	}
}

func TestParseReference_Errors(t *testing.T) {
	tests := []struct {
		name   string
		ref    string
		errMsg string
	}{
		{"empty", "", "empty reference"},
		{"whitespace", "  ", "empty reference"},
		{"no tag", "localhost:5000/repo", "missing tag"},
		{"no repo path", "my-skill:1.0.0", "missing repository path"},
		{"git no at", "git:https://example.com/repo.git", "missing @ref"},
		{"git empty url", "git:@v1.0.0", "empty URL"},
		{"git empty ref", "git:https://example.com/repo.git@", "empty ref"},
		{"oci no tag", "oci:./build", "missing tag"},
		{"oci empty path", "oci::tag", "empty path"},
		{"oci empty tag", "oci:./build:", "empty tag"},
		{"empty repo (trailing slash)", "host/:1.0.0", "empty host or repository"},
		{"empty host (leading slash)", "/repo:1.0.0", "empty host or repository"},
		{"oci trailing @ empty digest", "reg.io/skills/a:1.0.0@", "empty digest"},
		{"git trailing ! empty commit", "git:https://example.com/repo.git@main!", "empty commit"},
		{"git trailing ! empty commit with path", "git:https://example.com/repo.git@main#sub!", "empty commit"},
		{"git wrong ! ordering before #", "git:https://example.com/repo.git@main!abc123#sub", "commit delimiter"},
		{"git whitespace-only commit", "git:https://example.com/repo.git@main!   ", "empty commit"},
		{"git whitespace-only commit with path", "git:https://example.com/repo.git@main#sub!   ", "empty commit"},
		{"git empty path after #", "git:https://example.com/repo.git@main#", "empty path"},
		{"git empty path with commit", "git:https://example.com/repo.git@main#!abcdef0123456789abcdef0123456789abcdef01", "empty path"},
		{"oci whitespace-only digest", "reg.io/skills/a:1.0.0@   ", "empty digest"},
		{"git leading space in commit", "git:https://example.com/repo.git@main! abc", "commit"},
		{"oci leading space in digest", "reg.io/skills/a:1.0.0@ sha256:abc", "digest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseReference(tt.ref)
			if err == nil {
				t.Fatalf("ParseReference(%q) err = nil, want error", tt.ref)
			}
			if !strings.Contains(err.Error(), tt.errMsg) {
				t.Errorf("error %q should contain %q", err.Error(), tt.errMsg)
			}
		})
	}
}

func TestCanonicalRef_ParseReference_Roundtrip(t *testing.T) {
	tests := []struct {
		name string
		dep  artifact.Dependency
	}{
		{"OCI without digest", &artifact.OCIDependency{RegistryHost: "reg.io", Repository: "skills/a", Tag: "1.0.0"}},
		{"OCI with digest", &artifact.OCIDependency{RegistryHost: "reg.io", Repository: "skills/a", Tag: "1.0.0", Digest: "sha256:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"}},
		{"Git without commit", &artifact.GitDependency{URL: "https://example.com/r.git", Ref: "v1.0.0"}},
		{"Git with path", &artifact.GitDependency{URL: "https://example.com/r.git", Ref: "v1.0.0", Path: "sub"}},
		{"Git with commit", &artifact.GitDependency{URL: "https://example.com/r.git", Ref: "main", Commit: "abcdef0123456789abcdef0123456789abcdef01"}},
		{"Git with path and commit", &artifact.GitDependency{URL: "https://example.com/r.git", Ref: "v1.0.0", Path: "sub", Commit: "abcdef0123456789abcdef0123456789abcdef01"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			canonical := tt.dep.CanonicalRef()
			parsed, err := ParseReference(canonical)
			if err != nil {
				t.Fatalf("ParseReference(%q) err = %v", canonical, err)
			}
			if parsed.CanonicalRef() != canonical {
				t.Errorf("roundtrip failed: %q -> ParseReference -> %q", canonical, parsed.CanonicalRef())
			}
		})
	}
}

func TestParseReference_RemoteOCI_WithDigest(t *testing.T) {
	ref := "reg.io/skills/a:1.0.0@sha256:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	loc, err := ParseReference(ref)
	if err != nil {
		t.Fatalf("ParseReference(%q) err = %v", ref, err)
	}
	dep, ok := loc.(*artifact.OCIDependency)
	if !ok {
		t.Fatalf("type = %T, want *artifact.OCIDependency", loc)
	}
	if dep.RegistryHost != "reg.io" {
		t.Errorf("RegistryHost = %q, want %q", dep.RegistryHost, "reg.io")
	}
	if dep.Repository != "skills/a" {
		t.Errorf("Repository = %q, want %q", dep.Repository, "skills/a")
	}
	if dep.Tag != "1.0.0" {
		t.Errorf("Tag = %q, want %q", dep.Tag, "1.0.0")
	}
	if dep.Digest != "sha256:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789" {
		t.Errorf("Digest = %q", dep.Digest)
	}
}

func TestParseReference_Git_WithCommit(t *testing.T) {
	tests := []struct {
		name       string
		ref        string
		wantURL    string
		wantRef    string
		wantPath   string
		wantCommit string
	}{
		{
			name:       "with commit no path",
			ref:        "git:https://example.com/repo.git@main!abcdef0123456789abcdef0123456789abcdef01",
			wantURL:    "https://example.com/repo.git",
			wantRef:    "main",
			wantCommit: "abcdef0123456789abcdef0123456789abcdef01",
		},
		{
			name:       "with commit and path",
			ref:        "git:https://example.com/repo.git@v1.0.0#sub!abcdef0123456789abcdef0123456789abcdef01",
			wantURL:    "https://example.com/repo.git",
			wantRef:    "v1.0.0",
			wantPath:   "sub",
			wantCommit: "abcdef0123456789abcdef0123456789abcdef01",
		},
		{
			name:    "without commit still works",
			ref:     "git:https://example.com/repo.git@main",
			wantURL: "https://example.com/repo.git",
			wantRef: "main",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loc, err := ParseReference(tt.ref)
			if err != nil {
				t.Fatalf("ParseReference(%q) err = %v", tt.ref, err)
			}
			dep, ok := loc.(*artifact.GitDependency)
			if !ok {
				t.Fatalf("type = %T, want *artifact.GitDependency", loc)
			}
			if dep.URL != tt.wantURL {
				t.Errorf("URL = %q, want %q", dep.URL, tt.wantURL)
			}
			if dep.Ref != tt.wantRef {
				t.Errorf("Ref = %q, want %q", dep.Ref, tt.wantRef)
			}
			if dep.Path != tt.wantPath {
				t.Errorf("Path = %q, want %q", dep.Path, tt.wantPath)
			}
			if dep.Commit != tt.wantCommit {
				t.Errorf("Commit = %q, want %q", dep.Commit, tt.wantCommit)
			}
		})
	}
}

// --- Router ---

type mockOCIBackend struct {
	inspectFn func(ctx context.Context, dep *artifact.OCIDependency) (*artifact.Manifest, error)
	pullFn    func(ctx context.Context, dep *artifact.OCIDependency, outputDir string) error
}

func (m *mockOCIBackend) Inspect(ctx context.Context, dep *artifact.OCIDependency) (*artifact.Manifest, error) {
	return m.inspectFn(ctx, dep)
}
func (m *mockOCIBackend) Pull(ctx context.Context, dep *artifact.OCIDependency, outputDir string) error {
	return m.pullFn(ctx, dep, outputDir)
}

type mockGitBackend struct {
	inspectFn       func(ctx context.Context, dep *artifact.GitDependency) (*artifact.Manifest, error)
	pullFn          func(ctx context.Context, dep *artifact.GitDependency, outputDir string) error
	resolveCommitFn func(ctx context.Context, dep *artifact.GitDependency) (string, error)
}

func (m *mockGitBackend) Inspect(ctx context.Context, dep *artifact.GitDependency) (*artifact.Manifest, error) {
	return m.inspectFn(ctx, dep)
}
func (m *mockGitBackend) Pull(ctx context.Context, dep *artifact.GitDependency, outputDir string) error {
	return m.pullFn(ctx, dep, outputDir)
}
func (m *mockGitBackend) ResolveCommit(ctx context.Context, dep *artifact.GitDependency) (string, error) {
	if m.resolveCommitFn == nil {
		panic("mockGitBackend.ResolveCommit called without resolveCommitFn set")
	}
	return m.resolveCommitFn(ctx, dep)
}

type mockOCILayoutBackend struct {
	inspectFn func(ctx context.Context, loc *OCILayoutLocator) (*artifact.Manifest, error)
	pullFn    func(ctx context.Context, loc *OCILayoutLocator, outputDir string) error
}

func (m *mockOCILayoutBackend) Inspect(ctx context.Context, loc *OCILayoutLocator) (*artifact.Manifest, error) {
	return m.inspectFn(ctx, loc)
}
func (m *mockOCILayoutBackend) Pull(ctx context.Context, loc *OCILayoutLocator, outputDir string) error {
	return m.pullFn(ctx, loc, outputDir)
}

func TestRouter_Inspect_OCI(t *testing.T) {
	want := &artifact.Manifest{Metadata: artifact.Metadata{Name: "oci-skill"}}
	r := &Router{OCI: &mockOCIBackend{
		inspectFn: func(_ context.Context, dep *artifact.OCIDependency) (*artifact.Manifest, error) {
			if dep.RegistryHost != "reg" || dep.Repository != "repo" || dep.Tag != "v1" {
				t.Errorf("dep = %+v", dep)
			}
			return want, nil
		},
	}}
	got, err := r.Inspect(context.Background(), &artifact.OCIDependency{RegistryHost: "reg", Repository: "repo", Tag: "v1"})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got.Metadata.Name != want.Metadata.Name {
		t.Errorf("got name = %q", got.Metadata.Name)
	}
}

func TestRouter_Inspect_Git(t *testing.T) {
	want := &artifact.Manifest{Metadata: artifact.Metadata{Name: "git-skill"}}
	r := &Router{Git: &mockGitBackend{
		inspectFn: func(_ context.Context, dep *artifact.GitDependency) (*artifact.Manifest, error) {
			if dep.URL != "https://example.com/r.git" || dep.Ref != "v1" {
				t.Errorf("dep = %+v", dep)
			}
			return want, nil
		},
	}}
	got, err := r.Inspect(context.Background(), &artifact.GitDependency{URL: "https://example.com/r.git", Ref: "v1"})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got.Metadata.Name != want.Metadata.Name {
		t.Errorf("got name = %q", got.Metadata.Name)
	}
}

func TestRouter_Inspect_OCILayout(t *testing.T) {
	want := &artifact.Manifest{Metadata: artifact.Metadata{Name: "layout-skill"}}
	r := &Router{OCILayout: &mockOCILayoutBackend{
		inspectFn: func(_ context.Context, loc *OCILayoutLocator) (*artifact.Manifest, error) {
			if loc.LayoutPath != "./build" || loc.Tag != "1.0.0" {
				t.Errorf("loc = %+v", loc)
			}
			return want, nil
		},
	}}
	got, err := r.Inspect(context.Background(), &OCILayoutLocator{LayoutPath: "./build", Tag: "1.0.0"})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got.Metadata.Name != want.Metadata.Name {
		t.Errorf("got name = %q", got.Metadata.Name)
	}
}

func TestRouter_Inspect_NilBackend(t *testing.T) {
	r := &Router{}
	_, err := r.Inspect(context.Background(), &artifact.OCIDependency{RegistryHost: "reg", Repository: "repo", Tag: "v1"})
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("err = %v, want 'not configured'", err)
	}
}

type unsupportedLocator struct{}

func (u *unsupportedLocator) Source() string       { return "zip" }
func (u *unsupportedLocator) CanonicalRef() string { return "zip://a" }

func TestRouter_Inspect_UnsupportedLocator(t *testing.T) {
	r := &Router{}
	_, err := r.Inspect(context.Background(), &unsupportedLocator{})
	if err == nil || !strings.Contains(err.Error(), "unsupported locator") {
		t.Errorf("err = %v, want 'unsupported locator'", err)
	}
}

func TestRouter_Pull_OCI(t *testing.T) {
	var gotDir string
	r := &Router{OCI: &mockOCIBackend{
		pullFn: func(_ context.Context, dep *artifact.OCIDependency, outputDir string) error {
			gotDir = outputDir
			return nil
		},
	}}
	err := r.Pull(context.Background(), &artifact.OCIDependency{RegistryHost: "reg", Repository: "repo", Tag: "v1"}, "/tmp/out")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if gotDir != "/tmp/out" {
		t.Errorf("outputDir = %q, want /tmp/out", gotDir)
	}
}

func TestRouter_Pull_Git(t *testing.T) {
	called := false
	r := &Router{Git: &mockGitBackend{
		pullFn: func(_ context.Context, dep *artifact.GitDependency, _ string) error {
			called = true
			return nil
		},
	}}
	err := r.Pull(context.Background(), &artifact.GitDependency{URL: "u", Ref: "r"}, "/out")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if !called {
		t.Error("Git backend was not called")
	}
}

func TestRouter_Pull_OCILayout(t *testing.T) {
	var gotDir string
	r := &Router{OCILayout: &mockOCILayoutBackend{
		pullFn: func(_ context.Context, loc *OCILayoutLocator, outputDir string) error {
			gotDir = outputDir
			if loc.LayoutPath != "./build" || loc.Tag != "1.0.0" {
				t.Errorf("loc = %+v", loc)
			}
			return nil
		},
	}}
	err := r.Pull(context.Background(), &OCILayoutLocator{LayoutPath: "./build", Tag: "1.0.0"}, "/tmp/out")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if gotDir != "/tmp/out" {
		t.Errorf("outputDir = %q, want /tmp/out", gotDir)
	}
}

func TestRouter_Inspect_NilGitBackend(t *testing.T) {
	r := &Router{}
	_, err := r.Inspect(context.Background(), &artifact.GitDependency{URL: "u", Ref: "r"})
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("err = %v, want 'not configured'", err)
	}
}

func TestRouter_Inspect_NilOCILayoutBackend(t *testing.T) {
	r := &Router{}
	_, err := r.Inspect(context.Background(), &OCILayoutLocator{LayoutPath: "p", Tag: "t"})
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("err = %v, want 'not configured'", err)
	}
}

func TestRouter_Pull_NilOCIBackend(t *testing.T) {
	r := &Router{}
	err := r.Pull(context.Background(), &artifact.OCIDependency{RegistryHost: "r", Repository: "p", Tag: "t"}, "/out")
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("err = %v, want 'not configured'", err)
	}
}

func TestRouter_Pull_NilGitBackend(t *testing.T) {
	r := &Router{}
	err := r.Pull(context.Background(), &artifact.GitDependency{URL: "u", Ref: "r"}, "/out")
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("err = %v, want 'not configured'", err)
	}
}

func TestRouter_Pull_NilOCILayoutBackend(t *testing.T) {
	r := &Router{}
	err := r.Pull(context.Background(), &OCILayoutLocator{LayoutPath: "p", Tag: "t"}, "/out")
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("err = %v, want 'not configured'", err)
	}
}

func TestRouter_Pull_UnsupportedLocator(t *testing.T) {
	r := &Router{}
	err := r.Pull(context.Background(), &unsupportedLocator{}, "/out")
	if err == nil || !strings.Contains(err.Error(), "unsupported locator") {
		t.Errorf("err = %v, want 'unsupported locator'", err)
	}
}

func TestCanonicalRef_GitKind_Roundtrip(t *testing.T) {
	tests := []struct {
		name string
		dep  *artifact.GitDependency
		want string
	}{
		{"kind only", &artifact.GitDependency{URL: "https://example.com/r.git", Ref: "main", Kind: "Skill"}, "git:https://example.com/r.git@main?kind=Skill"},
		{"kind with path", &artifact.GitDependency{URL: "https://example.com/r.git", Ref: "main", Path: "sub", Kind: "Prompt"}, "git:https://example.com/r.git@main#sub?kind=Prompt"},
		{"kind with path and commit", &artifact.GitDependency{URL: "https://example.com/r.git", Ref: "main", Path: "sub", Commit: "abcdef0123456789abcdef0123456789abcdef01", Kind: "Workflow"}, "git:https://example.com/r.git@main#sub!abcdef0123456789abcdef0123456789abcdef01?kind=Workflow"},
		{"no kind unchanged", &artifact.GitDependency{URL: "https://example.com/r.git", Ref: "main"}, "git:https://example.com/r.git@main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			canonical := tt.dep.CanonicalRef()
			if canonical != tt.want {
				t.Fatalf("CanonicalRef() = %q, want %q", canonical, tt.want)
			}
			parsed, err := ParseReference(canonical)
			if err != nil {
				t.Fatalf("ParseReference(%q) err = %v", canonical, err)
			}
			gitDep, ok := parsed.(*artifact.GitDependency)
			if !ok {
				t.Fatalf("type = %T, want *artifact.GitDependency", parsed)
			}
			if gitDep.Kind != tt.dep.Kind {
				t.Errorf("Kind = %q, want %q", gitDep.Kind, tt.dep.Kind)
			}
			if parsed.CanonicalRef() != canonical {
				t.Errorf("roundtrip failed: %q -> ParseReference -> %q", canonical, parsed.CanonicalRef())
			}
		})
	}
}

func TestParseReference_GitKind(t *testing.T) {
	ref := "git:https://example.com/r.git@main#sub?kind=Prompt"
	loc, err := ParseReference(ref)
	if err != nil {
		t.Fatalf("ParseReference(%q) err = %v", ref, err)
	}
	dep, ok := loc.(*artifact.GitDependency)
	if !ok {
		t.Fatalf("type = %T, want *artifact.GitDependency", loc)
	}
	if dep.Kind != "Prompt" {
		t.Errorf("Kind = %q, want Prompt", dep.Kind)
	}
	if dep.Path != "sub" {
		t.Errorf("Path = %q, want sub", dep.Path)
	}
	if dep.Ref != "main" {
		t.Errorf("Ref = %q, want main", dep.Ref)
	}
}

func TestParseReference_GitKind_Errors(t *testing.T) {
	tests := []struct {
		name string
		ref  string
		want string
	}{
		{"empty kind", "git:https://example.com/r.git@main?kind=", "empty kind"},
		{"kind with slash", "git:https://example.com/r.git@main?kind=Sk/ill", "kind"},
		{"question mark before hash", "git:https://example.com/r.git@main?kind=Skill#sub", "kind"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseReference(tt.ref)
			if err == nil {
				t.Fatalf("ParseReference(%q) should error", tt.ref)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error should mention %q: %v", tt.want, err)
			}
		})
	}
}

func TestNormalizeForgeURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{"tree path", "https://github.com/mattpocock/skills/tree/main/skills/productivity/handoff", "git:https://github.com/mattpocock/skills.git@main#skills/productivity/handoff", true},
		{"blob file", "https://github.com/mattpocock/skills/blob/main/skills/productivity/handoff/SKILL.md", "git:https://github.com/mattpocock/skills.git@main#skills/productivity/handoff", true},
		{"blob file at repo root", "https://github.com/org/repo/blob/main/SKILL.md", "git:https://github.com/org/repo.git@main", true},
		{"tree at repo root", "https://github.com/org/repo/tree/main", "git:https://github.com/org/repo.git@main", true},
		{"http scheme", "http://github.com/org/repo/tree/main/sub", "git:http://github.com/org/repo.git@main#sub", true},
		{"trailing slash", "https://github.com/org/repo/tree/main/sub/", "git:https://github.com/org/repo.git@main#sub", true},
		{"bare repo", "https://github.com/org/repo", "git:https://github.com/org/repo.git@HEAD", true},
		{"bare repo trailing slash", "https://github.com/org/repo/", "git:https://github.com/org/repo.git@HEAD", true},
		{"bare repo with .git suffix", "https://github.com/org/repo.git", "git:https://github.com/org/repo.git@HEAD", true},
		{"tree with .git suffix", "https://github.com/org/repo.git/tree/main/sub", "git:https://github.com/org/repo.git@main#sub", true},
		{"query stripped", "https://github.com/org/repo?tab=readme-ov-file", "git:https://github.com/org/repo.git@HEAD", true},
		{"fragment stripped", "https://github.com/org/repo/tree/main#readme", "git:https://github.com/org/repo.git@main", true},
		{"gitlab tree path", "https://gitlab.com/org/repo/-/tree/main/docs/tools", "git:https://gitlab.com/org/repo.git@main#docs/tools", true},
		{"gitlab tree at repo root", "https://gitlab.com/org/repo/-/tree/main", "git:https://gitlab.com/org/repo.git@main", true},
		{"gitlab blob file", "https://gitlab.com/org/repo/-/blob/main/docs/SKILL.md", "git:https://gitlab.com/org/repo.git@main#docs", true},
		{"gitlab blob at repo root", "https://gitlab.com/org/repo/-/blob/main/SKILL.md", "git:https://gitlab.com/org/repo.git@main", true},
		{"gitlab bare repo", "https://gitlab.com/org/repo", "git:https://gitlab.com/org/repo.git@HEAD", true},
		{"gitlab bare subgroup repo", "https://gitlab.com/group/subgroup/repo", "git:https://gitlab.com/group/subgroup/repo.git@HEAD", true},
		{"gitlab subgroup tree", "https://gitlab.com/group/subgroup/repo/-/tree/main/docs", "git:https://gitlab.com/group/subgroup/repo.git@main#docs", true},
		{"bitbucket bare repo", "https://bitbucket.org/org/repo", "git:https://bitbucket.org/org/repo.git@HEAD", true},
		{"bitbucket src at repo root", "https://bitbucket.org/org/repo/src/main", "git:https://bitbucket.org/org/repo.git@main", true},
		{"bitbucket src path", "https://bitbucket.org/org/repo/src/main/docs/tools", "git:https://bitbucket.org/org/repo.git@main#docs/tools", true},
		{"bitbucket src trailing slash", "https://bitbucket.org/org/repo/src/main/docs/", "git:https://bitbucket.org/org/repo.git@main#docs", true},
		{"not a web url", "git:https://github.com/org/repo.git@main#sub", "", false},
		{"other host", "https://example.com/org/repo", "", false},
		{"github bare with extra segment", "https://github.com/org/repo/extra", "", false},
		{"missing ref", "https://github.com/org/repo/tree/", "", false},
		{"missing path after blob", "https://github.com/org/repo/blob/main", "", false},
		{"gitlab missing path after blob", "https://gitlab.com/org/repo/-/blob/main", "", false},
		{"gitlab tree without ref", "https://gitlab.com/org/repo/-/tree", "", false},
		{"gitlab tree missing ref", "https://gitlab.com/org/repo/-/tree/", "", false},
		{"gitlab verb without namespace rejected", "https://gitlab.com/org/-/tree/repo", "", false},
		{"bitbucket src without ref", "https://bitbucket.org/org/repo/src", "", false},
		// Split so no credential literal appears in the source.
		{"userinfo rejected", "https://user:" + "pass@github.com/org/repo", "", false},
		{"port rejected", "https://github.com:8443/org/repo", "", false},
		{"empty input", "", "", false},
		{"host only", "https://github.com/", "", false},
		{"single segment github", "https://github.com/org", "", false},
		{"single segment gitlab", "https://gitlab.com/org", "", false},
		{"empty org", "https://github.com//repo", "", false},
		{"empty repo", "https://github.com/org/", "", false},
		{"dot segment", "https://github.com/org/../repo", "", false},
		{"percent-encoded reserved char in ref", "https://github.com/org/repo/tree/fix%23bug", "", false},
		{"percent-encoded reserved char in path", "https://github.com/org/repo/tree/main/doc%3Fs", "", false},
		{"percent in org segment", "https://github.com/or%20g/repo", "", false},
		{"at sign in ref", "https://github.com/org/repo/tree/main@evil.com", "", false},
		{"exclamation in ref", "https://github.com/org/repo/tree/fix!bug", "", false},
		{"git scheme rejected", "git://github.com/org/repo", "", false},
		{"uppercase host rejected", "https://GitHub.COM/org/repo", "", false},
		{"ref at 1024 cap passes", "https://github.com/org/repo/tree/" + strings.Repeat("a", 1024), "git:https://github.com/org/repo.git@" + strings.Repeat("a", 1024), true},
		{"ref over cap rejected", "https://github.com/org/repo/tree/" + strings.Repeat("a", 1025), "", false},
		{"ref and path at cap passes", "https://github.com/org/repo/tree/" + strings.Repeat("a", 500) + "/" + strings.Repeat("b", 524), "git:https://github.com/org/repo.git@" + strings.Repeat("a", 500) + "#" + strings.Repeat("b", 524), true},
		{"http gitlab tree", "http://gitlab.com/org/repo/-/tree/main/docs", "git:http://gitlab.com/org/repo.git@main#docs", true},
		{"http bitbucket src", "http://bitbucket.org/org/repo/src/main/docs", "git:http://bitbucket.org/org/repo.git@main#docs", true},
		{"gitlab second -/tree in path", "https://gitlab.com/org/repo/-/tree/main/-/tree/main", "git:https://gitlab.com/org/repo.git@main#-/tree/main", true},
		{"bitbucket src sha ref", "https://bitbucket.org/org/repo/src/abc123def", "git:https://bitbucket.org/org/repo.git@abc123def", true},
		{"sha ref via tree", "https://github.com/org/repo/tree/0c6fc382ceec92e8aed1bf186f818f55fcb56ee8/sub", "git:https://github.com/org/repo.git@0c6fc382ceec92e8aed1bf186f818f55fcb56ee8#sub", true},
		{"HEAD ref via tree", "https://github.com/org/repo/tree/HEAD/sub", "git:https://github.com/org/repo.git@HEAD#sub", true},
		{"repo named tree", "https://github.com/org/tree", "git:https://github.com/org/tree.git@HEAD", true},
		{"repo named tree with tree verb", "https://github.com/org/tree/tree/main", "git:https://github.com/org/tree.git@main", true},
		{"gitlab bare .git", "https://gitlab.com/org/repo.git", "git:https://gitlab.com/org/repo.git@HEAD", true},
		{"bitbucket bare .git", "https://bitbucket.org/org/repo.git", "git:https://bitbucket.org/org/repo.git@HEAD", true},
		{"path with trailing dot segment", "https://github.com/org/repo/tree/main/sub./x", "git:https://github.com/org/repo.git@main#sub./x", true},
		{"gitlab subgroup blob without file", "https://gitlab.com/group/sub/repo/-/blob/main", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := NormalizeForgeURL(tt.in)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if got != tt.want {
				t.Errorf("NormalizeForgeURL(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
