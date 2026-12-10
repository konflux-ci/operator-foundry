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
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundledOPMPathForVersion(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "opm-v4.17")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatalf("write test opm binary: %v", err)
	}

	t.Run("executable", func(t *testing.T) {
		got, err := BundledOPMPathForVersion("v4.17", dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != binary {
			t.Fatalf("got %q, want %q", got, binary)
		}
	})

	t.Run("not found", func(t *testing.T) {
		_, err := BundledOPMPathForVersion("5.0", dir)
		if !errors.Is(err, ErrBundledOPMNotFound) {
			t.Fatalf("expected ErrBundledOPMNotFound, got %v", err)
		}
	})

	t.Run("directory", func(t *testing.T) {
		opmDir := filepath.Join(dir, "opm-v4.18")
		if err := os.Mkdir(opmDir, directoryMode); err != nil {
			t.Fatal(err)
		}
		_, err := BundledOPMPathForVersion("4.18", dir)
		if !errors.Is(err, ErrBundledOPMNotFound) {
			t.Fatalf("expected ErrBundledOPMNotFound for directory path, got %v", err)
		}
	})

	t.Run("not executable", func(t *testing.T) {
		nonExec := filepath.Join(dir, "opm-v4.19")
		if err := os.WriteFile(nonExec, []byte("text"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := BundledOPMPathForVersion("4.19", dir)
		if !errors.Is(err, ErrBundledOPMNotFound) {
			t.Fatalf("expected ErrBundledOPMNotFound for non-executable, got %v", err)
		}
	})

	t.Run("empty version", func(t *testing.T) {
		_, err := BundledOPMPathForVersion("", dir)
		if err == nil || !strings.Contains(err.Error(), "OCP version cannot be empty") {
			t.Fatalf("expected empty OCP version error, got %v", err)
		}
	})

	t.Run("invalid version", func(t *testing.T) {
		_, err := BundledOPMPathForVersion("../../etc/passwd", dir)
		if err == nil || !strings.Contains(err.Error(), "invalid OCP version") {
			t.Fatalf("expected invalid OCP version error, got %v", err)
		}
	})

	t.Run("stat error", func(t *testing.T) {
		lockedDir := t.TempDir()
		lockedBinary := filepath.Join(lockedDir, "opm-v4.20")
		if err := os.WriteFile(lockedBinary, []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(lockedDir, 0); err != nil {
			t.Skipf("chmod lockedDir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(lockedDir, directoryMode) })
		_, err := BundledOPMPathForVersion("4.20", lockedDir)
		if err == nil {
			t.Fatal("expected stat error for inaccessible bin dir")
		}
		if !strings.Contains(err.Error(), "stat bundled opm") {
			t.Fatalf("err = %q, want stat bundled opm context", err)
		}
		if errors.Is(err, ErrBundledOPMNotFound) {
			t.Fatalf("expected non-not-found stat error, got ErrBundledOPMNotFound: %v", err)
		}
	})

	t.Run("default bin dir", func(t *testing.T) {
		_, err := BundledOPMPathForVersion("4.99", "")
		if !errors.Is(err, ErrBundledOPMNotFound) {
			t.Fatalf("expected ErrBundledOPMNotFound for default bin dir, got %v", err)
		}
		if !strings.Contains(err.Error(), filepath.Join(defaultBundledOPMBinDir, "opm-v4.99")) {
			t.Fatalf("err = %q, want default bundled opm path", err)
		}
	})
}
