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
	"errors"
	"testing"
)

func TestResolveCatalogConfigPath(t *testing.T) {
	got, err := ResolveCatalogConfigPath(map[string]string{
		labelFBCIndexConfigs: "/configs",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "/configs" {
		t.Fatalf("got %q, want /configs", got)
	}

	_, err = ResolveCatalogConfigPath(map[string]string{})
	if !errors.Is(err, ErrCatalogConfigPathMissing) {
		t.Fatalf("expected ErrCatalogConfigPathMissing, got %v", err)
	}

	_, err = ResolveCatalogConfigPath(nil)
	if !errors.Is(err, ErrCatalogConfigPathMissing) {
		t.Fatalf("expected ErrCatalogConfigPathMissing for nil labels, got %v", err)
	}
}

func TestPrimaryOCPVersionForOPM(t *testing.T) {
	got, err := PrimaryOCPVersionForOPM([]string{"v4.20", "4.21", "v5.0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "5.0" {
		t.Fatalf("got %q, want 5.0", got)
	}

	got, err = PrimaryOCPVersionForOPM([]string{"v4.17"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "4.17" {
		t.Fatalf("got %q, want 4.17", got)
	}

	_, err = PrimaryOCPVersionForOPM(nil)
	if err == nil {
		t.Fatal("expected error for empty version list")
	}

	_, err = PrimaryOCPVersionForOPM([]string{"4.17", "not-a-version"})
	if err == nil {
		t.Fatal("expected error for unparseable version")
	}

	_, err = PrimaryOCPVersionForOPM([]string{"not-a-version"})
	if err == nil {
		t.Fatal("expected error for a single unparseable version")
	}
}
