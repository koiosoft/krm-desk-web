package config

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	laravel "go.laravel.com"
	laravelconfig "go.laravel.com/config"

	"app/services"
)

func TestLoadMediaDefaultsFromEnvAndProcessEnv(t *testing.T) {
	wantHosts := []string{
		"lookaside.fbsbx.com",
		".fbsbx.com",
		".fbcdn.net",
		".whatsapp.net",
	}

	root := t.TempDir()
	cfg, err := LoadMediaWithRoot(laravelconfig.NewEnv(map[string]string{}), root)
	if err != nil {
		t.Fatalf("LoadMediaWithRoot defaults err = %v", err)
	}

	if cfg.Disk != "local" {
		t.Fatalf("Disk = %q, want %q", cfg.Disk, "local")
	}
	if cfg.MaxAttachmentBytes != 16777216 {
		t.Fatalf("MaxAttachmentBytes = %d, want 16777216", cfg.MaxAttachmentBytes)
	}
	if cfg.WhatsAppAPIVersion != "v21.0" {
		t.Fatalf("WhatsAppAPIVersion = %q, want %q", cfg.WhatsAppAPIVersion, "v21.0")
	}
	if !slices.Equal(cfg.WhatsAppMediaAllowedHosts, wantHosts) {
		t.Fatalf("WhatsAppMediaAllowedHosts = %v, want %v", cfg.WhatsAppMediaAllowedHosts, wantHosts)
	}

	localStore, ok := cfg.Storage.(*services.LocalMediaStorage)
	if !ok {
		t.Fatalf("Storage = %T, want *services.LocalMediaStorage", cfg.Storage)
	}
	if localStore.RootDir() != filepath.Clean(root) {
		t.Fatalf("RootDir() = %q, want %q", localStore.RootDir(), filepath.Clean(root))
	}

	validator, err := cfg.NewAttachmentValidator()
	if err != nil {
		t.Fatalf("NewAttachmentValidator err = %v", err)
	}
	if validator.MaxBytes() != 16777216 {
		t.Fatalf("validator.MaxBytes() = %d, want 16777216", validator.MaxBytes())
	}

	// Nil env reads process environment and falls back to exact defaults when unset.
	t.Setenv("MEDIA_DISK", "")
	t.Setenv("MAX_ATTACHMENT_BYTES", "")
	t.Setenv("WHATSAPP_API_VERSION", "")
	t.Setenv("WHATSAPP_MEDIA_ALLOWED_HOSTS", "")

	procCfg, err := LoadMediaWithRoot(nil, root)
	if err != nil {
		t.Fatalf("LoadMediaWithRoot(nil) err = %v", err)
	}
	if procCfg.Disk != "local" || procCfg.MaxAttachmentBytes != 16777216 || procCfg.WhatsAppAPIVersion != "v21.0" {
		t.Fatalf("unexpected process env defaults: %+v", procCfg)
	}
	if !slices.Equal(procCfg.WhatsAppMediaAllowedHosts, wantHosts) {
		t.Fatalf("procCfg.WhatsAppMediaAllowedHosts = %v, want %v", procCfg.WhatsAppMediaAllowedHosts, wantHosts)
	}
}

