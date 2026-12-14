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
	"io"
	"os"
	"strings"

	imagepkg "github.com/konflux-ci/operator-foundry/pkg/image"
)

// ValidateOptions contains inputs for operator-foundry fbc validate.
type ValidateOptions struct {
	ImageURL          string
	ImageDigest       string
	OutputDir         string
	ResultFile        string
	Stderr            io.Writer
	Inspector         imagepkg.ImageInspector
	OPMBinDir         string
	ExtractFilesystem ImageFilesystemExtractor
}

// Validate runs image setup and structural checks in extract-and-validate order.
func Validate(ctx context.Context, opts ValidateOptions) error {
	if strings.TrimSpace(opts.OutputDir) == "" {
		return fmt.Errorf("output directory is empty")
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	inspector := opts.Inspector
	if inspector == nil {
		// Same registry login as the layer download.
		inspector = newContainersImageInspector()
	}

	setup, err := PrepareValidationEnv(ctx, inspector, ValidationSetupInput{
		ImageURL:          opts.ImageURL,
		ImageDigest:       opts.ImageDigest,
		OPMBinDir:         opts.OPMBinDir,
		ExtractFilesystem: opts.ExtractFilesystem,
	})
	if err != nil {
		return err
	}
	defer func() {
		_ = setup.Cleanup()
	}()

	_, _ = fmt.Fprintf(stderr, "validation setup complete (catalog=%s, opm=%s, ocp=%s)\n",
		setup.CatalogDir, setup.OPMBinary, setup.PrimaryOCP)

	_, _ = fmt.Fprintln(stderr, "Validating FBC image structure.")
	structure, err := checkStructure(ctx, setup.extractRoot, setup.CatalogDir, stderr)
	if err != nil {
		return fmt.Errorf("check image structure: %w", err)
	}
	structure.report(stderr)

	reportNotImplemented(stderr, "validate-catalog")
	reportNotImplemented(stderr, "render-catalog")
	reportNotImplemented(stderr, "check-package-entries")
	reportNotImplemented(stderr, "check-forbidden-bundle-metadata")
	reportNotImplemented(stderr, "check-required-bundle-metadata")
	reportNotImplemented(stderr, "check-bundle-images-pinned")
	reportNotImplemented(stderr, "check-bundle-image-registries")
	reportNotImplemented(stderr, "discover-related-images")

	// Reserved for post-setup checks (catalog.json, TEST_OUTPUT). Unused during setup.
	_ = opts.OutputDir
	_ = opts.ResultFile

	return ErrValidationChecksNotImplemented
}

func reportNotImplemented(stderr io.Writer, name string) {
	_, _ = fmt.Fprintf(stderr, "%s: not implemented\n", name)
}
