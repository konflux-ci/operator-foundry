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
	"os"

	"github.com/google/go-containerregistry/pkg/v1/remote"
	imagepkg "github.com/konflux-ci/operator-foundry/pkg/image"
	"github.com/konflux-ci/operator-foundry/pkg/ocp"
)

// ImageFilesystemExtractor exports an FBC image root filesystem into destDir.
type ImageFilesystemExtractor func(ctx context.Context, imageRef, destDir string, remoteOpts ...remote.Option) error

// ValidationSetupInput configures FBC validation image setup.
type ValidationSetupInput struct {
	ImageURL          string
	ImageDigest       string
	OPMBinDir         string
	RemoteOpts        []remote.Option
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

// Cleanup removes the temporary extract directory.
func (r *ValidationSetupResult) Cleanup() error {
	if r == nil || r.extractRoot == "" {
		return nil
	}
	err := os.RemoveAll(r.extractRoot)
	r.extractRoot = ""
	return err
}

// PrepareValidationEnv runs validate-fbc setup: image resolution, allowlist, OCP/catalog, extract, bundled opm.
func PrepareValidationEnv(ctx context.Context, inspector imagepkg.ImageInspector, input ValidationSetupInput) (*ValidationSetupResult, error) {
	setup, err := PrepareImageSetup(ctx, inspector, ImageSetupInput{
		ImageURL:    input.ImageURL,
		ImageDigest: input.ImageDigest,
	})
	if err != nil {
		return nil, fmt.Errorf("prepare image setup: %w", err)
	}

	// Returned as-is: ValidateAllowedBaseImageRepository already includes the rejected repository.
	if err := ValidateAllowedBaseImageRepository(setup.BaseImageRepository); err != nil {
		return nil, err
	}

	inspect, err := inspector.Inspect(ctx, setup.SourceImageRef)
	if err != nil {
		return nil, fmt.Errorf("inspect source image %q: %w", setup.SourceImageRef, err)
	}

	ocpVersions, err := ocp.GetOCPVersionsFromFBCFragment(inspect.Labels, setup.BaseImageTag)
	if err != nil {
		return nil, fmt.Errorf("resolve OCP version: %w", err)
	}
	primaryOCP, err := PrimaryOCPVersionForOPM(ocpVersions)
	if err != nil {
		return nil, fmt.Errorf("select primary OCP version: %w", err)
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
	}

	extractFn := input.ExtractFilesystem
	if extractFn == nil {
		extractFn = ExtractFBCImageFilesystem
	}
	if err := extractFn(ctx, setup.SourceImageRef, extractRoot, input.RemoteOpts...); err != nil {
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

	opmPath, err := BundledOPMPathForVersion(primaryOCP, input.OPMBinDir)
	if err != nil {
		_ = result.Cleanup()
		return nil, fmt.Errorf("select bundled opm: %w", err)
	}
	result.OPMBinary = opmPath

	return result, nil
}
