package config

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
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
	t.Setenv("APP_ENV", "testing")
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
	t.Setenv("APP_ENV", "testing")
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
	t.Setenv("APP_ENV", "testing")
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

func TestMediaTestModeEnabled(t *testing.T) {
	cases := []struct {
		appEnv string
		want   bool
	}{
		{"testing", true},
		{"local", true},
		{" TESTING ", true},
		{"Local", true},
		{"production", false},
		{"staging", false},
		{"", false},
	}
	for _, tc := range cases {
		t.Run("env="+tc.appEnv, func(t *testing.T) {
			t.Setenv("APP_ENV", tc.appEnv)
			if got := mediaTestModeEnabled(); got != tc.want {
				t.Fatalf("mediaTestModeEnabled() with APP_ENV=%q = %v, want %v", tc.appEnv, got, tc.want)
			}
		})
	}
}

func TestIsUnsafeMediaIP(t *testing.T) {
	unsafe := []string{
		"127.0.0.1", "127.8.9.10", // loopback IPv4
		"10.0.0.1", "172.16.0.1", "192.168.1.1", // private IPv4
		"169.254.169.254",    // link-local unicast IPv4
		"224.0.0.1",          // link-local multicast IPv4
		"0.0.0.0",            // unspecified IPv4
		"::1",                // loopback IPv6
		"::",                 // unspecified IPv6
		"fe80::1",            // link-local unicast IPv6
		"fc00::1", "fd00::1", // unique-local (private) IPv6
		"ff02::1", // link-local multicast IPv6
	}
	for _, raw := range unsafe {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("net.ParseIP(%q) returned nil", raw)
		}
		if !isUnsafeMediaIP(ip) {
			t.Fatalf("isUnsafeMediaIP(%s) = false, want true", raw)
		}
	}

	safe := []string{"8.8.8.8", "1.1.1.1", "11.0.0.1", "172.32.0.1", "2606:4700::1111"}
	for _, raw := range safe {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("net.ParseIP(%q) returned nil", raw)
		}
		if isUnsafeMediaIP(ip) {
			t.Fatalf("isUnsafeMediaIP(%s) = true, want false", raw)
		}
	}
}

func TestMediaValidateURLHTTPSPortAndSchemeStrictness(t *testing.T) {
	for _, appEnv := range []string{"production", ""} {
		t.Run("strict_env="+appEnv, func(t *testing.T) {
			t.Setenv("APP_ENV", appEnv)
			allowlist := DefaultMediaHostAllowlist()

			// Implicit and explicit port 443 are both accepted.
			for _, raw := range []string{
				"https://lookaside.fbsbx.com/media/1",
				"https://lookaside.fbsbx.com:443/media/1",
				"https://mmg.whatsapp.net:443/d/f/abc123",
				"https://cdn.fbsbx.com:443/media/123",
			} {
				if _, err := allowlist.ValidateURL(raw); err != nil {
					t.Fatalf("ValidateURL(%q) unexpected error: %v", raw, err)
				}
			}

			// Nonstandard ports and non-HTTPS schemes fail closed in production.
			for _, raw := range []string{
				"https://lookaside.fbsbx.com:8443/media/1",
				"https://mmg.whatsapp.net:8080/d/f/abc",
				"https://cdn.fbsbx.com:4443/media",
				"http://lookaside.fbsbx.com/media",
				"ftp://lookaside.fbsbx.com/media",
				"file:///etc/passwd",
			} {
				if _, err := allowlist.ValidateURL(raw); !errors.Is(err, ErrDisallowedMediaHost) {
					t.Fatalf("ValidateURL(%q) err = %v, want ErrDisallowedMediaHost", raw, err)
				}
			}
		})
	}

	// Test mode relaxes loopback ports only; public hosts keep the strict rules.
	t.Setenv("APP_ENV", "testing")
	allowlist := DefaultMediaHostAllowlist()
	for _, raw := range []string{
		"https://lookaside.fbsbx.com:8443/media/1",
		"http://lookaside.fbsbx.com/media",
	} {
		if _, err := allowlist.ValidateURL(raw); !errors.Is(err, ErrDisallowedMediaHost) {
			t.Fatalf("test mode ValidateURL(%q) err = %v, want ErrDisallowedMediaHost", raw, err)
		}
	}
	for _, raw := range []string{
		"https://lookaside.fbsbx.com/media/1",
		"https://lookaside.fbsbx.com:443/media/1",
	} {
		if _, err := allowlist.ValidateURL(raw); err != nil {
			t.Fatalf("test mode ValidateURL(%q) unexpected error: %v", raw, err)
		}
	}
}

