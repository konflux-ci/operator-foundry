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

package catalog

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/konflux-ci/operator-foundry/pkg/image"
)

const (
	testExecutableMode         = 0o700
	testImage                  = "quay.io/example/index:v1"
	testDigest                 = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	testPayload                = "{\"schema\":\"olm.package\",\"name\":\"example\"}\n"
	testOPMBinaryHash          = "017b91967e57be58a829be2c904eb9b87d95a08d9e8a3eb4a195de8dfc9027cc"
	testOPMBinaryHashCachePath = "opm-binaries-sha256/" + testOPMBinaryHash
	// Expected SHA-256 cache prefixes for quay.io/example/index and localhost:5000/example/index.
	testRepositoryCachePath   = testOPMBinaryHashCachePath + "/repositories-sha256/c43e683059d2605481b2596467e290717b14752a7ee70163b6f8ea1aff2096fd"
	testRegistryPortCachePath = testOPMBinaryHashCachePath + "/repositories-sha256/047cf8f3e5a55f861244b86ca83cb199a41e3e8c36b464848c4f8e4db0f9b6cb"

	testRetryCancelTimeout  = 2 * time.Second
	testRunnerStartTimeout  = 5 * time.Second
	testCancellationTimeout = 3 * time.Second
)

// An uncached image is rendered once and saved at the expected cache path for its reference format.
//
// Cache paths share the prefix <cacheDir>/opm-binaries-sha256/<opm-binary-hash>/repositories-sha256/<repository-hash>/_refs/:
//   - No tag or digest: untagged/no-digest/catalog.
//   - Tag only: tagged-base32/<encoded-tag>/no-digest/catalog.
//   - Digest only: untagged/digest/<digest>/catalog.
//   - Tag and digest: tagged-base32/<encoded-tag>/digest/<digest>/catalog.
func TestRenderOPM_CacheMiss(t *testing.T) {
	cases := []struct {
		name, target, relativePath string
	}{
		{"untagged", "quay.io/example/index", testRepositoryCachePath + "/_refs/untagged/no-digest/catalog"},
		{"tag", testImage, testRepositoryCachePath + "/_refs/tagged-base32/oyyq/no-digest/catalog"},
		{"digest", "quay.io/example/index@" + testDigest, testRepositoryCachePath + "/_refs/untagged/digest/" + testDigest + "/catalog"},
		{"tag and digest", testImage + "@" + testDigest, testRepositoryCachePath + "/_refs/tagged-base32/oyyq/digest/" + testDigest + "/catalog"},
		{"registry port", "localhost:5000/example/index:v1", testRegistryPortCachePath + "/_refs/tagged-base32/oyyq/no-digest/catalog"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{payload: testPayload}
			cacheDir := filepath.Join(t.TempDir(), "new_cache")
			got, err := renderOPM(t.Context(), tc.target, cacheDir, Config{}, runner)
			if err != nil {
				t.Fatalf("renderOPM: %v", err)
			}
			want := filepath.Join(cacheDir, filepath.FromSlash(tc.relativePath))
			if got != want {
				t.Fatalf("result path = %q, want %q", got, want)
			}
			assertContents(t, got, testPayload)
			runner.assertCalls(t, tc.target)
			assertFiles(t, cacheDir, want)
		})
	}
}

// An existing cached result is returned unchanged without rendering or creating extra files.
func TestRenderOPM_CacheHit(t *testing.T) {
	runner := &fakeRunner{}
	cacheDir := t.TempDir()
	want := imageCatalogPath(cacheDir)
	writeTestFile(t, want, "previous successful render", testFileMode)

	got, err := renderOPM(t.Context(), testImage, cacheDir, Config{}, runner)
	if err != nil {
		t.Fatalf("renderOPM: %v", err)
	}
	if got != want {
		t.Fatalf("result path = %q, want %q", got, want)
	}
	assertContents(t, got, "previous successful render")
	runner.assertBinaryHashCalls(t, 1)
	runner.assertCalls(t)
	assertFiles(t, cacheDir, want)
}

// Invalid retry settings are rejected even when a rendered catalog already exists in cache.
func TestRenderOPM_CacheHitRejectsInvalidRetrySettings(t *testing.T) {
	runner := &fakeRunner{}
	cacheDir := t.TempDir()
	want := imageCatalogPath(cacheDir)
	writeTestFile(t, want, "previous successful render", testFileMode)

	got, err := renderOPM(t.Context(), testImage, cacheDir, Config{RetryCount: -1}, runner)
	if err == nil || got != "" {
		t.Fatalf("cache hit with invalid retry settings = (%q, %v), want empty path and error", got, err)
	}
	if !errors.Is(err, ErrInvalidRetryCount) {
		t.Errorf("configuration error = %v, want %v", err, ErrInvalidRetryCount)
	}
	assertContents(t, want, "previous successful render")
	runner.assertBinaryHashCalls(t, 0)
	runner.assertCalls(t)
	assertFiles(t, cacheDir, want)
}

// The same image rendered with different OPM binary hashes must use separate cache entries.
func TestRenderOPM_CacheIsIsolatedByOPMBinaryHash(t *testing.T) {
	cacheDir := t.TempDir()

	firstRunner := &fakeRunner{binaryHash: strings.Repeat("1", sha256.Size*2), payload: "rendered by first binary"}
	firstPath, err := renderOPM(t.Context(), testImage, cacheDir, Config{}, firstRunner)
	if err != nil {
		t.Fatalf("first render: %v", err)
	}

	secondRunner := &fakeRunner{binaryHash: strings.Repeat("2", sha256.Size*2), payload: "rendered by second binary"}
	secondPath, err := renderOPM(t.Context(), testImage, cacheDir, Config{}, secondRunner)
	if err != nil {
		t.Fatalf("second render: %v", err)
	}

	if firstPath == secondPath {
		t.Fatalf("cache path must include OPM binary hash, got same path %q", firstPath)
	}
	assertContents(t, firstPath, "rendered by first binary")
	assertContents(t, secondPath, "rendered by second binary")
	firstRunner.assertCalls(t, testImage)
	secondRunner.assertCalls(t, testImage)
	assertFiles(t, cacheDir, firstPath, secondPath)
}

