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

import "errors"

// Image setup errors.
var (
	// ErrBaseImageNotAllowed is returned when the FBC base image repository is not on the allowlist.
	ErrBaseImageNotAllowed = errors.New("base image repository is not allowed for a file-based catalog image")
	// ErrCatalogConfigPathMissing is returned when the index configs label is absent or empty.
	ErrCatalogConfigPathMissing = errors.New("catalog config path label is missing")
	// ErrBundledOPMNotFound is returned when no bundled opm binary exists for the OCP version.
	ErrBundledOPMNotFound = errors.New("bundled opm binary not found")
)

// Post-setup validation errors.
var (
	// ErrValidationChecksNotImplemented is returned when post-setup validate-fbc checks are not implemented yet.
	ErrValidationChecksNotImplemented = errors.New("FBC validation checks after setup are not implemented yet")
)
