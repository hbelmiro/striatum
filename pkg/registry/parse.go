package registry

import (
	"fmt"
	"strings"

	"github.com/hbelmiro/striatum/pkg/artifact"
)

// ParseReference parses a CLI reference string into a Locator.
//
// Supported formats:
//   - "host/repo/name:tag"              -> *artifact.OCIDependency
//   - "host/repo/name:tag@digest"       -> *artifact.OCIDependency (with digest)
//   - "oci:path:tag"                    -> *OCILayoutLocator
//   - "git:URL@ref"                     -> *artifact.GitDependency
//   - "git:URL@ref#path"               -> *artifact.GitDependency (with sub-path)
//   - "git:URL@ref!commit"             -> *artifact.GitDependency (with commit)
//   - "git:URL@ref#path!commit"        -> *artifact.GitDependency (with sub-path and commit)
//   - "git:URL@ref[#path][!commit]?kind=K" -> *artifact.GitDependency (with kind, e.g. for manifestless repos)
//
// The characters '#', '!', and '?' are reserved delimiters in git references.
// Git refs or sub-paths containing these characters cannot be represented
// in this format.
func ParseReference(ref string) (Locator, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("empty reference")
	}
	if strings.HasPrefix(ref, "git:") {
		return parseGitReference(ref)
	}
	if strings.HasPrefix(ref, "oci:") {
		return parseOCILayoutReference(ref)
	}
	return parseRemoteOCIReference(ref)
}

// NormalizeForgeURL converts a forge web URL (GitHub, GitLab, Bitbucket) to a
// Striatum git reference. Supported shapes:
//   - "https://github.com/<org>/<repo>"                                -> "git:<repo>.git@HEAD"
//   - "https://github.com/<org>/<repo>/tree/<ref>[/<path>]"            -> "git:<repo>.git@<ref>[#<path>]"
//   - "https://github.com/<org>/<repo>/blob/<ref>/<file>"              -> "git:<repo>.git@<ref>[#<dir of file>]"
//   - "https://gitlab.com/<ns...>/<repo>"                              -> "git:<repo>.git@HEAD" (subgroups allowed)
//   - "https://gitlab.com/<ns...>/<repo>/-/tree/<ref>[/<path>]"        -> "git:<repo>.git@<ref>[#<path>]"
//   - "https://gitlab.com/<ns...>/<repo>/-/blob/<ref>/<file>"          -> "git:<repo>.git@<ref>[#<dir of file>]"
//   - "https://bitbucket.org/<org>/<repo>"                             -> "git:<repo>.git@HEAD"
//   - "https://bitbucket.org/<org>/<repo>/src/<ref>[/<path>]"          -> "git:<repo>.git@<ref>[#<path>]"
//
// http and https schemes are both accepted and preserved. Query strings and
// fragments are stripped. Returns ok=false when ref is not a supported forge
// web URL or fails validation: percent-encoding anywhere in the path (the
// reserved characters '@', '#', '!', '?' cannot be represented in a git
// reference and URL-encoded forms are not decoded), userinfo, ports, dot
// segments, and empty namespace/repo segments are all rejected. Refs
// containing slashes cannot be represented in this format; the first segment
// after the verb is taken as the ref (see docs: use the git: form for
// slash-containing refs).
func NormalizeForgeURL(ref string) (string, bool) {
	for _, scheme := range []string{"https://", "http://"} {
		for _, host := range []string{"github.com/", "gitlab.com/", "bitbucket.org/"} {
			if !strings.HasPrefix(ref, scheme+host) {
				continue
			}
			// Strip query and fragment: "path?query#fragment".
			rest := strings.TrimPrefix(ref, scheme+host)
			if idx := strings.IndexAny(rest, "?#"); idx >= 0 {
				rest = rest[:idx]
			}
			rest = strings.TrimSuffix(rest, "/")
			parts := strings.Split(rest, "/")
			for _, p := range parts {
				if p == "" || p == "." || p == ".." {
					return "", false
				}
			}
			if strings.Contains(rest, "%") {
				return "", false
			}
			host = strings.TrimSuffix(host, "/")
			switch host {
			case "github.com":
				return normalizeGitHubPath(scheme, host, parts)
			case "gitlab.com":
				return normalizeGitLabPath(scheme, host, parts)
			case "bitbucket.org":
				return normalizeBitbucketPath(scheme, host, parts)
			}
		}
	}
	return "", false
}

const forgeRefPathMaxLen = 1024

// validateForgeRefPath rejects refs and paths that cannot be represented in
// the git: reference format or that could smuggle delimiters into it.
func validateForgeRefPath(gitRef, path string) bool {
	if gitRef == "" || strings.ContainsAny(gitRef, "@#?!") {
		return false
	}
	if strings.ContainsAny(path, "@#?!") {
		return false
	}
	if len(gitRef)+len(path) > forgeRefPathMaxLen {
		return false
	}
	return true
}