// The same image rendered with the same OPM binary hash reuses the binary-scoped cache entry.
func TestRenderOPM_SameOPMBinaryHashReusesCache(t *testing.T) {
	cacheDir := t.TempDir()

	firstRunner := &fakeRunner{binaryHash: strings.Repeat("1", sha256.Size*2), payload: "rendered by first binary"}
	firstPath, err := renderOPM(t.Context(), testImage, cacheDir, Config{}, firstRunner)
	if err != nil {
		t.Fatalf("first render: %v", err)
	}

	secondRunner := &fakeRunner{binaryHash: strings.Repeat("1", sha256.Size*2)}
	secondPath, err := renderOPM(t.Context(), testImage, cacheDir, Config{}, secondRunner)
	if err != nil {
		t.Fatalf("second render: %v", err)
	}
	if secondPath != firstPath {
		t.Fatalf("cached path = %q, want %q", secondPath, firstPath)
	}
	assertContents(t, secondPath, "rendered by first binary")
	secondRunner.assertBinaryHashCalls(t, 1)
	secondRunner.assertCalls(t)
	assertFiles(t, cacheDir, firstPath)
}

// A long image reference must render and reuse its cache even when its registry exists locally.
func TestRenderOPM_LongImageReference(t *testing.T) {
	runner := &fakeRunner{payload: testPayload}
	t.Chdir(t.TempDir())
	if err := os.Mkdir("quay.io", testDirectoryMode); err != nil {
		t.Fatal(err)
	}
	repository := strings.Repeat("r", 100)
	tag := strings.Repeat("t", 128)

	target := "quay.io/" + repository + ":" + tag + "@" + testDigest
	cacheDir := t.TempDir()
	want := filepath.Join(cacheDir, filepath.FromSlash(testOPMBinaryHashCachePath), "repositories-sha256", "17ec59b541607a89300cb3a1530da071837e277425c1bf3a7556042f1bf42ec9", "_refs", "tagged-base32", strings.Repeat("or2hi5du", 25)+"or2hi", "digest", testDigest, "catalog")
	for range 2 {
		got, err := renderOPM(t.Context(), target, cacheDir, Config{}, runner)
		if err != nil || got != want {
			t.Fatalf("long image render = (%q, %v), want %q", got, err, want)
		}
		assertContents(t, got, testPayload)
	}
	runner.assertCalls(t, target)
	assertFiles(t, cacheDir, want)
}

// Cache paths must hash the repository identity, encode tags, and reject unsafe reference components.
func TestBuildRenderCachePath(t *testing.T) {
	const repository = "quay.io/example/index"
	cases := []struct {
		name, repository, tag, digest, relativePath string
	}{
		{"untagged", repository, "", "", testRepositoryCachePath + "/_refs/untagged/no-digest/catalog"},
		{"tag", repository, "v1", "", testRepositoryCachePath + "/_refs/tagged-base32/oyyq/no-digest/catalog"},
		{"digest", repository, "", testDigest, testRepositoryCachePath + "/_refs/untagged/digest/" + testDigest + "/catalog"},
		{"tag and digest", repository, "v1", testDigest, testRepositoryCachePath + "/_refs/tagged-base32/oyyq/digest/" + testDigest + "/catalog"},
		{"registry port", "localhost:5000/example/index", "v1", "", testRegistryPortCachePath + "/_refs/tagged-base32/oyyq/no-digest/catalog"},
		{"empty repository", "", "v1", "", ""},
		{"empty repository component", "quay.io/example//index", "v1", "", ""},
		{"repository dot", "quay.io/example/./index", "v1", "", ""},
		{"repository parent", "quay.io/example/a/../index", "v1", "", ""},
		{"repository escape", "quay.io/../../outside", "v1", "", ""},
		{"repository backslash", `quay.io/example/a\index`, "v1", "", ""},
		{"repository NUL", "quay.io/example/in\x00dex", "v1", "", ""},
		{"tag dot", repository, ".", "", ""},
		{"tag parent", repository, "..", "", ""},
		{"tag parent with digest", repository, "..", testDigest, ""},
		{"tag slash", repository, "v1/extra", "", ""},
		{"tag backslash", repository, `v1\extra`, "", ""},
		{"tag NUL", repository, "v1\x00", "", ""},
		{"digest dot", repository, "v1", ".", ""},
		{"digest parent", repository, "v1", "..", ""},
		{"digest slash", repository, "v1", testDigest + "/extra", ""},
		{"digest backslash", repository, "v1", testDigest + `\extra`, ""},
		{"digest NUL", repository, "v1", testDigest + "\x00", ""},
	}
	cacheDir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref := image.ParsedImageURL{RegistryRepository: tc.repository, Tag: tc.tag, Digest: tc.digest}
			got, err := buildRenderCachePath(cacheDir, testOPMBinaryHash, ref)
			if tc.relativePath == "" {
				if err == nil || got != "" {
					t.Fatalf("unsafe reference = (%q, %v), want empty path and error", got, err)
				}
				return
			}
			want := filepath.Join(cacheDir, filepath.FromSlash(tc.relativePath))
			if err != nil || got != want {
				t.Fatalf("cache path = (%q, %v), want %q", got, err, want)
			}
		})
	}
}

// Traversal must not create directories outside the cache or invoke the runner.
func TestRenderOPM_TraversalCannotEscapeCache(t *testing.T) {
	runner := &fakeRunner{}
	root := t.TempDir()
	cacheDir := filepath.Join(root, "cache")
	got, err := renderOPM(t.Context(), "quay.io/../../outside:v1", cacheDir, Config{}, runner)
	if err == nil || got != "" {
		t.Errorf("traversal reference = (%q, %v), want empty path and error", got, err)
	}
	// Check directories as well as files, including siblings outside cacheDir.
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("traversal reference created filesystem entries: %v", entries)
	}
	runner.assertCalls(t)
}

