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
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/v1/remote"
)

const (
	testCatalogFileMode = 0o644
	testDirectoryMode   = 0o755
)

func TestWriteImagesProcessedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "processed.json")
	digests := []string{testDigestAmd64, testDigestIndex}
	if err := writeImagesProcessedFile(path, digests); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(digests) || got[0] != digests[0] || got[1] != digests[1] {
		t.Fatalf("got %v, want %v", got, digests)
	}
}

func TestWriteImagesProcessedFile_NilDigests(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "processed.json")
	if err := writeImagesProcessedFile(path, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "[]\n" && string(data) != "[]" {
		t.Fatalf("got %q, want JSON empty array", string(data))
	}
}

func TestWriteImagesProcessedFile_ParentIsFile(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(parent, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := writeImagesProcessedFile(filepath.Join(parent, "processed.json"), []string{"sha256:abc"})
	if err == nil || !strings.Contains(err.Error(), "create images-processed directory") {
		t.Fatalf("err = %v, want create images-processed directory", err)
	}
}

func TestWriteImagesProcessedFile_CreatesParentDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "processed.json")
	if err := writeImagesProcessedFile(path, []string{"sha256:abc"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestValidate_WritesImagesProcessed(t *testing.T) {
	const renderedCatalog = "{\"schema\":\"olm.package\",\"name\":\"demo\"}\n"
	wantDigests := []string{testDigestAmd64, testDigestIndex}
	cases := []struct {
		name            string
		previousDigests bool
	}{
		{name: "processed file absent"},
		{name: "processed file already exists", previousDigests: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			catalogPath := filepath.Join(dir, "catalog.json")
			opts := validationOptionsWithFakeOPM(t, dir, "#!/bin/sh\nprintf '%s' '"+renderedCatalog+"'\n")
			opts.ImagesProcessedFile = filepath.Join(dir, "images-processed.json")
			if err := os.WriteFile(catalogPath, []byte("previous catalog"), testCatalogFileMode); err != nil {
				t.Fatal(err)
			}
			if tc.previousDigests {
				if err := os.WriteFile(opts.ImagesProcessedFile, []byte("[]"), testCatalogFileMode); err != nil {
					t.Fatal(err)
				}
			}
			var stderr bytes.Buffer
			opts.Stderr = &stderr
			err := Validate(t.Context(), opts)
			if !errors.Is(err, ErrValidationChecksNotImplemented) {
				t.Fatalf("Validate returned %v, want ErrValidationChecksNotImplemented", err)
			}
			if !strings.Contains(stderr.String(), "validation setup complete") {
				t.Fatalf("stderr = %q, want setup complete message", stderr.String())
			}
			gotCatalog, err := os.ReadFile(catalogPath)
			if err != nil || string(gotCatalog) != renderedCatalog {
				t.Fatalf("read catalog.json = %q, %v, want %q", gotCatalog, err, renderedCatalog)
			}
			assertProcessedDigests(t, opts.ImagesProcessedFile, wantDigests)
		})
	}
}

func TestValidate_RejectsNestedOutputPathsBeforeWriting(t *testing.T) {
	cases := []struct {
		name      string
		outputDir string
		processed string
	}{
		{name: "digests under catalog", outputDir: "out", processed: "out/catalog.json/digests.json"},
		{name: "catalog under digests", outputDir: "digests.json/out", processed: "digests.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			outputDir := filepath.Join(dir, tc.outputDir)
			processedPath := filepath.Join(dir, tc.processed)

			opts := validationOptionsWithFakeOPM(t, outputDir, "#!/bin/sh\nexit 64\n")
			opts.ImagesProcessedFile = processedPath
			err := Validate(t.Context(), opts)
			if err == nil || !strings.Contains(err.Error(), "cannot contain the other") {
				t.Errorf("Validate returned %v, want nested output paths error", err)
			}
			for _, path := range []string{filepath.Join(outputDir, "catalog.json"), processedPath} {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("output path %q should not be created, stat returned %v", path, err)
				}
			}
		})
	}
}

