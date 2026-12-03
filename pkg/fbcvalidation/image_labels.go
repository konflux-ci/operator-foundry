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
	"encoding/json"
	"fmt"
	"strings"

	"github.com/konflux-ci/operator-foundry/pkg/ocp"
)

const (
	labelFBCOpenShiftVersion = "com.redhat.fbc.openshift.version"
	labelFBCIndexConfigs     = "operators.operatorframework.io.index.configs.v1"
)

// ResolveCatalogConfigPath returns the catalog directory path from image labels.
func ResolveCatalogConfigPath(labels map[string]string) (string, error) {
	if labels == nil {
		return "", fmt.Errorf("labels are nil: %w", ErrCatalogConfigPathMissing)
	}
	path := strings.TrimSpace(labels[labelFBCIndexConfigs])
	if path == "" {
		return "", fmt.Errorf("label %q is missing: %w", labelFBCIndexConfigs, ErrCatalogConfigPathMissing)
	}
	return path, nil
}

// ResolveOCPVersionsFromFBCImage returns targeted OCP versions from the built FBC image.
// It prefers com.redhat.fbc.openshift.version and falls back to the base image tag.
func ResolveOCPVersionsFromFBCImage(labels map[string]string, baseImageTag string) ([]string, error) {
	versions, err := ocpVersionsFromImageLabel(labels)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		version, err := ocpVersionFromBaseTag(baseImageTag)
		if err != nil {
			return nil, fmt.Errorf("could not get OCP version from FBC image: %w", err)
		}
		versions = []string{version}
	}

	normalized := make([]string, 0, len(versions))
	for _, v := range versions {
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		if err := ocp.ValidateOCPVersion(v); err != nil {
			return nil, err
		}
		normalized = append(normalized, v)
	}
	return normalized, nil
}

// PrimaryOCPVersionForOPM picks the highest OCP version for bundled opm selection.
func PrimaryOCPVersionForOPM(versions []string) (string, error) {
	if len(versions) == 0 {
		return "", fmt.Errorf("no OCP versions provided")
	}
	primary := versions[0]
	for _, v := range versions[1:] {
		gte, err := ocp.OCPVersionGTE(v, primary)
		if err != nil {
			return "", err
		}
		if gte {
			primary = v
		}
	}
	return primary, nil
}

func ocpVersionsFromImageLabel(labels map[string]string) ([]string, error) {
	if labels == nil {
		return nil, nil
	}
	raw := strings.TrimSpace(labels[labelFBCOpenShiftVersion])
	if raw == "" {
		return nil, nil
	}
	var versions []string
	if err := json.Unmarshal([]byte(raw), &versions); err != nil {
		return nil, fmt.Errorf("label %q must contain a valid JSON array: %w", labelFBCOpenShiftVersion, err)
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("label %q must contain a non-empty JSON array", labelFBCOpenShiftVersion)
	}
	return versions, nil
}

func ocpVersionFromBaseTag(tag string) (string, error) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return "", fmt.Errorf("base image tag is empty")
	}
	version := strings.TrimPrefix(tag, "v")
	if err := ocp.ValidateOCPVersion(version); err != nil {
		return "", fmt.Errorf("base image tag %q is not a valid OCP version: %w", tag, err)
	}
	return version, nil
}