// Traversal must not alias a valid reference's existing cached result.
func TestRenderOPM_TraversalCannotReuseCache(t *testing.T) {
	runner := &fakeRunner{}
	cacheDir := t.TempDir()
	cached := imageCatalogPath(cacheDir)
	writeTestFile(t, cached, "previous successful render", testFileMode)

	got, err := renderOPM(t.Context(), "quay.io/example/a/../index:v1", cacheDir, Config{}, runner)
	if err == nil || got != "" {
		t.Errorf("traversal reference = (%q, %v), want empty path and error", got, err)
	}
	assertContents(t, cached, "previous successful render")
	assertFiles(t, cacheDir, cached)
	runner.assertCalls(t)
}

// Untagged and explicitly tagged images, including case variants and nested repositories, must coexist regardless of render order.
func TestRenderOPM_CachePathsDoNotCollide(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		name := "untagged first"
		if reverse {
			name = "tagged first"
		}
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{}
			cacheDir := t.TempDir()
			targets := []string{
				"quay.io/example/index",
				"quay.io/example/index:catalog",
				"quay.io/example/index:Catalog",
				"quay.io/example/index:untagged",
				"quay.io/example/index:_refs",
				"quay.io/example/index/catalog",
				"quay.io/example/index/_refs/untagged/no-digest/catalog",
				"quay.io/example/index@" + testDigest,
				"quay.io/example/index:catalog@" + testDigest,
				"quay.io/example/index:Catalog@" + testDigest,
			}
			if reverse {
				slices.Reverse(targets)
			}
			paths := make([]string, len(targets))
			for i, target := range targets {
				runner.payload = target
				path, err := renderOPM(t.Context(), target, cacheDir, Config{}, runner)
				if err != nil {
					t.Fatalf("render %q: %v", target, err)
				}
				for _, previous := range paths[:i] {
					if strings.EqualFold(previous, path) {
						t.Fatalf("cache paths collide under case folding: %q and %q", previous, path)
					}
				}
				paths[i] = path
			}
			for i, target := range targets {
				path, err := renderOPM(t.Context(), target, cacheDir, Config{}, runner)
				if err != nil || path != paths[i] {
					t.Fatalf("cached render %q = (%q, %v), want %q", target, path, err, paths[i])
				}
				assertContents(t, path, target)
			}
			runner.assertCalls(t, targets...)
			slices.Sort(paths)
			assertFiles(t, cacheDir, paths...)
		})
	}
}

// Local inputs are not supported by RenderOPM and fail image-reference validation without invoking OPM.
func TestRenderOPM_LocalInputIsInvalidImageReference(t *testing.T) {
	for _, kind := range []string{"file", "directory"} {
		t.Run(kind, func(t *testing.T) {
			runner := &fakeRunner{}
			t.Chdir(t.TempDir())
			target := "./local fbc/catalog.json"
			writeTestFile(t, target, testPayload, testFileMode)
			if kind == "directory" {
				target = "./local fbc"
			}
			cacheDir := t.TempDir()
			got, err := renderOPM(t.Context(), target, cacheDir, Config{}, runner)
			if got != "" || err == nil || !strings.Contains(err.Error(), "image reference") {
				t.Fatalf("local %s = (%q, %v), want empty path and image reference error", kind, got, err)
			}
			runner.assertCalls(t)
			assertFiles(t, cacheDir)
		})
	}
}

// A failed image render leaves no output files, and a later call can succeed for the same image.
func TestRenderOPM_FailedRenderCanRecover(t *testing.T) {
	runner := &fakeRunner{renders: []fakeRender{
		{payload: "partial output", shouldRetry: true, err: errors.New("mock render failed")},
		{payload: testPayload},
	}}
	cacheDir := t.TempDir()
	got, err := renderOPM(t.Context(), testImage, cacheDir, Config{}, runner)
	if err == nil || got != "" {
		t.Fatalf("failed render = (%q, %v), want empty path and error", got, err)
	}
	runner.assertCalls(t, testImage)
	assertFiles(t, cacheDir)

	got, err = renderOPM(t.Context(), testImage, cacheDir, Config{}, runner)
	if err != nil {
		t.Fatalf("render after previous failure: %v", err)
	}
	assertContents(t, got, testPayload)
	runner.assertCalls(t, testImage, testImage)
	assertFiles(t, cacheDir, got)
}

func TestRenderOPM_DoesNotCacheEmptyOutput(t *testing.T) {
	cacheDir := t.TempDir()
	runner := &fakeRunner{renders: []fakeRender{{payload: ""}}}

	path, err := renderOPM(t.Context(), testImage, cacheDir, Config{}, runner)
	if path != "" || !errors.Is(err, ErrEmptyOPMOutput) {
		t.Fatalf("renderOPM returned (%q, %v), want empty path and ErrEmptyOPMOutput", path, err)
	}
	runner.assertCalls(t, testImage)
	assertFiles(t, cacheDir)
}

// A successful retry replaces the failed attempt's partial output and leaves only the complete result.
func TestRenderOPM_RetryDiscardsPartialOutput(t *testing.T) {
	runner := &fakeRunner{renders: []fakeRender{
		{payload: "partial output", shouldRetry: true, err: errors.New("mock render failed")},
		{payload: testPayload},
	}}
	cacheDir := t.TempDir()
	got, err := renderOPM(t.Context(), testImage, cacheDir, Config{RetryCount: 1}, runner)
	if err != nil {
		t.Fatalf("renderOPM: %v", err)
	}
	assertContents(t, got, testPayload)
	runner.assertCalls(t, testImage, testImage)
	assertFiles(t, cacheDir, got)
}