func TestMediaHostAllowlistUnsafeIPEntries(t *testing.T) {
	unsafeHosts := []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "0.0.0.0", "224.0.0.1",
		"::1", "::", "fe80::1", "fd00::1", "[::1]", "ff02::1",
	}

	// Outside test mode, unsafe IP entries fail closed at allowlist construction,
	// so they can never reach ValidateURL in production.
	for _, appEnv := range []string{"production", ""} {
		t.Run("strict_env="+appEnv, func(t *testing.T) {
			t.Setenv("APP_ENV", appEnv)
			for _, host := range unsafeHosts {
				if _, err := NewMediaHostAllowlist(host); !errors.Is(err, ErrInvalidMediaHostAllowlist) {
					t.Fatalf("NewMediaHostAllowlist(%q) err = %v, want ErrInvalidMediaHostAllowlist", host, err)
				}
				if _, err := ParseMediaHostAllowlist("lookaside.fbsbx.com," + host); !errors.Is(err, ErrInvalidMediaHostAllowlist) {
					t.Fatalf("ParseMediaHostAllowlist with %q err = %v, want ErrInvalidMediaHostAllowlist", host, err)
				}
			}
			if _, err := MediaHostAllowlistFromEnv(laravelconfig.NewEnv(map[string]string{
				"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1",
			})); !errors.Is(err, ErrInvalidMediaHostAllowlist) {
				t.Fatalf("MediaHostAllowlistFromEnv loopback err = %v, want ErrInvalidMediaHostAllowlist", err)
			}
		})
	}

	// Test mode explicitly permits unsafe IP entries for fixtures.
	for _, appEnv := range []string{"testing", "local"} {
		t.Run("test_env="+appEnv, func(t *testing.T) {
			t.Setenv("APP_ENV", appEnv)
			allowlist, err := NewMediaHostAllowlist(unsafeHosts...)
			if err != nil {
				t.Fatalf("NewMediaHostAllowlist in %s mode err = %v", appEnv, err)
			}
			if allowlist.IsZero() {
				t.Fatal("expected non-empty allowlist in test mode")
			}
			if !allowlist.AllowsHost("127.0.0.1:8080") {
				t.Fatal("expected loopback host with port to be allowed in test mode")
			}
		})
	}
}

func TestMediaValidateURLRejectsUnsafeDestinationsInProduction(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	allowlist := DefaultMediaHostAllowlist()
	for _, raw := range []string{
		"https://127.0.0.1/media",
		"https://127.0.0.1:8443/media",
		"http://127.0.0.1:8080/media",
		"https://10.1.2.3/media",
		"https://192.168.0.5/media",
		"https://172.16.0.9/media",
		"https://169.254.169.254/latest/meta-data",
		"https://0.0.0.0/media",
		"https://[::1]/media",
		"https://[fe80::1]/media",
		"https://[fd00::2]/media",
		"http://localhost:8080/media",
		"https://localhost/media",
	} {
		if _, err := allowlist.ValidateURL(raw); !errors.Is(err, ErrDisallowedMediaHost) {
			t.Fatalf("ValidateURL(%q) err = %v, want ErrDisallowedMediaHost", raw, err)
		}
	}
}

