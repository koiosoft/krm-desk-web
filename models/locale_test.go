package models_test

import (
	"reflect"
	"testing"

	"app/models"
)

func strPtr(s string) *string {
	return &s
}

func TestSupportedLocales(t *testing.T) {
	want := []string{"es", "en"}
	got := models.SupportedLocales()

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SupportedLocales() = %v, want %v", got, want)
	}

	if models.LocaleES != "es" || models.LocaleEN != "en" {
		t.Fatalf("unexpected locale constants: LocaleES=%q LocaleEN=%q", models.LocaleES, models.LocaleEN)
	}

	// Mutating the returned slice must not affect subsequent calls.
	got[0] = "fr"
	if again := models.SupportedLocales(); !reflect.DeepEqual(again, want) {
		t.Fatalf("SupportedLocales() leaked mutation: got %v, want %v", again, want)
	}
}

func TestIsSupportedLocale(t *testing.T) {
	cases := []struct {
		locale string
		want   bool
	}{
		{locale: "es", want: true},
		{locale: "en", want: true},
		{locale: "ES", want: false},
		{locale: " es ", want: false},
		{locale: "", want: false},
		{locale: "fr", want: false},
		{locale: "es-MX", want: false},
	}

	for _, tc := range cases {
		if got := models.IsSupportedLocale(tc.locale); got != tc.want {
			t.Errorf("IsSupportedLocale(%q) = %v, want %v", tc.locale, got, tc.want)
		}
	}
}

func TestNormalizeLocale(t *testing.T) {
	cases := []struct {
		input string
		want  string
		ok    bool
	}{
		{input: "es", want: "es", ok: true},
		{input: "en", want: "en", ok: true},
		{input: " ES ", want: "es", ok: true},
		{input: "\tEn\n", want: "en", ok: true},
		{input: "", want: "", ok: false},
		{input: "   \t\n", want: "", ok: false},
		{input: "fr", want: "", ok: false},
		{input: "es-MX", want: "", ok: false},
		{input: "en_US", want: "", ok: false},
	}

	for _, tc := range cases {
		got, ok := models.NormalizeLocale(tc.input)
		if got != tc.want || ok != tc.ok {
			t.Errorf("NormalizeLocale(%q) = (%q, %v), want (%q, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}
}

func TestResolveLocale(t *testing.T) {
	cases := []struct {
		name          string
		userLocale    *string
		tenantDefault *string
		appDefault    string
		want          string
	}{
		{
			name:          "user preference wins over tenant and app defaults",
			userLocale:    strPtr("en"),
			tenantDefault: strPtr("es"),
			appDefault:    "es",
			want:          "en",
		},
		{
			name:          "user preference is normalized",
			userLocale:    strPtr(" EN "),
			tenantDefault: strPtr("es"),
			appDefault:    "es",
			want:          "en",
		},
		{
			name:          "empty user preference falls back to tenant default instead of es",
			userLocale:    strPtr(""),
			tenantDefault: strPtr("en"),
			appDefault:    "es",
			want:          "en",
		},
		{
			name:          "whitespace user preference falls back to tenant default",
			userLocale:    strPtr("   "),
			tenantDefault: strPtr("en"),
			appDefault:    "es",
			want:          "en",
		},
		{
			name:          "unsupported user preference falls back to tenant default",
			userLocale:    strPtr("fr"),
			tenantDefault: strPtr("en"),
			appDefault:    "es",
			want:          "en",
		},
		{
			name:          "nil user and empty tenant fall back to normalized app default",
			userLocale:    nil,
			tenantDefault: strPtr(""),
			appDefault:    " EN ",
			want:          "en",
		},
		{
			name:          "unsupported tenant falls back to app default",
			userLocale:    nil,
			tenantDefault: strPtr("pt"),
			appDefault:    "en",
			want:          "en",
		},
		{
			name:          "all unsupported or empty falls back safely to es",
			userLocale:    strPtr("fr"),
			tenantDefault: strPtr(""),
			appDefault:    "de",
			want:          "es",
		},
		{
			name:          "all nil and empty falls back safely to es",
			userLocale:    nil,
			tenantDefault: nil,
			appDefault:    "",
			want:          "es",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := models.ResolveLocale(tc.userLocale, tc.tenantDefault, tc.appDefault); got != tc.want {
				t.Errorf("ResolveLocale(%v, %v, %q) = %q, want %q", tc.userLocale, tc.tenantDefault, tc.appDefault, got, tc.want)
			}
		})
	}
}
