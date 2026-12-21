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

package ocp

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"

	"github.com/keilerkonzept/dockerfile-json/pkg/dockerfile"
	"github.com/moby/buildkit/frontend/dockerfile/instructions"

	"github.com/konflux-ci/operator-foundry/pkg/image"
)

type ocpVersion struct {
	major int
	minor int
}

const (
	// fbcOCPVersionLabel is the ADR 0074 version label.
	fbcOCPVersionLabel = "dev.konflux-ci.fbc.openshift.versions"
	// legacyFBCOCPVersionLabel is the Phase 1 label still written on built fragments.
	legacyFBCOCPVersionLabel = "com.redhat.fbc.openshift.version"
)

// fbcOCPVersionLabelKeys is the lookup order. The ADR label wins when both are set.
var fbcOCPVersionLabelKeys = []string{fbcOCPVersionLabel, legacyFBCOCPVersionLabel}

var ocpVersionRegex = regexp.MustCompile(`^[4-9]\.(0|[1-9][0-9]*)$`)

// GetOCPVersionsFromFBCFragment returns the validated OCP versions from the
// fragment's labels in their original order. It preserves any leading "v" in
// the returned versions so callers can use them directly as catalog image tags.
// If neither version label is present, it returns the validated base image tag as
// the only version. It reports all invalid label entries and returns no versions on error.
func GetOCPVersionsFromFBCFragment(labels map[string]string, baseTag string) ([]string, error) {
	versions, _, err := ResolveOCPVersionsFromFBCFragment(labels, baseTag)
	return versions, err
}

// ResolveOCPVersionsFromFBCFragment returns the fragment's OCP versions and
// whether they came from a version label. fromLabel is false when the only
// version is the parent image tag. An invalid label is an error and does not
// fall through to the other label or the parent tag.
func ResolveOCPVersionsFromFBCFragment(labels map[string]string, baseTag string) ([]string, bool, error) {
	labelName, raw, present := lookupFBCOCPVersionLabel(labels)
	if !present {
		slog.Info("OCP version label not found, falling back to base image tag", "labels", fbcOCPVersionLabelKeys)
		if err := ValidateOCPVersion(baseTag); err != nil {
			return nil, false, fmt.Errorf("invalid base image tag: %w", err)
		}
		return []string{baseTag}, false, nil
	}

	versions, err := parseAndValidateFBCOCPVersions(labelName, raw)
	if err != nil {
		return nil, true, err
	}
	return versions, true, nil
}

// lookupFBCOCPVersionLabel returns the first present FBC OCP version label key, its raw value, and true.
// It returns empty strings and false when no version label is set.
func lookupFBCOCPVersionLabel(labels map[string]string) (string, string, bool) {
	for _, key := range fbcOCPVersionLabelKeys {
		raw, present := labels[key]
		if present {
			return key, raw, true
		}
	}
	return "", "", false
}

// parseAndValidateFBCOCPVersions parses the raw label value and validates every version entry.
func parseAndValidateFBCOCPVersions(labelName, raw string) ([]string, error) {
	versions, err := parseFBCOCPVersionLabel(labelName, raw)
	if err != nil {
		return nil, err
	}
	var validationErrors []error
	for i, version := range versions {
		if err := ValidateOCPVersion(version); err != nil {
			validationErrors = append(validationErrors, fmt.Errorf("label %q version %d: %w", labelName, i+1, err))
		}
	}
	if err := errors.Join(validationErrors...); err != nil {
		return nil, err
	}
	return versions, nil
}

