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
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	imagepkg "github.com/konflux-ci/operator-foundry/pkg/image"
	"github.com/konflux-ci/operator-foundry/pkg/ocp"
)

// ImageFilesystemExtractor exports an FBC image root filesystem into destDir.
type ImageFilesystemExtractor func(ctx context.Context, imageRef, destDir string) error

// ValidationSetupInput configures FBC validation image setup.
type ValidationSetupInput struct {
	ImageURL          string
	ImageDigest       string
	OPMBinDir         string
	ExtractFilesystem ImageFilesystemExtractor
}

// ValidationSetupResult holds resources produced during setup for later validation checks.
type ValidationSetupResult struct {
	ImageSetup  *ImageSetupResult
	OCPVersions []string
	PrimaryOCP  string
	CatalogPath string
	CatalogDir  string
	extractRoot string
	OPMBinary   string
}

// ownerWriteBit is added to extracted directories so cleanup can delete their contents.
const ownerWriteBit = 0o200

// Cleanup removes the temporary extract directory.
// Read-only directories are made owner-writable first. A removal failure is
// logged and the path is kept so a later call can retry.
func (r *ValidationSetupResult) Cleanup() error {
	if r == nil || r.extractRoot == "" {
		return nil
	}
	makeExtractDirectoriesWritable(r.extractRoot)
	if err := os.RemoveAll(r.extractRoot); err != nil {
		slog.Error("remove extract directory", "path", r.extractRoot, "err", err)
		return fmt.Errorf("remove extract directory %q: %w", r.extractRoot, err)
	}
	r.extractRoot = ""
	return nil
}

// makeExtractDirectoriesWritable adds the owner write bit to real directories
// under root. Symlinks are not followed, so a link cannot change a directory
// outside the extract tree.
func makeExtractDirectoriesWritable(root string) {
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || !d.IsDir() {
			return nil
		}
		if err := pathWithinDest(root, path); err != nil {
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		mode := info.Mode().Perm()
		if mode&ownerWriteBit != 0 {
			return nil
		}
		_ = os.Chmod(path, mode|ownerWriteBit)
		return nil
	})
}

// binarylessAllowlistSkipMin is the oldest OCP version for which a label-sourced
// fragment may skip the operator-registry parent allowlist.
const binarylessAllowlistSkipMin = "4.15"

// skipBaseImageAllowlist reports whether the parent repository check should be
// skipped. That happens only for a version list read from a fragment label
// whose versions are all at least 4.15. A parent-tag fallback keeps the check.
func skipBaseImageAllowlist(fromLabel bool, versions []string) (bool, error) {
	if !fromLabel {
		return false, nil
	}
	return ocp.AllOCPVersionsGTE(versions, binarylessAllowlistSkipMin)
}

// PrepareValidationEnv runs validate-fbc setup: image resolution, OCP version,
// allowlist, bundled opm, catalog, extract.
func PrepareValidationEnv(ctx context.Context, inspector imagepkg.ImageInspector, input ValidationSetupInput) (*ValidationSetupResult, error) {
	setup, err := PrepareImageSetup(ctx, inspector, ImageSetupInput{
		ImageURL:    input.ImageURL,
		ImageDigest: input.ImageDigest,
	})
	if err != nil {
		return nil, fmt.Errorf("prepare image setup: %w", err)
	}

	inspect, err := inspector.Inspect(ctx, setup.SourceImageRef)
	if err != nil {
		return nil, fmt.Errorf("inspect source image %q: %w", setup.SourceImageRef, err)
	}

	ocpVersions, fromLabel, err := ocp.ResolveOCPVersionsFromFBCFragment(inspect.Labels, setup.BaseImageTag)
	if err != nil {
		return nil, fmt.Errorf("resolve OCP version: %w", err)
	}
	skipAllowlist, err := skipBaseImageAllowlist(fromLabel, ocpVersions)
	if err != nil {
		return nil, fmt.Errorf("check allowlist skip: %w", err)
	}
	if skipAllowlist {
		slog.Info("skipping base image allowlist for binaryless fragment", "versions", ocpVersions)
	} else if err := ValidateAllowedBaseImageRepository(setup.BaseImageRepository); err != nil {
		// Returned as-is: ValidateAllowedBaseImageRepository already includes the rejected repository.
		return nil, err
	}
	primaryOCP, err := PrimaryOCPVersionForOPM(ocpVersions)
	if err != nil {
		return nil, fmt.Errorf("select primary OCP version: %w", err)
	}
	opmPath, err := BundledOPMPathForVersion(primaryOCP, input.OPMBinDir)
	if err != nil {
		return nil, fmt.Errorf("select bundled opm: %w", err)
	}

	catalogPath, err := ResolveCatalogConfigPath(inspect.Labels)
	if err != nil {
		return nil, fmt.Errorf("resolve catalog config path: %w", err)
	}

	extractRoot, err := os.MkdirTemp("", "fbc-validate-extract-")
	if err != nil {
		return nil, fmt.Errorf("create extract root: %w", err)
	}
	result := &ValidationSetupResult{
		ImageSetup:  setup,
		OCPVersions: ocpVersions,
		PrimaryOCP:  primaryOCP,
		CatalogPath: catalogPath,
		extractRoot: extractRoot,
		OPMBinary:   opmPath,
	}

	extractFn := input.ExtractFilesystem
	if extractFn == nil {
		extractFn = ExtractFBCImageFilesystem
	}
	if err := extractFn(ctx, setup.SourceImageRef, extractRoot); err != nil {
		_ = result.Cleanup()
		return nil, fmt.Errorf("extract FBC image: %w", err)
	}

	catalogDir, err := catalogDirFromExtractRoot(extractRoot, catalogPath)
	if err != nil {
		_ = result.Cleanup()
		return nil, fmt.Errorf("resolve catalog directory: %w", err)
	}
	if err := validateCatalogDirNonEmpty(catalogDir); err != nil {
		_ = result.Cleanup()
		return nil, fmt.Errorf("validate catalog directory: %w", err)
	}
	result.CatalogDir = catalogDir

	return result, nil
}