// Persistent failures exhaust the configured retries and leave no output files.
func TestRenderOPM_RetryCount(t *testing.T) {
	for _, tc := range []struct {
		name              string
		retries, attempts int
	}{
		{"zero disables retries", 0, 1},
		{"configured retries", 2, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{payload: "partial output", shouldRetry: true, err: errors.New("mock render failed")}
			cacheDir := t.TempDir()
			got, err := renderOPM(t.Context(), testImage, cacheDir, Config{RetryCount: tc.retries}, runner)
			if err == nil || got != "" {
				t.Fatalf("exhausted retries = (%q, %v), want empty path and error", got, err)
			}
			wantCalls := make([]string, tc.attempts)
			for i := range wantCalls {
				wantCalls[i] = testImage
			}
			runner.assertCalls(t, wantCalls...)
			assertFiles(t, cacheDir)
		})
	}
}

// Retryable OPM binary hash failures use the configured retry policy before rendering.
func TestRenderOPM_RetriesBinaryHashDetection(t *testing.T) {
	runner := &fakeRunner{
		binaryHash:     strings.Repeat("3", sha256.Size*2),
		binaryHashErrs: []error{errors.New("mock binary hash failed")},
		payload:        testPayload,
	}
	cacheDir := t.TempDir()

	got, err := renderOPM(t.Context(), testImage, cacheDir, Config{RetryCount: 1}, runner)
	if err != nil {
		t.Fatalf("renderOPM: %v", err)
	}
	assertContents(t, got, testPayload)
	runner.assertBinaryHashCalls(t, 2)
	runner.assertCalls(t, testImage)
	assertFiles(t, cacheDir, got)
}

// Binary hash detection and rendering each receive the configured retry budget.
func TestRenderOPM_RetryBudgetAppliesPerPhase(t *testing.T) {
	runner := &fakeRunner{
		binaryHashErrs: []error{errors.New("mock binary hash failed")},
		renders: []fakeRender{
			{payload: "partial output", shouldRetry: true, err: errors.New("mock render failed")},
			{payload: testPayload},
		},
	}
	cacheDir := t.TempDir()

	got, err := renderOPM(t.Context(), testImage, cacheDir, Config{RetryCount: 1}, runner)
	if err != nil {
		t.Fatalf("renderOPM: %v", err)
	}
	assertContents(t, got, testPayload)
	runner.assertBinaryHashCalls(t, 2)
	runner.assertCalls(t, testImage, testImage)
	assertFiles(t, cacheDir, got)
}

// Empty OPM binary hash output is rejected without retrying or rendering.
func TestRenderOPM_EmptyOPMBinaryHashDoesNotRetryOrRender(t *testing.T) {
	runner := &fakeRunner{binaryHash: " \n\t "}
	cacheDir := t.TempDir()

	got, err := renderOPM(t.Context(), testImage, cacheDir, Config{RetryCount: 3}, runner)
	if err == nil || got != "" {
		t.Fatalf("empty binary hash = (%q, %v), want empty path and error", got, err)
	}
	if !errors.Is(err, ErrEmptyOPMBinaryHash) {
		t.Fatalf("empty binary hash error = %v, want %v", err, ErrEmptyOPMBinaryHash)
	}
	runner.assertBinaryHashCalls(t, 1)
	runner.assertCalls(t)
	assertFiles(t, cacheDir)
}

// The production runner uses the executable's content hash as its binary hash.
func TestExecOPMRunner_BinaryHashHashesExecutable(t *testing.T) {
	script := filepath.Join(t.TempDir(), "opm")
	writeTestFile(t, script, `#!/bin/sh
printf 'rendered'
`, testExecutableMode)

	data, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%x", sha256.Sum256(data))
	got, err := execOPMRunner{opmPath: script}.BinaryHash(t.Context())
	if err != nil || got != want {
		t.Fatalf("binary hash = (%q, %v), want %q", got, err, want)
	}
}

// Bare executable names are rejected because callers must provide a concrete OPM path.
func TestRenderOPM_RejectsBareExecutableName(t *testing.T) {
	start := time.Now()
	got, err := RenderOPM(t.Context(), testImage, "opm", t.TempDir(), Config{
		RetryCount:    2,
		RetryInterval: testRetryCancelTimeout,
	})
	if err == nil || got != "" || !strings.Contains(err.Error(), "path separator") {
		t.Fatalf("bare executable = (%q, %v), want empty path and path separator error", got, err)
	}
	if !errors.Is(err, errOPMBinaryPathNotExplicit) {
		t.Fatalf("bare executable error = %v, want %v", err, errOPMBinaryPathNotExplicit)
	}
	if elapsed := time.Since(start); elapsed >= testRetryCancelTimeout {
		t.Fatalf("bare executable took %s, want less than retry interval %s", elapsed, testRetryCancelTimeout)
	}
}

// Non-regular OPM paths are rejected before opening, without retrying.
func TestExecOPMRunner_BinaryHashRejectsNonRegularFiles(t *testing.T) {
	for _, tc := range []struct {
		name       string
		createPath func(t *testing.T) string
	}{
		{
			name: "directory",
			createPath: func(t *testing.T) string {
				return t.TempDir()
			},
		},
		{
			name: "fifo",
			createPath: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "opm")
				if err := syscall.Mkfifo(path, 0o600); err != nil {
					t.Fatalf("mkfifo: %v", err)
				}
				return path
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), testCancellationTimeout)
			defer cancel()

			got, err := execOPMRunner{opmPath: tc.createPath(t)}.BinaryHash(ctx)
			if got != "" || !errors.Is(err, errOPMBinaryNotRegular) {
				t.Fatalf("binary hash for %s = (%q, %v), want empty hash and %v", tc.name, got, err, errOPMBinaryNotRegular)
			}
		})
	}
}

