package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
)

// DefaultLocalMediaRoot is the default private filesystem directory for local media storage,
// kept outside public/ so files are never served directly as static assets.
var DefaultLocalMediaRoot = filepath.Join("storage", "app", "private", "media")

var _ MediaStorage = (*LocalMediaStorage)(nil)

// LocalMediaStorage persists private media files within a confined local root directory.
type LocalMediaStorage struct {
	rootDir string
}

// NewLocalMediaStorage constructs a LocalMediaStorage confined to rootDir.
// When rootDir is empty, DefaultLocalMediaRoot is used.
func NewLocalMediaStorage(rootDir string) (*LocalMediaStorage, error) {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = DefaultLocalMediaRoot
	}

	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("local media storage: resolve root dir: %w", err)
	}
	absRoot = filepath.Clean(absRoot)

	if info, statErr := os.Stat(absRoot); statErr == nil && !info.IsDir() {
		return nil, fmt.Errorf("local media storage: root %q is not a directory", absRoot)
	} else if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return nil, fmt.Errorf("local media storage: stat root dir: %w", statErr)
	}

	return &LocalMediaStorage{rootDir: absRoot}, nil
}

// RootDir returns the absolute root directory path confining this storage instance.
func (s *LocalMediaStorage) RootDir() string {
	return s.rootDir
}

// Save writes the contents of r to path within rootDir, creating parent directories
// as needed and committing via an atomic rename in the target directory.
func (s *LocalMediaStorage) Save(ctx context.Context, relPath string, r io.Reader) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if r == nil {
		return errors.New("local media storage: reader is required")
	}

	cleanPath, err := validateMediaPath(relPath)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(s.rootDir, 0o750); err != nil {
		return fmt.Errorf("local media storage: create root dir: %w", err)
	}

	root, err := os.OpenRoot(s.rootDir)
	if err != nil {
		return fmt.Errorf("local media storage: open root: %w", err)
	}
	defer root.Close()

	dir := pathpkg.Dir(cleanPath)
	if dir != "." {
		if err := root.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("local media storage: create parent dir: %w", err)
		}
	}

	tmpPath, tmpFile, err := createTempFileInRoot(root, dir)
	if err != nil {
		return err
	}

	committed := false
	defer func() {
		if !committed {
			_ = tmpFile.Close()
			_ = root.Remove(tmpPath)
		}
	}()

	reader := r
	if ctx != nil {
		reader = contextReader{ctx: ctx, r: r}
	}
	if _, err := io.Copy(tmpFile, reader); err != nil {
		return fmt.Errorf("local media storage: write %q: %w", cleanPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("local media storage: close %q: %w", cleanPath, err)
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	if err := root.Rename(tmpPath, cleanPath); err != nil {
		return fmt.Errorf("local media storage: commit %q: %w", cleanPath, err)
	}
	committed = true

	return nil
}

// Open opens an existing file at path within rootDir for reading.
func (s *LocalMediaStorage) Open(ctx context.Context, relPath string) (io.ReadCloser, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	cleanPath, err := validateMediaPath(relPath)
	if err != nil {
		return nil, err
	}

	root, err := os.OpenRoot(s.rootDir)
	if err != nil {
		return nil, fmt.Errorf("local media storage: open root: %w", err)
	}
	defer root.Close()

	file, err := root.Open(cleanPath)
	if err != nil {
		return nil, fmt.Errorf("local media storage: open %q: %w", cleanPath, err)
	}

	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("local media storage: stat %q: %w", cleanPath, err)
	}
	if info.IsDir() {
		_ = file.Close()
		return nil, fmt.Errorf("local media storage: %q is a directory: %w", cleanPath, fs.ErrInvalid)
	}

	return file, nil
}

// Delete removes the file at path within rootDir. Deleting a missing file succeeds without error.
func (s *LocalMediaStorage) Delete(ctx context.Context, relPath string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	cleanPath, err := validateMediaPath(relPath)
	if err != nil {
		return err
	}

	root, err := os.OpenRoot(s.rootDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("local media storage: open root: %w", err)
	}
	defer root.Close()

	info, err := root.Lstat(cleanPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("local media storage: stat %q: %w", cleanPath, err)
	}
	if info.IsDir() {
		return fmt.Errorf("local media storage: %q is a directory: %w", cleanPath, fs.ErrInvalid)
	}

	if err := root.Remove(cleanPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("local media storage: delete %q: %w", cleanPath, err)
	}

	return nil
}

func validateMediaPath(rawPath string) (string, error) {
	if strings.TrimSpace(rawPath) == "" {
		return "", fmt.Errorf("local media storage: path is required: %w", fs.ErrInvalid)
	}
	if strings.ContainsRune(rawPath, '\x00') || strings.ContainsRune(rawPath, '\\') {
		return "", fmt.Errorf("local media storage: invalid path %q: %w", rawPath, fs.ErrInvalid)
	}
	if filepath.IsAbs(rawPath) || filepath.VolumeName(rawPath) != "" {
		return "", fmt.Errorf("local media storage: absolute path %q is not allowed: %w", rawPath, fs.ErrInvalid)
	}
	if rawPath == "." || !fs.ValidPath(rawPath) || pathpkg.Clean(rawPath) != rawPath {
		return "", fmt.Errorf("local media storage: path %q escapes or is invalid: %w", rawPath, fs.ErrInvalid)
	}

	return rawPath, nil
}

func createTempFileInRoot(root *os.Root, dir string) (string, *os.File, error) {
	for range 8 {
		var suffix [8]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return "", nil, fmt.Errorf("local media storage: generate temp name: %w", err)
		}

		name := ".tmp-" + hex.EncodeToString(suffix[:])
		tmpPath := name
		if dir != "." {
			tmpPath = pathpkg.Join(dir, name)
		}

		file, err := root.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o640)
		if err == nil {
			return tmpPath, file, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", nil, fmt.Errorf("local media storage: create temp file: %w", err)
		}
	}

	return "", nil, errors.New("local media storage: exhausted temp file attempts")
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}

	return c.r.Read(p)
}
