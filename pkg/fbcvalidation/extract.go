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
	"archive/tar"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/go-containerregistry/pkg/crane"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

// ExtractFBCImageFilesystem exports the image root filesystem to destDir (layers + whiteouts).
func ExtractFBCImageFilesystem(ctx context.Context, imageRef, destDir string, remoteOpts ...remote.Option) error {
	if strings.TrimSpace(imageRef) == "" {
		return fmt.Errorf("image reference is empty")
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("create extract directory: %w", err)
	}

	ref, err := name.ParseReference(imageRef, name.WeakValidation)
	if err != nil {
		return fmt.Errorf("parse image reference %q: %w", imageRef, err)
	}
	opts := append(append([]remote.Option{}, remoteOpts...), remote.WithContext(ctx))
	img, err := remote.Image(ref, opts...)
	if err != nil {
		return fmt.Errorf("fetch image %q: %w", imageRef, err)
	}

	tmpTar, err := os.CreateTemp("", "fbc-image-export-*.tar")
	if err != nil {
		return fmt.Errorf("create export tarball: %w", err)
	}
	tmpPath := tmpTar.Name()
	defer func() {
		_ = tmpTar.Close()
		_ = os.Remove(tmpPath)
	}()

	if err := crane.Export(img, tmpTar); err != nil {
		return fmt.Errorf("export image %q filesystem: %w", imageRef, err)
	}
	if _, err := tmpTar.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind export tarball: %w", err)
	}
	if err := unpackTarFilesystem(tmpTar, destDir); err != nil {
		return fmt.Errorf("unpack image %q: %w", imageRef, err)
	}
	return nil
}

func catalogDirFromExtractRoot(extractRoot, catalogConfigPath string) (string, error) {
	rel := strings.TrimPrefix(strings.TrimSpace(catalogConfigPath), "/")
	catalogDir := filepath.Join(extractRoot, rel)
	if err := pathWithinDest(extractRoot, catalogDir); err != nil {
		return "", fmt.Errorf("catalog config path %q: %w", catalogConfigPath, err)
	}
	return catalogDir, nil
}

// extractDirMode returns directory permissions suitable for non-root extraction (e.g. operator-foundry USER 1001).
// Image layers often ship directories like root/ as 0555; the owner still needs write access to unpack children.
func extractDirMode(mode int64) os.FileMode {
	m := os.FileMode(mode) & os.ModePerm
	m |= 0o700
	return m
}

func validateCatalogDirNonEmpty(catalogDir string) error {
	entries, err := os.ReadDir(catalogDir)
	if err != nil {
		return fmt.Errorf("read catalog directory %q: %w", catalogDir, err)
	}
	if len(entries) == 0 {
		return fmt.Errorf("catalog directory %q is empty", catalogDir)
	}
	return nil
}

func pathWithinDest(destDir, absPath string) error {
	cleanDest := filepath.Clean(destDir)
	clean := filepath.Clean(absPath)
	if clean != cleanDest && !strings.HasPrefix(clean, cleanDest+string(os.PathSeparator)) {
		return fmt.Errorf("path %q escapes destination %q", absPath, destDir)
	}
	return nil
}

// assertResolvedWithinDest checks lexical containment and that existing path prefixes do not
// resolve via symlinks outside destDir (multi-hop symlink chains).
func assertResolvedWithinDest(destDir, absPath string) error {
	if err := pathWithinDest(destDir, absPath); err != nil {
		return err
	}
	root, err := filepath.EvalSymlinks(destDir)
	if err != nil {
		return fmt.Errorf("resolve destination root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(absPath)
	if err == nil {
		return pathWithinDest(root, resolved)
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("resolve %q: %w", absPath, err)
	}
	rel, err := filepath.Rel(destDir, absPath)
	if err != nil {
		return fmt.Errorf("path %q is not under destination: %w", absPath, err)
	}
	current := destDir
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		if _, err := os.Lstat(current); err != nil {
			if os.IsNotExist(err) {
				break
			}
			return fmt.Errorf("stat %q: %w", current, err)
		}
		resolvedCurrent, err := filepath.EvalSymlinks(current)
		if err != nil {
			return fmt.Errorf("resolve %q: %w", current, err)
		}
		if err := pathWithinDest(root, resolvedCurrent); err != nil {
			return fmt.Errorf("path %q resolves outside destination via symlinks: %w", current, err)
		}
		current = resolvedCurrent
	}
	return nil
}

func unpackTarFilesystem(r io.Reader, destDir string) error {
	tr := tar.NewReader(r)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}

		target := filepath.Join(destDir, filepath.Clean(header.Name))
		if err := pathWithinDest(destDir, target); err != nil {
			return fmt.Errorf("tar entry %q: %w", header.Name, err)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := assertResolvedWithinDest(destDir, target); err != nil {
				return fmt.Errorf("tar entry %q: %w", header.Name, err)
			}
			if err := os.MkdirAll(target, extractDirMode(header.Mode)); err != nil {
				return fmt.Errorf("create directory %q: %w", target, err)
			}
		case tar.TypeReg:
			if err := assertResolvedWithinDest(destDir, target); err != nil {
				return fmt.Errorf("tar entry %q: %w", header.Name, err)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("create parent directory for %q: %w", target, err)
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return fmt.Errorf("create file %q: %w", target, err)
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return fmt.Errorf("write file %q: %w", target, err)
			}
			if err := f.Close(); err != nil {
				return fmt.Errorf("close file %q: %w", target, err)
			}
		case tar.TypeLink:
			if err := assertResolvedWithinDest(destDir, target); err != nil {
				return fmt.Errorf("tar entry %q: %w", header.Name, err)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("create parent directory for hard link %q: %w", target, err)
			}
			linkTarget := filepath.Join(destDir, filepath.Clean(header.Linkname))
			if err := pathWithinDest(destDir, linkTarget); err != nil {
				return fmt.Errorf("tar hard link %q target %q: %w", header.Name, header.Linkname, err)
			}
			if err := assertResolvedWithinDest(destDir, linkTarget); err != nil {
				return fmt.Errorf("tar hard link %q target %q: %w", header.Name, header.Linkname, err)
			}
			if err := os.Link(linkTarget, target); err != nil {
				return fmt.Errorf("create hard link %q -> %q: %w", target, linkTarget, err)
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("create parent directory for symlink %q: %w", target, err)
			}
			if filepath.IsAbs(header.Linkname) {
				return fmt.Errorf("tar symlink %q: absolute symlink target %q not allowed", header.Name, header.Linkname)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(target), header.Linkname))
			if err := pathWithinDest(destDir, resolved); err != nil {
				return fmt.Errorf("tar symlink %q target %q: %w", header.Name, header.Linkname, err)
			}
			if err := os.Symlink(header.Linkname, target); err != nil {
				return fmt.Errorf("create symlink %q -> %q: %w", target, header.Linkname, err)
			}
			if err := assertResolvedWithinDest(destDir, target); err != nil {
				return fmt.Errorf("tar symlink %q: %w", header.Name, err)
			}
		default:
			// Skip unsupported entry types (devices, fifos, etc.).
		}
	}
}