func normalizeGitHubPath(scheme, host string, parts []string) (string, bool) {
	// org/repo or org/repo/(tree|blob)/ref[/rest...]
	if len(parts) == 2 {
		return forgeGitRef(scheme, host, parts[0], parts[1], "HEAD", ""), true
	}
	if len(parts) < 4 || (parts[2] != "tree" && parts[2] != "blob") {
		return "", false
	}
	org, repo, verb, gitRef := parts[0], parts[1], parts[2], parts[3]
	path := ""
	if len(parts) > 4 {
		if verb == "tree" {
			path = strings.Join(parts[4:], "/")
		} else {
			// blob points at a file; the artifact path is its directory.
			path = strings.Join(parts[4:len(parts)-1], "/")
		}
	} else if verb == "blob" {
		// blob/<ref> with no file: nothing to derive a directory from.
		return "", false
	}
	if !validateForgeRefPath(gitRef, path) {
		return "", false
	}
	return forgeGitRef(scheme, host, org, repo, gitRef, path), true
}

func normalizeGitLabPath(scheme, host string, parts []string) (string, bool) {
	// <ns...>/repo or <ns...>/repo/-/(tree|blob)/ref[/rest...]
	// The verb scan takes the first "-/tree" or "-/blob" pair; a namespace
	// or repo literally named "-" followed by "tree"/"blob" is misread as
	// the verb marker and rejected below.
	verbIdx := -1
	for i, p := range parts {
		if p == "-" && i+1 < len(parts) && (parts[i+1] == "tree" || parts[i+1] == "blob") {
			verbIdx = i
			break
		}
	}
	if verbIdx < 0 {
		// Bare repo: all segments are the namespace, the last is the repo.
		if len(parts) < 2 {
			return "", false
		}
		return forgeGitRef(scheme, host,
			strings.Join(parts[:len(parts)-1], "/"),
			parts[len(parts)-1], "HEAD", ""), true
	}
	// A verb marker with no namespace before it (e.g. "gitlab.com/repo/-/tree/main"
	// or a repo literally named "-") leaves the repo slot empty or misassigns
	// the first segment, silently normalizing to a different repo. Reject.
	if verbIdx < 2 {
		return "", false
	}
	ns, repo, verb := strings.Join(parts[:verbIdx-1], "/"), parts[verbIdx-1], parts[verbIdx+1]
	if len(parts) < verbIdx+3 {
		return "", false
	}
	gitRef := parts[verbIdx+2]
	path := ""
	if len(parts) > verbIdx+3 {
		if verb == "tree" {
			path = strings.Join(parts[verbIdx+3:], "/")
		} else {
			path = strings.Join(parts[verbIdx+3:len(parts)-1], "/")
		}
	} else if verb == "blob" {
		return "", false
	}
	if !validateForgeRefPath(gitRef, path) {
		return "", false
	}
	return forgeGitRef(scheme, host, ns, repo, gitRef, path), true
}

func normalizeBitbucketPath(scheme, host string, parts []string) (string, bool) {
	// org/repo or org/repo/src/<ref>[/<path>]
	// Bitbucket uses a single /src verb for both directories and files, and
	// the URL alone cannot distinguish them, so the trailing path is taken
	// verbatim: a file URL (e.g. /src/main/SKILL.md) yields the file's own
	// path, not its directory. Point at the directory URL instead.
	if len(parts) == 2 {
		return forgeGitRef(scheme, host, parts[0], parts[1], "HEAD", ""), true
	}
	if len(parts) < 4 || parts[2] != "src" {
		return "", false
	}
	org, repo, gitRef := parts[0], parts[1], parts[3]
	path := strings.Join(parts[4:], "/")
	if !validateForgeRefPath(gitRef, path) {
		return "", false
	}
	return forgeGitRef(scheme, host, org, repo, gitRef, path), true
}

// forgeGitRef builds the canonical git: reference, avoiding a double .git
// suffix when the repo name already carries one.
func forgeGitRef(scheme, host, ns, repo, gitRef, path string) string {
	base := scheme + host
	if ns != "" {
		base += "/" + ns
	}
	repo = strings.TrimSuffix(repo, ".git")
	out := "git:" + base + "/" + repo + ".git@" + gitRef
	if path != "" {
		out += "#" + path
	}
	return out
}

