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
	"context"
	_ "crypto/sha256" // registers sha256 for opencontainers/go-digest
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/opencontainers/go-digest"
	umocilayer "github.com/opencontainers/umoci/oci/layer"
	"go.podman.io/image/v5/docker"
	cimage "go.podman.io/image/v5/image"
	"go.podman.io/image/v5/pkg/blobinfocache/memory"
	"go.podman.io/image/v5/pkg/compression"
	"go.podman.io/image/v5/types"
)

// directoryMode is the mode for directories created during FBC validation.
const directoryMode = 0o755

// maxExtractBytes is the unpacked size allowed for every layer together.
const maxExtractBytes int64 = 1 << 30

// imageSourceOpener opens a containers/image source for an already parsed reference.
type imageSourceOpener func(ctx context.Context, ref types.ImageReference, sys *types.SystemContext) (types.ImageSource, error)

// ExtractFBCImageFilesystem pulls imageRef with containers/image and unpacks
// each layer, oldest first, into destDir.
//
// Registry auth comes from the default containers/image system context, which
// can hold more than one credential for the same registry. Layers are applied
// with umoci's rootless UnpackLayer so a whiteout and a replacement file in
// the same layer both take effect (.wh.configs followed by configs/new.yaml
// keeps configs/new.yaml).
// Each layer blob is hashed from a temporary file and checked against its digest before it is unpacked.
func ExtractFBCImageFilesystem(ctx context.Context, imageRef, destDir string) error {
	return extractFBCImageFilesystem(ctx, imageRef, destDir, openDockerImageSource, maxExtractBytes)
}

func openDockerImageSource(ctx context.Context, ref types.ImageReference, sys *types.SystemContext) (types.ImageSource, error) {
	return ref.NewImageSource(ctx, sys)
}

// defaultSystemContext uses containers/image defaults: the docker config and
// containers auth, including multiple logins for one registry host.
func defaultSystemContext() *types.SystemContext {
	return &types.SystemContext{}
}

func extractFBCImageFilesystem(ctx context.Context, imageRef, destDir string, open imageSourceOpener, maxBytes int64) error {
	parsed, err := dockerImageReference(imageRef)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(destDir, directoryMode); err != nil {
		return fmt.Errorf("create extract directory: %w", err)
	}

	sys := defaultSystemContext()
	src, err := open(ctx, parsed, sys)
	if err != nil {
		return fmt.Errorf("open image source %q: %w", imageRef, err)
	}
	img, err := cimage.FromSource(ctx, sys, src)
	if err != nil {
		_ = src.Close()
		return fmt.Errorf("read image %q: %w", imageRef, err)
	}
	defer func() {
		_ = img.Close()
	}()

	// containers/image records blob locations and does not accept a nil cache.
	cache := memory.New()
	// LayerInfos is ordered root layer first, then each successive layer.
	var used int64
	for i, info := range img.LayerInfos() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := unpackImageLayer(ctx, src, destDir, info, cache, used, maxBytes); err != nil {
			if _, ok := err.(*extractLimitError); ok {
				return err
			}
			return fmt.Errorf("unpack layer %d of %q: %w", i, imageRef, err)
		}
		measured, err := checkExtractSize(destDir, maxBytes)
		if err != nil {
			return err
		}
		used = measured
	}
	return nil
}

// extractLimitError is returned when unpacked files would pass maxBytes.
type extractLimitError struct {
	total int64
	limit int64
}

func (e *extractLimitError) Error() string {
	return fmt.Sprintf("extract size %d exceeds limit %d", e.total, e.limit)
}

func overExtractLimit(used, added, maxBytes int64) bool {
	if used > maxBytes {
		return true
	}
	return added > maxBytes-used
}

func extractTotal(used, added int64) int64 {
	if used > math.MaxInt64-added {
		return math.MaxInt64
	}
	return used + added
}

// checkExtractSize adds up regular files under destDir. Symlinks are not followed.
// The total includes every layer unpacked so far.
func checkExtractSize(destDir string, maxBytes int64) (int64, error) {
	total, err := measureExtractSize(destDir)
	if err != nil {
		return 0, err
	}
	if total > maxBytes {
		return total, &extractLimitError{total: total, limit: maxBytes}
	}
	return total, nil
}

func measureExtractSize(destDir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(destDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil {
			return err
		}
		if err := pathWithinDest(destDir, path); err != nil {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("measure extract size: %w", err)
	}
	return total, nil
}

// regularFileBytes sums the sizes of regular files declared in a layer tar.
// The tar is not written to disk.
func regularFileBytes(r io.Reader) (int64, error) {
	tr := tar.NewReader(r)
	var total int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return 0, fmt.Errorf("read layer tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if hdr.Size < 0 || total > math.MaxInt64-hdr.Size {
			return 0, fmt.Errorf("layer file %q size overflows", hdr.Name)
		}
		total += hdr.Size
	}
}

