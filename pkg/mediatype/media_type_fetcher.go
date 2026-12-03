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
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/types"
	"go.podman.io/image/v5/docker"
	imgtypes "go.podman.io/image/v5/types"
)

const (
	defaultTimeout        = 120 * time.Second
	transientErrorRetries = 2
)

// ManifestFetcher abstracts registry access so the check logic can be tested with a mock.
// Returned *remote.Descriptor values are only required to populate MediaType and Manifest.
type ManifestFetcher interface {
	FetchManifest(ctx context.Context, imageRef string) (*remote.Descriptor, error)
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
// errors (401, 429, 502, 503, 504). 401 is treated as transient because registries can
// return it under parallel pull pressure even when credentials are valid.
func (f *RegistryFetcher) FetchManifest(ctx context.Context, imageRef string) (*remote.Descriptor, error) {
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

	var desc *remote.Descriptor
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
// containers/image selects repository-scoped credentials. The returned descriptor
// sets MediaType, Size, and Manifest only; Digest is left unset (see ManifestFetcher).
func (f *RegistryFetcher) fetchManifest(ctx context.Context, ref imgtypes.ImageReference) (*remote.Descriptor, error) {
	src, err := ref.NewImageSource(ctx, f.sys)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()

	blob, mediaType, err := src.GetManifest(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &remote.Descriptor{
		Descriptor: v1.Descriptor{
			MediaType: types.MediaType(mediaType),
			Size:      int64(len(blob)),
		},
		Manifest: blob,
	}, nil
}

// isTransientError reports whether a containers/image registry error is worth retrying.
// Same shape as containers/common retry.IsErrorRetryable for 429 and 502–504, plus 401:
// Quay can return UNAUTHORIZED under parallel pull pressure with valid credentials.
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
			http.StatusBadGateway,
			http.StatusServiceUnavailable,
			http.StatusGatewayTimeout:
			return true
		}
		// Fall through: some errors may also unwrap to errcode.ErrorCoder.
	}
	// Quay: "authentication required" via errcode UNAUTHORIZED (%.0w unwrap).
	var coder errcode.ErrorCoder
	return errors.As(err, &coder) && coder.ErrorCode() == errcode.ErrorCodeUnauthorized
}
