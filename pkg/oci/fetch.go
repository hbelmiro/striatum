package oci

import (
	"context"
	"fmt"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"
)

// maxBlobSize caps how much of a remote blob (manifest, config, layer) is
// read into memory. Descriptor sizes come from a possibly hostile registry,
// so without a cap a malicious manifest can force unbounded reads (DoS).
const maxBlobSize = 512 << 20 // 512 MiB

// fetchAllCapped is content.FetchAll with a size cap: descriptors larger
// than maxBlobSize are rejected before any bytes are read.
func fetchAllCapped(ctx context.Context, target oras.ReadOnlyTarget, desc ocispec.Descriptor) ([]byte, error) {
	if desc.Size > maxBlobSize {
		return nil, fmt.Errorf("blob %s: declared size %d exceeds limit %d", desc.Digest, desc.Size, maxBlobSize)
	}
	return content.FetchAll(ctx, target, desc)
}
