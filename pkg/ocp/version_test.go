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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keilerkonzept/dockerfile-json/pkg/dockerfile"
)

func TestGetOCPVersionsFromFBCFragment(t *testing.T) {
	tests := []struct {
		name    string
		labels  map[string]string
		baseTag string
		want    []string
	}{
		{"label takes precedence", map[string]string{fbcOCPVersionLabel: `["v4.17","4.18"]`}, "v4.19", []string{"v4.17", "4.18"}},
		{"legacy label", map[string]string{legacyFBCOCPVersionLabel: `["v4.18","v4.20"]`}, "v4.19", []string{"v4.18", "v4.20"}},
		{"konflux label wins over legacy label", map[string]string{fbcOCPVersionLabel: `["v4.18"]`, legacyFBCOCPVersionLabel: `["v4.20"]`}, "v4.19", []string{"v4.18"}},
		{"invalid konflux label does not fall through", map[string]string{fbcOCPVersionLabel: "[]", legacyFBCOCPVersionLabel: `["v4.18"]`}, "v4.19", nil},
		{"malformed konflux JSON does not fall through", map[string]string{fbcOCPVersionLabel: "[", legacyFBCOCPVersionLabel: `["v4.18"]`}, "v4.19", nil},
		{"missing label uses base tag", map[string]string{"author": "example"}, "v4.18", []string{"v4.18"}},
		{"empty label", map[string]string{fbcOCPVersionLabel: ""}, "v4.18", nil},
		{"empty array", map[string]string{fbcOCPVersionLabel: "[]"}, "v4.18", nil},
		{"null label", map[string]string{fbcOCPVersionLabel: "null"}, "v4.18", nil},
		{"malformed JSON", map[string]string{fbcOCPVersionLabel: "["}, "v4.18", nil},
		{"numeric array entry", map[string]string{fbcOCPVersionLabel: "[4.17]"}, "v4.18", nil},
		{"version with surrounding whitespace", map[string]string{fbcOCPVersionLabel: `[" 4.17 "]`}, "v4.18", nil},
		{"invalid second version", map[string]string{fbcOCPVersionLabel: `["v4.17","g"]`}, "v4.18", nil},
		{"empty base tag", nil, "", nil},
		{"invalid base tag", nil, "latest", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetOCPVersionsFromFBCFragment(tt.labels, tt.baseTag)
			if tt.want == nil {
				if err == nil || got != nil {
					t.Fatalf("got (%v, %v), want nil versions and an error", got, err)
				}
				return
			}
			if err != nil || !slices.Equal(got, tt.want) {
				t.Fatalf("got (%v, %v), want (%v, nil)", got, err, tt.want)
			}
		})
	}
}

func TestResolveOCPVersionsFromFBCFragment_FromLabel(t *testing.T) {
	versions, fromLabel, err := ResolveOCPVersionsFromFBCFragment(map[string]string{
		legacyFBCOCPVersionLabel: `["v4.18"]`,
	}, "v4.19")
	if err != nil || !fromLabel || !slices.Equal(versions, []string{"v4.18"}) {
		t.Fatalf("legacy label: got (%v, %v, %v)", versions, fromLabel, err)
	}

	versions, fromLabel, err = ResolveOCPVersionsFromFBCFragment(map[string]string{
		fbcOCPVersionLabel: `["v4.20"]`,
	}, "v4.19")
	if err != nil || !fromLabel || !slices.Equal(versions, []string{"v4.20"}) {
		t.Fatalf("konflux label: got (%v, %v, %v)", versions, fromLabel, err)
	}

	versions, fromLabel, err = ResolveOCPVersionsFromFBCFragment(map[string]string{"author": "example"}, "v4.18")
	if err != nil || fromLabel || !slices.Equal(versions, []string{"v4.18"}) {
		t.Fatalf("missing label: got (%v, %v, %v)", versions, fromLabel, err)
	}

	versions, fromLabel, err = ResolveOCPVersionsFromFBCFragment(map[string]string{fbcOCPVersionLabel: "[]"}, "v4.18")
	if versions != nil || err == nil || !fromLabel {
		t.Fatalf("invalid label: got (%v, %v, %v), want nil versions, error, fromLabel true", versions, fromLabel, err)
	}
}