// Non-regular OPM paths fail binary identification without consuming retries.
func TestRenderOPM_OPMBinaryDirectoryDoesNotRetry(t *testing.T) {
	start := time.Now()
	got, err := RenderOPM(t.Context(), testImage, t.TempDir(), t.TempDir(), Config{
		RetryCount:    2,
		RetryInterval: testRetryCancelTimeout,
	})
	if got != "" || !errors.Is(err, errOPMBinaryNotRegular) {
		t.Fatalf("directory OPM path = (%q, %v), want empty path and %v", got, err, errOPMBinaryNotRegular)
	}
	if elapsed := time.Since(start); elapsed >= testRetryCancelTimeout {
		t.Fatalf("directory OPM path took %s, want less than retry interval %s", elapsed, testRetryCancelTimeout)
	}
}

// Invalid retry settings return an error naming the setting without invoking OPM or creating output files.
func TestRenderOPM_InvalidRetrySettings(t *testing.T) {
	for _, tc := range []struct {
		key     string
		cfg     Config
		wantErr error
	}{
		{"RetryCount", Config{RetryCount: -1}, ErrInvalidRetryCount},
		{"RetryInterval", Config{RetryInterval: -time.Nanosecond}, ErrInvalidRetryInterval},
	} {
		t.Run(tc.key, func(t *testing.T) {
			runner := &fakeRunner{}
			cacheDir := t.TempDir()
			got, err := renderOPM(t.Context(), testImage, cacheDir, tc.cfg, runner)
			if err == nil || got != "" {
				t.Fatalf("invalid setting = (%q, %v), want empty path and error", got, err)
			}
			if !strings.Contains(err.Error(), tc.key) {
				t.Errorf("configuration error must identify %s, got: %v", tc.key, err)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("configuration error = %v, want %v", err, tc.wantErr)
			}
			runner.assertCalls(t)
			assertFiles(t, cacheDir)
		})
	}
}

// Empty required arguments or an invalid image reference return an error without invoking OPM.
func TestRenderOPM_InvalidArguments(t *testing.T) {
	for _, name := range []string{"empty target", "empty opmPath", "empty cacheDir", "invalid image"} {
		t.Run(name, func(t *testing.T) {
			target, opmPath, cacheDir := testImage, "/unused/opm", t.TempDir()
			switch name {
			case "empty target":
				target = ""
			case "empty opmPath":
				opmPath = ""
			case "empty cacheDir":
				cacheDir = ""
			case "invalid image":
				target = "quay.io/example/index@not-a-digest"
			}
			got, err := RenderOPM(t.Context(), target, opmPath, cacheDir, Config{})
			if err == nil || got != "" {
				t.Fatalf("invalid input = (%q, %v), want empty path and error", got, err)
			}
		})
	}
}

// A directory at the expected cached result path is preserved and rejected without invoking OPM.
func TestRenderOPM_DirectoryIsNotCachedResult(t *testing.T) {
	runner := &fakeRunner{}
	cacheDir := t.TempDir()
	path := imageCatalogPath(cacheDir)
	if err := os.MkdirAll(path, testDirectoryMode); err != nil {
		t.Fatal(err)
	}
	got, err := renderOPM(t.Context(), testImage, cacheDir, Config{}, runner)
	if err == nil || got != "" {
		t.Fatalf("directory at result path = (%q, %v), want empty path and error", got, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("pre-existing directory was not preserved: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("cached result path %q is no longer a directory", path)
	}
	runner.assertCalls(t)
	assertFiles(t, cacheDir)
}

// Canceling a running render stops it promptly without retrying or leaving partial output files.
func TestRenderOPM_CancelRunningProcess(t *testing.T) {
	started := make(chan struct{})
	runner := &fakeRunner{renders: []fakeRender{{
		payload:        "partial output",
		started:        started,
		waitForContext: true,
	}}}
	cacheDir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := startRenderWithRunner(ctx, testImage, cacheDir, Config{RetryCount: 3}, runner)
	waitForRunnerStart(t, started, done)
	// Partial stdout must not be visible under the final cache filename.
	if _, err := os.Stat(imageCatalogPath(cacheDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("result was published before OPM finished: stat error = %v", err)
	}
	cancel()
	assertCanceledResult(t, done, context.Canceled)
	runner.assertCalls(t, testImage)
	assertFiles(t, cacheDir)
}

// Completed output becomes a cache entry only after the runner exits successfully.
func TestRenderOPM_PublishesAfterSuccess(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	runner := &fakeRunner{renders: []fakeRender{{
		payload: testPayload,
		started: started,
		release: release,
	}}}
	cacheDir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), testRunnerStartTimeout)
	defer cancel()
	done := startRenderWithRunner(ctx, testImage, cacheDir, Config{}, runner)
	waitForRunnerStart(t, started, done)
	want := imageCatalogPath(cacheDir)
	if _, err := os.Stat(want); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("result published before OPM finished: %v", err)
	}
	close(release)
	select {
	case result := <-done:
		if result.err != nil || result.path != want {
			t.Fatalf("render = (%q, %v), want %q", result.path, result.err, want)
		}
	case <-ctx.Done():
		t.Fatal("render did not finish before the deadline")
	}
	assertContents(t, want, testPayload)
	assertFiles(t, cacheDir, want)
	runner.assertCalls(t, testImage)
}

// A regular file at the cache directory path causes an error without invoking OPM or changing the file.
func TestRenderOPM_OutputDirectoryError(t *testing.T) {
	runner := &fakeRunner{}
	cacheDir := filepath.Join(t.TempDir(), "cache")
	writeTestFile(t, cacheDir, "existing file", testFileMode)
	got, err := renderOPM(t.Context(), testImage, cacheDir, Config{}, runner)
	if got != "" || err == nil || !strings.Contains(err.Error(), "output directory") {
		t.Fatalf("invalid output directory = (%q, %v), want empty path and directory error", got, err)
	}
	assertContents(t, cacheDir, "existing file")
	runner.assertCalls(t)
}

