package services

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestNewMediaStorageDiskSelection(t *testing.T) {
	root := t.TempDir()

	for _, disk := range []string{"", "local", " LOCAL "} {
		store, err := NewMediaStorage(disk, root)
		if err != nil {
			t.Fatalf("NewMediaStorage(%q) unexpected error: %v", disk, err)
		}

		localStore, ok := store.(*LocalMediaStorage)
		if !ok {
			t.Fatalf("NewMediaStorage(%q) returned %T, want *LocalMediaStorage", disk, store)
		}
		if localStore.RootDir() != filepath.Clean(root) {
			t.Fatalf("RootDir() = %q, want %q", localStore.RootDir(), filepath.Clean(root))
		}
	}

	defaultStore, err := NewMediaStorage("", "")
	if err != nil {
		t.Fatalf("NewMediaStorage(\"\", \"\") unexpected error: %v", err)
	}
	localDefault := defaultStore.(*LocalMediaStorage)
	wantDefaultRoot, err := filepath.Abs(DefaultLocalMediaRoot)
	if err != nil {
		t.Fatalf("filepath.Abs: %v", err)
	}
	if localDefault.RootDir() != wantDefaultRoot {
		t.Fatalf("default RootDir() = %q, want %q", localDefault.RootDir(), wantDefaultRoot)
	}
	absPublic, err := filepath.Abs("public")
	if err != nil {
		t.Fatalf("filepath.Abs(public): %v", err)
	}
	relToPublic, err := filepath.Rel(absPublic, wantDefaultRoot)
	if err == nil && relToPublic != ".." && !strings.HasPrefix(relToPublic, ".."+string(filepath.Separator)) {
		t.Fatalf("default root %q must not live inside %q", wantDefaultRoot, absPublic)
	}

	fileRoot := filepath.Join(root, "not-a-dir")
	if err := os.WriteFile(fileRoot, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile fileRoot: %v", err)
	}
	if _, err := NewLocalMediaStorage(fileRoot); err == nil {
		t.Fatal("NewLocalMediaStorage with regular file root succeeded, expected error")
	}

	for _, disk := range []string{"s3", " S3 "} {
		store, err := NewMediaStorage(disk, root)
		if !errors.Is(err, ErrMediaStorageNotImplemented) {
			t.Fatalf("NewMediaStorage(%q) error = %v, want ErrMediaStorageNotImplemented", disk, err)
		}
		if store != nil {
			t.Fatalf("NewMediaStorage(%q) store = %v, want nil", disk, store)
		}
	}

	for _, disk := range []string{"gcs", "azure", "public"} {
		store, err := NewMediaStorage(disk, root)
		if !errors.Is(err, ErrUnsupportedMediaDisk) {
			t.Fatalf("NewMediaStorage(%q) error = %v, want ErrUnsupportedMediaDisk", disk, err)
		}
		if store != nil {
			t.Fatalf("NewMediaStorage(%q) store = %v, want nil", disk, store)
		}
	}
}

func TestLocalMediaStorageSaveOpenDeleteLifecycle(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	store, err := NewLocalMediaStorage(root)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}

	const key = "tenants/42/conversations/99/receipt.pdf"
	firstPayload := []byte("first-payload-bytes")
	if err := store.Save(ctx, key, bytes.NewReader(firstPayload)); err != nil {
		t.Fatalf("Save initial: %v", err)
	}

	onDiskPath := filepath.Join(root, filepath.FromSlash(key))
	onDiskBytes, err := os.ReadFile(onDiskPath)
	if err != nil {
		t.Fatalf("ReadFile on-disk after Save: %v", err)
	}
	if !bytes.Equal(onDiskBytes, firstPayload) {
		t.Fatalf("on-disk content = %q, want %q", onDiskBytes, firstPayload)
	}

	rc, err := store.Open(ctx, key)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("ReadAll initial: %v", err)
	}
	if !bytes.Equal(got, firstPayload) {
		t.Fatalf("Open content = %q, want %q", got, firstPayload)
	}

	// Overwrite existing file atomically.
	secondPayload := []byte("updated-payload")
	if err := store.Save(ctx, key, bytes.NewReader(secondPayload)); err != nil {
		t.Fatalf("Save overwrite: %v", err)
	}

	rc, err = store.Open(ctx, key)
	if err != nil {
		t.Fatalf("Open overwrite: %v", err)
	}
	got, err = io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("ReadAll overwrite: %v", err)
	}
	if !bytes.Equal(got, secondPayload) {
		t.Fatalf("Open overwrite content = %q, want %q", got, secondPayload)
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete existing: %v", err)
	}

	if _, err := os.Stat(onDiskPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("on-disk file still exists after Delete: stat err = %v", err)
	}

	if _, err := store.Open(ctx, key); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Open after Delete error = %v, want fs.ErrNotExist", err)
	}

	// Deleting a non-existent file is idempotent.
	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete missing: %v", err)
	}
}

func TestLocalMediaStorageRejectsPathsOutsideRoot(t *testing.T) {
	ctx := context.Background()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("outside-secret"), 0o600); err != nil {
		t.Fatalf("WriteFile outside: %v", err)
	}

	root := t.TempDir()
	store, err := NewLocalMediaStorage(root)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}

	invalidPaths := []string{
		"",
		"   ",
		".",
		"..",
		"./inside.txt",
		"../secret.txt",
		"a/..",
		"a/../../secret.txt",
		"a/../b.txt",
		"/etc/passwd",
		outsideFile,
		"a//b.txt",
		"a/b/",
		"a\\b.txt",
		"a\x00b.txt",
	}

	for _, bad := range invalidPaths {
		if err := store.Save(ctx, bad, strings.NewReader("bad")); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("Save(%q) error = %v, want fs.ErrInvalid", bad, err)
		}
		if rc, err := store.Open(ctx, bad); !errors.Is(err, fs.ErrInvalid) {
			if rc != nil {
				_ = rc.Close()
			}
			t.Fatalf("Open(%q) error = %v, want fs.ErrInvalid", bad, err)
		}
		if err := store.Delete(ctx, bad); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("Delete(%q) error = %v, want fs.ErrInvalid", bad, err)
		}
	}

	gotOutside, err := os.ReadFile(outsideFile)
	if err != nil {
		t.Fatalf("ReadFile outside: %v", err)
	}
	if string(gotOutside) != "outside-secret" {
		t.Fatalf("outside file mutated: %q", gotOutside)
	}
}

