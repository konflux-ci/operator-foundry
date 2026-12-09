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

package catalog

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

const (
	testFileMode      = 0o600
	testDirectoryMode = 0o755
)

// writeTestFile writes contents to path with mode after creating parent directories.
func writeTestFile(t *testing.T, path, contents string, mode fs.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), testDirectoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
}

// catalogTestFile writes input to a temporary catalog file and returns it opened for reading.
func catalogTestFile(t *testing.T, input string) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "catalog.json")
	writeTestFile(t, path, input, testFileMode)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}