func TestValidate_RejectsParentTraversalInOutputPaths(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "nested", "target")
	if err := os.MkdirAll(target, testDirectoryMode); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(dir, "catalog.json")
	const original = "previous catalog"
	if err := os.WriteFile(oldPath, []byte(original), testCatalogFileMode); err != nil {
		t.Fatal(err)
	}

	for _, flag := range []string{"--output-dir", "--images-processed-file"} {
		t.Run(flag, func(t *testing.T) {
			parentPath := alias + string(filepath.Separator) + ".."
			opts := validationOptionsWithFakeOPM(t, dir, "#!/bin/sh\nprintf 'new catalog'\n")
			if flag == "--output-dir" {
				opts.OutputDir = parentPath
			} else {
				opts.ImagesProcessedFile = parentPath + string(filepath.Separator) + "digests.json"
			}

			err := Validate(t.Context(), opts)
			if err == nil || !strings.Contains(err.Error(), flag+" must not contain") {
				t.Errorf("Validate returned %v, want invalid %s error", err, flag)
			}
			got, err := os.ReadFile(oldPath)
			if err != nil || string(got) != original {
				t.Errorf("read previous catalog = %q, %v, want %q", got, err, original)
			}
		})
	}
}

func TestValidate_PreservesDirectoriesAndFilesAtInvalidOutputPaths(t *testing.T) {
	t.Run("catalog path is a directory", func(t *testing.T) {
		outputDir := t.TempDir()
		catalogPath := filepath.Join(outputDir, "catalog.json")
		if err := os.Mkdir(catalogPath, testDirectoryMode); err != nil {
			t.Fatal(err)
		}
		opts := validationOptionsWithFakeOPM(t, outputDir, "#!/bin/sh\nexit 64\n")

		err := Validate(t.Context(), opts)
		if err == nil || !strings.Contains(err.Error(), "is a directory") {
			t.Fatalf("Validate returned %v, want catalog path directory error", err)
		}
		info, err := os.Stat(catalogPath)
		if err != nil || !info.IsDir() {
			t.Fatalf("catalog path should remain a directory, stat returned %v", err)
		}
	})

	t.Run("output directory is a regular file", func(t *testing.T) {
		const original = "existing file"
		outputDir := filepath.Join(t.TempDir(), "output")
		if err := os.WriteFile(outputDir, []byte(original), testCatalogFileMode); err != nil {
			t.Fatal(err)
		}
		opts := validationOptionsWithFakeOPM(t, outputDir, "#!/bin/sh\nexit 64\n")

		err := Validate(t.Context(), opts)
		var pathErr *os.PathError
		if !errors.As(err, &pathErr) || pathErr.Path != filepath.Join(outputDir, "catalog.json") {
			t.Fatalf("Validate returned %v, want path error for catalog.json", err)
		}
		got, err := os.ReadFile(outputDir)
		if err != nil || string(got) != original {
			t.Fatalf("read output path = %q, %v, want %q", got, err, original)
		}
	})
}

func assertProcessedDigests(t *testing.T, path string, want []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read IMAGES_PROCESSED: %v", err)
	}
	var got []string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("decode IMAGES_PROCESSED: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("processed digests = %v, want %v", got, want)
	}
}

func TestValidate_RejectsSameOutputPathBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	catalogPath := filepath.Join(dir, "catalog.json")
	err := Validate(t.Context(), ValidateOptions{
		OutputDir:           dir,
		ImagesProcessedFile: catalogPath,
	})
	if err == nil || !strings.Contains(err.Error(), "--images-processed-file and --output-dir both use") {
		t.Fatalf("Validate returned %v, want conflicting output paths error", err)
	}
	if _, err := os.Lstat(catalogPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("catalog path should not be created, stat returned %v", err)
	}
}

func TestValidate_EmptyImagesProcessedFileSkipsWrite(t *testing.T) {
	extract := fakeExtractFromTar(t)
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "opm-v4.17"), []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer

	err := Validate(t.Context(), ValidateOptions{
		ImageURL:          testFBCRepository,
		ImageDigest:       testDigestIndex,
		OutputDir:         t.TempDir(),
		Inspector:         inspector,
		OPMBinDir:         binDir,
		Stderr:            &stderr,
		ExtractFilesystem: extract,
	})
	if err == nil || !errors.Is(err, ErrValidationChecksNotImplemented) {
		t.Fatalf("err = %v, want ErrValidationChecksNotImplemented", err)
	}
	if !strings.Contains(stderr.String(), "validation setup complete") {
		t.Fatalf("stderr = %q, want setup complete message", stderr.String())
	}
}

