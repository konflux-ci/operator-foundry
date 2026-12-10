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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/konflux-ci/operator-foundry/pkg/catalog"
	imagepkg "github.com/konflux-ci/operator-foundry/pkg/image"
)

const renderedCatalogFilename = "catalog.json"

// ValidateOptions contains inputs for operator-foundry fbc validate.
type ValidateOptions struct {
	ImageURL    string
	ImageDigest string
	OutputDir   string
	// IgnoreChecks names validate-fbc checks to skip. The CLI accepts the flag;
	// checks are not applied until the post-setup checks land.
	IgnoreChecks        []string
	ImagesProcessedFile string
	ResultFile          string
	Stderr              io.Writer
	Inspector           imagepkg.ImageInspector
	RemoteOpts          []remote.Option
	OPMBinDir           string
	ExtractFilesystem   ImageFilesystemExtractor
}

// Validate prepares the image, renders its catalog, and reports pending validation checks.
func Validate(ctx context.Context, opts ValidateOptions) error {
	if strings.TrimSpace(opts.OutputDir) == "" {
		return fmt.Errorf("output directory is empty")
	}
	if hasParentComponent(opts.OutputDir) {
		return fmt.Errorf("--output-dir must not contain a parent directory component")
	}
	if hasParentComponent(opts.ImagesProcessedFile) {
		return fmt.Errorf("--images-processed-file must not contain a parent directory component")
	}
	outputPath := filepath.Join(opts.OutputDir, renderedCatalogFilename)
	if opts.ImagesProcessedFile != "" {
		if err := validateOutputPaths(outputPath, opts.ImagesProcessedFile); err != nil {
			return err
		}
	}

	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	remoteOpts := opts.RemoteOpts
	inspector := opts.Inspector
	if inspector == nil {
		// Same login as the media-type check: the Docker config on this machine.
		// A caller-supplied Inspector or RemoteOpts is left unchanged.
		if len(remoteOpts) == 0 {
			remoteOpts = []remote.Option{remote.WithAuthFromKeychain(authn.DefaultKeychain)}
		}
		inspector = imagepkg.NewRemoteInspector(remoteOpts...)
	}

	setup, err := PrepareValidationEnv(ctx, inspector, ValidationSetupInput{
		ImageURL:          opts.ImageURL,
		ImageDigest:       opts.ImageDigest,
		OPMBinDir:         opts.OPMBinDir,
		RemoteOpts:        remoteOpts,
		ExtractFilesystem: opts.ExtractFilesystem,
	})
	if err != nil {
		return err
	}
	defer func() {
		_ = setup.Cleanup()
	}()

	if opts.ImagesProcessedFile != "" {
		if err := writeImagesProcessedFile(opts.ImagesProcessedFile, setup.ImageSetup.ProcessedDigests); err != nil {
			return fmt.Errorf("write images-processed result: %w", err)
		}
	}

	_, _ = fmt.Fprintf(stderr, "validation setup complete (catalog=%s, opm=%s, ocp=%s)\n",
		setup.CatalogDir, setup.OPMBinary, setup.PrimaryOCP)

	reportNotImplemented(stderr, "check-health-probe")
	reportNotImplemented(stderr, "check-package-directories-present")
	reportNotImplemented(stderr, "check-package-directories-non-empty")
	reportNotImplemented(stderr, "validate-catalog")
	if err := removePreviousCatalog(outputPath); err != nil {
		return err
	}
	if err := catalog.RenderLocalCatalog(ctx, setup.CatalogDir, setup.OPMBinary, outputPath); err != nil {
		return fmt.Errorf("render extracted catalog: %w", err)
	}
	reportNotImplemented(stderr, "check-package-entries")
	reportNotImplemented(stderr, "check-forbidden-bundle-metadata")
	reportNotImplemented(stderr, "check-required-bundle-metadata")
	reportNotImplemented(stderr, "check-bundle-images-pinned")
	reportNotImplemented(stderr, "check-bundle-image-registries")
	reportNotImplemented(stderr, "discover-related-images")

	// Reserved for the TEST_OUTPUT result.
	_ = opts.ResultFile

	return ErrValidationChecksNotImplemented
}

// Delete the old catalog.json so a failed render leaves no catalog file.
func removePreviousCatalog(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect previous rendered catalog: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("rendered catalog path %q is a directory", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove previous rendered catalog: %w", err)
	}
	return nil
}

func hasParentComponent(path string) bool {
	for component := range strings.SplitSeq(filepath.ToSlash(path), "/") {
		if component == ".." {
			return true
		}
	}
	return false
}

// Reject matching or nested output paths before writing either result.
func validateOutputPaths(catalogPath, processedPath string) error {
	catalog, err := filepath.Abs(catalogPath)
	if err != nil {
		return fmt.Errorf("resolve --output-dir: %w", err)
	}
	processed, err := filepath.Abs(processedPath)
	if err != nil {
		return fmt.Errorf("resolve --images-processed-file: %w", err)
	}

	if catalog == processed {
		return fmt.Errorf("--images-processed-file and --output-dir both use %q", catalog)
	}
	separator := string(filepath.Separator)
	if strings.HasPrefix(catalog, strings.TrimSuffix(processed, separator)+separator) ||
		strings.HasPrefix(processed, strings.TrimSuffix(catalog, separator)+separator) {
		return fmt.Errorf("catalog output %q and --images-processed-file %q cannot contain the other", catalog, processed)
	}

	return nil
}

func writeImagesProcessedFile(path string, digests []string) error {
	if digests == nil {
		digests = []string{}
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, directoryMode); err != nil {
			return fmt.Errorf("create images-processed directory: %w", err)
		}
	}
	data, err := json.Marshal(digests)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func reportNotImplemented(stderr io.Writer, name string) {
	_, _ = fmt.Fprintf(stderr, "%s: not implemented\n", name)
}
