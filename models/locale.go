package models

import "strings"

const (
	LocaleES = "es"
	LocaleEN = "en"
)

var supportedLocales = []string{
	LocaleES,
	LocaleEN,
}

// SupportedLocales returns a fresh copy of supported locales in canonical order.
func SupportedLocales() []string {
	locales := make([]string, len(supportedLocales))
	copy(locales, supportedLocales)

	return locales
}

// IsSupportedLocale reports whether locale matches a canonical supported locale.
func IsSupportedLocale(locale string) bool {
	for _, supported := range supportedLocales {
		if locale == supported {
			return true
		}
	}

	return false
}

// NormalizeLocale trims and lowercases locale, returning ("", false) when empty or unsupported.
func NormalizeLocale(locale string) (string, bool) {
	normalized := strings.ToLower(strings.TrimSpace(locale))
	if normalized == "" || !IsSupportedLocale(normalized) {
		return "", false
	}

	return normalized, true
}

// ResolveLocale picks the first supported locale across user preference, tenant default,
// and application default, falling back to LocaleES when none is valid.
func ResolveLocale(userLocale *string, tenantDefault *string, appDefault string) string {
	for _, candidate := range []*string{userLocale, tenantDefault} {
		if candidate == nil {
			continue
		}

		if locale, ok := NormalizeLocale(*candidate); ok {
			return locale
		}
	}

	if locale, ok := NormalizeLocale(appDefault); ok {
		return locale
	}

	return LocaleES
}