func TestGetOCPVersionsFromFBCFragment_ReportsAllInvalidVersions(t *testing.T) {
	labels := map[string]string{fbcOCPVersionLabel: `["bad","v4.18","also-bad"]`}
	versions, err := GetOCPVersionsFromFBCFragment(labels, "v4.19")
	if versions != nil || err == nil {
		t.Fatalf("got (%v, %v), want nil versions and an error", versions, err)
	}
	for _, want := range []string{`version 1: invalid OCP version "bad"`, `version 3: invalid OCP version "also-bad"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

func mustParseDockerfile(t *testing.T, src string) *dockerfile.Dockerfile {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "Dockerfile")
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatalf("failed to write temp Dockerfile: %v", err)
	}
	d, err := dockerfile.Parse(path)
	if err != nil {
		t.Fatalf("failed to parse test Dockerfile: %v", err)
	}
	return d
}

// ── GetOCPVersionsFromDockerfile ────────────────────────────────────────────────────────────

func TestGetOCPVersionsFromDockerfile_NilDockerfile(t *testing.T) {
	_, err := GetOCPVersionsFromDockerfile(nil, nil)
	if err == nil {
		t.Fatal("expected error for nil Dockerfile, got nil")
	}
}

func TestGetOCPVersionsFromDockerfile_FromLabel(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=["4.20","4.21","5.0"]
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 3 {
		t.Fatalf("got %d versions, want 3", len(versions))
	}
	if versions[0] != "4.20" || versions[1] != "4.21" || versions[2] != "5.0" {
		t.Errorf("got %v, want [4.20 4.21 5.0]", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_FromLegacyLabel(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu
LABEL com.redhat.fbc.openshift.version=["v4.18","4.19"]
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 2 || versions[0] != "4.18" || versions[1] != "4.19" {
		t.Fatalf("got %v, want [4.18 4.19]", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_InvalidKonfluxLabelDoesNotFallThrough(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=[]
LABEL com.redhat.fbc.openshift.version=["4.18"]
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err == nil || versions != nil {
		t.Fatalf("got (%v, %v), want nil versions and an error", versions, err)
	}
}

func TestGetOCPVersionsFromDockerfile_MalformedKonfluxJSONDoesNotFallThrough(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=not-a-json-array
LABEL com.redhat.fbc.openshift.version=["4.18"]
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err == nil || versions != nil {
		t.Fatalf("got (%v, %v), want nil versions and an error", versions, err)
	}
}

func TestGetOCPVersionsFromDockerfile_KonfluxLabelWins(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=["4.18"]
LABEL com.redhat.fbc.openshift.version=["4.20","4.21"]
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "4.18" {
		t.Fatalf("got %v, want [4.18]", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_FromBaseImage(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:v4.15
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "4.15" {
		t.Errorf("got %v, want [4.15]", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_FromBaseImageWithPort(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM registry.example.com:5000/openshift4/ose-operator-registry-rhel9:v4.15
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "4.15" {
		t.Errorf("got %v, want [4.15]", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_LabelTakesPrecedenceOverBaseImage(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:v4.15
LABEL dev.konflux-ci.fbc.openshift.versions=["4.20","4.21"]
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 2 {
		t.Fatalf("got %d versions, want 2", len(versions))
	}
	if versions[0] != "4.20" || versions[1] != "4.21" {
		t.Errorf("got %v, want [4.20 4.21]", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_EmptyLabel_ReturnsError(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=[]
`)
	_, err := GetOCPVersionsFromDockerfile(d, nil)
	if err == nil {
		t.Fatal("expected error for empty label array, got nil")
	}
}

func TestGetOCPVersionsFromDockerfile_InvalidLabelFormat_ReturnsError(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=not-a-json-array
`)
	_, err := GetOCPVersionsFromDockerfile(d, nil)
	if err == nil {
		t.Fatal("expected error for invalid label format, got nil")
	}
}

func TestGetOCPVersionsFromDockerfile_InvalidVersionInLabel_ReturnsError(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=["4.20","invalid"]
`)
	_, err := GetOCPVersionsFromDockerfile(d, nil)
	if err == nil {
		t.Fatal("expected error for invalid OCP version in label, got nil")
	}
}

