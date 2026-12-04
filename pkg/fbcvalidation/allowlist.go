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
)

// allowedFBCBaseRepositories matches validate-fbc v0.3 extract-and-validate Bash allowlist.
var allowedFBCBaseRepositories = []string{
	"registry.redhat.io/openshift4/ose-operator-registry",
	"registry.redhat.io/openshift4/ose-operator-registry-rhel9",
	"registry.redhat.io/openshift5/ose-operator-registry",
	"registry.redhat.io/openshift5/ose-operator-registry-rhel9",
	"brew.registry.redhat.io/rh-osbs/openshift-ose-operator-registry-rhel9",
}

// ValidateAllowedBaseImageRepository ensures the base image repo matches validate-fbc Bash policy.
func ValidateAllowedBaseImageRepository(baseImageRepository string) error {
	repo := strings.TrimSpace(baseImageRepository)
	if repo == "" {
		return fmt.Errorf("base image repository is empty: %w", ErrBaseImageNotAllowed)
	}
	for _, allowed := range allowedFBCBaseRepositories {
		if repo == allowed {
			return nil
		}
	}
	return fmt.Errorf("%q is not an allowed base image repository (allowed: %s): %w", repo, strings.Join(allowedFBCBaseRepositories, ", "), ErrBaseImageNotAllowed)
}