func TestValidate_ImagesProcessedParentIsFile(t *testing.T) {
	extract := fakeExtractFromTar(t)
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "opm-v4.17"), []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	parent := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(parent, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	err := Validate(t.Context(), ValidateOptions{
		ImageURL:            testFBCRepository,
		ImageDigest:         testDigestIndex,
		OutputDir:           dir,
		ImagesProcessedFile: filepath.Join(parent, "images-processed.json"),
		Inspector:           inspector,
		OPMBinDir:           binDir,
		Stderr:              &stderr,
		ExtractFilesystem:   extract,
	})
	if err == nil || !strings.Contains(err.Error(), "write images-processed result") {
		t.Fatalf("err = %v, want write images-processed result", err)
	}
}

func TestValidate_RejectsEmptyOutputDir(t *testing.T) {
	inspector := &mockInspector{t: t}
	err := Validate(t.Context(), ValidateOptions{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
		OutputDir:   "  ",
		Inspector:   inspector,
	})
	if err == nil || !strings.Contains(err.Error(), "output directory is empty") {
		t.Fatalf("err = %v, want empty output directory", err)
	}
}

func TestValidate_NilInspectorStopsBeforeRegistry(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stderr bytes.Buffer
	err := Validate(ctx, ValidateOptions{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
		OutputDir:   t.TempDir(),
		Stderr:      &stderr,
	})
	if err == nil || !strings.Contains(err.Error(), "prepare image setup") {
		t.Fatalf("err = %v, want prepare image setup", err)
	}
}

func TestValidate_NilStderrUsesDefault(t *testing.T) {
	extract := fakeExtractFromTar(t)
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	binDir := t.TempDir()
	opmPath := filepath.Join(binDir, "opm-v4.17")
	if err := os.WriteFile(opmPath, []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	processedPath := filepath.Join(dir, "images-processed.json")

	err := Validate(t.Context(), ValidateOptions{
		ImageURL:            testFBCRepository,
		ImageDigest:         testDigestIndex,
		OutputDir:           dir,
		ImagesProcessedFile: processedPath,
		Inspector:           inspector,
		OPMBinDir:           binDir,
		ExtractFilesystem:   extract,
	})
	if err == nil || !errors.Is(err, ErrValidationChecksNotImplemented) {
		t.Fatalf("err = %v, want ErrValidationChecksNotImplemented", err)
	}
	if _, statErr := os.Stat(processedPath); statErr != nil {
		t.Fatal(statErr)
	}
}

func TestValidate_PublishesRenderedCatalog(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	const want = "{\"schema\":\"olm.package\",\"name\":\"demo\"}\n"
	extract := func(_ context.Context, _, destDir string, _ ...remote.Option) error {
		catalogDir := filepath.Join(destDir, "configs")
		packageDir := filepath.Join(catalogDir, "demo")
		if err := os.MkdirAll(packageDir, testDirectoryMode); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(packageDir, "catalog.json"), []byte(want), testCatalogFileMode); err != nil {
			return err
		}
		resolvedCatalogDir, err := filepath.EvalSymlinks(catalogDir)
		if err != nil {
			return err
		}
		t.Setenv("TEST_RENDER_CATALOG_DIR", resolvedCatalogDir)
		return nil
	}
	binDir := t.TempDir()
	const fakeOPM = `#!/bin/sh
if [ "$#" -ne 2 ] || [ "$1" != render ] || [ "$2" != "$TEST_RENDER_CATALOG_DIR" ]; then
    exit 1
fi
cat "$2/demo/catalog.json"
`
	if err := os.WriteFile(filepath.Join(binDir, "opm-v4.17"), []byte(fakeOPM), testExecutableMode); err != nil {
		t.Fatal(err)
	}
	outputDir := t.TempDir()
	validationErr := Validate(t.Context(), ValidateOptions{
		ImageURL:          testFBCRepository,
		ImageDigest:       testDigestIndex,
		OutputDir:         outputDir,
		Inspector:         inspectorForValidationSetup(t, baseRef, testCatalogLabels()),
		OPMBinDir:         binDir,
		Stderr:            &bytes.Buffer{},
		ExtractFilesystem: extract,
	})
	outputPath := filepath.Join(outputDir, "catalog.json")
	got, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read catalog.json: %v (Validate returned %v)", err, validationErr)
	}
	if string(got) != want {
		t.Fatalf("catalog.json = %q, want %q (Validate returned %v)", got, want, validationErr)
	}
	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatalf("stat catalog.json: %v", err)
	}
	if mode := info.Mode().Perm(); mode != testCatalogFileMode {
		t.Fatalf("catalog.json permissions = %04o, want %04o", mode, testCatalogFileMode)
	}
}

