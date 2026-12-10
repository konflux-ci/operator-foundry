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
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/v1/remote"
	imagepkg "github.com/konflux-ci/operator-foundry/pkg/image"
)

const testExecutableMode = 0o755

func countExtractTempDirs() int {
	matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "fbc-validate-extract-*"))
	return len(matches)
}

func inspectorForValidationSetup(t *testing.T, baseNameInAnnotation string, inspectLabels map[string]string) *mockInspector {
	t.Helper()
	return &mockInspector{
		t: t,
		GetManifestsFn: func(_ context.Context, ref string) (map[string]string, error) {
			if ref != testFBCRepository+"@"+testDigestIndex {
				t.Fatalf("GetManifests ref = %q, want %q", ref, testFBCRepository+"@"+testDigestIndex)
			}
			return map[string]string{"linux/amd64": testDigestAmd64}, nil
		},
		InspectRawFn: func(_ context.Context, ref string) (json.RawMessage, error) {
			if ref != testFBCRepository+"@"+testDigestAmd64 {
				t.Fatalf("InspectRaw ref = %q", ref)
			}
			payload := `{"annotations":{"org.opencontainers.image.base.name":"` + baseNameInAnnotation + `"}}`
			return json.RawMessage(payload), nil
		},
		InspectFn: func(_ context.Context, ref string) (*imagepkg.InspectResult, error) {
			if ref != testFBCRepository+"@"+testDigestAmd64 {
				t.Fatalf("Inspect ref = %q", ref)
			}
			return &imagepkg.InspectResult{Labels: inspectLabels}, nil
		},
	}
}

func testCatalogLabels() map[string]string {
	return map[string]string{
		labelFBCIndexConfigs: "/configs",
	}
}

func fakeExtractFromTar(t *testing.T) ImageFilesystemExtractor {
	t.Helper()
	return func(_ context.Context, _, destDir string, _ ...remote.Option) error {
		catalogDir := filepath.Join(destDir, "configs")
		if err := os.MkdirAll(catalogDir, directoryMode); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(catalogDir, "catalog.yaml"), []byte("foo\n"), 0o644)
	}
}

func TestPrepareValidationEnv_ImageSetupError(t *testing.T) {
	inspector := &mockInspector{
		t: t,
		GetManifestsFn: func(context.Context, string) (map[string]string, error) {
			return nil, errors.New("manifest lookup failed")
		},
	}
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !strings.Contains(err.Error(), "prepare image setup") {
		t.Fatalf("err = %v, want prepare image setup", err)
	}
}

func TestPrepareValidationEnv_InspectError(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	inspector.InspectFn = func(context.Context, string) (*imagepkg.InspectResult, error) {
		return nil, errors.New("inspect failed")
	}
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !strings.Contains(err.Error(), "inspect source image") {
		t.Fatalf("err = %v, want inspect source image", err)
	}
}

func TestPrepareValidationEnv_InvalidBaseTagOCPVersion(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:not-a-version"
	inspector := inspectorForValidationSetup(t, baseRef, map[string]string{})
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !strings.Contains(err.Error(), "resolve OCP version") {
		t.Fatalf("err = %v, want resolve OCP version", err)
	}
}

func TestPrepareValidationEnv_EmptyCatalogDirectory(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	before := countExtractTempDirs()
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
		ExtractFilesystem: func(_ context.Context, _, destDir string, _ ...remote.Option) error {
			return os.MkdirAll(filepath.Join(destDir, "configs"), directoryMode)
		},
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !strings.Contains(err.Error(), "validate catalog directory") {
		t.Fatalf("err = %v, want validate catalog directory", err)
	}
	after := countExtractTempDirs()
	if after != before {
		t.Fatalf("temp extract dirs before=%d after=%d, want unchanged (cleanup)", before, after)
	}
}

