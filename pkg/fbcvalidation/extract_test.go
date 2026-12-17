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
	"math"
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
	err = extractFBCImageFilesystem(t.Context(), "registry.example/foo:tag", dest, layerSource(t, layerBytes, nil, nil).open, maxExtractBytes)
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
		}, maxExtractBytes)
		if err == nil || !strings.Contains(err.Error(), "open image source") {
			t.Fatalf("err = %v, want open image source", err)
		}
	})

	t.Run("manifest", func(t *testing.T) {
		err := extractFBCImageFilesystem(t.Context(), ref, dest, layerSource(t, []byte("unused"), errors.New("manifest failed"), nil).open, maxExtractBytes)
		if err == nil || !strings.Contains(err.Error(), "read image") {
			t.Fatalf("err = %v, want read image", err)
		}
	})

	t.Run("blob", func(t *testing.T) {
		err := extractFBCImageFilesystem(t.Context(), ref, dest, layerSource(t, []byte("not a tar"), nil, errors.New("blob failed")).open, maxExtractBytes)
		if err == nil || !strings.Contains(err.Error(), "fetch blob") {
			t.Fatalf("err = %v, want fetch blob", err)
		}
	})

	t.Run("read", func(t *testing.T) {
		src := layerSource(t, []byte("not a tar"), nil, nil)
		src.blobReadErr = errors.New("short read")
		err := extractFBCImageFilesystem(t.Context(), ref, dest, src.open, maxExtractBytes)
		if err == nil || !strings.Contains(err.Error(), "read blob") {
			t.Fatalf("err = %v, want read blob", err)
		}
	})

	t.Run("create layer file", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMPDIR", blocker)
		err := extractFBCImageFilesystem(t.Context(), ref, dest, layerSource(t, []byte("not a tar"), nil, nil).open, maxExtractBytes)
		if err == nil || !strings.Contains(err.Error(), "create layer file") {
			t.Fatalf("err = %v, want create layer file", err)
		}
	})

	t.Run("decompress", func(t *testing.T) {
		err := extractFBCImageFilesystem(t.Context(), ref, dest, layerSource(t, []byte{0x1f, 0x8b, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00}, nil, nil).open, maxExtractBytes)
		if err == nil || !strings.Contains(err.Error(), "decompress blob") {
			t.Fatalf("err = %v, want decompress blob", err)
		}
	})

	t.Run("measure", func(t *testing.T) {
		err := extractFBCImageFilesystem(t.Context(), ref, dest, layerSource(t, []byte("not a tar"), nil, nil).open, maxExtractBytes)
		if err == nil || !strings.Contains(err.Error(), "measure blob") {
			t.Fatalf("err = %v, want measure blob", err)
		}
	})

	t.Run("apply", func(t *testing.T) {
		layer := tarLayer(t, tarEntry{name: ".", typeflag: tar.TypeReg, mode: 0o644, body: []byte("x")})
		layerBytes, err := io.ReadAll(layer)
		if err != nil {
			t.Fatal(err)
		}
		err = extractFBCImageFilesystem(t.Context(), ref, dest, layerSource(t, layerBytes, nil, nil).open, maxExtractBytes)
		if err == nil || !strings.Contains(err.Error(), "apply blob") {
			t.Fatalf("err = %v, want apply blob", err)
		}
	})

	t.Run("digest mismatch", func(t *testing.T) {
		layer := tarLayer(t, tarEntry{
			name: "configs/catalog.yaml", typeflag: tar.TypeReg, mode: 0o644, body: []byte("catalog\n"),
		})
		layerBytes, err := io.ReadAll(layer)
		if err != nil {
			t.Fatal(err)
		}
		src := layerSource(t, layerBytes, nil, nil)
		src.blobs[digest.FromBytes(layerBytes).String()] = []byte("tampered layer")
		err = extractFBCImageFilesystem(t.Context(), ref, dest, src.open, maxExtractBytes)
		if err == nil || !strings.Contains(err.Error(), "blob digest mismatch") {
			t.Fatalf("err = %v, want blob digest mismatch", err)
		}
		if _, statErr := os.Stat(filepath.Join(dest, "configs", "catalog.yaml")); !os.IsNotExist(statErr) {
			t.Fatalf("catalog.yaml written before digest check, stat err = %v", statErr)
		}
	})
}

