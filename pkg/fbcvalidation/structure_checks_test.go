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
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCheckStructure_HappyPath(t *testing.T) {
	root := t.TempDir()
	catalogDir := filepath.Join(root, "configs")
	packageDir := filepath.Join(catalogDir, "example-operator")
	createStructureFile(t, filepath.Join(root, "a-bin", "grpc_health_probe"))
	createExecutableProbe(t, filepath.Join(root, "bin", "grpc_health_probe"))
	createStructureFile(t, filepath.Join(packageDir, "catalog.yaml"))

	got, err := checkStructure(t.Context(), root, catalogDir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := structureChecks{
		healthProbe:     checkPassed,
		packagesPresent: checkPassed,
		packagesFilled:  checkPassed,
	}
	if got != want {
		t.Errorf("checks = %+v, want %+v", got, want)
	}
}

func createStructureFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), directoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func createExecutableProbe(t *testing.T, path string) {
	t.Helper()
	createStructureFile(t, path)
	if err := os.Chmod(path, testExecutableMode); err != nil {
		t.Fatal(err)
	}
}

func TestCheckStructure_Statuses(t *testing.T) {
	tests := []struct {
		name            string
		probe           string
		files           []string
		dirs            []string
		wantProbe       checkStatus
		wantDirs        checkStatus
		wantFull        checkStatus
		unreadableDir   string
		wantDiagnostics []string
	}{
		{
			name:      "file at catalog root without packages",
			probe:     "executable",
			files:     []string{"catalog.yaml"},
			wantProbe: checkPassed,
			wantDirs:  checkFailed,
			wantFull:  checkSkipped,
		},
		{
			name:      "missing probe still checks packages",
			files:     []string{"example-operator/catalog.yaml"},
			wantProbe: checkFailed,
			wantDirs:  checkPassed,
			wantFull:  checkPassed,
			wantDiagnostics: []string{
				"No executable regular file named grpc_health_probe found in the extracted image.",
			},
		},
		{
			name:      "multiple empty packages fail one check",
			probe:     "executable",
			dirs:      []string{"empty-a", "empty-b"},
			files:     []string{"full/catalog.yaml"},
			wantProbe: checkPassed,
			wantDirs:  checkPassed,
			wantFull:  checkFailed,
			wantDiagnostics: []string{
				`package directory "empty-a" is empty`,
				`package directory "empty-b" is empty`,
			},
		},
		{
			name:          "unreadable package does not stop later checks",
			probe:         "executable",
			dirs:          []string{"z-empty"},
			unreadableDir: "a-locked",
			wantProbe:     checkPassed,
			wantDirs:      checkPassed,
			wantFull:      checkFailed,
			wantDiagnostics: []string{
				`warning: read package directory "a-locked": permission denied`,
				`package directory "z-empty" is empty`,
			},
		},
		{
			name:      "nested directory counts as content",
			probe:     "executable",
			dirs:      []string{"example-operator/subdir"},
			wantProbe: checkPassed,
			wantDirs:  checkPassed,
			wantFull:  checkPassed,
		},
		{
			name:      "probe name belongs to directory",
			probe:     "directory",
			files:     []string{"example-operator/catalog.yaml"},
			wantProbe: checkFailed,
			wantDirs:  checkPassed,
			wantFull:  checkPassed,
		},
		{
			name:      "probe name belongs to dangling symlink",
			probe:     "symlink",
			files:     []string{"example-operator/catalog.yaml"},
			wantProbe: checkFailed,
			wantDirs:  checkPassed,
			wantFull:  checkPassed,
		},
		{
			name:      "probe file is not executable",
			probe:     "file",
			files:     []string{"example-operator/catalog.yaml"},
			wantProbe: checkFailed,
			wantDirs:  checkPassed,
			wantFull:  checkPassed,
		},
		{
			name:      "probe name belongs to symlink to executable",
			probe:     "symlink to executable",
			files:     []string{"example-operator/catalog.yaml"},
			wantProbe: checkFailed,
			wantDirs:  checkPassed,
			wantFull:  checkPassed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			catalogDir := filepath.Join(root, "configs")
			probe := filepath.Join(root, "grpc_health_probe")
			switch tt.probe {
			case "executable":
				createExecutableProbe(t, probe)
			case "file":
				createStructureFile(t, probe)
			case "directory":
				if err := os.Mkdir(probe, directoryMode); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink("missing-target", probe); err != nil {
					t.Fatal(err)
				}
			case "symlink to executable":
				createExecutableProbe(t, filepath.Join(root, "probe-target"))
				if err := os.Symlink("probe-target", probe); err != nil {
					t.Fatal(err)
				}
			}
			for _, file := range tt.files {
				createStructureFile(t, filepath.Join(catalogDir, file))
			}
			for _, dir := range tt.dirs {
				if err := os.MkdirAll(filepath.Join(catalogDir, dir), directoryMode); err != nil {
					t.Fatal(err)
				}
			}

			if tt.unreadableDir != "" {
				path := filepath.Join(catalogDir, tt.unreadableDir)
				if err := os.Mkdir(path, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := os.ReadDir(path); err == nil {
					t.Skip("current user can read a directory with mode 000")
				} else if !errors.Is(err, os.ErrPermission) {
					t.Fatal(err)
				}
			}

			var diagnostics bytes.Buffer
			got, err := checkStructure(t.Context(), root, catalogDir, &diagnostics)
			if err != nil {
				t.Fatal(err)
			}
			want := structureChecks{
				healthProbe:     tt.wantProbe,
				packagesPresent: tt.wantDirs,
				packagesFilled:  tt.wantFull,
			}
			if got != want {
				t.Errorf("checks = %+v, want %+v", got, want)
			}
			if tt.wantDirs == checkFailed {
				want := "No package subdirectories found in " + strconv.Quote(catalogDir) + ". At least one is required."
				if !strings.Contains(diagnostics.String(), want) {
					t.Errorf("diagnostics = %q, want %q", diagnostics.String(), want)
				}
			}
			for _, want := range tt.wantDiagnostics {
				if !strings.Contains(diagnostics.String(), want) {
					t.Errorf("diagnostics = %q, want %q", diagnostics.String(), want)
				}
			}
		})
	}
}

