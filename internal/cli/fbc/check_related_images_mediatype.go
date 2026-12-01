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

package fbc

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/konflux-ci/operator-foundry/pkg/image"
	"github.com/konflux-ci/operator-foundry/pkg/mediatype"
	"github.com/konflux-ci/operator-foundry/pkg/testoutput"
	"github.com/spf13/cobra"
)

func newCheckRelatedImagesMediaTypeCmd() *cobra.Command {
	var ocpVersion string
	var relatedImagesPath string
	var imageMirrorSetPath string
	var outputFile string

	cmd := &cobra.Command{
		Use:   "check-related-images-mediatype",
		Short: "Check related images for incompatible OCI mediaTypes",
		Long: `Checks whether the list of related bundle images saved as JSON is compliant 
with the condition that OCI mediaType is not present for OCP < v4.21.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Read the JSON list with related image references
			relatedImages, err := loadRelatedImages(relatedImagesPath)
			if err != nil {
				return err
			}

			fetcher, err := newMediaTypeFetcher(imageMirrorSetPath)
			if err != nil {
				return err
			}
			result, err := mediatype.CheckRelatedImagesMediaType(cmd.Context(), ocpVersion, relatedImages, fetcher)
			if err != nil {
				return err
			}

			// Format the result as Tekton TEST_OUTPUT JSON
			var output string
			if result.Skipped {
				output, err = testoutput.MakeResultJSON(
					testoutput.ResultSuccess,
					testoutput.WithSuccesses(1),
					testoutput.WithNote("Check skipped: OCP version supports OCI natively."),
				)
			} else if len(result.WrongMediaTypeImages) == 0 && len(result.BrokenImages) == 0 {
				output, err = testoutput.MakeResultJSON(
					testoutput.ResultSuccess,
					testoutput.WithSuccesses(1),
					testoutput.WithNote("All related images use compatible mediaTypes."),
				)
			} else {
				note := fmt.Sprintf(
					"Related images mediaType check failed: incompatible=%d, unavailable=%d. See task log for details.",
					len(result.WrongMediaTypeImages),
					len(result.BrokenImages),
				)
				output, err = testoutput.MakeResultJSON(
					testoutput.ResultFailure,
					testoutput.WithFailures(1),
					testoutput.WithNote(note),
				)
			}
			if err != nil {
				return err
			}

			// Write result to file or stdout
			if outputFile != "" {
				if err := os.WriteFile(outputFile, []byte(output+"\n"), 0644); err != nil {
					return err
				}
			} else {
				fmt.Println(output)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&ocpVersion, "ocp-version", "", "OCP version to check the related bundle images against (required)")
	cmd.Flags().StringVar(&relatedImagesPath, "related-images-json-path", "", "Path to the file with saved JSON list of related bundle images (required)")
	cmd.Flags().StringVar(&imageMirrorSetPath, "image-mirror-set-path", "", "Optional path to an ImageDigestMirrorSet YAML file used when the original pullspec is unreachable")
	cmd.Flags().StringVar(&outputFile, "output", "", "Path to write the result (default: stdout)")

	for _, flag := range []string{"ocp-version", "related-images-json-path"} {
		if err := cmd.MarkFlagRequired(flag); err != nil {
			panic(err)
		}
	}

	return cmd
}

// newMediaTypeFetcher returns a RegistryFetcher, optionally wrapped with IDMS
// mirroring. A missing mirror-set file is treated as no mirrors (logged); a
// present but invalid file is an error.
func newMediaTypeFetcher(imageMirrorSetPath string) (mediatype.ManifestFetcher, error) {
	var fetcher mediatype.ManifestFetcher = &mediatype.RegistryFetcher{}
	if imageMirrorSetPath == "" {
		return fetcher, nil
	}

	mirrorMap, err := image.LoadMirrorConfigFromFile(imageMirrorSetPath)
	if err != nil {
		if errors.Is(err, image.ErrMirrorConfigReadFailed) {
			slog.Warn("mirror config file missing or unreadable, continuing without mirrors",
				"path", imageMirrorSetPath,
				"error", err,
			)
			return fetcher, nil
		}
		return nil, err
	}
	slog.Info("loaded ImageDigestMirrorSet for mediaType check",
		"path", imageMirrorSetPath,
		"sources", len(mirrorMap),
	)
	return &mediatype.MirroringFetcher{Inner: fetcher, Mirrors: mirrorMap}, nil
}

// loadRelatedImages reads the JSON file at path and returns the image reference strings it contains.
func loadRelatedImages(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read related images JSON from %q: %w", path, err)
	}
	var images []string
	if err := json.Unmarshal(data, &images); err != nil {
		return nil, fmt.Errorf("failed to parse related images JSON from %q: %w", path, err)
	}
	if images == nil {
		return nil, fmt.Errorf("related images JSON must be a non-null array")
	}
	return images, nil
}