func TestLocalMediaStorageBlocksSymlinkEscape(t *testing.T) {
	ctx := context.Background()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "target.txt")
	if err := os.WriteFile(outsideFile, []byte("top-secret"), 0o600); err != nil {
		t.Fatalf("WriteFile outside: %v", err)
	}

	root := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape_dir")); err != nil {
		t.Fatalf("Symlink dir: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "escape_file")); err != nil {
		t.Fatalf("Symlink file: %v", err)
	}

	store, err := NewLocalMediaStorage(root)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}

	if err := store.Save(ctx, "escape_dir/pwn.txt", strings.NewReader("pwn")); err == nil {
		t.Fatal("Save through symlinked directory succeeded, expected error")
	}
	if _, err := os.Stat(filepath.Join(outside, "pwn.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("outside file created via symlink dir: stat err = %v", err)
	}

	if rc, err := store.Open(ctx, "escape_dir/target.txt"); err == nil {
		_ = rc.Close()
		t.Fatal("Open through symlinked directory succeeded, expected error")
	}
	if rc, err := store.Open(ctx, "escape_file"); err == nil {
		_ = rc.Close()
		t.Fatal("Open through symlinked file succeeded, expected error")
	}
	if err := store.Delete(ctx, "escape_dir/target.txt"); err == nil {
		t.Fatal("Delete through symlinked directory succeeded, expected error")
	}

	// Deleting or saving at a direct symlink replaces/removes only the symlink itself, not the outside target.
	if err := store.Delete(ctx, "escape_file"); err != nil {
		t.Fatalf("Delete symlink entry: %v", err)
	}
	gotOutside, err := os.ReadFile(outsideFile)
	if err != nil {
		t.Fatalf("ReadFile outside after Delete: %v", err)
	}
	if string(gotOutside) != "top-secret" {
		t.Fatalf("outside target modified: %q", gotOutside)
	}
}

func TestLocalMediaStorageEdgeCasesAndConcurrency(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "nested-root")

	store, err := NewLocalMediaStorage(root)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}

	// Delete on nonexistent root is a no-op; Open returns ErrNotExist.
	if err := store.Delete(ctx, "tenants/1/missing.bin"); err != nil {
		t.Fatalf("Delete on nonexistent root: %v", err)
	}
	if _, err := store.Open(ctx, "tenants/1/missing.bin"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Open on nonexistent root err = %v, want fs.ErrNotExist", err)
	}

	if err := store.Save(ctx, "tenants/1/file.txt", strings.NewReader("ok")); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Directory paths cannot be opened or deleted as files.
	if rc, err := store.Open(ctx, "tenants/1"); !errors.Is(err, fs.ErrInvalid) {
		if rc != nil {
			_ = rc.Close()
		}
		t.Fatalf("Open dir err = %v, want fs.ErrInvalid", err)
	}
	if err := store.Delete(ctx, "tenants/1"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("Delete dir err = %v, want fs.ErrInvalid", err)
	}

	// Nil reader and failed reader do not leave partial files or temp files.
	if err := store.Save(ctx, "tenants/1/nil.txt", nil); err == nil {
		t.Fatal("Save with nil reader succeeded, expected error")
	}
	failingErr := errors.New("boom")
	if err := store.Save(ctx, "tenants/1/fail.txt", errReader{err: failingErr}); !errors.Is(err, failingErr) {
		t.Fatalf("Save with failing reader err = %v, want %v", err, failingErr)
	}
	if _, err := store.Open(ctx, "tenants/1/fail.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("failed Save created target file: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "tenants", "1"))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "file.txt" {
		t.Fatalf("unexpected entries after failed Save: %+v", entries)
	}

	// Canceled context fails fast.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if err := store.Save(canceledCtx, "tenants/1/c.txt", strings.NewReader("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("Save canceled err = %v, want context.Canceled", err)
	}
	if rc, err := store.Open(canceledCtx, "tenants/1/file.txt"); !errors.Is(err, context.Canceled) {
		if rc != nil {
			_ = rc.Close()
		}
		t.Fatalf("Open canceled err = %v, want context.Canceled", err)
	}
	if err := store.Delete(canceledCtx, "tenants/1/file.txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Delete canceled err = %v, want context.Canceled", err)
	}

	// Concurrent saves to the same key produce a complete payload without errors.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload := strings.Repeat("x", 1024)
			if err := store.Save(ctx, "tenants/1/concurrent.txt", strings.NewReader(payload)); err != nil {
				t.Errorf("concurrent Save %d: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	rc, err := store.Open(ctx, "tenants/1/concurrent.txt")
	if err != nil {
		t.Fatalf("Open concurrent: %v", err)
	}
	data, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("ReadAll concurrent: %v", err)
	}
	if len(data) != 1024 {
		t.Fatalf("concurrent file len = %d, want 1024", len(data))
	}
}

type errReader struct {
	err error
}

func (e errReader) Read([]byte) (int, error) {
	return 0, e.err
}