func TestCheckStructure_ReadError(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "missing")
	for _, tc := range []struct {
		name, extractRoot, catalogDir, operation string
	}{
		{name: "missing catalog", extractRoot: root, catalogDir: missing, operation: "read catalog directory"},
		{name: "missing extract root", extractRoot: missing, catalogDir: root, operation: "walk extracted image"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := checkStructure(t.Context(), tc.extractRoot, tc.catalogDir, io.Discard)
			if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), tc.operation) {
				t.Fatalf("err = %v, want %s wrapping os.ErrNotExist", err, tc.operation)
			}
		})
	}
}

func TestCheckStructure_Canceled(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := checkStructure(ctx, root, root, io.Discard)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestValidate_ReportsStructureChecks(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "opm-v4.17"), []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	err := Validate(t.Context(), ValidateOptions{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
		OutputDir:   t.TempDir(),
		Inspector:   inspectorForValidationSetup(t, baseRef, testCatalogLabels()),
		OPMBinDir:   binDir,
		Stderr:      &stderr,
		ExtractFilesystem: func(_ context.Context, _, dest string) error {
			createExecutableProbe(t, filepath.Join(dest, "bin", "grpc_health_probe"))
			createStructureFile(t, filepath.Join(dest, "configs", "catalog.yaml"))
			return nil
		},
	})
	if !errors.Is(err, ErrValidationChecksNotImplemented) {
		t.Fatalf("err = %v, want ErrValidationChecksNotImplemented", err)
	}
	for _, want := range []string{
		"Validating FBC image structure.",
		"check-health-probe: passed",
		"check-package-directories-present: failed",
		"check-package-directories-non-empty: skipped",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr = %q, want %q", stderr.String(), want)
		}
	}
}

func TestValidate_CancelsBeforeCheckingPackageContents(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "opm-v4.17"), []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stderr := &structureDiagnosticWriter{onWrite: func(p []byte) {
		if bytes.HasPrefix(p, []byte("No executable regular file named grpc_health_probe")) {
			cancel()
		}
	}}
	err := Validate(ctx, ValidateOptions{
		ImageURL:    testFBCRepository,
		ImageDigest: testDigestIndex,
		OutputDir:   t.TempDir(),
		Inspector:   inspectorForValidationSetup(t, baseRef, testCatalogLabels()),
		OPMBinDir:   binDir,
		Stderr:      stderr,
		ExtractFilesystem: func(_ context.Context, _, dest string) error {
			createStructureFile(t, filepath.Join(dest, "configs", "example-operator", "catalog.yaml"))
			return nil
		},
	})
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "check image structure") {
		t.Fatalf("err = %v, want check image structure wrapping context.Canceled", err)
	}
	if strings.Contains(stderr.String(), "check-package-directories-non-empty:") {
		t.Errorf("stderr = %q, want no package contents status after cancellation", stderr.String())
	}
}

