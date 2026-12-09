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
	"os"
	"path/filepath"
	"strings"

	"github.com/konflux-ci/operator-foundry/pkg/ocp"
)

const defaultBundledOPMBinDir = "/usr/local/bin"

// BundledOPMPathForVersion resolves the versioned opm path installed in the operator-foundry image.
func BundledOPMPathForVersion(ocpVersion string, binDir string) (string, error) {
	ocpVersion = strings.TrimSpace(ocpVersion)
	if err := ocp.ValidateOCPVersion(ocpVersion); err != nil {
		return "", err
	}
	ocpVersion = strings.TrimPrefix(ocpVersion, "v")
	if binDir == "" {
		binDir = defaultBundledOPMBinDir
	}
	path := filepath.Join(binDir, "opm-v"+ocpVersion)
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%q: %w", path, ErrBundledOPMNotFound)
		}
		return "", fmt.Errorf("stat bundled opm %q: %w", path, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory: %w", path, ErrBundledOPMNotFound)
	}
	mode := info.Mode()
	if mode&0o111 == 0 {
		return "", fmt.Errorf("%q is not executable: %w", path, ErrBundledOPMNotFound)
	}
	return path, nil
}