func TestLoadMediaOverridesAndDiskFailFast(t *testing.T) {
	root := t.TempDir()

	cfg, err := LoadMediaWithRoot(laravelconfig.NewEnv(map[string]string{
		"MEDIA_DISK":                   " LOCAL ",
		"MAX_ATTACHMENT_BYTES":         "8388608",
		"WHATSAPP_API_VERSION":         " v22.0 ",
		"WHATSAPP_MEDIA_ALLOWED_HOSTS": " 127.0.0.1 , .custom.example ",
	}), root)
	if err != nil {
		t.Fatalf("LoadMediaWithRoot overrides err = %v", err)
	}

	if cfg.Disk != "local" {
		t.Fatalf("Disk = %q, want local", cfg.Disk)
	}
	if cfg.MaxAttachmentBytes != 8388608 {
		t.Fatalf("MaxAttachmentBytes = %d, want 8388608", cfg.MaxAttachmentBytes)
	}
	if cfg.WhatsAppAPIVersion != "v22.0" {
		t.Fatalf("WhatsAppAPIVersion = %q, want v22.0", cfg.WhatsAppAPIVersion)
	}
	if !slices.Equal(cfg.WhatsAppMediaAllowedHosts, []string{"127.0.0.1", ".custom.example"}) {
		t.Fatalf("WhatsAppMediaAllowedHosts = %v, want [127.0.0.1 .custom.example]", cfg.WhatsAppMediaAllowedHosts)
	}

	// s3 must fail fast through the MediaStorage factory instead of silently falling back to local.
	for _, s3Disk := range []string{"s3", " S3 "} {
		_, err := LoadMediaWithRoot(laravelconfig.NewEnv(map[string]string{"MEDIA_DISK": s3Disk}), root)
		if !errors.Is(err, services.ErrMediaStorageNotImplemented) {
			t.Fatalf("LoadMediaWithRoot(%q) err = %v, want ErrMediaStorageNotImplemented", s3Disk, err)
		}

		direct := DefaultMedia()
		direct.Disk = s3Disk
		direct.LocalRootDir = root
		if _, err := direct.NewMediaStorage(); !errors.Is(err, services.ErrMediaStorageNotImplemented) {
			t.Fatalf("direct.NewMediaStorage(%q) err = %v, want ErrMediaStorageNotImplemented", s3Disk, err)
		}
	}

	// Other unsupported disks must also fail fast.
	for _, disk := range []string{"gcs", "azure", "public", "minio"} {
		_, err := LoadMediaWithRoot(laravelconfig.NewEnv(map[string]string{"MEDIA_DISK": disk}), root)
		if !errors.Is(err, services.ErrUnsupportedMediaDisk) {
			t.Fatalf("LoadMediaWithRoot(%q) err = %v, want ErrUnsupportedMediaDisk", disk, err)
		}
	}

	// Invalid MAX_ATTACHMENT_BYTES and WHATSAPP_API_VERSION fail closed.
	if _, err := LoadMediaWithRoot(laravelconfig.NewEnv(map[string]string{"MAX_ATTACHMENT_BYTES": "0"}), root); !errors.Is(err, services.ErrInvalidMaxAttachmentBytes) {
		t.Fatalf("MAX_ATTACHMENT_BYTES=0 err = %v, want ErrInvalidMaxAttachmentBytes", err)
	}
	for _, badVer := range []string{"v21.0/../../me", "v21.0?foo=bar", "v21 0"} {
		if _, err := LoadMediaWithRoot(laravelconfig.NewEnv(map[string]string{"WHATSAPP_API_VERSION": badVer}), root); !errors.Is(err, ErrInvalidWhatsAppAPIVersion) {
			t.Fatalf("WHATSAPP_API_VERSION=%q err = %v, want ErrInvalidWhatsAppAPIVersion", badVer, err)
		}
	}
}