// A missing OPM executable returns an error without retrying and leaves no output files.
func TestRenderOPM_MissingExecutable(t *testing.T) {
	cacheDir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), testRetryCancelTimeout)
	defer cancel()
	got, err := RenderOPM(ctx, testImage, filepath.Join(t.TempDir(), "missing-opm"), cacheDir, Config{RetryCount: 3, RetryInterval: time.Hour})
	if got != "" || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing executable = (%q, %v), want empty path and not-exist error", got, err)
	}
	assertFiles(t, cacheDir)
}

func TestRenderLocalCatalog_PublishesOutput(t *testing.T) {
	catalogDir := t.TempDir()
	opmPath := filepath.Join(t.TempDir(), "opm")
	writeTestFile(t, opmPath, `#!/bin/sh
[ "$#" -eq 2 ] && [ "$1" = render ] && [ -d "$2" ] || exit 64
printf 'rendered catalog\n'
`, testExecutableMode)
	outputPath := filepath.Join(t.TempDir(), "rendered", "catalog.json")

	if err := RenderLocalCatalog(t.Context(), catalogDir, catalogDir, opmPath, outputPath); err != nil {
		t.Fatalf("RenderLocalCatalog: %v", err)
	}

	assertContents(t, outputPath, "rendered catalog\n")
	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("catalog mode = %04o, want 0644", got)
	}
}

func TestRenderLocalCatalog_AllowsSymlinkToRegularFileInsideExtractRoot(t *testing.T) {
	extractRoot := t.TempDir()
	catalogDir := filepath.Join(extractRoot, "configs")
	if err := os.Mkdir(catalogDir, testDirectoryMode); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(extractRoot, "shared", "package.yaml"), testPayload, testFileMode)
	if err := os.Symlink("../shared/package.yaml", filepath.Join(catalogDir, "package.yaml")); err != nil {
		t.Fatal(err)
	}
	opmPath := filepath.Join(t.TempDir(), "opm")
	writeTestFile(t, opmPath, `#!/bin/sh
[ "$1" = render ] || exit 64
cat "$2/package.yaml"
`, testExecutableMode)
	outputPath := filepath.Join(t.TempDir(), "catalog.json")

	if err := RenderLocalCatalog(t.Context(), extractRoot, catalogDir, opmPath, outputPath); err != nil {
		t.Fatalf("RenderLocalCatalog: %v", err)
	}
	assertContents(t, outputPath, testPayload)
}