// GetOCPVersionsFromDockerfile returns the OCP versions targeted by the FBC fragment.
// It first tries dev.konflux-ci.fbc.openshift.versions, then
// com.redhat.fbc.openshift.version, then the base image tag.
// buildArgs resolves any ARG references (e.g. FROM image:${CATALOG_VERSION})
// in the base image tag; a Dockerfile ARG's own default value is used for
// any key not present in buildArgs.
func GetOCPVersionsFromDockerfile(d *dockerfile.Dockerfile, buildArgs map[string]string) ([]string, error) {
	if d == nil {
		return nil, fmt.Errorf("dockerfile is nil")
	}

	versions, err := getOCPVersionsFromDockerfileLabel(d)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		slog.Info("OCP version label not found, falling back to base image tag", "labels", fbcOCPVersionLabelKeys)
		version, err := getOCPVersionFromDockerfileBaseImage(d, buildArgs)
		if err != nil {
			return nil, fmt.Errorf("failed to determine OCP version: %w", err)
		}
		slog.Info("determined OCP version from base image tag", "version", version)
		versions = []string{version}
	}

	for _, v := range versions {
		if err := ValidateOCPVersion(v); err != nil {
			return nil, err
		}
	}

	for i, v := range versions {
		versions[i] = strings.TrimPrefix(v, "v")
	}

	slog.Info("fetched OCP versions", "versions", versions)
	return versions, nil
}

// getOCPVersionsFromDockerfileLabel reads the OCP version label
// from the Dockerfile and returns the list of targeted OCP versions.
// Returns nil if the label is not present.
func getOCPVersionsFromDockerfileLabel(d *dockerfile.Dockerfile) ([]string, error) {
	for _, key := range fbcOCPVersionLabelKeys {
		raw := getFBCLabel(d, key)
		if raw == "" {
			continue
		}
		versions, err := parseFBCOCPVersionLabel(key, raw)
		if err != nil {
			return nil, err
		}
		slog.Info("determined OCP version(s) from Dockerfile label", "label", key, "versions", versions)
		return versions, nil
	}
	return nil, nil
}

// parseFBCOCPVersionLabel decodes a non-empty JSON array of strings and rejects JSON null.
func parseFBCOCPVersionLabel(labelName, raw string) ([]string, error) {
	var versions []string
	if err := json.Unmarshal([]byte(raw), &versions); err != nil {
		return nil, fmt.Errorf("label %q must contain a valid JSON array: %w", labelName, err)
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("label %q must contain a non-empty JSON array", labelName)
	}
	return versions, nil
}

// getOCPVersionFromDockerfileBaseImage extracts the OCP version from the base image tag
// in the final Dockerfile stage, as a fallback when the label is absent.
// e.g. FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:v4.15 → "v4.15"
//
// The base image reference may contain an ARG reference (e.g.
// FROM ...:${CATALOG_VERSION}), commonly used so the same Dockerfile can be
// built against different OCP base images via --build-arg. Such references
// are resolved using buildArgs first, falling back to the ARG's own default
// value declared in the Dockerfile.
func getOCPVersionFromDockerfileBaseImage(d *dockerfile.Dockerfile, buildArgs map[string]string) (string, error) {
	if len(d.Stages) == 0 {
		return "", fmt.Errorf("no stages found in Dockerfile")
	}

	d.Expand(func(key string) (string, error) {
		if value, ok := buildArgs[key]; ok {
			return value, nil
		}
		return "", fmt.Errorf("build arg %q not provided", key)
	})

	lastStage := d.Stages[len(d.Stages)-1]
	baseImage := lastStage.BaseName
	if baseImage == "" {
		return "", fmt.Errorf("base image is empty in final stage")
	}

	slog.Info("extracting OCP version from base image", "image", baseImage)

	parsed, err := image.ParseImageURL(baseImage)
	if err != nil {
		return "", fmt.Errorf("could not parse base image reference %q: %w (if the tag references a build ARG without a usable default, pass its value with --build-arg, or add the %s or %s label instead)", baseImage, err, fbcOCPVersionLabel, legacyFBCOCPVersionLabel)
	}

	if parsed.Tag == "" {
		return "", fmt.Errorf("base image %q has no version tag", baseImage)
	}

	return parsed.Tag, nil
}

