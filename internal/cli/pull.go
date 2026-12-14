package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hbelmiro/striatum/pkg/installer"
	"github.com/hbelmiro/striatum/pkg/oci"
	"github.com/hbelmiro/striatum/pkg/registry"
	"github.com/hbelmiro/striatum/pkg/resolver"
	"github.com/hbelmiro/striatum/pkg/selfcontained"
	"github.com/spf13/cobra"
	oras "oras.land/oras-go/v2"
	orasoci "oras.land/oras-go/v2/content/oci"
)

func newPullCmd() *cobra.Command {
	var outputDir string
	var noCache bool
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Download an artifact and its transitive dependencies",
		Long: `Downloads the artifact and all dependencies into the output directory (default: current working directory).
Reference can be a registry (host/repo/name:tag or the digest-only host/repo/name@sha256:... form) or an OCI layout (oci:/path:tag or the digest-only oci:/path@sha256:... form).
Git dependencies declared in artifact.json are resolved automatically during pull.
Each artifact is placed in a subdirectory named after the artifact (<output>/<name>/).

By default, artifacts are also stored under the Striatum cache (STRIATUM_HOME or ~/.striatum/cache), the same layout used by "install", so "list" can show pulled artifacts. Use --no-cache to write only to the output directory.`,
		Example: "  striatum pull localhost:5000/skills/my-skill:1.0.0\n  striatum pull -o ./out oci:./build:my-skill:1.0.0",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reference := strings.TrimSpace(args[0])
			if _, ok := registry.NormalizeForgeURL(reference); ok {
				return fmt.Errorf("pull does not support forge web URLs; use \"install\" or \"inspect\" for %q, or pass a registry or oci: reference", reference)
			}
			wd, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("get working directory: %w", err)
			}
			target, ref, refDigest, err := resolveTargetAndRef(reference)
			if err != nil {
				return fmt.Errorf("resolve reference: %w", err)
			}
			ctx := cmd.Context()
			rootManifest, configBytes, err := oci.InspectWithConfig(ctx, target, ref)
			if err != nil {
				return fmt.Errorf("read artifact manifest: %w", err)
			}
			outputDir = strings.TrimSpace(outputDir)
			if outputDir == "" {
				outputDir = wd
			} else {
				outputDir = filepath.Clean(outputDir)
				if !filepath.IsAbs(outputDir) {
					outputDir = filepath.Join(wd, outputDir)
				}
			}
			if err := os.MkdirAll(outputDir, 0o755); err != nil {
				return fmt.Errorf("create output dir: %w", err)
			}
			// Self-contained images are pulled verbatim without external
			// dependency resolution.
			if selfcontained.IsMarked(configBytes) {
				return pullSelfContained(cmd, target, reference, ref, refDigest, outputDir, noCache)
			}

			var resolved []resolver.ResolvedArtifact
			if len(rootManifest.Dependencies) == 0 {
				resolved = rootAsResolved(rootManifest)
			} else {
				fetcher := NewRemoteFetcher()
				if !noCache {
					fetcher = NewCacheFirstFetcher(fetcher)
				}
				var resolveErr error
				resolved, resolveErr = resolver.Resolve(ctx, rootManifest, fetcher)
				if resolveErr != nil {
					return fmt.Errorf("resolving dependencies: %w", resolveErr)
				}
			}

			if err := validateResolvedPaths(resolved); err != nil {
				return err
			}

			if noCache {
				for i, r := range resolved {
					if err := os.RemoveAll(filepath.Join(outputDir, r.Name)); err != nil {
						return fmt.Errorf("clean output dir for %s: %w", r.Name, err)
					}
					if i == 0 {
						if err := oci.Pull(ctx, target, ref, outputDir); err != nil {
							return fmt.Errorf("pull %s@%s: %w", r.Name, r.Version, err)
						}
					} else {
						if err := pullDependency(ctx, r.Dependency, outputDir); err != nil {
							return fmt.Errorf("pull %s@%s: %w", r.Name, r.Version, err)
						}
					}
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Pulled to", outputDir)
				return nil
			}

			if err := ensureArtifactsInCache(ctx, reference, "", target, ref, resolved); err != nil {
				return err
			}
			for _, r := range resolved {
				cacheDir := installer.CacheDir(resolvedKind(r), r.Name, r.Version)
				if err := installer.InstallToTarget(cacheDir, outputDir, r.Name); err != nil {
					return fmt.Errorf("copy %s to output: %w", r.Name, err)
				}
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Pulled to", outputDir)
			return nil
		},
	}
	cmd.Flags().StringVarP(&outputDir, "output", "o", "", "Output directory (default: current working directory)")
	cmd.Flags().BoolVar(&noCache, "no-cache", false, "Do not write to the Striatum cache; only populate the output directory")
	return cmd
}

// resolveTargetAndRef parses reference and returns a read-only target, the ref to resolve (tag),
// and an optional OCI manifest digest (empty when absent or for layout references).
func resolveTargetAndRef(reference string) (oras.ReadOnlyTarget, string, string, error) {
	if strings.HasPrefix(reference, "oci:") {
		layoutPath, tag, digest, err := oci.SplitReference(reference)
		if err != nil {
			return nil, "", "", err
		}
		store, err := orasoci.New(layoutPath)
		if err != nil {
			return nil, "", "", fmt.Errorf("open OCI layout: %w", err)
		}
		if tag == "" {
			// Digest-only layout reference: resolve by digest.
			return store, digest, digest, nil
		}
		return store, tag, "", nil
	}
	repo, tag, digest, err := oci.SplitReference(reference)
	if err != nil {
		return nil, "", "", err
	}
	reg, err := oci.NewRepository(repo)
	if err != nil {
		return nil, "", "", fmt.Errorf("create repository: %w", err)
	}
	if tag == "" {
		// Digest-only reference: resolve by digest instead of a tag.
		return reg, digest, digest, nil
	}
	return reg, tag, digest, nil
}