func dockerImageReference(imageRef string) (types.ImageReference, error) {
	ref := strings.TrimSpace(imageRef)
	ref = strings.TrimPrefix(ref, "docker://")
	if ref == "" {
		return nil, fmt.Errorf("image reference is empty")
	}
	parsed, err := docker.ParseReference("//" + ref)
	if err != nil {
		return nil, fmt.Errorf("parse image reference %q: %w", imageRef, err)
	}
	return parsed, nil
}

func unpackImageLayer(ctx context.Context, src types.ImageSource, destDir string, info types.BlobInfo, cache types.BlobInfoCache, used, maxBytes int64) error {
	if err := info.Digest.Validate(); err != nil {
		return fmt.Errorf("layer digest %q: %w", info.Digest, err)
	}
	blob, _, err := src.GetBlob(ctx, info, cache)
	if err != nil {
		return fmt.Errorf("fetch blob %s: %w", info.Digest, err)
	}
	defer func() {
		_ = blob.Close()
	}()

	layerFile, err := os.CreateTemp("", "fbc-validate-layer-")
	if err != nil {
		return fmt.Errorf("create layer file: %w", err)
	}
	defer func() {
		_ = layerFile.Close()
		_ = os.Remove(layerFile.Name())
	}()

	hasher := info.Digest.Algorithm().Hash()
	if _, err := io.Copy(layerFile, io.TeeReader(blob, hasher)); err != nil {
		return fmt.Errorf("read blob %s: %w", info.Digest, err)
	}
	if got := digest.NewDigest(info.Digest.Algorithm(), hasher); got != info.Digest {
		return fmt.Errorf("blob digest mismatch: got %s, want %s", got, info.Digest)
	}
	if _, err := layerFile.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind layer %s: %w", info.Digest, err)
	}

	plain, _, err := compression.AutoDecompress(layerFile)
	if err != nil {
		return fmt.Errorf("decompress blob %s: %w", info.Digest, err)
	}
	added, measureErr := regularFileBytes(plain)
	closeErr := plain.Close()
	if closeErr != nil {
		return fmt.Errorf("close layer %s: %w", info.Digest, closeErr)
	}
	if measureErr != nil {
		return fmt.Errorf("measure blob %s: %w", info.Digest, measureErr)
	}
	if overExtractLimit(used, added, maxBytes) {
		return &extractLimitError{total: extractTotal(used, added), limit: maxBytes}
	}
	if _, err := layerFile.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind layer %s: %w", info.Digest, err)
	}
	plain, _, err = compression.AutoDecompress(layerFile)
	if err != nil {
		return fmt.Errorf("decompress blob %s: %w", info.Digest, err)
	}
	defer func() {
		_ = plain.Close()
	}()

	if err := umocilayer.UnpackLayer(destDir, plain, rootlessUnpackOptions()); err != nil {
		return fmt.Errorf("apply blob %s: %w", info.Digest, err)
	}
	return nil
}

func rootlessUnpackOptions() *umocilayer.UnpackOptions {
	return &umocilayer.UnpackOptions{
		OnDiskFormat: umocilayer.DirRootfs{
			MapOptions: umocilayer.MapOptions{Rootless: true},
		},
	}
}

func catalogDirFromExtractRoot(extractRoot, catalogConfigPath string) (string, error) {
	rel := strings.TrimPrefix(strings.TrimSpace(catalogConfigPath), "/")
	catalogDir := filepath.Join(extractRoot, rel)
	if err := pathWithinDest(extractRoot, catalogDir); err != nil {
		return "", fmt.Errorf("catalog config path %q: %w", catalogConfigPath, err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(extractRoot)
	if err != nil {
		return "", fmt.Errorf("resolve extract root: %w", err)
	}
	resolvedCatalog, err := filepath.EvalSymlinks(catalogDir)
	if err != nil {
		return "", fmt.Errorf("resolve catalog directory %q: %w", catalogConfigPath, err)
	}
	if err := pathWithinDest(resolvedRoot, resolvedCatalog); err != nil {
		return "", fmt.Errorf("catalog config path %q: %w", catalogConfigPath, err)
	}
	return resolvedCatalog, nil
}

func validateCatalogDirNonEmpty(catalogDir string) error {
	entries, err := os.ReadDir(catalogDir)
	if err != nil {
		return fmt.Errorf("read catalog directory %q: %w", catalogDir, err)
	}
	if len(entries) == 0 {
		return fmt.Errorf("catalog directory %q is empty", catalogDir)
	}
	return nil
}

func pathWithinDest(destDir, absPath string) error {
	cleanDest := filepath.Clean(destDir)
	clean := filepath.Clean(absPath)
	if clean != cleanDest && !strings.HasPrefix(clean, cleanDest+string(os.PathSeparator)) {
		return fmt.Errorf("path %q escapes destination %q", absPath, destDir)
	}
	return nil
}
