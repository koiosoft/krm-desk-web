package validators

import "testing"

func TestLogoURL(t *testing.T) {
	valid := []struct {
		name string
		raw  string
	}{
		{name: "empty string", raw: ""},
		{name: "storage path", raw: "/storage/logos/acme.png"},
		{name: "storage path with query", raw: "/storage/logos/acme.png?v=1"},
		{name: "storage path with double dots inside filename", raw: "/storage/logos/acme..logo.png"},
		{name: "https url", raw: "https://cdn.example.com/logos/acme.png"},
		{name: "https url uppercase scheme", raw: "HTTPS://CDN.EXAMPLE.COM/logos/acme.png"},
		{name: "https url with port", raw: "https://cdn.example.com:8443/logos/acme.png"},
		{name: "https url ipv6 host", raw: "https://[::1]/logos/acme.png"},
	}

	for _, tc := range valid {
		t.Run("accept/"+tc.name, func(t *testing.T) {
			if err := LogoURL(tc.raw); err != nil {
				t.Fatalf("LogoURL(%q) returned unexpected error: %v", tc.raw, err)
			}
		})
	}

	invalid := []struct {
		name string
		raw  string
	}{
		{name: "data uri png", raw: "data:image/png;base64,iVBORw0KGgo="},
		{name: "data uri svg", raw: "data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg'/>"},
		{name: "javascript uri", raw: "javascript:alert(1)"},
		{name: "javascript uri mixed case", raw: "JaVaScRiPt:alert(1)"},
		{name: "http url", raw: "http://example.com/logo.png"},
		{name: "file url", raw: "file:///etc/passwd"},
		{name: "ftp url", raw: "ftp://example.com/logo.png"},
		{name: "relative filename", raw: "logo.png"},
		{name: "relative slash other dir", raw: "/assets/logo.png"},
		{name: "relative dot slash", raw: "./storage/logo.png"},
		{name: "relative dot dot slash", raw: "../storage/logo.png"},
		{name: "protocol relative url", raw: "//evil.com/logo.png"},
		{name: "protocol relative storage", raw: "//storage/logo.png"},
		{name: "storage without trailing slash", raw: "/storage"},
		{name: "storage prefix collision", raw: "/storage-evil/logo.png"},
		{name: "storage traversal at start", raw: "/storage/../etc/passwd"},
		{name: "storage traversal in middle", raw: "/storage/logos/../../etc/passwd"},
		{name: "storage traversal at end", raw: "/storage/logos/.."},
		{name: "storage traversal only", raw: "/storage/.."},
		{name: "storage traversal encoded", raw: "/storage/%2e%2e/etc/passwd"},
		{name: "storage traversal backslash", raw: "/storage/logos\\..\\secret.png"},
		{name: "https missing host", raw: "https:///logo.png"},
		{name: "https scheme only", raw: "https://"},
		{name: "https empty hostname with port", raw: "https://:8443/logo.png"},
		{name: "https opaque without slashes", raw: "https:example.com/logo.png"},
		{name: "https invalid port", raw: "https://example.com:abc/logo.png"},
		{name: "https invalid ipv6 bracket", raw: "https://[::1/logo.png"},
		{name: "whitespace only", raw: "   "},
	}

	for _, tc := range invalid {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			err := LogoURL(tc.raw)
			if err == nil {
				t.Fatalf("LogoURL(%q) = nil, want validation error", tc.raw)
			}
			if err.Error() == "" {
				t.Fatalf("LogoURL(%q) returned empty error message", tc.raw)
			}
		})
	}
}
