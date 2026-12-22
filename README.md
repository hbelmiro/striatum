# Striatum

OCI-native CLI for packaging, versioning, and distributing AI artifacts with dependency management, using standard container registries.

Striatum gives skills, prompts, and workflows the same publish/pull/install lifecycle that container images already have, with full dependency resolution across the artifact tree. You author an `artifact.json` manifest, declare dependencies (OCI or Git), pack the files into an OCI image, push to any compliant registry, and install into Claude Code or Cursor with a single command. Striatum resolves transitive dependencies, detects version conflicts, and fetches anything missing from the local cache.

## Install

### Homebrew (macOS / Linux)

```bash
brew tap hbelmiro/striatum https://github.com/hbelmiro/striatum
brew install striatum
```

### Binary releases

Download the latest binary from [GitHub Releases](https://github.com/hbelmiro/striatum/releases).

### From source

```bash
go install github.com/hbelmiro/striatum/cmd/striatum@latest
```

## Quickstart

```bash
# Scaffold a new skill
striatum init --name my-skill --kind Skill --entrypoint SKILL.md

# Edit SKILL.md, then pack and push
striatum pack
striatum push quay.io/my-org/my-skill:1.0.0

# Install into Claude Code
striatum install --target claude quay.io/my-org/my-skill:1.0.0
```

See [docs/demo.md](docs/demo.md) for a full walkthrough with dependency resolution, Git dependencies, and install/uninstall flows.

## Artifact manifest

Every artifact has an `artifact.json` at its root. A minimal manifest looks like this:

```json
{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {
    "name": "my-skill",
    "version": "1.0.0"
  },
  "spec": {
    "entrypoint": "SKILL.md",
    "files": ["SKILL.md"]
  }
}
```

Artifacts can declare OCI and Git dependencies. During `pack` and `pull`, Striatum resolves the full dependency tree, detects version conflicts, and fetches anything missing from the local cache.

```json
{
  "apiVersion": "striatum.dev/v1alpha2",
  "kind": "Skill",
  "metadata": {
    "name": "my-skill",
    "version": "1.0.0",
    "description": "A skill with dependencies",
    "authors": ["alice"],
    "license": "Apache-2.0",
    "tags": ["example"]
  },
  "spec": {
    "entrypoint": "SKILL.md",
    "files": ["SKILL.md"]
  },
  "dependencies": [
    {
      "source": "oci",
      "registry": "quay.io",
      "repository": "my-org/helper-skill",
      "tag": "1.0.0",
      "digest": "sha256:abc123..."
    },
    {
      "source": "git",
      "url": "https://github.com/example/skill.git",
      "ref": "v1.0.0",
      "path": "skills/helper",
      "commit": "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"
    }
  ]
}
```

| Field                   | Description                                        |
|-------------------------|----------------------------------------------------|
| `apiVersion`            | Schema version (currently `striatum.dev/v1alpha2`) |
| `kind`                  | `Skill`, `Prompt`, `Workflow`, or `Memory`         |
| `metadata.name`         | Artifact name (required)                           |
| `metadata.version`      | Semver version (required)                          |
| `metadata.description`  | Short description                                  |
| `metadata.authors`      | List of author names                               |
| `metadata.license`      | SPDX license identifier                            |
| `metadata.tags`         | Free-form tags                                     |
| `spec.entrypoint`       | Primary file (must appear in `files`)              |
| `spec.files`            | All files to bundle                                |
| `dependencies[].source` | `oci` or `git`                                     |

OCI dependencies use `registry`, `repository`, `tag`, and an optional `digest` for pinning. Git dependencies use `url`, `ref`, an optional `path` (subdirectory), and an optional `commit` SHA for pinning.

## Commands

For `validate`, `pack`, and `push`, the `-f` / `--manifest` flag accepts a path to `artifact.json` or to the project directory that contains it (defaults to `./artifact.json` in the current working directory). Paths in `spec.files` are resolved relative to the directory that contains the manifest.

### init

Scaffold an `artifact.json` in the current directory.

```bash
striatum init --name my-skill --kind Skill --entrypoint SKILL.md
striatum init --name severity-rubric --kind Prompt --entrypoint severity-rubric.md
striatum init --name thorough-review --kind Workflow --entrypoint review.js
```

| Flag           | Description                                 |
|----------------|---------------------------------------------|
| `--name`       | Artifact name (required)                    |
| `--kind`       | `Skill`, `Prompt`, or `Workflow` (required) |
| `--entrypoint` | Entrypoint file (required)                  |
| `--version`    | Artifact version (default `0.1.0`)          |

### validate

Validate the manifest schema and check that all `spec.files` exist. Use `--check-deps` to verify that dependencies resolve from their declared sources.

```bash
striatum validate
striatum validate -f packages/my-skill
striatum validate --check-deps
```

| Flag               | Description                                                |
|--------------------|------------------------------------------------------------|
| `-f`, `--manifest` | Path to manifest file or project directory                 |
| `--check-deps`     | Verify all dependencies exist in their declared registries |

### pack

Bundle the artifact into a local OCI Image Layout directory. The default output is `<project>/build/`; override with `-o`.

For Workflow artifacts with Prompt dependencies, `pack` resolves and inlines the prompt files as extra OCI layers under `deps/<prompt-name>/`.

```bash
striatum pack
striatum pack -f packages/my-skill
striatum pack -o ./dist
```

| Flag               | Description                                                                      |
|--------------------|----------------------------------------------------------------------------------|
| `-f`, `--manifest` | Path to manifest file or project directory                                       |
| `-o`, `--output`   | OCI layout output directory                                                      |
| `--self-contained` | Bundle the Skill with its complete dependency closure into one image (see below) |

#### Self-contained images

`pack --self-contained` (Skill artifacts only) prepares one self-contained, MLflow-compatible image: the root Skill plus its complete Skill and Prompt dependency closure, with artifact-owned Markdown references rewritten so they resolve inside the image. The root `SKILL.md` sits at the image root (as MLflow's Skill Registry requires), dependencies live under `deps/skills/<name>/` and `deps/prompts/<name>/`, and a provenance document at `.striatum/provenance.json` preserves the original `artifact.json` declarations and resolved source identities (including declared pins).

Because external consumers read the skill from the image alone, the root `SKILL.md` must carry YAML frontmatter with a non-empty `name` field. Markdown rewriting matches regular pack's accept-everything contract: links to files declared in some closure artifact's `spec.files` are rewritten to their image paths, links to a closure artifact's install directory (e.g. `../other-skill/`, without a query string) are rewritten to that artifact's `deps/<kind>/<name>/` directory, and everything else (URLs, anchors, absolute paths, links to undeclared files, references outside the closure) is left untouched.

During preparation the self-contained image is validated against the audited MLflow constraints (root `SKILL.md` with valid frontmatter, portable paths without case/Unicode collisions, at most 256 layers, 25 MiB content budget), and inputs are strictly materialized: only regular files are accepted (symlinks, directories used as files, and special files such as FIFOs are rejected). Ordinary `validate`, `pack`, and `push` keep their existing defaults and do not impose these restrictions.

Source files and ordinary cache entries are never modified; the transformed payload is staged separately and never contaminates the name/version caches. The same image works with both MLflow (`mlflow skills register oci --image <ref>`) and `striatum install`, which installs the bundled closure as one unit without re-resolving dependencies from their original sources.

### push

Pack and push the artifact to an OCI registry. Push is registry-only: `oci:` layout references are rejected; use `striatum pack -o <dir>` to write a local OCI layout.

```bash
striatum push quay.io/my-org/my-skill:1.0.0
striatum push -f ./my-skill quay.io/my-org/my-skill:1.0.0
```

`push --self-contained` publishes one self-contained image instead of the plain artifact. It re-runs the same preparation as `pack --self-contained` from the manifest (push never consumes a previously packed layout), so the two commands are interchangeable entry points for the same preparation.

The default push output is human-facing and may change between releases. Use `--print-digest` for a stable machine-readable contract: on success exactly one canonical reference line (`registry/repository@sha256:...`) is written to stdout, diagnostics go to stderr, and a failed push writes no successful reference to stdout. The emitted digest-only reference is accepted by `striatum install`, `striatum pull`, and `striatum inspect`, and selects the exact image even after the original tag moves or is deleted.

```bash
ref=$(striatum push --self-contained --print-digest quay.io/my-org/my-skill:999-SNAPSHOT)
striatum install --target claude "$ref"
```

| Flag               | Description                                                         |
|--------------------|---------------------------------------------------------------------|
| `-f`, `--manifest` | Path to manifest file or project directory                          |
| `--self-contained` | Publish one image bundling the Skill with its complete closure      |
| `--print-digest`   | Print one canonical `registry/repository@sha256:...` line to stdout |

### pull

Download an artifact and its transitive dependencies to the output directory (default: current working directory). Each artifact is placed in `<output>/<name>/`. Git dependencies declared in `artifact.json` are resolved automatically.

By default, pulled artifacts are also stored in the Striatum cache (`~/.striatum/cache`). Use `--no-cache` to write only to the output directory. Use [`striatum clear-cache`](#clear-cache) to remove the cache.

```bash
striatum pull quay.io/my-org/my-skill:1.0.0
striatum pull -o ./out oci:./build:my-skill:1.0.0
```

| Flag             | Description                        |
|------------------|------------------------------------|
| `-o`, `--output` | Output directory                   |
| `--no-cache`     | Skip writing to the Striatum cache |

### inspect

Display the artifact manifest and metadata of a remote artifact without downloading layers. For self-contained images, a `Self-contained:` section additionally lists the bundled dependencies and the sources they were resolved from.

```bash
striatum inspect quay.io/my-org/my-skill:1.0.0
striatum inspect git:https://github.com/example/skill.git@v1.0.0
```

### install

Pull and install an artifact into the appropriate target directory. The artifact kind is auto-detected from the manifest. Accepts a registry reference, `oci:/path:tag`, a `git:` reference, or a local directory path.

Workflows install to `~/.claude/workflows/<name>/`, Skills and Prompts to the target's skills or prompts directory. Memory artifacts require `--target claude` plus `--project` or `--all-existing-projects`, and install into the project's memory directory (see [Memory artifacts](#memory-artifacts)).

Git references can point at repos without an `artifact.json`. When the path contains a `SKILL.md`, the kind is inferred as Skill and `SKILL.md` becomes the entrypoint. The name comes from the path segment (or the repo name at the repo root), and the version is the short SHA of the commit the ref resolved to. Use `--kind` when the kind cannot be inferred. Repos that do contain `artifact.json` install exactly as before.

Forge web URLs work too: GitHub, GitLab, and Bitbucket. A bare repo URL installs the default branch. A `tree` URL installs the directory at that path, and a `blob` URL installs the directory containing the file. Bitbucket `src` URLs must point at the directory: the URL shape alone cannot distinguish a file from a directory. Web URLs need a ref without slashes (a plain branch or tag name); for slash-containing refs like `feature/x`, use the `git:` form with a fully-qualified ref.

The same manifestless support applies to local directories, whether or not they are inside a git repository. A `SKILL.md` infers kind Skill and becomes the entrypoint, and `--kind` sets the kind when it cannot be inferred. Unlike a remote `git:` reference, which installs the commit's tree (committed files only), a local directory installs its current on-disk state: uncommitted new files are included. The name comes from the directory basename (symlinked paths resolve to the real directory first), and the version is `local-<hash of the resolved path>` so two different directories that share a basename do not collide: installing the second one requires `--force`, while re-installing the same directory never does. When the directory is inside a git repository, only tracked and untracked non-ignored files are installed (so `.venv` and cache directories stay out); otherwise the whole directory is installed except `.git` and broken or directory symlinks. A synthesized `artifact.json` is written into the cache entry, so `uninstall` and the install database work exactly as for manifest installs.

```bash
striatum install --target claude ../my-skill
striatum install --target claude --project . ../my-skill
```

```bash
striatum install --target claude quay.io/my-org/my-skill:1.0.0
striatum install --target cursor quay.io/my-org/my-skill:1.0.0
striatum install --target claude --project . quay.io/my-org/my-workflow:1.0.0
striatum install --target claude git:https://github.com/org/skills.git@main#skills/my-skill
striatum install --target claude --kind Skill git:https://github.com/org/repo.git@main#docs/myskill
striatum install --target claude https://github.com/org/skills/tree/main/skills/my-skill
striatum install --target claude https://github.com/org/skills/blob/main/skills/my-skill/SKILL.md
striatum install --target claude https://github.com/org/skills
striatum install --target claude https://gitlab.com/group/subgroup/skills/-/tree/main/docs/my-skill
striatum install --target claude https://bitbucket.org/org/skills/src/main/docs/my-skill
```

Digest-only references (`registry/repository@sha256:...`, e.g. the output of `push --print-digest`, or `oci:/path@sha256:...` for a local layout) are accepted by `install`, `pull`, and `inspect`, and always select the exact image the digest points at.

Installing an exported image (see [Self-contained images](#self-contained-images)) pulls the bundled dependency closure as one unit: dependencies are not re-resolved from their original sources, the payload is cached under the isolated `~/.striatum/cache/self-contained/` directory (never mixed with ordinary cache entries), and `--reinstall-all` re-pulls it by its immutable digest reference even if the original tag has moved.

| Flag                      | Description                                                                                                                 |
|---------------------------|-----------------------------------------------------------------------------------------------------------------------------|
| `-t`, `--target`          | Install target: `cursor`, `claude`, or `codex` (required)                                                                   |
| `--project`               | Project path for project-level install                                                                                      |
| `--kind`                  | Artifact kind for manifestless `git:` refs or local directories when inference fails                                        |
| `--force`                 | Overwrite conflicting versions                                                                                              |
| `--all-existing-projects` | Install Memory artifacts to all existing Claude Code project directories (Memory only; mutually exclusive with `--project`) |
| `--reinstall-all`         | Replay all entries from the install database                                                                                |

### uninstall

Remove an installed artifact and any dependencies that are no longer required by other installed artifacts.

```bash
striatum uninstall --target claude my-skill
striatum uninstall --target claude --kind Workflow my-workflow
```

| Flag                      | Description                                                                                |
|---------------------------|--------------------------------------------------------------------------------------------|
| `-t`, `--target`          | Uninstall from target: `cursor`, `claude`, or `codex` (required)                           |
| `-k`, `--kind`            | Artifact kind filter; required when multiple kinds share the same name                     |
| `--project`               | Project path (match project-level install)                                                 |
| `--all-existing-projects` | Uninstall Memory artifacts from all existing Claude Code project directories (Memory only) |

### list

List artifacts in the local cache. Use `--installed` to list installed artifacts instead.

```bash
striatum list
striatum list --installed --target claude
striatum list --installed --project .
```

| Flag             | Description                                                      |
|------------------|------------------------------------------------------------------|
| `--installed`    | List installed artifacts instead of cache                        |
| `-t`, `--target` | Filter by target (`cursor` or `claude`); only with `--installed` |
| `--project`      | Filter by project path; only with `--installed`                  |

### update

Check for newer versions of installed artifacts and upgrade them in place. Without arguments, updates all installed artifacts. With arguments, updates only the named artifacts.

```bash
striatum update
striatum update my-skill
striatum update --check
striatum update --target claude
striatum update --yes
```

| Flag             | Description                                |
|------------------|--------------------------------------------|
| `--check`        | List outdated artifacts without installing |
| `-t`, `--target` | Filter by target (`cursor` or `claude`)    |
| `--project`      | Filter by project path                     |
| `-y`, `--yes`    | Skip confirmation prompt                   |

### clear-cache

Remove the entire local artifact cache (`~/.striatum/cache`), including self-contained image payloads. Installed artifacts are not affected. Running it on an empty or missing cache succeeds and reports zero removed entries.

```bash
striatum clear-cache
```

## Supported registries

Striatum works with any OCI-compliant container registry. Tested with:

- [Quay.io](https://quay.io)
- [GitHub Container Registry (ghcr.io)](https://ghcr.io)
- [Docker Hub](https://hub.docker.com)

Authentication uses your Docker config (`~/.docker/config.json` or `$DOCKER_CONFIG`). Localhost registries (`localhost`, `127.0.0.1`, `::1`) are automatically accessed over plain HTTP.

## Workflow artifacts

Workflow artifacts are [Claude Code workflow](https://docs.anthropic.com/en/docs/claude-code/workflows) scripts that orchestrate multiple agents. When a Workflow declares Prompt dependencies, `striatum pack` resolves them and bundles the prompt files as extra OCI layers under `deps/<prompt-name>/`. After install, the layout on disk looks like this:

```text
~/.claude/workflows/thorough-review/
  review.js
  deps/
    severity-rubric/
      severity-rubric.md
```

Example flow:

```bash
striatum init --name thorough-review --kind Workflow --entrypoint review.js
# add a Prompt dependency to artifact.json, then:
striatum pack
striatum push quay.io/my-org/thorough-review:1.0.0
striatum install --target claude quay.io/my-org/thorough-review:1.0.0
```

## Memory artifacts

Memory artifacts are [Claude Code memory](https://docs.anthropic.com/en/docs/claude-code/memory) files that agents load as persistent background context. A Memory artifact bundles one or more Markdown files, optionally with YAML frontmatter; files without frontmatter install but get no `MEMORY.md` index entry:

```markdown
---
name: feedback-testing
description: How the team tests changes before merging
---

Team members require a full test run before merge...
```

Within frontmatter, `name` is required for the file to be indexed; `description` is optional. Each indexed file gets a line in the project's `MEMORY.md`, in the form `- [Title](path)` followed by `— description` when a description is set, where `Title` is the frontmatter `name` with hyphens replaced by spaces and each word capitalized (e.g. `feedback-testing` becomes `Feedback Testing`). Claude Code picks the indexed files up through the `MEMORY.md` index just like memories it creates itself. Install copies exactly the files listed in `spec.files` (`artifact.json` is not part of the payload) into the target project's memory directory, `~/.claude/projects/<project-slug>/memory/<name>/`. `<project-slug>` is the Claude Code project directory name: the project path's git root (or the absolute path when not inside a git repo) with non-alphanumeric characters replaced by `-`. Uninstall removes both the files and their index entries.

Memory artifacts require `--target claude` and either `--project <path>` (install into that project's memory directory) or `--all-existing-projects` (install into every existing Claude Code project directory); the two flags are mutually exclusive. After install, Striatum validates `[[name]]` links in the installed files against the `name` frontmatter of any memory file in the project's memory directory and prints a warning for each link with no matching name.

Example flow:

```bash
striatum init --name team-conventions --kind Memory --entrypoint feedback_testing.md
striatum pack
striatum push quay.io/my-org/team-conventions:1.0.0
striatum install --target claude --project . quay.io/my-org/team-conventions:1.0.0
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for build, test, and release instructions.

## License

Apache-2.0. See [LICENSE](LICENSE).