func TestExtractFBCImageFilesystem_StopsBeforeNextLayerWhenCancelled(t *testing.T) {
	readTar := func(name, body string) []byte {
		t.Helper()
		b, err := io.ReadAll(tarLayer(t, tarEntry{name: name, typeflag: tar.TypeReg, mode: 0o644, body: []byte(body)}))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	src := imageLayers(t, nil, nil, readTar("configs/first.yaml", "one\n"), readTar("configs/second.yaml", "two\n"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	src.onGetBlob = cancel
	dest := t.TempDir()

	err := extractFBCImageFilesystem(ctx, "registry.example/foo:tag", dest, src.open, maxExtractBytes)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "configs", "first.yaml")); err != nil {
		t.Fatalf("first layer: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "configs", "second.yaml")); !os.IsNotExist(err) {
		t.Fatalf("second layer unpacked after cancel, stat err = %v", err)
	}
}

func TestPrepareValidationEnv_ExtractSizeLimitCleansTemp(t *testing.T) {
	readTar := func(name string, body []byte) []byte {
		t.Helper()
		packed, err := io.ReadAll(tarLayer(t, tarEntry{name: name, typeflag: tar.TypeReg, mode: 0o644, body: body}))
		if err != nil {
			t.Fatal(err)
		}
		return packed
	}
	body := bytes.Repeat([]byte("a"), 100)
	src := imageLayers(t, nil, nil, readTar("configs/first.yaml", body), readTar("configs/second.yaml", body))
	const limit int64 = 150
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	before := countExtractTempDirs()
	var firstExists, secondExists bool
	var written int64
	var measureErr error

	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
		OPMBinDir:   writeTestOPM(t),
		ExtractFilesystem: func(ctx context.Context, imageRef, destDir string) error {
			extractErr := extractFBCImageFilesystem(ctx, imageRef, destDir, src.open, limit)
			if extractErr != nil {
				_, firstErr := os.Stat(filepath.Join(destDir, "configs/first.yaml"))
				firstExists = firstErr == nil
				_, secondErr := os.Stat(filepath.Join(destDir, "configs/second.yaml"))
				secondExists = secondErr == nil
				written, measureErr = measureExtractSize(destDir)
			}
			return extractErr
		},
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("err = %v, want extract size limit", err)
	}
	if measureErr != nil {
		t.Fatal(measureErr)
	}
	if !firstExists {
		t.Fatal("first layer was not written")
	}
	if secondExists {
		t.Fatal("second layer was written past the limit")
	}
	if written > limit {
		t.Fatalf("written %d exceeds limit %d", written, limit)
	}
	after := countExtractTempDirs()
	if after != before {
		t.Fatalf("temp extract dirs before=%d after=%d, want unchanged (cleanup)", before, after)
	}
}

func TestUnpackImageLayer_RejectsEmptyDigest(t *testing.T) {
	src := layerSource(t, []byte("unused"), nil, nil)
	err := unpackImageLayer(t.Context(), src, t.TempDir(), types.BlobInfo{}, nil, 0, maxExtractBytes)
	if err == nil || !strings.Contains(err.Error(), "layer digest") {
		t.Fatalf("err = %v, want invalid layer digest", err)
	}
}

func TestExtractFBCImageFilesystem_CreateDirectoryError(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(parent, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := extractFBCImageFilesystem(t.Context(), "registry.example/foo:tag", filepath.Join(parent, "dest"), layerSource(t, nil, nil, nil).open, maxExtractBytes)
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
	mime           string
	blobs          map[string][]byte
	getManifestErr error
	getBlobErr     error
	blobReadErr    error
	onGetBlob      func()
}

func layerSource(t *testing.T, layer []byte, manifestErr, blobErr error) *fakeLayerSource {
	t.Helper()
	return imageLayers(t, manifestErr, blobErr, layer)
}

func imageLayers(t *testing.T, manifestErr, blobErr error, layers ...[]byte) *fakeLayerSource {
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
	src.blobs[configDigest.String()] = config
	descriptors := make([]map[string]any, len(layers))
	for i, layer := range layers {
		layerDigest := digest.FromBytes(layer)
		src.blobs[layerDigest.String()] = layer
		descriptors[i] = map[string]any{
			"mediaType": "application/vnd.oci.image.layer.v1.tar",
			"size":      len(layer),
			"digest":    layerDigest.String(),
		}
	}
	src.manifest, err = json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config": map[string]any{
			"mediaType": "application/vnd.oci.image.config.v1+json",
			"size":      len(config),
			"digest":    configDigest.String(),
		},
		"layers": descriptors,
	})
	if err != nil {
		t.Fatal(err)
	}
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
	mime := f.mime
	if mime == "" {
		mime = "application/vnd.oci.image.manifest.v1+json"
	}
	return f.manifest, mime, nil
}
func (f *fakeLayerSource) GetBlob(_ context.Context, info types.BlobInfo, _ types.BlobInfoCache) (io.ReadCloser, int64, error) {
	if f.getBlobErr != nil {
		return nil, -1, f.getBlobErr
	}
	if f.blobReadErr != nil {
		return errReadCloser{f.blobReadErr}, 0, nil
	}
	blob, ok := f.blobs[info.Digest.String()]
	if !ok {
		return nil, -1, errors.New("missing blob")
	}
	if f.onGetBlob != nil {
		f.onGetBlob()
	}
	return io.NopCloser(bytes.NewReader(blob)), int64(len(blob)), nil
}