func TestMediaHostAllowlistMatchingAndInjection(t *testing.T) {
	allowlist := DefaultMediaHostAllowlist()

	allowedURLs := []string{
		"https://lookaside.fbsbx.com/whatsapp_business/attachments/?mid=123",
		"https://LOOKASIDE.FBSBX.COM/whatsapp_business/attachments/?mid=123",
		"https://cdn.fbsbx.com/media/123",
		"https://scontent-iad3-1.xx.fbcdn.net/v/t62.7118-24/abc",
		"https://mmg.whatsapp.net/d/f/abc123",
		"https://mmg.whatsapp.net:443/d/f/abc123",
	}
	for _, raw := range allowedURLs {
		u, err := allowlist.ValidateURL(raw)
		if err != nil {
			t.Fatalf("ValidateURL(%q) unexpected error: %v", raw, err)
		}
		if u.Hostname() == "" {
			t.Fatalf("ValidateURL(%q) returned empty hostname", raw)
		}
	}

	disallowedURLs := []string{
		"",
		"not a url ://",
		"http://lookaside.fbsbx.com/insecure",
		"file:///etc/passwd",
		"ftp://lookaside.fbsbx.com/file",
		"https://user@lookaside.fbsbx.com/media",
		"https://evil.lookaside.fbsbx.com.attacker.com/media",
		"https://evilwhatsapp.net/media",
		"https://whatsapp.net.evil.com/media",
		"https://whatsapp.net/media",
		"https://127.0.0.1/media",
		"http://127.0.0.1:8080/media",
		"http://169.254.169.254/latest/meta-data",
	}
	for _, raw := range disallowedURLs {
		if _, err := allowlist.ValidateURL(raw); !errors.Is(err, ErrDisallowedMediaHost) {
			t.Fatalf("ValidateURL(%q) err = %v, want ErrDisallowedMediaHost", raw, err)
		}
	}

	// Host matching handles trailing FQDN dots, ports, and rejects spoofed inputs.
	if !allowlist.AllowsHost("Lookaside.FBSBX.com.") {
		t.Fatal("expected trailing dot FQDN lookaside.fbsbx.com. to be allowed")
	}
	if allowlist.AllowsHost(".whatsapp.net") {
		t.Fatal("expected leading-dot candidate .whatsapp.net to be rejected")
	}

	// Injectable allowlist in tests (e.g., for httptest.Server loopback URLs).
	cfg := DefaultMedia()
	injected, err := cfg.WithAllowedMediaHosts("127.0.0.1", "media.test")
	if err != nil {
		t.Fatalf("WithAllowedMediaHosts err = %v", err)
	}
	if _, err := injected.ValidateMediaURL("http://127.0.0.1:54321/media/42"); err != nil {
		t.Fatalf("expected injected loopback HTTP test URL to be allowed, got: %v", err)
	}
	if _, err := injected.ValidateMediaURL("https://media.test/media/42"); err != nil {
		t.Fatalf("expected injected HTTPS fixture host to be allowed, got: %v", err)
	}
	if _, err := injected.ValidateMediaURL("http://media.test/media/42"); !errors.Is(err, ErrDisallowedMediaHost) {
		t.Fatalf("expected non-loopback HTTP URL to be rejected, got: %v", err)
	}
	if _, err := injected.ValidateMediaURL("https://lookaside.fbsbx.com/media/42"); !errors.Is(err, ErrDisallowedMediaHost) {
		t.Fatalf("expected replaced allowlist to exclude default host, got: %v", err)
	}

	// Zero-value Media fails closed.
	var emptyMedia Media
	if emptyMedia.AllowsMediaHost("lookaside.fbsbx.com") {
		t.Fatal("zero-value Media must fail closed")
	}
	if _, err := emptyMedia.ValidateMediaURL("https://lookaside.fbsbx.com/x"); !errors.Is(err, ErrInvalidMediaHostAllowlist) {
		t.Fatalf("zero-value Media ValidateMediaURL err = %v, want ErrInvalidMediaHostAllowlist", err)
	}

	// Invalid allowlist configurations fail closed.
	for _, badHosts := range []string{",", " * ", "*.whatsapp.net", "https://fbcdn.net", "fbcdn.net:443", "fbcdn.net/path", "."} {
		if _, err := ParseMediaHostAllowlist(badHosts); !errors.Is(err, ErrInvalidMediaHostAllowlist) {
			t.Fatalf("ParseMediaHostAllowlist(%q) err = %v, want ErrInvalidMediaHostAllowlist", badHosts, err)
		}
	}
}

func TestRegisterMediaWiresServiceAndFailsFastOnUnsupportedDisk(t *testing.T) {
	baseEnv := map[string]string{
		"APP_ENV":          "testing",
		"CACHE_STORE":      "memory",
		"SESSION_DRIVER":   "memory",
		"QUEUE_CONNECTION": "sync",
	}

	app, err := laravel.New(laravel.Options{
		Env:      laravelconfig.NewEnv(baseEnv),
		Register: RegisterMedia,
	})
	if err != nil {
		t.Fatalf("laravel.New with default media config err = %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	ctx := app.Context(context.Background())
	mediaCfg := MediaFrom(ctx)
	if mediaCfg.Disk != "local" || mediaCfg.MaxAttachmentBytes != 16777216 || mediaCfg.WhatsAppAPIVersion != "v21.0" {
		t.Fatalf("unexpected registered media config: %+v", mediaCfg)
	}
	if _, ok := mediaCfg.Storage.(*services.LocalMediaStorage); !ok {
		t.Fatalf("registered Storage = %T, want *services.LocalMediaStorage", mediaCfg.Storage)
	}

	if err := mediaCfg.SetAllowedMediaHosts("127.0.0.1"); err != nil {
		t.Fatalf("SetAllowedMediaHosts err = %v", err)
	}
	if _, err := MediaFrom(ctx).ValidateMediaURL("http://127.0.0.1:8080/media"); err != nil {
		t.Fatalf("ValidateMediaURL after SetAllowedMediaHosts err = %v", err)
	}

	// RegisterMedia fails fast at boot when MEDIA_DISK=s3.
	s3Env := map[string]string{
		"APP_ENV":          "testing",
		"CACHE_STORE":      "memory",
		"SESSION_DRIVER":   "memory",
		"QUEUE_CONNECTION": "sync",
		"MEDIA_DISK":       "s3",
	}
	if _, err := laravel.New(laravel.Options{
		Env:      laravelconfig.NewEnv(s3Env),
		Register: RegisterMedia,
	}); !errors.Is(err, services.ErrMediaStorageNotImplemented) {
		t.Fatalf("laravel.New with MEDIA_DISK=s3 err = %v, want ErrMediaStorageNotImplemented", err)
	}
}
