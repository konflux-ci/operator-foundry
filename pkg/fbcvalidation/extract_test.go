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
	"os"
	"path/filepath"
	"strings"
	"testing"

	umocilayer "github.com/opencontainers/umoci/oci/layer"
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

// A newer layer that whiteouts configs/ and then adds configs/new.yaml must
// keep the new file. crane.Export walks newest-to-oldest and can drop it.
func TestUnpackLayer_WhiteoutThenRewriteInSameLayer(t *testing.T) {
	dest := t.TempDir()
	base := tarLayer(t, tarEntry{name: "configs/", typeflag: tar.TypeDir, mode: 0o755}, tarEntry{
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
	if err := os.Mkdir(filepath.Join(root, "configs"), 0o755); err != nil {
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
