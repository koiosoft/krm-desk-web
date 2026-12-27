package feature_test

import (
	"errors"
	"slices"
	"testing"

	laravel "go.laravel.com"
	laravelconfig "go.laravel.com/config"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	appconfig "app/config"
	"app/services"
	"app/tests"
)

func TestMediaConfigWiredInBootstrapAndOverridableInTests(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	client := tests.New(t)
	media := appconfig.MediaFrom(client.Context())

	if media.Disk != "local" {
		t.Fatalf("Disk = %q, want local", media.Disk)
	}
	if media.MaxAttachmentBytes != 16777216 {
		t.Fatalf("MaxAttachmentBytes = %d, want 16777216", media.MaxAttachmentBytes)
	}
	if media.WhatsAppAPIVersion != "v21.0" {
		t.Fatalf("WhatsAppAPIVersion = %q, want v21.0", media.WhatsAppAPIVersion)
	}
	wantHosts := []string{"lookaside.fbsbx.com", ".fbsbx.com", ".fbcdn.net", ".whatsapp.net"}
	if !slices.Equal(media.WhatsAppMediaAllowedHosts, wantHosts) {
		t.Fatalf("WhatsAppMediaAllowedHosts = %v, want %v", media.WhatsAppMediaAllowedHosts, wantHosts)
	}
	if _, ok := media.Storage.(*services.LocalMediaStorage); !ok {
		t.Fatalf("Storage = %T, want *services.LocalMediaStorage", media.Storage)
	}

	// Per-test environment override via laraveltest.Env injects test host allowlist.
	customClient := tests.New(t, laraveltest.Env(map[string]string{
		"MAX_ATTACHMENT_BYTES":         "1048576",
		"WHATSAPP_API_VERSION":         "v22.0",
		"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1,media.test",
	}))
	customMedia := appconfig.MediaFrom(customClient.Context())
	if customMedia.MaxAttachmentBytes != 1048576 {
		t.Fatalf("custom MaxAttachmentBytes = %d, want 1048576", customMedia.MaxAttachmentBytes)
	}
	if customMedia.WhatsAppAPIVersion != "v22.0" {
		t.Fatalf("custom WhatsAppAPIVersion = %q, want v22.0", customMedia.WhatsAppAPIVersion)
	}
	if _, err := customMedia.ValidateMediaURL("http://127.0.0.1:9999/media/1"); err != nil {
		t.Fatalf("expected injected test host to be allowed, got: %v", err)
	}
	if _, err := customMedia.ValidateMediaURL("https://lookaside.fbsbx.com/media/1"); !errors.Is(err, appconfig.ErrDisallowedMediaHost) {
		t.Fatalf("expected overridden allowlist to reject default host, got: %v", err)
	}
}

func TestBootstrapOptionsFailFastOnUnsupportedMediaDisk(t *testing.T) {
	for _, tc := range []struct {
		disk    string
		wantErr error
	}{
		{disk: "s3", wantErr: services.ErrMediaStorageNotImplemented},
		{disk: "gcs", wantErr: services.ErrUnsupportedMediaDisk},
	} {
		opts := bootstrap.Options()
		opts.Env = laravelconfig.NewEnv(map[string]string{
			"APP_ENV":              "testing",
			"BROADCAST_CONNECTION": "discard",
			"CACHE_STORE":          "memory",
			"FEATURE_STORE":        "memory",
			"QUEUE_CONNECTION":     "sync",
			"SEARCH_ENGINE":        "database",
			"SESSION_DRIVER":       "memory",
			"WORKFLOW_STORE":       "memory",
			"MEDIA_DISK":           tc.disk,
		})

		if _, err := laravel.New(opts); !errors.Is(err, tc.wantErr) {
			t.Fatalf("laravel.New with MEDIA_DISK=%q err = %v, want %v", tc.disk, err, tc.wantErr)
		}
	}
}
