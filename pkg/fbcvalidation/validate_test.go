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
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
	var stderr bytes.Buffer

	validationErr := Validate(t.Context(), ValidateOptions{
		ImageURL:            testFBCRepository,
		ImageDigest:         testDigestIndex,
		OutputDir:           dir,
		ImagesProcessedFile: processedPath,
		Inspector:           inspector,
		OPMBinDir:           binDir,
		Stderr:              &stderr,
		ExtractFilesystem:   extract,
	})
	if validationErr == nil || !errors.Is(validationErr, ErrValidationChecksNotImplemented) {
		t.Fatalf("err = %v, want ErrValidationChecksNotImplemented", validationErr)
	}
	if !strings.Contains(stderr.String(), "validation setup complete") {
		t.Fatalf("stderr = %q, want setup complete message", stderr.String())
	}
	data, err := os.ReadFile(processedPath)
	if err != nil {
		t.Fatalf("read IMAGES_PROCESSED: %v (Validate returned %v)", err, validationErr)
	}
	var got []string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("decode IMAGES_PROCESSED: %v", err)
	}
	want := []string{testDigestAmd64, testDigestIndex}
	if !slices.Equal(got, want) {
		t.Fatalf("processed digests = %v, want %v", got, want)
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
