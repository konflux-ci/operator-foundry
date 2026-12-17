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
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidate_SetupReportsNotImplemented(t *testing.T) {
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
	err := Validate(t.Context(), ValidateOptions{
		ImageURL:          testFBCRepository,
		ImageDigest:       testDigestIndex,
		OutputDir:         t.TempDir(),
		Inspector:         inspector,
		OPMBinDir:         binDir,
		ExtractFilesystem: extract,
	})
	if err == nil || !errors.Is(err, ErrValidationChecksNotImplemented) {
		t.Fatalf("err = %v, want ErrValidationChecksNotImplemented", err)
	}
}
