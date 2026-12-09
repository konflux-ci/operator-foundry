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
	"fmt"
	"strings"

	"github.com/konflux-ci/operator-foundry/pkg/ocp"
)

const labelFBCIndexConfigs = "operators.operatorframework.io.index.configs.v1"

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

// PrimaryOCPVersionForOPM picks the highest OCP version for bundled opm selection.
// A leading "v" from dev.konflux-ci.fbc.openshift.versions is stripped so the
// result matches bundled names such as opm-v4.17.
func PrimaryOCPVersionForOPM(versions []string) (string, error) {
	if len(versions) == 0 {
		return "", fmt.Errorf("no OCP versions provided")
	}
	for _, v := range versions {
		if err := ocp.ValidateOCPVersion(v); err != nil {
			return "", err
		}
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
	return strings.TrimPrefix(strings.TrimSpace(primary), "v"), nil
}