func TestPrepareValidationEnv_NilExtractorUsesDockerSource(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	before := countExtractTempDirs()
	result, err := PrepareValidationEnv(ctx, inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !strings.Contains(err.Error(), "extract FBC image") {
		t.Fatalf("err = %v, want extract FBC image", err)
	}
	after := countExtractTempDirs()
	if after != before {
		t.Fatalf("temp extract dirs before=%d after=%d, want unchanged (cleanup)", before, after)
	}
}

func TestValidationSetupResult_NilCleanup(t *testing.T) {
	if err := (*ValidationSetupResult)(nil).Cleanup(); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareValidationEnv_RejectsDisallowedBase(t *testing.T) {
	inspector := inspectorForValidationSetup(t, "registry.example.com/disallowed:v4.17", testCatalogLabels())
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !errors.Is(err, ErrBaseImageNotAllowed) {
		t.Fatalf("err = %v, want ErrBaseImageNotAllowed", err)
	}
	if !strings.Contains(err.Error(), "not an allowed base image repository") {
		t.Fatalf("err = %q, want allowlist rejection context", err)
	}
}

func TestPrepareValidationEnv_MissingCatalogLabel(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, map[string]string{})
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !errors.Is(err, ErrCatalogConfigPathMissing) {
		t.Fatalf("err = %v, want ErrCatalogConfigPathMissing", err)
	}
}

func TestPrepareValidationEnv_ExtractFailureCleansTemp(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	before := countExtractTempDirs()
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
		ExtractFilesystem: func(context.Context, string, string, ...remote.Option) error {
			return errors.New("injected extract failure")
		},
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !strings.Contains(err.Error(), "extract FBC image") {
		t.Fatalf("err = %v, want extract failure", err)
	}
	after := countExtractTempDirs()
	if after != before {
		t.Fatalf("temp extract dirs before=%d after=%d, want unchanged (cleanup)", before, after)
	}
}

func TestPrepareValidationEnv_CatalogPathOutsideExtractRoot(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	labels := map[string]string{
		labelFBCIndexConfigs: "../../../../etc",
	}
	inspector := inspectorForValidationSetup(t, baseRef, labels)
	before := countExtractTempDirs()
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:          testFBCRepository,
		ImageDigest:       testDigestIndex,
		ExtractFilesystem: fakeExtractFromTar(t),
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !strings.Contains(err.Error(), "resolve catalog directory") {
		t.Fatalf("err = %v, want catalog path containment failure", err)
	}
	after := countExtractTempDirs()
	if after != before {
		t.Fatalf("temp extract dirs before=%d after=%d, want unchanged (cleanup)", before, after)
	}
}

func TestPrepareValidationEnv_CatalogSymlinkEscapesExtractRoot(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "catalog.yaml"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	before := countExtractTempDirs()
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
		ExtractFilesystem: func(_ context.Context, _, destDir string, _ ...remote.Option) error {
			return os.Symlink(outside, filepath.Join(destDir, "configs"))
		},
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !strings.Contains(err.Error(), "resolve catalog directory") {
		t.Fatalf("err = %v, want catalog symlink rejection", err)
	}
	after := countExtractTempDirs()
	if after != before {
		t.Fatalf("temp extract dirs before=%d after=%d, want unchanged (cleanup)", before, after)
	}
}

func TestPrepareValidationEnv_OPMMissingCleansTemp(t *testing.T) {
	extract := fakeExtractFromTar(t)
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	before := countExtractTempDirs()
	binDir := t.TempDir()
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:          testFBCRepository,
		ImageDigest:       testDigestIndex,
		OPMBinDir:         binDir,
		ExtractFilesystem: extract,
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !errors.Is(err, ErrBundledOPMNotFound) {
		t.Fatalf("err = %v, want ErrBundledOPMNotFound", err)
	}
	after := countExtractTempDirs()
	if after != before {
		t.Fatalf("temp extract dirs before=%d after=%d, want unchanged (cleanup)", before, after)
	}
}

func TestPrepareValidationEnv_HappyPath(t *testing.T) {
	extract := fakeExtractFromTar(t)
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	binDir := t.TempDir()
	opmPath := filepath.Join(binDir, "opm-v4.17")
	if err := os.WriteFile(opmPath, []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}

	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:          testFBCRepository,
		ImageDigest:       testDigestIndex,
		OPMBinDir:         binDir,
		ExtractFilesystem: extract,
	})
	if err != nil {
		t.Fatalf("PrepareValidationEnv: %v", err)
	}
	t.Cleanup(func() { _ = result.Cleanup() })

	if result.PrimaryOCP != "4.17" {
		t.Fatalf("PrimaryOCP = %q, want 4.17", result.PrimaryOCP)
	}
	if result.OPMBinary != opmPath {
		t.Fatalf("OPMBinary = %q, want %q", result.OPMBinary, opmPath)
	}
	wantCatalog, err := filepath.EvalSymlinks(filepath.Join(result.extractRoot, "configs"))
	if err != nil {
		t.Fatal(err)
	}
	if result.CatalogDir != wantCatalog {
		t.Fatalf("CatalogDir = %q, want %q", result.CatalogDir, wantCatalog)
	}
}
