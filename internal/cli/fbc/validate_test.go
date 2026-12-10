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
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateCmd_RunsWithCanceledContext(t *testing.T) {
	cmd := NewFBCCmd()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cmd.SetContext(ctx)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	dir := t.TempDir()
	cmd.SetArgs([]string{
		"validate",
		"--image-url", "registry.example.com/ns/fbc",
		"--image-digest", "sha256:3333333333333333333333333333333333333333333333333333333333333333",
		"--output-dir", dir,
		"--images-processed-file", filepath.Join(dir, "images-processed.json"),
		"--ignore-checks", "render-catalog",
	})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected validate to fail before reaching a registry")
	}
}

func TestValidateCmd_RejectsEmptyOutputDir(t *testing.T) {
	cmd := NewFBCCmd()
	cmd.SetOut(&bytes.Buffer{})
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	dir := t.TempDir()
	cmd.SetArgs([]string{
		"validate",
		"--image-url", "registry.example.com/ns/fbc",
		"--image-digest", "sha256:3333333333333333333333333333333333333333333333333333333333333333",
		"--output-dir", "",
		"--images-processed-file", filepath.Join(dir, "images-processed.json"),
	})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "output directory is empty") {
		t.Fatalf("err = %v, want empty output directory", err)
	}
}
