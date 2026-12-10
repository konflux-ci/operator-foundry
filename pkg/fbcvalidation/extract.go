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
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/go-containerregistry/pkg/v1/remote"
	umocilayer "github.com/opencontainers/umoci/oci/layer"
	"go.podman.io/image/v5/docker"
	cimage "go.podman.io/image/v5/image"
	"go.podman.io/image/v5/pkg/blobinfocache/memory"
	"go.podman.io/image/v5/pkg/compression"
	"go.podman.io/image/v5/types"
)

// directoryMode is the mode for directories created during FBC validation.
const directoryMode = 0o755

// imageSourceOpener opens a containers/image source for an already parsed reference.
type imageSourceOpener func(ctx context.Context, ref types.ImageReference, sys *types.SystemContext) (types.ImageSource, error)

// ExtractFBCImageFilesystem pulls imageRef with containers/image and unpacks
// each layer, oldest first, into destDir.
//
// remote.Option values are ignored. Registry auth comes from the default
// containers/image system context, which can hold more than one credential for
// the same registry. Layers are applied with umoci's rootless UnpackLayer so a
// whiteout and a replacement file in the same layer both take effect
// (.wh.configs followed by configs/new.yaml keeps configs/new.yaml).
func ExtractFBCImageFilesystem(ctx context.Context, imageRef, destDir string, _ ...remote.Option) error {
	return extractFBCImageFilesystem(ctx, imageRef, destDir, openDockerImageSource)
}

func openDockerImageSource(ctx context.Context, ref types.ImageReference, sys *types.SystemContext) (types.ImageSource, error) {
	return ref.NewImageSource(ctx, sys)
}

func extractFBCImageFilesystem(ctx context.Context, imageRef, destDir string, open imageSourceOpener) error {
	parsed, err := dockerImageReference(imageRef)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(destDir, directoryMode); err != nil {
		return fmt.Errorf("create extract directory: %w", err)
	}

	// Empty context uses containers/image defaults (docker config and
	// containers auth), including multiple logins for one registry host.
	sys := &types.SystemContext{}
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
	for i, info := range img.LayerInfos() {
		if err := unpackImageLayer(ctx, src, destDir, info, cache); err != nil {
			return fmt.Errorf("unpack layer %d of %q: %w", i, imageRef, err)
		}
	}
	return nil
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

func unpackImageLayer(ctx context.Context, src types.ImageSource, destDir string, info types.BlobInfo, cache types.BlobInfoCache) error {
	blob, _, err := src.GetBlob(ctx, info, cache)
	if err != nil {
		return fmt.Errorf("fetch blob %s: %w", info.Digest, err)
	}
	defer func() {
		_ = blob.Close()
	}()

	plain, _, err := compression.AutoDecompress(blob)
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