type errReadCloser struct{ err error }

func (e errReadCloser) Read([]byte) (int, error) { return 0, e.err }
func (e errReadCloser) Close() error             { return nil }

func (f *fakeLayerSource) HasThreadSafeGetBlob() bool { return false }
func (f *fakeLayerSource) GetSignatures(context.Context, *digest.Digest) ([][]byte, error) {
	return nil, nil
}
func (f *fakeLayerSource) LayerInfosForCopy(context.Context, *digest.Digest) ([]types.BlobInfo, error) {
	return nil, nil
}

func TestRegularFileBytes_SkipsDirectory(t *testing.T) {
	layer := tarLayer(t,
		tarEntry{name: "configs/", typeflag: tar.TypeDir, mode: int64(directoryMode)},
		tarEntry{name: "configs/a.yaml", typeflag: tar.TypeReg, mode: 0o644, body: []byte("foo")},
	)
	got, err := regularFileBytes(layer)
	if err != nil {
		t.Fatal(err)
	}
	if got != 3 {
		t.Fatalf("size = %d, want 3", got)
	}
}

func TestRegularFileBytes_SizeOverflow(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: "a", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "b", Typeflag: tar.TypeReg, Mode: 0o644, Size: math.MaxInt64}); err != nil {
		t.Fatal(err)
	}
	_, err := regularFileBytes(&buf)
	if err == nil || !strings.Contains(err.Error(), "size overflows") {
		t.Fatalf("err = %v, want size overflow", err)
	}
}

func TestOverExtractLimit_UsedAlreadyOver(t *testing.T) {
	if !overExtractLimit(maxExtractBytes+1, 0, maxExtractBytes) {
		t.Fatal("expected the limit to be reached when unpacked bytes are already over")
	}
}

func TestExtractTotal_Overflow(t *testing.T) {
	if got := extractTotal(math.MaxInt64, 1); got != math.MaxInt64 {
		t.Fatalf("total = %d, want max int64", got)
	}
}

func TestCheckExtractSize_OverLimitAndMissingDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "catalog.yaml"), bytes.Repeat([]byte("a"), 100), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := checkExtractSize(dir, 50)
	if err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("err = %v, want exceeds limit", err)
	}
	_, err = checkExtractSize(filepath.Join(dir, "missing"), 50)
	if err == nil || !strings.Contains(err.Error(), "measure extract size") {
		t.Fatalf("err = %v, want measure extract size", err)
	}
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
