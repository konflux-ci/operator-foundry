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

	imagepkg "github.com/konflux-ci/operator-foundry/pkg/image"
)

const testExecutableMode = 0o755

func writeTestOPM(t *testing.T) string {
	t.Helper()
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "opm-v4.17"), []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}
	return binDir
}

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
	return func(_ context.Context, _, destDir string) error {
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

func TestPrepareValidationEnv_CreateExtractRootError(t *testing.T) {
	binDir := writeTestOPM(t)
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", blocker)
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
		OPMBinDir:   binDir,
	})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err == nil || !strings.Contains(err.Error(), "create extract root") {
		t.Fatalf("err = %v, want create extract root", err)
	}
}

func TestPrepareValidationEnv_EmptyCatalogDirectory(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	inspector := inspectorForValidationSetup(t, baseRef, testCatalogLabels())
	before := countExtractTempDirs()
	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
		OPMBinDir:   writeTestOPM(t),
		ExtractFilesystem: func(_ context.Context, _, destDir string) error {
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
		OPMBinDir:   writeTestOPM(t),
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

func TestValidationSetupResult_CleanupFailureKeepsPath(t *testing.T) {
	parent := t.TempDir()
	blocker := filepath.Join(parent, "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	extractRoot := filepath.Join(blocker, "extract")
	result := &ValidationSetupResult{extractRoot: extractRoot}

	err := result.Cleanup()
	if err == nil {
		t.Fatal("expected remove error")
	}
	if !strings.Contains(err.Error(), "remove extract directory") {
		t.Fatalf("err = %v, want remove extract directory", err)
	}
	if result.extractRoot != extractRoot {
		t.Fatalf("extract root = %q, want %q kept for retry", result.extractRoot, extractRoot)
	}

	if retryErr := result.Cleanup(); retryErr == nil {
		t.Fatal("expected remove error on retry")
	}
	if result.extractRoot != extractRoot {
		t.Fatalf("extract root = %q, want %q kept after retry", result.extractRoot, extractRoot)
	}
}

func TestValidationSetupResult_CleanupRemovesReadOnlyDirectory(t *testing.T) {
	extractRoot := filepath.Join(t.TempDir(), "extract")
	catalog := filepath.Join(extractRoot, "configs")
	if err := os.MkdirAll(catalog, directoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(catalog, "catalog.yaml"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(catalog, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(catalog, directoryMode) })

	result := &ValidationSetupResult{extractRoot: extractRoot}
	if err := result.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if result.extractRoot != "" {
		t.Fatalf("extract root = %q, want empty after removal", result.extractRoot)
	}
	if _, err := os.Stat(catalog); !os.IsNotExist(err) {
		t.Fatalf("read-only catalog still present, stat err = %v", err)
	}
}

func TestValidationSetupResult_CleanupLeavesOutsideSymlinkTarget(t *testing.T) {
	parent := t.TempDir()
	outside := filepath.Join(parent, "outside")
	if err := os.Mkdir(outside, directoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(outside, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(outside, directoryMode) })

	extractRoot := filepath.Join(parent, "extract")
	if err := os.Mkdir(extractRoot, directoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(extractRoot, "link")); err != nil {
		t.Fatal(err)
	}

	result := &ValidationSetupResult{extractRoot: extractRoot}
	if err := result.Cleanup(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o555 {
		t.Fatalf("outside mode = %o, want 0555", info.Mode().Perm())
	}
}

func TestValidationSetupResult_CleanupRemovesPath(t *testing.T) {
	extractRoot := filepath.Join(t.TempDir(), "extract")
	if err := os.Mkdir(extractRoot, directoryMode); err != nil {
		t.Fatal(err)
	}
	result := &ValidationSetupResult{extractRoot: extractRoot}
	if err := result.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if result.extractRoot != "" {
		t.Fatalf("extract root = %q, want empty after removal", result.extractRoot)
	}
	if _, err := os.Stat(extractRoot); !os.IsNotExist(err) {
		t.Fatalf("extract directory still present, stat err = %v", err)
	}
}

func TestPrepareValidationEnv_SkipsAllowlistForKonfluxLabel(t *testing.T) {
	const baseRef = "registry.example.com/disallowed:v4.12"
	labels := testCatalogLabels()
	labels["dev.konflux-ci.fbc.openshift.versions"] = `["v4.18","v4.19"]`
	inspector := inspectorForValidationSetup(t, baseRef, labels)
	binDir := t.TempDir()
	opmPath := filepath.Join(binDir, "opm-v4.19")
	if err := os.WriteFile(opmPath, []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}

	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:          testFBCRepository,
		ImageDigest:       testDigestIndex,
		OPMBinDir:         binDir,
		ExtractFilesystem: fakeExtractFromTar(t),
	})
	if err != nil {
		t.Fatalf("PrepareValidationEnv: %v", err)
	}
	t.Cleanup(func() { _ = result.Cleanup() })
	if result.PrimaryOCP != "4.19" {
		t.Fatalf("PrimaryOCP = %q, want 4.19", result.PrimaryOCP)
	}
	if result.OPMBinary != opmPath {
		t.Fatalf("OPMBinary = %q, want %q", result.OPMBinary, opmPath)
	}
}

func TestPrepareValidationEnv_InvalidKonfluxLabelDoesNotSkipAllowlist(t *testing.T) {
	const baseRef = "registry.example.com/disallowed:v4.12"
	labels := testCatalogLabels()
	labels["dev.konflux-ci.fbc.openshift.versions"] = "[]"
	labels["com.redhat.fbc.openshift.version"] = `["v4.18"]`
	inspector := inspectorForValidationSetup(t, baseRef, labels)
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

func TestPrepareValidationEnv_SkipsAllowlistForBinarylessLabel(t *testing.T) {
	const baseRef = "registry.example.com/disallowed:v4.12"
	labels := testCatalogLabels()
	labels["com.redhat.fbc.openshift.version"] = `["v4.18","v4.20"]`
	inspector := inspectorForValidationSetup(t, baseRef, labels)
	binDir := t.TempDir()
	opmPath := filepath.Join(binDir, "opm-v4.20")
	if err := os.WriteFile(opmPath, []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}

	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:          testFBCRepository,
		ImageDigest:       testDigestIndex,
		OPMBinDir:         binDir,
		ExtractFilesystem: fakeExtractFromTar(t),
	})
	if err != nil {
		t.Fatalf("PrepareValidationEnv: %v", err)
	}
	t.Cleanup(func() { _ = result.Cleanup() })
	if result.PrimaryOCP != "4.20" {
		t.Fatalf("PrimaryOCP = %q, want 4.20", result.PrimaryOCP)
	}
	if result.OPMBinary != opmPath {
		t.Fatalf("OPMBinary = %q, want %q", result.OPMBinary, opmPath)
	}
}

func TestPrepareValidationEnv_AllowsOlderLabelWhenBaseIsAllowlisted(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.14"
	labels := testCatalogLabels()
	labels["com.redhat.fbc.openshift.version"] = `["v4.14"]`
	inspector := inspectorForValidationSetup(t, baseRef, labels)
	binDir := t.TempDir()
	opmPath := filepath.Join(binDir, "opm-v4.14")
	if err := os.WriteFile(opmPath, []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}

	result, err := PrepareValidationEnv(t.Context(), inspector, ValidationSetupInput{
		ImageURL:          testFBCRepository,
		ImageDigest:       testDigestIndex,
		OPMBinDir:         binDir,
		ExtractFilesystem: fakeExtractFromTar(t),
	})
	if err != nil {
		t.Fatalf("PrepareValidationEnv: %v", err)
	}
	t.Cleanup(func() { _ = result.Cleanup() })
	if result.PrimaryOCP != "4.14" {
		t.Fatalf("PrimaryOCP = %q, want 4.14", result.PrimaryOCP)
	}
	if result.OPMBinary != opmPath {
		t.Fatalf("OPMBinary = %q, want %q", result.OPMBinary, opmPath)
	}
}

func TestPrepareValidationEnv_KeepsAllowlistWhenLabelBelowThreshold(t *testing.T) {
	const baseRef = "registry.example.com/disallowed:v4.14"
	labels := testCatalogLabels()
	labels["com.redhat.fbc.openshift.version"] = `["v4.14","v4.18"]`
	inspector := inspectorForValidationSetup(t, baseRef, labels)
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
		OPMBinDir:   writeTestOPM(t),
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
		OPMBinDir:   writeTestOPM(t),
		ExtractFilesystem: func(context.Context, string, string) error {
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
		OPMBinDir:         writeTestOPM(t),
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
		OPMBinDir:   writeTestOPM(t),
		ExtractFilesystem: func(_ context.Context, _, destDir string) error {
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
	extracted := false
	extract := func(ctx context.Context, imageRef, destDir string) error {
		extracted = true
		return fakeExtractFromTar(t)(ctx, imageRef, destDir)
	}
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
	if extracted {
		t.Fatal("extract ran before the bundled opm check failed")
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

func TestSkipBaseImageAllowlist_InvalidVersionReturnsError(t *testing.T) {
	skip, err := skipBaseImageAllowlist(true, []string{"g"})
	if skip || err == nil {
		t.Fatalf("skip = %v, err = %v, want false and an error", skip, err)
	}
}