func TestValidate_DoesNotPublishPartialRender(t *testing.T) {
	const fakeOPM = `#!/bin/sh
set -eu
[ "$#" -eq 2 ] && [ "$1" = render ] && [ -f "$2/catalog.yaml" ] || exit 2
printf '%s' '{"schema":'
exit 1
`
	testCases := []struct {
		name            string
		previousCatalog bool
	}{
		{name: "fresh output directory"},
		{name: "previous catalog exists", previousCatalog: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			outputDir := t.TempDir()
			outputPath := filepath.Join(outputDir, "catalog.json")
			if tc.previousCatalog {
				const previous = "{\"schema\":\"olm.package\",\"name\":\"previous\"}\n"
				if err := os.WriteFile(outputPath, []byte(previous), testCatalogFileMode); err != nil {
					t.Fatal(err)
				}
			}

			err := Validate(t.Context(), validationOptionsWithFakeOPM(t, outputDir, fakeOPM))
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
				t.Fatalf("Validate returned %v, want OPM exit code 1", err)
			}
			if _, err := os.Lstat(outputPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("catalog.json: expected no published result, stat returned %v", err)
			}
		})
	}
}

func TestValidate_PublishesEmptyRender(t *testing.T) {
	const fakeOPM = `#!/bin/sh
[ "$#" -eq 2 ] && [ "$1" = render ] && [ -f "$2/catalog.yaml" ] || exit 2
exit 0
`
	outputDir := t.TempDir()
	validationErr := Validate(t.Context(), validationOptionsWithFakeOPM(t, outputDir, fakeOPM))
	got, err := os.ReadFile(filepath.Join(outputDir, "catalog.json"))
	if err != nil {
		t.Fatalf("read catalog.json: %v (Validate returned %v)", err, validationErr)
	}
	if len(got) != 0 {
		t.Fatalf("catalog.json = %q, want empty output", got)
	}
}

func TestValidate_CancelsRunningRender(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "render-started")
	t.Setenv("TEST_RENDER_MARKER", marker)
	const fakeOPM = `#!/bin/sh
set -eu
[ "$#" -eq 2 ] && [ "$1" = render ] && [ -f "$2/catalog.yaml" ] || exit 2
printf '%s' '{"schema":'
: > "$TEST_RENDER_MARKER"
exec sleep 15
`

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	canceledAt := make(chan time.Time, 1)
	go func() {
		defer close(canceledAt)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := os.Stat(marker); err == nil {
					canceledAt <- time.Now()
					cancel()
					return
				}
			}
		}
	}()

	outputDir := t.TempDir()
	err := Validate(ctx, validationOptionsWithFakeOPM(t, outputDir, fakeOPM))
	cancel()
	canceled, ok := <-canceledAt
	if !ok {
		t.Fatalf("render did not signal that it started: %v", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Validate returned %v, want context.Canceled", err)
	}
	if elapsed := time.Since(canceled); elapsed > 5*time.Second {
		t.Fatalf("Validate took %v to return after cancellation", elapsed)
	}
	if _, err := os.Lstat(filepath.Join(outputDir, "catalog.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("catalog.json: expected no published result, stat returned %v", err)
	}
}

func validationOptionsWithFakeOPM(t *testing.T, outputDir, script string) ValidateOptions {
	t.Helper()
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "opm-v4.17"), []byte(script), testExecutableMode); err != nil {
		t.Fatal(err)
	}
	return ValidateOptions{
		ImageURL:          testFBCRepository,
		ImageDigest:       testDigestIndex,
		OutputDir:         outputDir,
		Inspector:         inspectorForValidationSetup(t, baseRef, testCatalogLabels()),
		OPMBinDir:         binDir,
		Stderr:            &bytes.Buffer{},
		ExtractFilesystem: fakeExtractFromTar(t),
	}
}
