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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	imagepkg "github.com/konflux-ci/operator-foundry/pkg/image"
	"github.com/opencontainers/go-digest"
	"go.podman.io/image/v5/types"
)

func TestContainersImageInspector_SingleImage(t *testing.T) {
	config := []byte(`{"architecture":"amd64","os":"linux","config":{"Labels":{"operators.operatorframework.io.index.configs.v1":"/configs"}}}`)
	src, manifest := ociImageSource(t, "registry.example/foo:tag", config, map[string]string{
		"org.opencontainers.image.base.name": "registry.example/base:v1",
	})
	insp := &containersImageInspector{open: src.open}
	const ref = "registry.example/foo:tag"

	raw, err := insp.InspectRaw(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, manifest) || !bytes.Contains(raw, []byte("org.opencontainers.image.base.name")) {
		t.Fatalf("raw manifest = %s, want original bytes with the base image annotation", raw)
	}

	got, err := insp.Inspect(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	wantDigest := digest.FromBytes(manifest).String()
	if got.Digest != wantDigest || got.Architecture != "amd64" || got.Labels[labelFBCIndexConfigs] != "/configs" {
		t.Fatalf("inspect = %+v, want digest %s arch amd64 catalog label", got, wantDigest)
	}

	manifests, err := insp.GetManifests(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifests) != 1 || manifests["linux/amd64"] != wantDigest {
		t.Fatalf("manifests = %#v, want linux/amd64 %s", manifests, wantDigest)
	}
}

func TestContainersImageInspector_Index(t *testing.T) {
	const mime = "application/vnd.oci.image.index.v1+json"
	const ref = "registry.example/foo:tag"
	amd64Digest := "sha256:" + strings.Repeat("11", 32)
	arm64Digest := "sha256:" + strings.Repeat("22", 32)
	raw := listManifest(t, mime, []map[string]any{
		listEntry(amd64Digest, map[string]any{"architecture": "AMD64", "os": "Linux"}),
		listEntry(arm64Digest, map[string]any{"architecture": "arm64", "os": "linux"}),
		listEntry("sha256:"+strings.Repeat("33", 32), nil),
		listEntry("sha256:"+strings.Repeat("44", 32), map[string]any{"architecture": "", "os": "linux"}),
	})
	insp := &containersImageInspector{open: staticManifestSource(t, ref, raw, mime).open}

	got, err := insp.GetManifests(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["linux/amd64"] != amd64Digest || got["linux/arm64"] != arm64Digest {
		t.Fatalf("manifests = %#v", got)
	}

	empty := listManifest(t, mime, []map[string]any{
		listEntry("sha256:"+strings.Repeat("33", 32), nil),
	})
	insp = &containersImageInspector{open: staticManifestSource(t, ref, empty, mime).open}
	if _, err := insp.GetManifests(t.Context(), ref); !errors.Is(err, imagepkg.ErrNoUsableManifests) {
		t.Fatalf("err = %v, want ErrNoUsableManifests", err)
	}
}

func TestContainersImageInspector_IndexKeepsAMD64WithRepeatedDigest(t *testing.T) {
	const mime = "application/vnd.oci.image.index.v1+json"
	_, child := ociImageSource(t, "registry.example/foo:amd64", []byte(`{"architecture":"amd64","os":"linux"}`), nil)
	want := digest.FromBytes(child).String()

	withoutPlatform := listEntry(want, nil)
	withoutPlatform["size"] = len(child)
	withPlatform := listEntry(want, map[string]any{"architecture": "amd64", "os": "linux"})
	withPlatform["size"] = len(child)

	check := func(t *testing.T, entries []map[string]any) {
		t.Helper()
		raw := listManifest(t, mime, entries)
		ref := "registry.example/foo@" + digest.FromBytes(raw).String()
		inspector := &containersImageInspector{open: staticManifestSource(t, ref, raw, mime).open}
		got, err := inspector.GetManifests(t.Context(), ref)
		if err != nil || got["linux/amd64"] != want {
			t.Fatalf("GetManifests = %v, %v; want linux/amd64 digest %s and no error", got, err, want)
		}
	}
	check(t, []map[string]any{withoutPlatform, withPlatform})
	check(t, []map[string]any{withPlatform, withoutPlatform})
}

func TestContainersImageInspector_MissingArchitecture(t *testing.T) {
	const ref = "registry.example/foo:tag"
	src, _ := ociImageSource(t, ref, []byte(`{"architecture":"","os":"linux"}`), nil)
	insp := &containersImageInspector{open: src.open}

	_, err := insp.GetManifests(t.Context(), ref)
	if !errors.Is(err, imagepkg.ErrMissingArchDigest) {
		t.Fatalf("err = %v, want ErrMissingArchDigest", err)
	}
}

func TestContainersImageInspector_FetchErrors(t *testing.T) {
	const ref = "registry.example/foo:tag"
	openFail := &containersImageInspector{
		open: func(context.Context, types.ImageReference, *types.SystemContext) (types.ImageSource, error) {
			return nil, errors.New("refused")
		},
	}
	if _, err := openFail.Inspect(t.Context(), ref); !errors.Is(err, imagepkg.ErrImageFetchFailed) || !strings.Contains(err.Error(), "open image source") {
		t.Fatalf("Inspect err = %v, want open failure", err)
	}
	if _, err := openFail.GetManifests(t.Context(), ref); !errors.Is(err, imagepkg.ErrRawInspectFailed) {
		t.Fatalf("GetManifests err = %v, want raw fetch failure", err)
	}

	src := layerSource(t, []byte("unused"), errors.New("manifest failed"), nil)
	manifestFail := &containersImageInspector{open: src.open}
	if _, err := manifestFail.InspectRaw(t.Context(), ref); !errors.Is(err, imagepkg.ErrRawInspectFailed) || !strings.Contains(err.Error(), "read manifest") {
		t.Fatalf("InspectRaw err = %v, want read manifest", err)
	}
}

func TestContainersImageInspector_DigestMismatch(t *testing.T) {
	const ref = "registry.example/foo:tag"
	src, _ := ociImageSource(t, ref, []byte(`{"architecture":"amd64","os":"linux"}`), nil)
	badRef := "registry.example/foo@sha256:" + strings.Repeat("ab", 32)
	parsed, err := dockerImageReference(badRef)
	if err != nil {
		t.Fatal(err)
	}
	src.ref = parsed
	src.blobs = nil
	insp := &containersImageInspector{open: src.open}

	_, err = insp.InspectRaw(t.Context(), badRef)
	if err == nil || !errors.Is(err, imagepkg.ErrRawInspectFailed) || !strings.Contains(err.Error(), "Manifest does not match") {
		t.Fatalf("InspectRaw err = %v, want digest mismatch", err)
	}
	_, err = insp.GetManifests(t.Context(), badRef)
	if err == nil || !errors.Is(err, imagepkg.ErrRawInspectFailed) || !strings.Contains(err.Error(), "Manifest does not match") {
		t.Fatalf("GetManifests err = %v, want digest mismatch", err)
	}
	_, err = insp.Inspect(t.Context(), badRef)
	if err == nil || !errors.Is(err, imagepkg.ErrImageFetchFailed) || !strings.Contains(err.Error(), "Manifest does not match") {
		t.Fatalf("Inspect err = %v, want digest mismatch", err)
	}
	if strings.Contains(err.Error(), "missing blob") {
		t.Fatalf("err = %v, digest mismatch must happen before the config blob is read", err)
	}
}

func TestContainersImageInspector_RejectsEmptyReference(t *testing.T) {
	insp := &containersImageInspector{open: func(context.Context, types.ImageReference, *types.SystemContext) (types.ImageSource, error) {
		t.Fatal("empty reference must fail before the image source is opened")
		return nil, nil
	}}
	_, err := insp.InspectRaw(t.Context(), " ")
	if err == nil || !strings.Contains(err.Error(), "image reference is empty") {
		t.Fatalf("err = %v, want empty image reference", err)
	}
}

func TestContainersImageInspector_ConfigReadError(t *testing.T) {
	const ref = "registry.example/foo:tag"
	src, _ := ociImageSource(t, ref, []byte(`{"architecture":"amd64","os":"linux"}`), nil)
	src.blobs = map[string][]byte{}
	insp := &containersImageInspector{open: src.open}

	_, err := insp.Inspect(t.Context(), ref)
	if err == nil || !errors.Is(err, imagepkg.ErrImageFetchFailed) || strings.Contains(err.Error(), "read manifest") {
		t.Fatalf("Inspect err = %v, want config read failure", err)
	}
	_, err = insp.GetManifests(t.Context(), ref)
	if err == nil || !errors.Is(err, imagepkg.ErrManifestInspectFailed) {
		t.Fatalf("GetManifests err = %v, want manifest inspect failure", err)
	}
}

func TestContainersImageInspector_InvalidList(t *testing.T) {
	const mime = "application/vnd.oci.image.index.v1+json"
	const ref = "registry.example/foo:tag"
	src := staticManifestSource(t, ref, []byte("not-json"), mime)
	insp := &containersImageInspector{open: src.open}

	_, err := insp.GetManifests(t.Context(), ref)
	if !errors.Is(err, imagepkg.ErrRawManifestParseFailed) {
		t.Fatalf("err = %v, want manifest parse failure", err)
	}
}

func staticManifestSource(t *testing.T, ref string, manifest []byte, mime string) *fakeLayerSource {
	t.Helper()
	parsed, err := dockerImageReference(ref)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeLayerSource{
		ref:      parsed,
		manifest: manifest,
		mime:     mime,
		blobs:    map[string][]byte{},
	}
}

func ociImageSource(t *testing.T, ref string, config []byte, annotations map[string]string) (*fakeLayerSource, []byte) {
	t.Helper()
	layer := []byte("layer")
	configDigest := digest.FromBytes(config)
	layerDigest := digest.FromBytes(layer)
	doc := map[string]any{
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
	}
	if annotations != nil {
		doc["annotations"] = annotations
	}
	manifest, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	src := staticManifestSource(t, ref, manifest, "application/vnd.oci.image.manifest.v1+json")
	src.blobs[configDigest.String()] = config
	src.blobs[layerDigest.String()] = layer
	return src, manifest
}

func listManifest(t *testing.T, mime string, manifests []map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     mime,
		"manifests":     manifests,
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func listEntry(digest string, platform map[string]any) map[string]any {
	entry := map[string]any{
		"mediaType": "application/vnd.oci.image.manifest.v1+json",
		"size":      1,
		"digest":    digest,
	}
	if platform != nil {
		entry["platform"] = platform
	}
	return entry
}
