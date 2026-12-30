package config

import (
	"context"
	"testing"

	laravel "go.laravel.com"
	laravelconfig "go.laravel.com/config"

	"app/models"
)

func TestLoadLocaleDefaultsAndNormalization(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "absent falls back to es",
			env:  map[string]string{},
			want: models.LocaleES,
		},
		{
			name: "empty falls back to es",
			env:  map[string]string{"APP_LOCALE": ""},
			want: models.LocaleES,
		},
		{
			name: "whitespace falls back to es",
			env:  map[string]string{"APP_LOCALE": "   \t "},
			want: models.LocaleES,
		},
		{
			name: "unsupported falls back to es",
			env:  map[string]string{"APP_LOCALE": "fr"},
			want: models.LocaleES,
		},
		{
			name: "regional variant unsupported falls back to es",
			env:  map[string]string{"APP_LOCALE": "es-MX"},
			want: models.LocaleES,
		},
		{
			name: "supported es",
			env:  map[string]string{"APP_LOCALE": "es"},
			want: models.LocaleES,
		},
		{
			name: "supported en",
			env:  map[string]string{"APP_LOCALE": "en"},
			want: models.LocaleEN,
		},
		{
			name: "trimmed and lowercased supported en",
			env:  map[string]string{"APP_LOCALE": "  EN "},
			want: models.LocaleEN,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := LoadLocale(laravelconfig.NewEnv(tc.env))
			if got.Default != tc.want {
				t.Fatalf("LoadLocale(%v).Default = %q, want %q", tc.env, got.Default, tc.want)
			}
		})
	}

	t.Setenv("APP_LOCALE", "en")
	if got := LoadLocale(nil); got.Default != models.LocaleEN {
		t.Fatalf("LoadLocale(nil) with process env en = %q, want %q", got.Default, models.LocaleEN)
	}

	t.Setenv("APP_LOCALE", "pt")
	if got := LoadLocale(nil); got.Default != models.LocaleES {
		t.Fatalf("LoadLocale(nil) with unsupported process env pt = %q, want %q", got.Default, models.LocaleES)
	}
}

func TestRegisterLocaleWiresServiceThroughAppEnv(t *testing.T) {
	baseEnv := func(extra map[string]string) map[string]string {
		env := map[string]string{
			"APP_ENV":          "testing",
			"CACHE_STORE":      "memory",
			"SESSION_DRIVER":   "memory",
			"QUEUE_CONNECTION": "sync",
		}
		for k, v := range extra {
			env[k] = v
		}
		return env
	}

	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "absent defaults to es",
			env:  baseEnv(nil),
			want: models.LocaleES,
		},
		{
			name: "empty defaults to es",
			env:  baseEnv(map[string]string{"APP_LOCALE": ""}),
			want: models.LocaleES,
		},
		{
			name: "unsupported defaults to es",
			env:  baseEnv(map[string]string{"APP_LOCALE": "de"}),
			want: models.LocaleES,
		},
		{
			name: "supported en via app.Env()",
			env:  baseEnv(map[string]string{"APP_LOCALE": "en"}),
			want: models.LocaleEN,
		},
		{
			name: "uppercase EN normalized via app.Env()",
			env:  baseEnv(map[string]string{"APP_LOCALE": " EN "}),
			want: models.LocaleEN,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, err := laravel.New(laravel.Options{
				Env:      laravelconfig.NewEnv(tc.env),
				Register: RegisterLocale,
			})
			if err != nil {
				t.Fatalf("laravel.New with locale config err = %v", err)
			}
			t.Cleanup(func() { _ = app.Close() })

			cfg := LocaleFrom(app.Context(context.Background()))
			if cfg == nil {
				t.Fatal("LocaleFrom returned nil")
			}
			if cfg.Default != tc.want {
				t.Fatalf("LocaleFrom(ctx).Default = %q, want %q", cfg.Default, tc.want)
			}
		})
	}

	if err := RegisterLocale(nil); err == nil {
		t.Fatal("RegisterLocale(nil) expected error, got nil")
	}
}
