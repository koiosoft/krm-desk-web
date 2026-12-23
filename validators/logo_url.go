package validators

import (
	"errors"
	"net/url"
	"strings"
)

func LogoURL(raw string) error {
	if raw == "" {
		return nil
	}

	if strings.HasPrefix(raw, "/storage/") {
		u, err := url.Parse(raw)
		if err != nil {
			return errors.New("Logo URL must be a valid /storage/ path.")
		}
		if u.Scheme != "" || u.Host != "" {
			return errors.New("Logo URL must be a relative /storage/ path.")
		}
		if hasTraversalSegment(u.Path) || hasTraversalSegment(rawPathPart(raw)) {
			return errors.New("Logo URL cannot contain path traversal segments.")
		}

		return nil
	}

	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("Logo URL must be a valid https:// URL or /storage/ path.")
	}
	if u.Scheme == "" {
		return errors.New("Logo URL must be an https:// URL or a path starting with /storage/.")
	}
	if u.Scheme != "https" {
		return errors.New("Logo URL must use the https:// scheme or be a /storage/ path.")
	}
	if u.Hostname() == "" {
		return errors.New("Logo URL must include a valid host.")
	}

	return nil
}

func rawPathPart(raw string) string {
	if idx := strings.IndexAny(raw, "?#"); idx != -1 {
		return raw[:idx]
	}

	return raw
}

func hasTraversalSegment(path string) bool {
	for _, seg := range strings.FieldsFunc(path, func(r rune) bool {
		return r == '/' || r == '\\'
	}) {
		if seg == ".." {
			return true
		}
	}

	return false
}