func TestMediaValidateURLLoopbackTestPorts(t *testing.T) {
	for _, appEnv := range []string{"testing", "local", " TESTING "} {
		t.Run("env="+appEnv, func(t *testing.T) {
			t.Setenv("APP_ENV", appEnv)
			allowlist, err := NewMediaHostAllowlist("127.0.0.1", "::1", "localhost", "media.test")
			if err != nil {
				t.Fatalf("NewMediaHostAllowlist err = %v", err)
			}

			// Loopback hosts accept arbitrary httptest-style ports on http and https.
			for _, raw := range []string{
				"http://127.0.0.1:54321/media/1",
				"https://127.0.0.1:54321/media/1",
				"http://localhost:8080/media",
				"https://localhost:8443/media",
				"http://[::1]:9000/media",
				"https://[::1]:9443/media",
			} {
				if _, err := allowlist.ValidateURL(raw); err != nil {
					t.Fatalf("ValidateURL(%q) unexpected error: %v", raw, err)
				}
			}

			// Non-loopback hosts stay strict even in test mode.
			for _, raw := range []string{
				"http://media.test/media",
				"https://media.test:8443/media",
			} {
				if _, err := allowlist.ValidateURL(raw); !errors.Is(err, ErrDisallowedMediaHost) {
					t.Fatalf("ValidateURL(%q) err = %v, want ErrDisallowedMediaHost", raw, err)
				}
			}
		})
	}
}

func TestMediaValidateURLAcceptsHTTPTestServerLoopback(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	cfg := DefaultMedia()
	injected, err := cfg.WithAllowedMediaHosts("127.0.0.1")
	if err != nil {
		t.Fatalf("WithAllowedMediaHosts err = %v", err)
	}
	allowlist, err := NewMediaHostAllowlist("127.0.0.1")
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist err = %v", err)
	}
	u, err := injected.ValidateMediaURL(srv.URL + "/media/1")
	if err != nil {
		t.Fatalf("ValidateMediaURL(%q) err = %v", srv.URL, err)
	}
	if u.Port() == "" || u.Port() == "443" {
		t.Fatalf("expected arbitrary httptest loopback port, got %q", u.Port())
	}

	// The same loopback URLs must be rejected once the process leaves test mode.
	// The allowlist value does not re-normalize, so this exercises ValidateURL's
	// production http-scheme and https-port gates directly.
	t.Setenv("APP_ENV", "production")
	for _, raw := range []string{
		srv.URL + "/media/1",
		"https://127.0.0.1:8443/media",
	} {
		if _, err := allowlist.ValidateURL(raw); !errors.Is(err, ErrDisallowedMediaHost) {
			t.Fatalf("production ValidateURL(%q) err = %v, want ErrDisallowedMediaHost", raw, err)
		}
	}

	// Media.ValidateMediaURL rebuilds the allowlist per call, so in production the
	// loopback entry fails closed at construction instead.
	if _, err := injected.ValidateMediaURL(srv.URL + "/media/1"); !errors.Is(err, ErrInvalidMediaHostAllowlist) {
		t.Fatalf("production ValidateMediaURL err = %v, want ErrInvalidMediaHostAllowlist", err)
	}
}

func TestMediaHostAllowlistNormalization(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	allowlist, err := NewMediaHostAllowlist(
		" LOOKASIDE.FBSBX.COM ",
		"lookaside.fbsbx.com", // duplicate after normalization
		".WhatsApp.NET.",
		"[::1]",
		"::1", // duplicate after bracket stripping
		"127.0.0.1",
	)
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist err = %v", err)
	}
	want := []string{"lookaside.fbsbx.com", ".whatsapp.net", "::1", "127.0.0.1"}
	if !slices.Equal(allowlist.Hosts(), want) {
		t.Fatalf("Hosts() = %v, want %v", allowlist.Hosts(), want)
	}

	hosts := allowlist.Hosts()
	hosts[0] = "mutated.example"
	if allowlist.Hosts()[0] != "lookaside.fbsbx.com" {
		t.Fatal("Hosts() must return a defensive copy")
	}

	if !allowlist.AllowsHost("LOOKASIDE.FBSBX.COM.") {
		t.Fatal("expected case/trailing-dot normalized host to match")
	}
	if !allowlist.AllowsHost("mmg.whatsapp.net:443") {
		t.Fatal("expected suffix pattern to match subdomain with port")
	}
	if allowlist.AllowsHost("whatsapp.net") {
		t.Fatal("leading-dot pattern must not match the bare apex domain")
	}
}