// getFBCLabel searches the final Dockerfile stage for a LABEL instruction
// matching the given key, returning the value that would survive into the
// built image. Commands are iterated in reverse so the last declaration
// wins, mirroring Docker's label precedence rules.
// Only the final stage is searched since earlier builder stages do not
// contribute labels to the built image.
func getFBCLabel(d *dockerfile.Dockerfile, key string) string {
	if len(d.Stages) == 0 {
		return ""
	}
	lastStage := d.Stages[len(d.Stages)-1]
	for j := len(lastStage.Commands) - 1; j >= 0; j-- {
		cmd := lastStage.Commands[j]
		labelCmd, ok := cmd.Command.(*instructions.LabelCommand)
		if !ok {
			continue
		}
		for k := len(labelCmd.Labels) - 1; k >= 0; k-- {
			if labelCmd.Labels[k].Key == key {
				return labelCmd.Labels[k].Value
			}
		}
	}
	return ""
}

// ValidateOCPVersion returns an error if the version is not in the expected
// major.minor format, with an optional leading "v" (e.g., 4.21 or v5.0).
func ValidateOCPVersion(version string) error {
	v := strings.TrimPrefix(version, "v")
	if v == "" {
		return fmt.Errorf("OCP version cannot be empty")
	}
	if !ocpVersionRegex.MatchString(v) {
		return fmt.Errorf("invalid OCP version %q (expected an optional 'v' followed by major.minor format, e.g., 4.21 or v5.0)", version)
	}
	return nil
}

// AllOCPVersionsGTE returns true if all versions in the list are >= the threshold.
// Returns an error if any version or the threshold cannot be parsed.
func AllOCPVersionsGTE(versions []string, threshold string) (bool, error) {
	if len(versions) == 0 {
		return false, nil
	}
	for _, v := range versions {
		gte, err := OCPVersionGTE(v, threshold)
		if err != nil {
			return false, err
		}
		if !gte {
			return false, nil
		}
	}
	return true, nil
}

// OCPVersionGTE returns true if version >= threshold.
// Both must be in major.minor format, with or without a leading "v" (e.g., 4.21 or v5.0).
// Returns an error if either version string cannot be parsed.
func OCPVersionGTE(version, threshold string) (bool, error) {
	if err := ValidateOCPVersion(version); err != nil {
		return false, fmt.Errorf("invalid version provided for comparison: %w", err)
	}
	if err := ValidateOCPVersion(threshold); err != nil {
		return false, fmt.Errorf("invalid threshold provided for comparison: %w", err)
	}

	v := parseOCPVersion(strings.TrimPrefix(version, "v"))
	t := parseOCPVersion(strings.TrimPrefix(threshold, "v"))

	if v == nil {
		return false, fmt.Errorf("failed to parse version %q", version)
	}
	if t == nil {
		return false, fmt.Errorf("failed to parse threshold %q", threshold)
	}

	if v.major != t.major {
		return v.major > t.major, nil
	}
	return v.minor >= t.minor, nil
}

// BundleMetadataRequirements holds the required and forbidden olm.bundle property types.
type BundleMetadataRequirements struct {
	Required  string
	Forbidden string
}

// BundleMetadataPropertyRequirements returns the required and forbidden olm.bundle
// property types for a target OCP version.
// Starting with OCP 4.17, olm.csv.metadata replaces olm.bundle.object.
// On error, the returned requirements have empty fields.
func BundleMetadataPropertyRequirements(version string) (BundleMetadataRequirements, error) {
	const (
		bundleObject         = "olm.bundle.object"
		csvMetadata          = "olm.csv.metadata"
		csvMetadataThreshold = "4.17"
	)

	gte, err := OCPVersionGTE(version, csvMetadataThreshold)
	if err != nil {
		return BundleMetadataRequirements{}, fmt.Errorf("failed to determine bundle metadata formats: %w", err)
	}
	if gte {
		return BundleMetadataRequirements{Required: csvMetadata, Forbidden: bundleObject}, nil
	}
	return BundleMetadataRequirements{Required: bundleObject, Forbidden: csvMetadata}, nil
}

// parseOCPVersion parses "4.15" into [4, 15]. Returns nil on failure.
func parseOCPVersion(v string) *ocpVersion {
	parts := strings.SplitN(v, ".", 2)
	if len(parts) != 2 {
		return nil
	}

	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return nil
	}

	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return nil
	}

	return &ocpVersion{major: major, minor: minor}
}