func TestRenderLocalCatalog_RejectsInvalidInputBeforeInvokingOPM(t *testing.T) {
	cases := []struct {
		name     string
		relative bool
		wantErr  error
		prepare  func(*testing.T, string)
	}{
		{name: "missing directory"},
		{name: "relative directory", relative: true},
		{name: "regular file", prepare: func(t *testing.T, path string) {
			writeTestFile(t, path, testPayload, testFileMode)
		}},
		{name: "symlink outside extract root", prepare: func(t *testing.T, path string) {
			outside := filepath.Join(filepath.Dir(filepath.Dir(path)), "outside.yaml")
			writeTestFile(t, outside, testPayload, testFileMode)
			if err := os.MkdirAll(path, testDirectoryMode); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(path, "package.yaml")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "dangling symlink", prepare: func(t *testing.T, path string) {
			if err := os.MkdirAll(path, testDirectoryMode); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("missing.yaml", filepath.Join(path, "package.yaml")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "symlink to directory", prepare: func(t *testing.T, path string) {
			if err := os.MkdirAll(path, testDirectoryMode); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(".", filepath.Join(path, "linked-dir")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "unreadable subdirectory", wantErr: fs.ErrPermission, prepare: func(t *testing.T, path string) {
			locked := filepath.Join(path, "locked")
			if err := os.MkdirAll(locked, testDirectoryMode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(locked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(locked, testDirectoryMode); err != nil {
					t.Error(err)
				}
			})
			if _, err := os.ReadDir(locked); err == nil {
				t.Skip("current user can read the locked directory")
			} else if !errors.Is(err, fs.ErrPermission) {
				t.Fatal(err)
			}
		}},
		{name: "named pipe inside catalog", prepare: func(t *testing.T, path string) {
			if err := os.Mkdir(path, testDirectoryMode); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(filepath.Join(path, "catalog.pipe"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			extractRoot := filepath.Join(dir, "rootfs")
			if err := os.Mkdir(extractRoot, testDirectoryMode); err != nil {
				t.Fatal(err)
			}
			catalogDir := filepath.Join(extractRoot, "catalog")
			if tc.relative {
				catalogDir = "."
			}
			if tc.prepare != nil {
				tc.prepare(t, catalogDir)
			}
			marker := filepath.Join(dir, "opm-called")
			t.Setenv("TEST_RENDER_LOCAL_OPM_MARKER", marker)
			opmPath := filepath.Join(dir, "opm")
			writeTestFile(t, opmPath, `#!/bin/sh
set -eu
: > "$TEST_RENDER_LOCAL_OPM_MARKER"
printf 'rendered catalog\n'
`, testExecutableMode)
			outputDir := filepath.Join(dir, "rendered")

			err := RenderLocalCatalog(t.Context(), extractRoot, catalogDir, opmPath, filepath.Join(outputDir, "catalog.json"))
			if err == nil {
				t.Error("RenderLocalCatalog accepted an invalid catalog input")
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("RenderLocalCatalog returned %v, want wrapped %v", err, tc.wantErr)
			}
			if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("OPM should not run, marker stat returned %v", err)
			}
			if _, err := os.Stat(outputDir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("output directory should not be created, stat returned %v", err)
			}
		})
	}
}

func TestValidateLocalCatalogDir_CanceledWalk(t *testing.T) {
	catalogDir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := validateLocalCatalogDir(ctx, catalogDir, catalogDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("validateLocalCatalogDir returned %v, want context.Canceled", err)
	}
}

func TestRenderLocalCatalog_RejectsInvalidExtractRoot(t *testing.T) {
	dir := t.TempDir()
	catalogDir := filepath.Join(dir, "configs")
	if err := os.Mkdir(catalogDir, testDirectoryMode); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		root    string
		want    string
		wantErr error
	}{
		{name: "relative", root: ".", want: "must be an absolute extract root path"},
		{name: "missing", root: filepath.Join(dir, "missing"), want: "failed to resolve extract root", wantErr: fs.ErrNotExist},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outputDir := filepath.Join(dir, tc.name)
			outputPath := filepath.Join(outputDir, "catalog.json")
			err := RenderLocalCatalog(t.Context(), tc.root, catalogDir, filepath.Join(dir, "opm"), outputPath)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RenderLocalCatalog returned %v, want %q", err, tc.want)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("RenderLocalCatalog returned %v, want wrapped %v", err, tc.wantErr)
			}
			if _, err := os.Stat(outputDir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("output directory should not be created, stat returned %v", err)
			}
		})
	}
}

func TestRenderLocalCatalog_DiscardsPartialOutput(t *testing.T) {
	opmPath := filepath.Join(t.TempDir(), "opm")
	writeTestFile(t, opmPath, `#!/bin/sh
printf 'partial output'
exit 1
`, testExecutableMode)
	outputDir := t.TempDir()
	outputPath := filepath.Join(outputDir, "catalog.json")

	catalogDir := t.TempDir()
	err := RenderLocalCatalog(t.Context(), catalogDir, catalogDir, opmPath, outputPath)
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("RenderLocalCatalog returned %v, want OPM exit code 1", err)
	}
	assertFiles(t, outputDir)
}

func TestRenderLocalCatalog_AlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	outputDir := filepath.Join(t.TempDir(), "rendered")
	opmPath := filepath.Join(t.TempDir(), "opm")

	catalogDir := t.TempDir()
	err := RenderLocalCatalog(ctx, catalogDir, catalogDir, opmPath, filepath.Join(outputDir, "catalog.json"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RenderLocalCatalog returned %v, want context.Canceled", err)
	}
	if _, err := os.Stat(outputDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("output directory should not be created, stat returned %v", err)
	}
}

func TestRenderLocalCatalog_OutputDirectoryIsFile(t *testing.T) {
	dir := t.TempDir()
	outputDir := filepath.Join(dir, "rendered")
	writeTestFile(t, outputDir, "existing file", testFileMode)
	opmPath := filepath.Join(dir, "opm")

	catalogDir := t.TempDir()
	err := RenderLocalCatalog(t.Context(), catalogDir, catalogDir, opmPath, filepath.Join(outputDir, "catalog.json"))
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != outputDir {
		t.Fatalf("RenderLocalCatalog returned %v, want path error for %q", err, outputDir)
	}
	assertContents(t, outputDir, "existing file")
}

func TestRenderLocalCatalog_DiscardsOutputIfPublishFails(t *testing.T) {
	outputDir := t.TempDir()
	outputPath := filepath.Join(outputDir, "catalog.json")
	existing := filepath.Join(outputPath, "keep.txt")
	writeTestFile(t, existing, "keep this file", testFileMode)
	opmPath := filepath.Join(t.TempDir(), "opm")
	writeTestFile(t, opmPath, "#!/bin/sh\nprintf 'rendered catalog'\n", testExecutableMode)

	catalogDir := t.TempDir()
	err := RenderLocalCatalog(t.Context(), catalogDir, catalogDir, opmPath, outputPath)
	var linkErr *os.LinkError
	if !errors.As(err, &linkErr) || linkErr.Op != "rename" || linkErr.New != outputPath {
		t.Fatalf("RenderLocalCatalog returned %v, want rename error for %q", err, outputPath)
	}
	assertContents(t, existing, "keep this file")
	assertFiles(t, outputDir, existing)
}

func TestWriteSharedRenderedCatalog_RejectsMissingOutputDirectory(t *testing.T) {
	dir := t.TempDir()
	outputPath := filepath.Join(dir, "missing", "catalog.json")

	err := writeSharedRenderedCatalog(t.Context(), outputPath, func(*os.File) error {
		t.Error("prepare should not run without a temporary file")
		return nil
	})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("writeSharedRenderedCatalog returned %v, want not-exist error", err)
	}
	assertFiles(t, dir)
}

func TestWriteSharedRenderedCatalog_AlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	outputDir := t.TempDir()
	outputPath := filepath.Join(outputDir, "catalog.json")

	err := writeSharedRenderedCatalog(ctx, outputPath, func(*os.File) error {
		t.Error("prepare should not run after cancellation")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("writeSharedRenderedCatalog returned %v, want context.Canceled", err)
	}
	assertFiles(t, outputDir)
}

