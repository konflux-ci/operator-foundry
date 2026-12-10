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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	imagepkg "github.com/konflux-ci/operator-foundry/pkg/image"
)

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

// Validate runs image setup, then reports pending validation checks in extract-and-validate order.
func Validate(ctx context.Context, opts ValidateOptions) error {
	if strings.TrimSpace(opts.OutputDir) == "" {
		return fmt.Errorf("output directory is empty")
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