type structureDiagnosticWriter struct {
	bytes.Buffer
	onWrite func([]byte)
}

func (w *structureDiagnosticWriter) Write(p []byte) (int, error) {
	if w.onWrite != nil {
		w.onWrite(p)
	}
	return w.Buffer.Write(p)
}

func TestValidate_ContinuesAfterProbeSearchError(t *testing.T) {
	const baseRef = "registry.redhat.io/openshift4/ose-operator-registry:v4.17"
	const unreadableDir = "a-locked"

	permissionCheckDir := filepath.Join(t.TempDir(), unreadableDir)
	if err := os.Mkdir(permissionCheckDir, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadDir(permissionCheckDir); err == nil {
		t.Skip("current user can read a directory with mode 000")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "opm-v4.17"), []byte("#!/bin/sh\n"), testExecutableMode); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name            string
		probe           bool
		probeDisappears bool
		wantProbe       checkStatus
	}{
		{name: "probe found", probe: true, wantProbe: checkPassed},
		{name: "probe missing", wantProbe: checkFailed},
		{name: "first probe disappears", probe: true, probeDisappears: true, wantProbe: checkPassed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var lockedPath, disappearingProbe string
			var stderr structureDiagnosticWriter
			if tt.probeDisappears {
				stderr.onWrite = func(p []byte) {
					if !bytes.HasPrefix(p, []byte("warning: search for grpc_health_probe at "+strconv.Quote(lockedPath)+":")) {
						return
					}
					// WalkDir has listed the root but has yet to visit the probe.
					if err := os.Remove(disappearingProbe); err != nil {
						t.Fatalf("remove first probe: %v", err)
					}
				}
			}
			err := Validate(t.Context(), ValidateOptions{
				ImageURL:    testFBCRepository,
				ImageDigest: testDigestIndex,
				OutputDir:   t.TempDir(),
				Inspector:   inspectorForValidationSetup(t, baseRef, testCatalogLabels()),
				OPMBinDir:   binDir,
				Stderr:      &stderr,
				ExtractFilesystem: func(_ context.Context, _, dest string) error {
					lockedPath = filepath.Join(dest, unreadableDir)
					if err := os.Mkdir(lockedPath, 0); err != nil {
						return err
					}
					if tt.probeDisappears {
						disappearingProbe = filepath.Join(dest, "grpc_health_probe")
						createExecutableProbe(t, disappearingProbe)
					}
					if tt.probe {
						// WalkDir reaches z-bin after the unreadable directory.
						createExecutableProbe(t, filepath.Join(dest, "z-bin", "grpc_health_probe"))
					}
					return os.MkdirAll(filepath.Join(dest, "configs", "empty-package"), directoryMode)
				},
			})
			if !errors.Is(err, ErrValidationChecksNotImplemented) {
				t.Errorf("err = %v, want ErrValidationChecksNotImplemented", err)
			}

			log := stderr.String()
			wantWarning := "warning: search for grpc_health_probe at " + strconv.Quote(lockedPath) + ": permission denied\n"
			if !strings.Contains(log, wantWarning) {
				t.Errorf("stderr = %q, want %q", log, wantWarning)
			}
			if tt.probeDisappears {
				wantWarning := "warning: inspect grpc_health_probe at " + strconv.Quote(disappearingProbe) + ":"
				if !strings.Contains(log, wantWarning) {
					t.Errorf("stderr = %q, want %q", log, wantWarning)
				}
			}
			for _, want := range []string{
				"check-health-probe: " + string(tt.wantProbe),
				"check-package-directories-present: passed",
				"check-package-directories-non-empty: failed",
			} {
				if !strings.Contains(log, want) {
					t.Errorf("stderr = %q, want %q", log, want)
				}
			}
		})
	}
}
