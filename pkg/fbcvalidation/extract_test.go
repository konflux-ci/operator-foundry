/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package fbcvalidation

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"
	umocilayer "github.com/opencontainers/umoci/oci/layer"
	"go.podman.io/image/v5/types"
)

func TestExtractFBCImageFilesystem_EmptyRef(t *testing.T) {
	if err := ExtractFBCImageFilesystem(t.Context(), "  ", t.TempDir()); err == nil {
		t.Fatal("expected error for empty image reference")
	}
}

func TestDockerImageReference(t *testing.T) {
	got, err := dockerImageReference("registry.example/foo:tag")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got == nil {
		t.Fatal("expected a parsed image reference")
	}

	_, err = dockerImageReference("not a reference")
	if err == nil || !strings.Contains(err.Error(), "parse image reference") {
		t.Fatalf("err = %v, want parse image reference error", err)
	}
}

func TestExtractFBCImageFilesystem_UnpacksLayerFromSource(t *testing.T) {
	layer := tarLayer(t,
		tarEntry{name: "configs/", typeflag: tar.TypeDir, mode: directoryMode},
		tarEntry{name: "configs/catalog.yaml", typeflag: tar.TypeReg, mode: 0o644, body: []byte("catalog\n")},
	)
	layerBytes, err := io.ReadAll(layer)
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	err = extractFBCImageFilesystem(t.Context(), "registry.example/foo:tag", dest, layerSource(t, layerBytes, nil, nil).open)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "configs", "catalog.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "catalog\n" {
		t.Fatalf("catalog.yaml = %q, want catalog", got)
	}
}

func TestExtractFBCImageFilesystem_SourceErrors(t *testing.T) {
	dest := t.TempDir()
	const ref = "registry.example/foo:tag"

	t.Run("open", func(t *testing.T) {
		err := extractFBCImageFilesystem(t.Context(), ref, dest, func(context.Context, types.ImageReference, *types.SystemContext) (types.ImageSource, error) {
			return nil, errors.New("refused")
		})
		if err == nil || !strings.Contains(err.Error(), "open image source") {
			t.Fatalf("err = %v, want open image source", err)
		}
	})

	t.Run("manifest", func(t *testing.T) {
		err := extractFBCImageFilesystem(t.Context(), ref, dest, layerSource(t, []byte("unused"), errors.New("manifest failed"), nil).open)
		if err == nil || !strings.Contains(err.Error(), "read image") {
			t.Fatalf("err = %v, want read image", err)
		}
	})

	t.Run("blob", func(t *testing.T) {
		err := extractFBCImageFilesystem(t.Context(), ref, dest, layerSource(t, []byte("not a tar"), nil, errors.New("blob failed")).open)
		if err == nil || !strings.Contains(err.Error(), "fetch blob") {
			t.Fatalf("err = %v, want fetch blob", err)
		}
	})

	t.Run("decompress", func(t *testing.T) {
		err := extractFBCImageFilesystem(t.Context(), ref, dest, layerSource(t, []byte{0x1f, 0x8b, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00}, nil, nil).open)
		if err == nil || !strings.Contains(err.Error(), "decompress blob") {
			t.Fatalf("err = %v, want decompress blob", err)
		}
	})

	t.Run("apply", func(t *testing.T) {
		err := extractFBCImageFilesystem(t.Context(), ref, dest, layerSource(t, []byte("not a tar"), nil, nil).open)
		if err == nil || !strings.Contains(err.Error(), "apply blob") {
			t.Fatalf("err = %v, want apply blob", err)
		}
	})
}

func TestExtractFBCImageFilesystem_CreateDirectoryError(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(parent, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := extractFBCImageFilesystem(t.Context(), "registry.example/foo:tag", filepath.Join(parent, "dest"), layerSource(t, nil, nil, nil).open)
	if err == nil || !strings.Contains(err.Error(), "create extract directory") {
		t.Fatalf("err = %v, want create extract directory", err)
	}
}

func TestExtractFBCImageFilesystem_DockerSourceRefused(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := ExtractFBCImageFilesystem(ctx, "127.0.0.1:1/ns/fbc:tag", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "open image source") {
		t.Fatalf("err = %v, want open image source", err)
	}
}

// A newer layer that whiteouts configs/ and then adds configs/new.yaml must
// keep the new file. crane.Export walks newest-to-oldest and can drop it.
func TestUnpackLayer_WhiteoutThenRewriteInSameLayer(t *testing.T) {
	dest := t.TempDir()
	base := tarLayer(t, tarEntry{name: "configs/", typeflag: tar.TypeDir, mode: directoryMode}, tarEntry{
		name: "configs/old.yaml", typeflag: tar.TypeReg, mode: 0o644, body: []byte("old\n"),
	})
	if err := umocilayer.UnpackLayer(dest, base, rootlessUnpackOptions()); err != nil {
		t.Fatalf("unpack base layer: %v", err)
	}

	upper := tarLayer(t,
		tarEntry{name: ".wh.configs", typeflag: tar.TypeReg, mode: 0o644},
		tarEntry{name: "configs/new.yaml", typeflag: tar.TypeReg, mode: 0o644, body: []byte("new\n")},
	)
	if err := umocilayer.UnpackLayer(dest, upper, rootlessUnpackOptions()); err != nil {
		t.Fatalf("unpack upper layer: %v", err)
	}

	newPath := filepath.Join(dest, "configs", "new.yaml")
	got, err := os.ReadFile(newPath)
	if err != nil {
		t.Fatalf("configs/new.yaml after whiteout: %v", err)
	}
	if string(got) != "new\n" {
		t.Fatalf("configs/new.yaml = %q, want new", got)
	}
	if _, err := os.Stat(filepath.Join(dest, "configs", "old.yaml")); !os.IsNotExist(err) {
		t.Fatalf("old.yaml still present, stat err = %v", err)
	}
}

func TestCatalogDirFromExtractRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "configs"), directoryMode); err != nil {
		t.Fatal(err)
	}
	got, err := catalogDirFromExtractRoot(root, "/configs")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want, err := filepath.EvalSymlinks(filepath.Join(root, "configs"))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	_, err = catalogDirFromExtractRoot(root, "../../../../etc")
	if err == nil {
		t.Fatal("expected error for path escape")
	}

	_, err = catalogDirFromExtractRoot(root, "/missing")
	if err == nil || !strings.Contains(err.Error(), "resolve catalog directory") {
		t.Fatalf("err = %v, want missing catalog directory", err)
	}

	_, err = catalogDirFromExtractRoot(filepath.Join(root, "missing-root"), "/configs")
	if err == nil || !strings.Contains(err.Error(), "resolve extract root") {
		t.Fatalf("err = %v, want missing extract root", err)
	}
}

func TestValidateCatalogDirNonEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := validateCatalogDirNonEmpty(dir); err == nil {
		t.Fatal("expected error for empty catalog dir")
	}
	if err := os.WriteFile(filepath.Join(dir, "catalog.yaml"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateCatalogDirNonEmpty(dir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	filePath := filepath.Join(dir, "catalog.yaml")
	if err := validateCatalogDirNonEmpty(filePath); err == nil || !strings.Contains(err.Error(), "read catalog directory") {
		t.Fatalf("err = %v, want read catalog directory", err)
	}
}

type tarEntry struct {
	name     string
	typeflag byte
	mode     int64
	body     []byte
}

type fakeLayerSource struct {
	ref            types.ImageReference
	manifest       []byte
	blobs          map[string][]byte
	getManifestErr error
	getBlobErr     error
}

func layerSource(t *testing.T, layer []byte, manifestErr, blobErr error) *fakeLayerSource {
	t.Helper()
	ref, err := dockerImageReference("registry.example/foo:tag")
	if err != nil {
		t.Fatal(err)
	}
	src := &fakeLayerSource{
		ref:            ref,
		blobs:          map[string][]byte{},
		getManifestErr: manifestErr,
		getBlobErr:     blobErr,
	}
	if manifestErr != nil {
		return src
	}
	config := []byte(`{"architecture":"amd64","os":"linux"}`)
	configDigest := digest.FromBytes(config)
	layerDigest := digest.FromBytes(layer)
	manifest, err := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config": map[string]any{
			"mediaType": "application/vnd.oci.image.config.v1+json",
			"size":      len(config),
			"digest":    configDigest.String(),
		},
		"layers": []map[string]any{{
			"mediaType": "application/vnd.oci.image.layer.v1.tar",
			"size":      len(layer),
			"digest":    layerDigest.String(),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	src.manifest = manifest
	src.blobs[configDigest.String()] = config
	src.blobs[layerDigest.String()] = layer
	return src
}

func (f *fakeLayerSource) open(context.Context, types.ImageReference, *types.SystemContext) (types.ImageSource, error) {
	return f, nil
}

func (f *fakeLayerSource) Reference() types.ImageReference { return f.ref }
func (f *fakeLayerSource) Close() error                    { return nil }
func (f *fakeLayerSource) GetManifest(context.Context, *digest.Digest) ([]byte, string, error) {
	if f.getManifestErr != nil {
		return nil, "", f.getManifestErr
	}
	return f.manifest, "application/vnd.oci.image.manifest.v1+json", nil
}
func (f *fakeLayerSource) GetBlob(_ context.Context, info types.BlobInfo, _ types.BlobInfoCache) (io.ReadCloser, int64, error) {
	if f.getBlobErr != nil {
		return nil, -1, f.getBlobErr
	}
	blob, ok := f.blobs[info.Digest.String()]
	if !ok {
		return nil, -1, errors.New("missing blob")
	}
	return io.NopCloser(bytes.NewReader(blob)), int64(len(blob)), nil
}
func (f *fakeLayerSource) HasThreadSafeGetBlob() bool { return false }
func (f *fakeLayerSource) GetSignatures(context.Context, *digest.Digest) ([][]byte, error) {
	return nil, nil
}
func (f *fakeLayerSource) LayerInfosForCopy(context.Context, *digest.Digest) ([]types.BlobInfo, error) {
	return nil, nil
}

func tarLayer(t *testing.T, entries ...tarEntry) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, entry := range entries {
		hdr := &tar.Header{
			Name:     entry.name,
			Typeflag: entry.typeflag,
			Mode:     entry.mode,
			Size:     int64(len(entry.body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if len(entry.body) == 0 {
			continue
		}
		if _, err := tw.Write(entry.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}
