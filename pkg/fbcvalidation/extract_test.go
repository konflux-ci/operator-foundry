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
	"testing"
)

func TestUnpackTarFilesystem_WritesFilesAndDirs(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "configs/",
		Typeflag: tar.TypeDir,
		Mode:     0o755,
	}); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{
		Name:     "configs/catalog.yaml",
		Typeflag: tar.TypeReg,
		Mode:     0o644,
		Size:     4,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("foo\n")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	dest := t.TempDir()
	if err := unpackTarFilesystem(&buf, dest); err != nil {
		t.Fatalf("unpackTarFilesystem: %v", err)
	}
	catalogFile := filepath.Join(dest, "configs", "catalog.yaml")
	if _, err := os.Stat(catalogFile); err != nil {
		t.Fatalf("expected catalog file: %v", err)
	}
}

func TestUnpackTarFilesystem_CreatesChildrenUnderReadOnlyRootDir(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "root/",
		Typeflag: tar.TypeDir,
		Mode:     0o555,
	}); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{
		Name:     "root/buildinfo",
		Typeflag: tar.TypeReg,
		Mode:     0o644,
		Size:     3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("ver")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	dest := t.TempDir()
	if err := unpackTarFilesystem(&buf, dest); err != nil {
		t.Fatalf("unpackTarFilesystem: %v", err)
	}
	buildinfo := filepath.Join(dest, "root", "buildinfo")
	if _, err := os.Stat(buildinfo); err != nil {
		t.Fatalf("expected buildinfo file: %v", err)
	}
}

func TestUnpackTarFilesystem_RejectsHardLinkOutsideDest(t *testing.T) {
	dest := t.TempDir()
	escapePath := filepath.Join(dest, "inside", "link")
	if err := os.MkdirAll(filepath.Dir(escapePath), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	relOutside, err := filepath.Rel(dest, outside)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "inside/link",
		Typeflag: tar.TypeLink,
		Linkname: relOutside,
	}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unpackTarFilesystem(&buf, dest); err == nil {
		t.Fatal("expected error for hard link outside dest")
	}
}

func TestUnpackTarFilesystem_RejectsAbsoluteSymlink(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "evil",
		Typeflag: tar.TypeSymlink,
		Linkname: "/etc/passwd",
	}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := unpackTarFilesystem(&buf, dest); err == nil {
		t.Fatal("expected error for absolute symlink")
	}
}

func TestUnpackTarFilesystem_RejectsSymlinkEscape(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "sub/link",
		Typeflag: tar.TypeSymlink,
		Linkname: "../../outside",
	}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := unpackTarFilesystem(&buf, dest); err == nil {
		t.Fatal("expected error for escaping symlink")
	}
}

func TestUnpackTarFilesystem_RejectsChainedSymlinkEscape(t *testing.T) {
	dest := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dest, "configs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dest, "configs", "vault"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../..", filepath.Join(dest, "configs", "vault", "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("vault/escape", filepath.Join(dest, "configs", "pivot")); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "configs/pivot/secret.txt",
		Typeflag: tar.TypeReg,
		Mode:     0o644,
		Size:     3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("bad")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dest, "configs", "pivot", "secret.txt")
	if err := assertResolvedWithinDest(dest, target); err == nil {
		t.Fatal("expected assertResolvedWithinDest error for chained symlink escape")
	}
	if err := unpackTarFilesystem(&buf, dest); err == nil {
		t.Fatal("expected error for chained symlink escape")
	}
}

func TestUnpackTarFilesystem_AllowsInBoundsSymlink(t *testing.T) {
	dest := t.TempDir()
	targetFile := filepath.Join(dest, "configs", "catalog.yaml")
	if err := os.MkdirAll(filepath.Dir(targetFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetFile, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "configs/link",
		Typeflag: tar.TypeSymlink,
		Linkname: "catalog.yaml",
	}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unpackTarFilesystem(&buf, dest); err != nil {
		t.Fatalf("unpackTarFilesystem: %v", err)
	}
	linkPath := filepath.Join(dest, "configs", "link")
	if st, err := os.Lstat(linkPath); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected symlink at %s", linkPath)
	}
}

func TestCatalogDirFromExtractRoot(t *testing.T) {
	root := t.TempDir()
	got, err := catalogDirFromExtractRoot(root, "/configs")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(root, "configs")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	_, err = catalogDirFromExtractRoot(root, "../../../../etc")
	if err == nil {
		t.Fatal("expected error for path escape")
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
}