func parseGitReference(ref string) (*artifact.GitDependency, error) {
	rest := ref[len("git:"):]
	atIdx := strings.LastIndex(rest, "@")
	if atIdx < 0 {
		return nil, fmt.Errorf("invalid git reference %q: missing @ref", ref)
	}
	url := rest[:atIdx]
	refAndPath := rest[atIdx+1:]

	kind := ""
	if qIdx := strings.Index(refAndPath, "?"); qIdx >= 0 {
		kindSeg := refAndPath[qIdx+1:]
		refAndPath = refAndPath[:qIdx]
		if !strings.HasPrefix(kindSeg, "kind=") {
			return nil, fmt.Errorf("invalid git reference %q: '?' must be followed by 'kind='", ref)
		}
		kind = strings.TrimSpace(kindSeg[len("kind="):])
		if kind == "" {
			return nil, fmt.Errorf("invalid git reference %q: empty kind after '?kind='", ref)
		}
		if strings.ContainsAny(kind, "/\\?#!") || strings.Contains(kind, "..") {
			return nil, fmt.Errorf("invalid git reference %q: kind must not contain delimiters or path separators", ref)
		}
	}

	var gitRef string
	path := ""
	commit := ""
	if hashIdx := strings.Index(refAndPath, "#"); hashIdx >= 0 {
		gitRef = refAndPath[:hashIdx]
		path = refAndPath[hashIdx+1:]
		if bangIdx := strings.Index(path, "!"); bangIdx >= 0 {
			commit = path[bangIdx+1:]
			path = path[:bangIdx]
		}
	} else {
		gitRef, commit, _ = strings.Cut(refAndPath, "!")
	}

	url = strings.TrimSpace(url)
	gitRef = strings.TrimSpace(gitRef)
	path = strings.TrimSpace(path)
	commit = strings.TrimSpace(commit)

	if url == "" {
		return nil, fmt.Errorf("invalid git reference %q: empty URL", ref)
	}
	if gitRef == "" {
		return nil, fmt.Errorf("invalid git reference %q: empty ref", ref)
	}
	if strings.Contains(gitRef, "!") {
		return nil, fmt.Errorf("invalid git reference %q: commit delimiter '!' must appear after ref (and optional #path), not before '#'", ref)
	}
	if strings.ContainsRune(refAndPath, '#') && path == "" {
		return nil, fmt.Errorf("invalid git reference %q: empty path after '#'", ref)
	}
	if commit == "" && strings.ContainsRune(refAndPath, '!') {
		return nil, fmt.Errorf("invalid git reference %q: empty commit after '!'", ref)
	}
	if commit != "" && !artifact.IsValidCommitSHA(commit) {
		return nil, fmt.Errorf("invalid git reference %q: commit must be a 40-character lowercase hex SHA", ref)
	}
	return &artifact.GitDependency{URL: url, Ref: gitRef, Path: path, Commit: commit, Kind: kind}, nil
}

func parseOCILayoutReference(ref string) (*OCILayoutLocator, error) {
	rest := ref[len("oci:"):]
	colonIdx := strings.Index(rest, ":")
	if colonIdx < 0 {
		return nil, fmt.Errorf("invalid oci layout reference %q: missing tag", ref)
	}
	// Windows drive letter: "C:\path:tag" — first colon is the drive separator.
	if colonIdx == 1 && len(rest) > 2 && (rest[2] == '\\' || rest[2] == '/') {
		colonIdx = strings.LastIndex(rest, ":")
	}
	layoutPath := rest[:colonIdx]
	tag := rest[colonIdx+1:]

	if strings.TrimSpace(layoutPath) == "" {
		return nil, fmt.Errorf("invalid oci layout reference %q: empty path", ref)
	}
	if strings.TrimSpace(tag) == "" {
		return nil, fmt.Errorf("invalid oci layout reference %q: empty tag", ref)
	}
	return &OCILayoutLocator{LayoutPath: layoutPath, Tag: tag}, nil
}

func parseRemoteOCIReference(ref string) (*artifact.OCIDependency, error) {
	originalRef := ref
	digest := ""
	if atIdx := strings.Index(ref, "@"); atIdx >= 0 {
		digest = strings.TrimSpace(ref[atIdx+1:])
		if digest == "" {
			return nil, fmt.Errorf("invalid reference %q: empty digest after @", originalRef)
		}
		if !artifact.IsValidDigest(digest) {
			return nil, fmt.Errorf("invalid reference %q: digest must match sha256:<64 lowercase hex chars>", originalRef)
		}
		ref = ref[:atIdx]
	}

	lastSlash := strings.LastIndex(ref, "/")
	if lastSlash < 0 {
		return nil, fmt.Errorf("invalid reference %q: missing repository path (expected host/repo:tag)", originalRef)
	}

	// Search from lastSlash to avoid confusing host:port with the tag colon.
	tagColon := strings.LastIndex(ref[lastSlash:], ":")
	if tagColon < 0 {
		return nil, fmt.Errorf("invalid reference %q: missing tag", originalRef)
	}
	tagColon += lastSlash

	repoWithHost := strings.TrimSpace(ref[:tagColon])
	tag := strings.TrimSpace(ref[tagColon+1:])

	if repoWithHost == "" || tag == "" {
		return nil, fmt.Errorf("invalid reference %q: empty host/repository or tag", originalRef)
	}

	before, after, ok := strings.Cut(repoWithHost, "/")
	if !ok {
		return nil, fmt.Errorf("invalid reference %q: missing repository path (expected host/repo:tag)", originalRef)
	}

	host := before
	repository := after
	if host == "" || repository == "" {
		return nil, fmt.Errorf("invalid reference %q: empty host or repository", originalRef)
	}

	return &artifact.OCIDependency{
		RegistryHost: host,
		Repository:   repository,
		Tag:          tag,
		Digest:       digest,
	}, nil
}
