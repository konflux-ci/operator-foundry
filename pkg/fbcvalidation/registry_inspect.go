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
	_ "crypto/sha256" // registers sha256 for opencontainers/go-digest
	"encoding/json"
	"fmt"
	"strings"

	imagepkg "github.com/konflux-ci/operator-foundry/pkg/image"
	"github.com/opencontainers/go-digest"
	cimage "go.podman.io/image/v5/image"
	"go.podman.io/image/v5/manifest"
	"go.podman.io/image/v5/types"
)

// containersImageInspector reads image metadata with containers/image.
// Registry auth uses the same default system context as image extract.
type containersImageInspector struct {
	open imageSourceOpener
}

func newContainersImageInspector() imagepkg.ImageInspector {
	return &containersImageInspector{open: openDockerImageSource}
}

// Inspect reads architecture, labels, and the manifest digest.
// FromSource checks a digest in the source reference before the config is read.
func (c *containersImageInspector) Inspect(ctx context.Context, imageRef string) (*imagepkg.InspectResult, error) {
	src, raw, _, err := c.readManifest(ctx, imageRef, imagepkg.ErrImageFetchFailed)
	if err != nil {
		return nil, err
	}
	_, arch, labels, err := imageConfig(ctx, src)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", imagepkg.ErrImageFetchFailed, err)
	}
	return &imagepkg.InspectResult{
		Digest:       digest.FromBytes(raw).String(),
		Architecture: arch,
		Labels:       labels,
	}, nil
}

// InspectRaw returns the manifest bytes from the registry.
// Annotations are left on those bytes for the caller to read.
func (c *containersImageInspector) InspectRaw(ctx context.Context, imageRef string) (json.RawMessage, error) {
	src, raw, _, err := c.readManifest(ctx, imageRef, imagepkg.ErrRawInspectFailed)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	return json.RawMessage(raw), nil
}

// GetManifests returns manifest digests keyed by lowercase os/architecture.
// An index is parsed as a list. FromSource is not used for a list because it
// selects one platform instead of returning every instance.
func (c *containersImageInspector) GetManifests(ctx context.Context, imageRef string) (map[string]string, error) {
	src, raw, mime, err := c.readManifest(ctx, imageRef, imagepkg.ErrRawInspectFailed)
	if err != nil {
		return nil, err
	}
	if manifest.MIMETypeIsMultiImage(mime) {
		defer func() { _ = src.Close() }()
		return manifestsFromList(raw, mime)
	}

	osName, arch, _, err := imageConfig(ctx, src)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", imagepkg.ErrManifestInspectFailed, err)
	}
	key := manifestPlatformKey(osName, arch)
	if key == "" {
		return nil, imagepkg.ErrMissingArchDigest
	}
	return map[string]string{key: digest.FromBytes(raw).String()}, nil
}

// readManifest returns the manifest bytes for imageRef.
// UnparsedInstance checks a digest in the reference before those bytes are used.
func (c *containersImageInspector) readManifest(ctx context.Context, imageRef string, sentinel error) (types.ImageSource, []byte, string, error) {
	parsed, err := dockerImageReference(imageRef)
	if err != nil {
		return nil, nil, "", err
	}
	src, err := c.open(ctx, parsed, defaultSystemContext())
	if err != nil {
		return nil, nil, "", fmt.Errorf("%w: open image source %q: %w", sentinel, imageRef, err)
	}
	raw, mime, err := cimage.UnparsedInstance(src, nil).Manifest(ctx)
	if err != nil {
		_ = src.Close()
		return nil, nil, "", fmt.Errorf("%w: read manifest %q: %w", sentinel, imageRef, err)
	}
	return src, raw, mime, nil
}

func imageConfig(ctx context.Context, src types.ImageSource) (osName, arch string, labels map[string]string, err error) {
	img, err := imageFromSource(ctx, src)
	if err != nil {
		return "", "", nil, err
	}
	defer func() { _ = img.Close() }()
	cfg, err := img.OCIConfig(ctx)
	if err != nil {
		return "", "", nil, err
	}
	return cfg.OS, cfg.Architecture, cfg.Config.Labels, nil
}

func imageFromSource(ctx context.Context, src types.ImageSource) (types.ImageCloser, error) {
	img, err := cimage.FromSource(ctx, defaultSystemContext(), src)
	if err != nil {
		_ = src.Close()
		return nil, err
	}
	return img, nil
}

// indexManifestLine is one manifests entry. The same digest can appear on more
// than one line, so each line is read on its own instead of looked up by digest.
type indexManifestLine struct {
	Digest   string `json:"digest"`
	Platform *struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
	} `json:"platform"`
}

func manifestsFromList(raw []byte, mime string) (map[string]string, error) {
	if _, err := manifest.ListFromBlob(raw, mime); err != nil {
		return nil, fmt.Errorf("%w: %w", imagepkg.ErrRawManifestParseFailed, err)
	}
	var index struct {
		Manifests []indexManifestLine `json:"manifests"`
	}
	if err := json.Unmarshal(raw, &index); err != nil {
		return nil, fmt.Errorf("%w: %w", imagepkg.ErrRawManifestParseFailed, err)
	}
	result := make(map[string]string)
	for _, entry := range index.Manifests {
		if entry.Platform == nil {
			continue
		}
		key := manifestPlatformKey(entry.Platform.OS, entry.Platform.Architecture)
		if key == "" {
			continue
		}
		result[key] = entry.Digest
	}
	if len(result) == 0 {
		return nil, imagepkg.ErrNoUsableManifests
	}
	return result, nil
}

func manifestPlatformKey(osName, arch string) string {
	if osName == "" || arch == "" {
		return ""
	}
	return strings.ToLower(osName + "/" + arch)
}
