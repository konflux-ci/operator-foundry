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

package mediatype

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"time"

	"github.com/docker/distribution/registry/api/errcode"
	"go.podman.io/image/v5/docker"
	"go.podman.io/image/v5/image"
	imgtypes "go.podman.io/image/v5/types"
)

const (
	defaultTimeout        = 120 * time.Second
	transientErrorRetries = 2
)

// ManifestResult is the manifest bytes and the media type string returned by the registry.
// Callers that need structured fields parse Manifest themselves.
type ManifestResult struct {
	MediaType string
	Manifest  []byte
}

// ManifestFetcher abstracts registry access so the check logic can be tested with a mock.
type ManifestFetcher interface {
	FetchManifest(ctx context.Context, imageRef string) (*ManifestResult, error)
}

// RegistryFetcher implements ManifestFetcher.
// A nil sys uses the containers/image defaults, the same credential and
// registry lookup Skopeo uses.
type RegistryFetcher struct {
	Timeout time.Duration
	sys     *imgtypes.SystemContext
}

// FetchManifest resolves an image reference and returns its manifest descriptor.
// Retries up to transientErrorRetries times with exponential backoff on transient HTTP
// errors (401, 429, 502, 503, 504). 401 is treated as retryable; that can include
// permanently invalid credentials, which still fail after the bounded retry budget.
func (f *RegistryFetcher) FetchManifest(ctx context.Context, imageRef string) (*ManifestResult, error) {
	timeout := f.Timeout
	// Protection against setting the timeout to 0
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ref, err := docker.ParseReference("//" + imageRef)
	if err != nil {
		return nil, fmt.Errorf("failed to parse image reference %q: %w", imageRef, err)
	}

	var desc *ManifestResult
	// retry on transient HTTP errors (401, 429, 502, 503, 504) with exponential backoff and jitter
	for attempt := range transientErrorRetries + 1 {
		// skip the wait on the first pass
		if attempt > 0 {

			// ~1s, ~2s delays + jitter to avoid retry waves
			delay := time.Duration(float64(int(1)<<(attempt-1)) * float64(time.Second) * (0.5 + rand.Float64()))
			slog.Warn("retrying transient registry error",
				"imageRef", imageRef,
				"attempt", attempt,
				"maxAttempts", transientErrorRetries+1,
				"delay", delay,
				"error", err,
			)
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, context.Cause(ctx)
			case <-timer.C:
			}
		}
		desc, err = f.fetchManifest(ctx, ref)
		if err == nil {
			return desc, nil
		}

		// A cancelled context can race with the HTTP response: the registry may return a 502/503
		// before the connection tears down, which isTransientError would classify as retryable.
		// Check the context first to avoid retrying on a context that is already done.
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		if !isTransientError(err) {
			return nil, fmt.Errorf("failed to fetch image manifest for %q: %w", imageRef, err)
		}
	}

	return nil, fmt.Errorf("failed to fetch image manifest for %q after transient error retries: %w", imageRef, err)
}

// fetchManifest performs a single registry fetch for the given parsed reference.
// containers/image selects repository-scoped credentials. UnparsedInstance.Manifest
// returns the media type and raw bytes and verifies a digest when the pullspec is
// digest-pinned (src.GetManifest alone does not).
func (f *RegistryFetcher) fetchManifest(ctx context.Context, ref imgtypes.ImageReference) (*ManifestResult, error) {
	src, err := ref.NewImageSource(ctx, f.sys)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()

	blob, mediaType, err := image.UnparsedInstance(src, nil).Manifest(ctx)
	if err != nil {
		return nil, err
	}
	return &ManifestResult{
		MediaType: mediaType,
		Manifest:  blob,
	}, nil
}

// isTransientError reports whether a containers/image registry error is worth retrying.
// Same shape as containers/common retry.IsErrorRetryable for 429 and 502–504, plus 401.
// Unauthorized errors share the FetchManifest retry budget; invalid credentials are not
// distinguished from other 401s and still fail after those attempts.
func isTransientError(err error) bool {
	if errors.Is(err, docker.ErrTooManyRequests) {
		return true
	}
	var unauth docker.ErrUnauthorizedForCredentials
	if errors.As(err, &unauth) {
		return true
	}
	var unexpected docker.UnexpectedHTTPStatusError
	if errors.As(err, &unexpected) {
		switch unexpected.StatusCode {
		case http.StatusUnauthorized,
			http.StatusTooManyRequests,
			http.StatusBadGateway,
			http.StatusServiceUnavailable,
			http.StatusGatewayTimeout:
			return true
		}
		// Fall through: some errors may also unwrap to errcode.ErrorCoder.
	}
	// registryHTTPResponseToError may surface errcode UNAUTHORIZED / TOOMANYREQUESTS
	// instead of the docker sentinels above.
	var coder errcode.ErrorCoder
	if !errors.As(err, &coder) {
		return false
	}
	switch coder.ErrorCode() {
	case errcode.ErrorCodeUnauthorized, errcode.ErrorCodeTooManyRequests:
		return true
	}
	return false
}
