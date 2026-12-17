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

func TestValidateAllowedBaseImageRepository_AcceptsAllowlistedRepos(t *testing.T) {
	for _, repo := range allowedFBCBaseRepositories {
		if err := ValidateAllowedBaseImageRepository(repo); err != nil {
			t.Errorf("ValidateAllowedBaseImageRepository(%q) = %v, want nil", repo, err)
		}
	}
}

func TestValidateAllowedBaseImageRepository_RejectsUnknownRepo(t *testing.T) {
	err := ValidateAllowedBaseImageRepository("quay.io/untrusted/fbc-base")
	if err == nil {
		t.Fatal("expected error for unknown base repository")
	}
	if !errors.Is(err, ErrBaseImageNotAllowed) {
		t.Fatalf("errors.Is(err, ErrBaseImageNotAllowed) = false, err = %v", err)
	}
}

func TestValidateAllowedBaseImageRepository_RejectsEmpty(t *testing.T) {
	err := ValidateAllowedBaseImageRepository("")
	if err == nil {
		t.Fatal("expected error for empty repository")
	}
	if !errors.Is(err, ErrBaseImageNotAllowed) {
		t.Fatalf("errors.Is(err, ErrBaseImageNotAllowed) = false, err = %v", err)
	}
}
