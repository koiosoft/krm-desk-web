package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

var (
	// ErrMediaStorageNotImplemented indicates that the requested storage disk backend is not yet implemented.
	ErrMediaStorageNotImplemented = errors.New("media storage: s3 disk is not implemented")
	// ErrUnsupportedMediaDisk indicates that the configured media storage disk name is unknown.
	ErrUnsupportedMediaDisk = errors.New("media storage: unsupported disk")
)

// MediaStorage defines private binary media persistence operations across storage disks.
type MediaStorage interface {
	Save(ctx context.Context, path string, r io.Reader) error
	Open(ctx context.Context, path string) (io.ReadCloser, error)
	Delete(ctx context.Context, path string) error
}

// NewMediaStorage returns a MediaStorage implementation for disk.
// Empty or "local" selects LocalMediaStorage rooted at rootDir (or DefaultLocalMediaRoot when empty).
// "s3" returns ErrMediaStorageNotImplemented; any other disk returns ErrUnsupportedMediaDisk.
func NewMediaStorage(disk string, rootDir string) (MediaStorage, error) {
	switch strings.ToLower(strings.TrimSpace(disk)) {
	case "", "local":
		return NewLocalMediaStorage(rootDir)
	case "s3":
		return nil, ErrMediaStorageNotImplemented
	default:
		return nil, fmt.Errorf("%w %q", ErrUnsupportedMediaDisk, disk)
	}
}
