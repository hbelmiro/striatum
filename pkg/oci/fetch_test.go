package oci

import (
	"bytes"
	"context"
	"strings"
	"testing"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/memory"
)

// Happy path: a descriptor under the cap fetches through fetchAllCapped.
func TestFetchAllCapped_AllowsNormalDescriptor(t *testing.T) {
	mem := memory.New()
	ctx := context.Background()
	data := []byte("hello")
	desc := content.NewDescriptorFromBytes(LayerMediaType, data)
	if err := mem.Push(ctx, desc, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	got, err := fetchAllCapped(ctx, mem, desc)
	if err != nil {
		t.Fatalf("fetchAllCapped: %v", err)
	}
	if string(got) != string(data) {
		t.Errorf("fetchAllCapped = %q, want %q", got, data)
	}
}

// A hostile registry can declare any descriptor size; oversized descriptors
// must be rejected before any bytes are read.
func TestFetchAllCapped_RejectsOversizedDescriptor(t *testing.T) {
	desc := ocispec.Descriptor{
		MediaType: LayerMediaType,
		Digest:    "sha256:0000000000000000000000000000000000000000000000000000000000000000",
		Size:      maxBlobSize + 1,
	}
	_, err := fetchAllCapped(context.Background(), memory.New(), desc)
	if err == nil {
		t.Fatal("fetchAllCapped want error for oversized descriptor, got nil")
	}
	if !strings.Contains(err.Error(), "exceeds limit") {
		t.Errorf("error should mention the size limit, got %q", err.Error())
	}
}