func TestWriteSharedRenderedCatalog_DiscardsCompletedOutputOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	outputDir := t.TempDir()
	outputPath := filepath.Join(outputDir, "catalog.json")

	err := writeSharedRenderedCatalog(ctx, outputPath, func(output *os.File) error {
		if _, err := output.WriteString(testPayload); err != nil {
			return err
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("writeSharedRenderedCatalog returned %v, want context.Canceled", err)
	}
	assertFiles(t, outputDir)
}

func TestWriteSharedRenderedCatalog_DiscardsOutputIfCloseFails(t *testing.T) {
	outputDir := t.TempDir()
	outputPath := filepath.Join(outputDir, "catalog.json")

	err := writeSharedRenderedCatalog(t.Context(), outputPath, func(output *os.File) error {
		if _, err := output.WriteString(testPayload); err != nil {
			return err
		}
		// Close early to make the publisher's own close fail.
		return output.Close()
	})
	if !errors.Is(err, fs.ErrClosed) || !strings.Contains(err.Error(), "failed to close output") {
		t.Fatalf("writeSharedRenderedCatalog returned %v, want an error closing the output file", err)
	}
	assertFiles(t, outputDir)
}

// The production runner invokes the configured executable as "opm render <image>" and streams stdout.
// Render logic is covered above through renderOPM with fakeRunner.
func TestExecOPMRunner_RenderPassesArgumentsAndStreamsOutput(t *testing.T) {
	script := filepath.Join(t.TempDir(), "opm")
	writeTestFile(t, script, `#!/bin/sh
if [ "$#" -ne 2 ] || [ "$1" != "render" ] || [ "$2" != "quay.io/example/index:v1" ]; then
	echo "bad args: $*" >&2
	exit 64
fi
printf 'exec payload\n'
`, testExecutableMode)
	var output strings.Builder
	shouldRetry, err := execOPMRunner{opmPath: script}.Render(t.Context(), testImage, &output)
	if err != nil || shouldRetry {
		t.Fatalf("exec render = (%v, %v), want no retry and no error", shouldRetry, err)
	}
	if got := output.String(); got != "exec payload\n" {
		t.Fatalf("exec output = %q, want payload", got)
	}
}

// A context deadline interrupts the retry wait before another attempt and leaves no output files.
func TestRenderOPM_CancelRetryWait(t *testing.T) {
	started := make(chan struct{})
	runner := &fakeRunner{renders: []fakeRender{{
		payload:     "partial output",
		shouldRetry: true,
		err:         errors.New("mock render failed"),
		started:     started,
	}}}
	cacheDir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), testRetryCancelTimeout)
	defer cancel()
	done := startRenderWithRunner(ctx, testImage, cacheDir, Config{RetryCount: 3, RetryInterval: time.Hour}, runner)
	waitForRunnerStart(t, started, done)
	assertCanceledResult(t, done, context.DeadlineExceeded)
	runner.assertCalls(t, testImage)
	assertFiles(t, cacheDir)
}

type fakeRender struct {
	payload        string
	shouldRetry    bool
	err            error
	started        chan<- struct{}
	release        <-chan struct{}
	waitForContext bool
}

type fakeRunner struct {
	binaryHash      string
	binaryHashErrs  []error
	binaryHashCalls int
	payload         string
	shouldRetry     bool
	err             error
	calls           []string
	renders         []fakeRender
}

func (r *fakeRunner) BinaryHash(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	callIndex := r.binaryHashCalls
	r.binaryHashCalls++
	if callIndex < len(r.binaryHashErrs) {
		return "", r.binaryHashErrs[callIndex]
	}
	if r.binaryHash != "" {
		return r.binaryHash, nil
	}
	return testOPMBinaryHash, nil
}

func (r *fakeRunner) Render(ctx context.Context, target string, output io.Writer) (bool, error) {
	render := r.nextRender(target)
	if render.payload != "" {
		if _, err := io.WriteString(output, render.payload); err != nil {
			return false, err
		}
	}
	if render.started != nil {
		close(render.started)
	}
	if render.waitForContext {
		<-ctx.Done()
		return false, ctx.Err()
	}
	if render.release != nil {
		select {
		case <-render.release:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	return render.shouldRetry, render.err
}

func (r *fakeRunner) nextRender(target string) fakeRender {
	callIndex := len(r.calls)
	r.calls = append(r.calls, target)
	render := fakeRender{
		payload:     r.payload,
		shouldRetry: r.shouldRetry,
		err:         r.err,
	}
	if callIndex < len(r.renders) {
		render = r.renders[callIndex]
	}
	return render
}

func (r *fakeRunner) assertBinaryHashCalls(t *testing.T, want int) {
	t.Helper()
	if r.binaryHashCalls != want {
		t.Fatalf("binary hash calls = %d, want %d", r.binaryHashCalls, want)
	}
}

func (r *fakeRunner) assertCalls(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(r.calls, want) {
		t.Fatalf("runner targets = %q, want %q", r.calls, want)
	}
}

func imageCatalogPath(cacheDir string) string {
	return filepath.Join(cacheDir, filepath.FromSlash(testRepositoryCachePath), "_refs", "tagged-base32", "oyyq", "no-digest", "catalog")
}

func assertContents(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Errorf("contents of %s = %q, want %q", path, data, want)
	}
}

// assertFiles ignores empty directories but catches any abandoned partial output.
func assertFiles(t *testing.T, root string, want ...string) {
	t.Helper()
	var got []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path == root {
			return nil
		}
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			got = append(got, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want = slices.Clone(want)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("remaining files = %q, want %q", got, want)
	}
}

type renderResult struct {
	path string
	err  error
}

func startRenderWithRunner(ctx context.Context, target, cacheDir string, cfg Config, runner opmRunner) <-chan renderResult {
	done := make(chan renderResult, 1)
	go func() {
		path, err := renderOPM(ctx, target, cacheDir, cfg, runner)
		done <- renderResult{path, err}
	}()
	return done
}

func waitForRunnerStart(t *testing.T, started <-chan struct{}, done <-chan renderResult) {
	t.Helper()
	select {
	case <-started:
	case result := <-done:
		t.Fatalf("render returned before runner started: (%q, %v)", result.path, result.err)
	case <-time.After(testRunnerStartTimeout):
		t.Fatalf("runner did not start within %s", testRunnerStartTimeout)
	}
}

// assertCanceledResult checks that rendering stops within the timeout with the expected context error and no result path.
func assertCanceledResult(t *testing.T, done <-chan renderResult, want error) {
	t.Helper()
	select {
	case result := <-done:
		if result.path != "" || !errors.Is(result.err, want) {
			t.Fatalf("canceled render = (%q, %v), want empty path and %v", result.path, result.err, want)
		}
	case <-time.After(testCancellationTimeout):
		t.Fatal("render did not stop promptly after context cancellation")
	}
}
