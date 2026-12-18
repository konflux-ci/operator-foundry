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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// checkStatus is the outcome of one structural validation check.
type checkStatus string

const (
	checkPassed  checkStatus = "passed"
	checkFailed  checkStatus = "failed"
	checkSkipped checkStatus = "skipped"
)

// structureChecks holds one outcome per check, even when several package directories are empty.
type structureChecks struct {
	healthProbe     checkStatus
	packagesPresent checkStatus
	packagesFilled  checkStatus
}

// checkStructure looks for an executable regular probe file and inspects the
// catalog's immediate package directories. It skips the contents check when no
// package directories exist. Unreadable directories encountered during the probe
// search are reported to diagnostics, and the search continues. It reports empty
// or unreadable package directories and fails the contents check if it finds any.
func checkStructure(ctx context.Context, extractRoot, catalogDir string, diagnostics io.Writer) (structureChecks, error) {
	checks := structureChecks{
		healthProbe:     checkFailed,
		packagesPresent: checkFailed,
		packagesFilled:  checkSkipped,
	}
	err := filepath.WalkDir(extractRoot, func(path string, entry fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			if entry == nil {
				return fmt.Errorf("walk extracted image at %q: %w", path, err)
			}
			_, _ = fmt.Fprintf(diagnostics, "warning: search for grpc_health_probe at %q: %v\n", path, pathErrorCause(err))
			return nil
		}
		if entry.Name() != "grpc_health_probe" || !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			_, _ = fmt.Fprintf(diagnostics, "warning: inspect grpc_health_probe at %q: %v\n", path, pathErrorCause(err))
			return nil
		}
		if info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			checks.healthProbe = checkPassed
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return checks, err
	}

	if err := ctx.Err(); err != nil {
		return checks, err
	}
	if checks.healthProbe == checkFailed {
		_, _ = fmt.Fprintln(diagnostics, "No executable regular file named grpc_health_probe found in the extracted image.")
	}
	entries, err := os.ReadDir(catalogDir)
	if err != nil {
		return checks, fmt.Errorf("read catalog directory %q: %w", catalogDir, err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return checks, err
		}
		checks.packagesPresent = checkPassed
		path := filepath.Join(catalogDir, entry.Name())
		children, err := os.ReadDir(path)
		if err != nil {
			_, _ = fmt.Fprintf(diagnostics, "warning: read package directory %q: %v\n", entry.Name(), pathErrorCause(err))
			checks.packagesFilled = checkFailed
			continue
		}
		if len(children) == 0 {
			_, _ = fmt.Fprintf(diagnostics, "package directory %q is empty\n", entry.Name())
			checks.packagesFilled = checkFailed
		}
	}
	if checks.packagesPresent == checkFailed {
		_, _ = fmt.Fprintf(diagnostics, "No package subdirectories found in %q. At least one is required.\n", catalogDir)
	} else if checks.packagesFilled == checkSkipped {
		checks.packagesFilled = checkPassed
	}
	return checks, ctx.Err()
}

// pathErrorCause avoids repeating the path already included in a diagnostic.
func pathErrorCause(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

// report writes each outcome to the CLI diagnostic stream in validation order.
func (checks structureChecks) report(w io.Writer) {
	_, _ = fmt.Fprintf(w, "check-health-probe: %s\n", checks.healthProbe)
	_, _ = fmt.Fprintf(w, "check-package-directories-present: %s\n", checks.packagesPresent)
	_, _ = fmt.Fprintf(w, "check-package-directories-non-empty: %s\n", checks.packagesFilled)
}