func TestGetOCPVersionsFromDockerfile_NoLabelNoBaseImageTag_ReturnsError(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9
`)
	_, err := GetOCPVersionsFromDockerfile(d, nil)
	if err == nil {
		t.Fatal("expected error when no label and no versioned base image, got nil")
	}
}

func TestGetOCPVersionsFromDockerfile_LabelInBuilderStageIgnored(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu AS builder
LABEL dev.konflux-ci.fbc.openshift.versions=["4.20"]

FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=["5.0"]
COPY --from=builder /catalog /configs
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "5.0" {
		t.Errorf("got %v, want [5.0] — builder stage label should be ignored", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_DuplicateLabelInStage_LastWins(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=["4.20"]
LABEL dev.konflux-ci.fbc.openshift.versions=["5.0"]
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "5.0" {
		t.Errorf("got %v, want [5.0] — last label declaration should win", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_LabelOnlyInFinalStage(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM ubuntu AS builder
RUN make catalog

FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=["5.0"]
COPY --from=builder /catalog /configs
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "5.0" {
		t.Errorf("got %v, want [5.0]", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_LabelOnlyInBuilderStage_FallsBackToBaseImage(t *testing.T) {
	// label only in builder stage — must NOT be picked up
	// falls back to base image tag
	d := mustParseDockerfile(t, `
FROM ubuntu AS builder
LABEL dev.konflux-ci.fbc.openshift.versions=["4.20"]

FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:v5.0
COPY --from=builder /catalog /configs
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "5.0" {
		t.Errorf("got %v, want [5.0] — should fall back to base image, not use builder stage label", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_DuplicateKeyInSingleLabel_LastWins(t *testing.T) {
	// LABEL with duplicate key on same line — last value must win (Docker semantics)
	d := mustParseDockerfile(t, `
FROM ubuntu
LABEL dev.konflux-ci.fbc.openshift.versions=["4.20"] dev.konflux-ci.fbc.openshift.versions=["5.0"]
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "5.0" {
		t.Errorf("got %v, want [5.0] — last value in LABEL instruction should win", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_TagAndDigestBaseImage_ExtractsTag(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:v4.15@sha256:abc123def456abc123def456abc123def456abc123def456abc123def456abcd
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "4.15" {
		t.Errorf("got %v, want [4.15]", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_DigestOnlyBaseImage_ReturnsError(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9@sha256:abc123def456abc123def456abc123def456abc123def456abc123def456abcd
`)
	_, err := GetOCPVersionsFromDockerfile(d, nil)
	if err == nil {
		t.Fatal("expected error for digest-only base image (no tag), got nil")
	}
}

func TestGetOCPVersionsFromDockerfile_BaseImageTagFromArgDefault_Resolves(t *testing.T) {
	d := mustParseDockerfile(t, `
ARG CATALOG_VERSION=v4.15
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:${CATALOG_VERSION}
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "4.15" {
		t.Errorf("got %v, want [4.15]", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_BaseImageTagFromBuildArg_OverridesDefault(t *testing.T) {
	d := mustParseDockerfile(t, `
ARG CATALOG_VERSION=v4.15
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:${CATALOG_VERSION}
`)
	versions, err := GetOCPVersionsFromDockerfile(d, map[string]string{"CATALOG_VERSION": "v5.0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "5.0" {
		t.Errorf("got %v, want [5.0] — build arg should override the ARG default", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_BaseImageTagFromUnresolvableArg_ReturnsError(t *testing.T) {
	d := mustParseDockerfile(t, `
ARG CATALOG_VERSION
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:${CATALOG_VERSION}
`)
	_, err := GetOCPVersionsFromDockerfile(d, nil)
	if err == nil {
		t.Fatal("expected error when ARG has no default and no build-arg is provided, got nil")
	}
}

func TestGetOCPVersionsFromDockerfile_BaseImageWithNonOCPTag_ReturnsError(t *testing.T) {
	d := mustParseDockerfile(t, `
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:4.17-ubi9
`)
	_, err := GetOCPVersionsFromDockerfile(d, nil)
	if err == nil {
		t.Fatal("expected error for non-OCP base image tag, got nil")
	}
}

func TestGetOCPVersionsFromDockerfile_MultipleBuildArgs_OnlyRelevantOneUsed(t *testing.T) {
	d := mustParseDockerfile(t, `
ARG CATALOG_VERSION=v4.15
ARG OTHER_ARG=unused-default
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:${CATALOG_VERSION}
`)
	versions, err := GetOCPVersionsFromDockerfile(d, map[string]string{
		"OTHER_ARG":                "irrelevant",
		"CATALOG_VERSION":          "v5.0",
		"SOME_UNRELATED_THIRD_ARG": "whatever",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "5.0" {
		t.Errorf("got %v, want [5.0] — should resolve only the ARG referenced in FROM, ignoring unrelated build-args", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_MultipleArgsInSameFromLine_BothResolved(t *testing.T) {
	d := mustParseDockerfile(t, `
ARG REGISTRY=registry.redhat.io/openshift4
ARG CATALOG_VERSION=v4.15
FROM ${REGISTRY}/ose-operator-registry-rhel9:${CATALOG_VERSION}
`)
	versions, err := GetOCPVersionsFromDockerfile(d, map[string]string{
		"REGISTRY":        "registry.example.com/openshift4",
		"CATALOG_VERSION": "v5.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "5.0" {
		t.Errorf("got %v, want [5.0] — both ARGs referenced in FROM should resolve independently", versions)
	}
}

func TestGetOCPVersionsFromDockerfile_LabelPresent_SkipsUnresolvableBaseImageArg(t *testing.T) {
	// The label path must short-circuit before base image ARG expansion is
	// attempted, so an unresolvable ARG in FROM must not break builds that
	// already declare the label.
	d := mustParseDockerfile(t, `
ARG CATALOG_VERSION
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:${CATALOG_VERSION}
LABEL dev.konflux-ci.fbc.openshift.versions=["5.0"]
`)
	versions, err := GetOCPVersionsFromDockerfile(d, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(versions) != 1 || versions[0] != "5.0" {
		t.Errorf("got %v, want [5.0] — label should be used without touching the unresolvable base image ARG", versions)
	}
}

// ── ValidateOCPVersion ────────────────────────────────────────────────────────

func TestValidateOCPVersion_ValidFormats(t *testing.T) {
	valid := []string{"4.15", "4.20", "5.0", "v4.15", "v5.0"}
	for _, v := range valid {
		if err := ValidateOCPVersion(v); err != nil {
			t.Errorf("expected valid for %q, got error: %v", v, err)
		}
	}
}

func TestValidateOCPVersion_InvalidFormats(t *testing.T) {
	invalid := []string{"3.11", "4", "4.", ".15", "abc", "", "v", "4.15.1", " 4.17 "}
	for _, v := range invalid {
		if err := ValidateOCPVersion(v); err == nil {
			t.Errorf("expected error for %q, got nil", v)
		}
	}
}

// ── AllOCPVersionsGTE ──────────────────────────────────────────────────────────

func TestAllOCPVersionsGTE_AllVersionsMeetThreshold(t *testing.T) {
	versions := []string{"5.0", "5.1", "6.0"}
	got, err := AllOCPVersionsGTE(versions, "5.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Error("expected true, got false")
	}
}

func TestAllOCPVersionsGTE_SomeVersionsBelowThreshold(t *testing.T) {
	versions := []string{"4.20", "4.21", "5.0"}
	got, err := AllOCPVersionsGTE(versions, "5.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got {
		t.Error("expected false, got true")
	}
}

func TestAllOCPVersionsGTE_AllVersionsBelowThreshold(t *testing.T) {
	versions := []string{"4.20", "4.21", "4.23"}
	got, err := AllOCPVersionsGTE(versions, "5.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got {
		t.Error("expected false, got true")
	}
}

func TestAllOCPVersionsGTE_EmptyVersions(t *testing.T) {
	got, err := AllOCPVersionsGTE([]string{}, "5.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got {
		t.Error("expected false for empty versions, got true")
	}
}

func TestAllOCPVersionsGTE_WithLeadingV(t *testing.T) {
	// Production caller skipBaseImageAllowlist passes "v"-prefixed versions
	// from fragment labels (e.g. "v4.18"). Verify AllOCPVersionsGTE handles
	// the prefix the same way OCPVersionGTE does.
	got, err := AllOCPVersionsGTE([]string{"v4.18", "v4.20"}, "4.15")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Error("expected true for v-prefixed versions above threshold, got false")
	}

	got, err = AllOCPVersionsGTE([]string{"v4.14", "v4.18"}, "4.15")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got {
		t.Error("expected false when a v-prefixed version is below threshold, got true")
	}
}

// ── OCPVersionGTE ─────────────────────────────────────────────────────────────

func TestOCPVersionGTE_MajorVersionDiffers(t *testing.T) {
	got, err := OCPVersionGTE("5.0", "4.23")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Error("expected 5.0 >= 4.23")
	}

	got, err = OCPVersionGTE("4.23", "5.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got {
		t.Error("expected 4.23 < 5.0")
	}
}

func TestOCPVersionGTE_MinorVersionDiffers(t *testing.T) {
	got, err := OCPVersionGTE("4.21", "4.20")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Error("expected 4.21 >= 4.20")
	}

	got, err = OCPVersionGTE("4.19", "4.20")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got {
		t.Error("expected 4.19 < 4.20")
	}
}

func TestOCPVersionGTE_EqualVersions(t *testing.T) {
	got, err := OCPVersionGTE("4.20", "4.20")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Error("expected 4.20 >= 4.20")
	}
}

func TestOCPVersionGTE_WithLeadingV(t *testing.T) {
	got, err := OCPVersionGTE("v5.0", "5.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Error("expected v5.0 >= 5.0")
	}

	got, err = OCPVersionGTE("5.0", "v5.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Error("expected 5.0 >= v5.0")
	}
}

func TestOCPVersionGTE_NumericalMinorComparison(t *testing.T) {
	got, err := OCPVersionGTE("4.10", "4.2")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Error("expected 4.10 >= 4.2 (integer comparison, not string)")
	}

	got, err = OCPVersionGTE("4.2", "4.10")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got {
		t.Error("expected 4.2 < 4.10")
	}
}

func TestOCPVersionGTE_InvalidVersion_ReturnsError(t *testing.T) {
	_, err := OCPVersionGTE("invalid", "4.20")
	if err == nil {
		t.Error("expected error when version is invalid, got nil")
	}
}

func TestOCPVersionGTE_InvalidThreshold_ReturnsError(t *testing.T) {
	_, err := OCPVersionGTE("4.20", "invalid")
	if err == nil {
		t.Error("expected error when threshold is invalid, got nil")
	}
}

// ── BundleMetadataPropertyRequirements ────────────────────────────────────────

func TestBundleMetadataPropertyRequirements(t *testing.T) {
	tests := []struct {
		name      string
		version   string
		required  string
		forbidden string
		wantErr   bool
	}{
		{"below threshold", "v4.16", "olm.bundle.object", "olm.csv.metadata", false},
		{"at threshold", "v4.17", "olm.csv.metadata", "olm.bundle.object", false},
		{"without prefix", "4.17", "olm.csv.metadata", "olm.bundle.object", false},
		{"higher major version", "v5.0", "olm.csv.metadata", "olm.bundle.object", false},
		{"empty version", "", "", "", true},
		{"invalid version", "invalid", "", "", true},
		{"minor version overflows int", "v4.99999999999999999999", "", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requirements, err := BundleMetadataPropertyRequirements(tt.version)
			if (err != nil) != tt.wantErr {
				t.Fatalf("got error %v, want error: %t", err, tt.wantErr)
			}
			if requirements.Required != tt.required || requirements.Forbidden != tt.forbidden {
				t.Errorf("got required %q and forbidden %q, want required %q and forbidden %q",
					requirements.Required, requirements.Forbidden, tt.required, tt.forbidden)
			}
		})
	}
}
