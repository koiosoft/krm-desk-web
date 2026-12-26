package config

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"

	laravel "go.laravel.com"
	laravelconfig "go.laravel.com/config"

	"app/services"
)

const (
	// DefaultMediaDisk is the default private attachment storage backend.
	DefaultMediaDisk = "local"

	// DefaultMaxAttachmentBytes is the fallback attachment size limit (16 MB / 16 MiB)
	// used when MAX_ATTACHMENT_BYTES is unset or blank.
	DefaultMaxAttachmentBytes int64 = services.DefaultMaxAttachmentBytes

	// DefaultWhatsAppAPIVersion is the default Meta WhatsApp Cloud API version.
	DefaultWhatsAppAPIVersion = "v21.0"

	// DefaultWhatsAppMediaAllowedHosts is the default comma-separated host allowlist
	// for inbound WhatsApp media downloads.
	DefaultWhatsAppMediaAllowedHosts = "lookaside.fbsbx.com,.fbsbx.com,.fbcdn.net,.whatsapp.net"
)

var (
	// ErrInvalidWhatsAppAPIVersion indicates WHATSAPP_API_VERSION is malformed.
	ErrInvalidWhatsAppAPIVersion = errors.New("config: invalid WHATSAPP_API_VERSION")

	// ErrInvalidMediaHostAllowlist indicates WHATSAPP_MEDIA_ALLOWED_HOSTS is empty or contains invalid entries.
	ErrInvalidMediaHostAllowlist = errors.New("config: invalid WHATSAPP_MEDIA_ALLOWED_HOSTS")

	// ErrDisallowedMediaHost indicates a media download URL or host is not in the configured allowlist.
	ErrDisallowedMediaHost = errors.New("config: media download host is not allowlisted")
)

// MediaHostAllowlist validates media download hosts and URLs against an approved
// set of exact hostnames (e.g. "lookaside.fbsbx.com") or leading-dot domain
// suffixes (e.g. ".whatsapp.net").
type MediaHostAllowlist struct {
	patterns []string
}

// DefaultMediaHostAllowlist returns the default Meta/WhatsApp media host allowlist.
func DefaultMediaHostAllowlist() MediaHostAllowlist {
	allowlist, err := ParseMediaHostAllowlist(DefaultWhatsAppMediaAllowedHosts)
	if err != nil {
		panic(err)
	}

	return allowlist
}

// NewMediaHostAllowlist builds a MediaHostAllowlist from explicit host patterns.
// Tests can pass loopback or fixture hosts (such as "127.0.0.1") to override
// the default Meta/WhatsApp allowlist.
func NewMediaHostAllowlist(hosts ...string) (MediaHostAllowlist, error) {
	if len(hosts) == 0 {
		return MediaHostAllowlist{}, fmt.Errorf("%w: at least one host is required", ErrInvalidMediaHostAllowlist)
	}

	patterns := make([]string, 0, len(hosts))
	for _, raw := range hosts {
		normalized, err := normalizeAllowlistEntry(raw)
		if err != nil {
			return MediaHostAllowlist{}, err
		}
		if !slices.Contains(patterns, normalized) {
			patterns = append(patterns, normalized)
		}
	}

	return MediaHostAllowlist{patterns: patterns}, nil
}

// ParseMediaHostAllowlist parses a comma-separated WHATSAPP_MEDIA_ALLOWED_HOSTS
// value. Blank input resolves to DefaultMediaHostAllowlist; non-blank input with
// zero valid entries or invalid patterns fails closed with ErrInvalidMediaHostAllowlist.
func ParseMediaHostAllowlist(raw string) (MediaHostAllowlist, error) {
	if strings.TrimSpace(raw) == "" {
		raw = DefaultWhatsAppMediaAllowedHosts
	}

	parts := strings.Split(raw, ",")
	hosts := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			hosts = append(hosts, trimmed)
		}
	}

	return NewMediaHostAllowlist(hosts...)
}

// MediaHostAllowlistFromEnv reads WHATSAPP_MEDIA_ALLOWED_HOSTS from env (or the
// process environment when env is nil), defaulting to DefaultWhatsAppMediaAllowedHosts.
func MediaHostAllowlistFromEnv(env *laravelconfig.Env) (MediaHostAllowlist, error) {
	raw, _ := lookupEnv(env, "WHATSAPP_MEDIA_ALLOWED_HOSTS")
	return ParseMediaHostAllowlist(raw)
}

// Hosts returns a copy of the normalized allowlist entries.
func (a MediaHostAllowlist) Hosts() []string {
	return slices.Clone(a.patterns)
}

// IsZero reports whether the allowlist contains no host rules.
func (a MediaHostAllowlist) IsZero() bool {
	return len(a.patterns) == 0
}

// AllowsHost reports whether host (optionally with :port) is permitted by the allowlist.
func (a MediaHostAllowlist) AllowsHost(host string) bool {
	if len(a.patterns) == 0 {
		return false
	}

	normalized, isIP, ok := normalizeCandidateHost(host)
	if !ok {
		return false
	}

	for _, pattern := range a.patterns {
		if strings.HasPrefix(pattern, ".") {
			if !isIP && strings.HasSuffix(normalized, pattern) && len(normalized) > len(pattern) {
				return true
			}
			continue
		}
		if normalized == pattern {
			return true
		}
	}

	return false
}

// ValidateURL parses rawURL and verifies that its scheme and host are allowed.
// HTTPS is required on the default port 443 (implicit or explicit); HTTP is
// permitted only for loopback hosts in test mode, where httptest.Server URLs
// carry arbitrary ports. Private, link-local, and loopback IP destinations are
// rejected outside test mode.
func (a MediaHostAllowlist) ValidateURL(rawURL string) (*url.URL, error) {
	if len(a.patterns) == 0 {
		return nil, fmt.Errorf("%w: empty allowlist", ErrInvalidMediaHostAllowlist)
	}

	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty URL", ErrDisallowedMediaHost)
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDisallowedMediaHost, err)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: userinfo is not allowed", ErrDisallowedMediaHost)
	}

	hostname := u.Hostname()
	if hostname == "" {
		return nil, fmt.Errorf("%w: missing host", ErrDisallowedMediaHost)
	}
	if !a.AllowsHost(hostname) {
		return nil, fmt.Errorf("%w: %q", ErrDisallowedMediaHost, hostname)
	}

	if testMode := mediaTestModeEnabled(); !testMode {
		if ip := net.ParseIP(hostname); ip != nil && isUnsafeMediaIP(ip) {
			return nil, fmt.Errorf("%w: %q resolves to a private, link-local, or loopback address", ErrDisallowedMediaHost, hostname)
		}
	}

	testMode := mediaTestModeEnabled()
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
		if err := validateHTTPSPort(u, hostname, testMode); err != nil {
			return nil, err
		}
		return u, nil
	case "http":
		if !testMode || !isLoopbackHost(hostname) {
			return nil, fmt.Errorf("%w: http scheme is only allowed for loopback test hosts", ErrDisallowedMediaHost)
		}
		return u, nil
	default:
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrDisallowedMediaHost, u.Scheme)
	}
}

func validateHTTPSPort(u *url.URL, hostname string, testMode bool) error {
	port := u.Port()
	if port == "" || port == "443" {
		return nil
	}
	if testMode && isLoopbackHost(hostname) {
		return nil
	}

	return fmt.Errorf("%w: https port %q is not allowed; use the default port 443", ErrDisallowedMediaHost, port)
}

// Media holds media storage, attachment size, and WhatsApp integration settings.
type Media struct {
	Disk                      string
	LocalRootDir              string
	MaxAttachmentBytes        int64
	WhatsAppAPIVersion        string
	WhatsAppMediaAllowedHosts []string
	Storage                   services.MediaStorage
}

// DefaultMedia returns a Media configuration populated with the default values
// without initializing Storage on disk.
func DefaultMedia() Media {
	return Media{
		Disk:                      DefaultMediaDisk,
		LocalRootDir:              services.DefaultLocalMediaRoot,
		MaxAttachmentBytes:        DefaultMaxAttachmentBytes,
		WhatsAppAPIVersion:        DefaultWhatsAppAPIVersion,
		WhatsAppMediaAllowedHosts: DefaultMediaHostAllowlist().Hosts(),
	}
}

// LoadMedia reads media and WhatsApp settings from env (or process environment
// when env is nil) and initializes MediaStorage via its factory so unsupported
// disks such as "s3" fail fast.
func LoadMedia(env *laravelconfig.Env) (Media, error) {
	return LoadMediaWithRoot(env, "")
}

// LoadMediaWithRoot reads media and WhatsApp settings from env (or process
// environment when env is nil), confining local storage to localRootDir (or
// services.DefaultLocalMediaRoot when blank), and initializes MediaStorage via
// services.NewMediaStorage.
func LoadMediaWithRoot(env *laravelconfig.Env, localRootDir string) (Media, error) {
	rawDisk, _ := lookupEnv(env, "MEDIA_DISK")
	disk := strings.ToLower(strings.TrimSpace(rawDisk))
	if disk == "" {
		disk = DefaultMediaDisk
	}

	if strings.TrimSpace(localRootDir) == "" {
		localRootDir = services.DefaultLocalMediaRoot
	}

	maxBytes, err := services.MaxAttachmentBytesFromEnv(env)
	if err != nil {
		return Media{}, err
	}

	rawAPIVersion, _ := lookupEnv(env, "WHATSAPP_API_VERSION")
	apiVersion, err := parseWhatsAppAPIVersion(rawAPIVersion)
	if err != nil {
		return Media{}, err
	}

	allowlist, err := MediaHostAllowlistFromEnv(env)
	if err != nil {
		return Media{}, err
	}

	storage, err := services.NewMediaStorage(disk, localRootDir)
	if err != nil {
		return Media{}, err
	}

	return Media{
		Disk:                      disk,
		LocalRootDir:              localRootDir,
		MaxAttachmentBytes:        maxBytes,
		WhatsAppAPIVersion:        apiVersion,
		WhatsAppMediaAllowedHosts: allowlist.Hosts(),
		Storage:                   storage,
	}, nil
}

// RegisterMedia loads media and WhatsApp configuration from app.Env(),
// initializes MediaStorage via its factory (failing fast on unsupported disks),
// and registers *Media as an application service accessible via MediaFrom(ctx).
func RegisterMedia(app *laravel.Registrar) error {
	if app == nil {
		return errors.New("config: registrar is required")
	}

	localRoot := app.Config().App.StoragePath("app", "private", "media")
	mediaCfg, err := LoadMediaWithRoot(app.Env(), localRoot)
	if err != nil {
		return err
	}

	app.Services(&mediaCfg)
	return nil
}

// MediaFrom returns the registered *Media configuration from ctx's application.
func MediaFrom(ctx context.Context) *Media {
	return laravel.ServicesOf[*Media](ctx)
}

// NewMediaStorage initializes a MediaStorage backend for this configuration
// through services.NewMediaStorage so unsupported disks fail fast.
func (m Media) NewMediaStorage() (services.MediaStorage, error) {
	disk := strings.TrimSpace(m.Disk)
	if disk == "" {
		disk = DefaultMediaDisk
	}

	return services.NewMediaStorage(disk, m.LocalRootDir)
}

// NewAttachmentValidator constructs an AttachmentValidator enforcing m.MaxAttachmentBytes.
func (m Media) NewAttachmentValidator() (*services.AttachmentValidator, error) {
	return services.NewAttachmentValidator(m.MaxAttachmentBytes)
}

// MediaHostAllowlist returns a validated MediaHostAllowlist built from
// m.WhatsAppMediaAllowedHosts.
func (m Media) MediaHostAllowlist() (MediaHostAllowlist, error) {
	return NewMediaHostAllowlist(m.WhatsAppMediaAllowedHosts...)
}

// AllowsMediaHost reports whether host is permitted by m.WhatsAppMediaAllowedHosts.
func (m Media) AllowsMediaHost(host string) bool {
	allowlist, err := m.MediaHostAllowlist()
	if err != nil {
		return false
	}

	return allowlist.AllowsHost(host)
}

// ValidateMediaURL verifies that rawURL uses an approved scheme and host from
// m.WhatsAppMediaAllowedHosts.
func (m Media) ValidateMediaURL(rawURL string) (*url.URL, error) {
	allowlist, err := m.MediaHostAllowlist()
	if err != nil {
		return nil, err
	}

	return allowlist.ValidateURL(rawURL)
}

// SetAllowedMediaHosts replaces m.WhatsAppMediaAllowedHosts after validating
// the supplied host patterns (useful for injecting test hosts on MediaFrom(ctx)).
func (m *Media) SetAllowedMediaHosts(hosts ...string) error {
	if m == nil {
		return errors.New("config: media config is nil")
	}

	allowlist, err := NewMediaHostAllowlist(hosts...)
	if err != nil {
		return err
	}

	m.WhatsAppMediaAllowedHosts = allowlist.Hosts()
	return nil
}

// WithAllowedMediaHosts returns a copy of m with WhatsAppMediaAllowedHosts
// replaced by the validated host patterns.
func (m Media) WithAllowedMediaHosts(hosts ...string) (Media, error) {
	if err := m.SetAllowedMediaHosts(hosts...); err != nil {
		return Media{}, err
	}

	return m, nil
}

func lookupEnv(env *laravelconfig.Env, key string) (string, bool) {
	if env == nil {
		return os.LookupEnv(key)
	}

	return env.Lookup(key)
}

func parseWhatsAppAPIVersion(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultWhatsAppAPIVersion, nil
	}

	if strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, "/\\?# \t\r\n") {
		return "", fmt.Errorf("%w: %q", ErrInvalidWhatsAppAPIVersion, raw)
	}
	for _, r := range trimmed {
		if r < 0x21 || r == 0x7f {
			return "", fmt.Errorf("%w: %q", ErrInvalidWhatsAppAPIVersion, raw)
		}
	}

	return trimmed, nil
}

func normalizeAllowlistEntry(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", fmt.Errorf("%w: empty host entry", ErrInvalidMediaHostAllowlist)
	}
	if strings.ContainsAny(s, "/\\?#*@ \t\r\n") {
		return "", fmt.Errorf("%w: invalid host entry %q", ErrInvalidMediaHostAllowlist, raw)
	}
	for _, r := range s {
		if r < 0x21 || r == 0x7f {
			return "", fmt.Errorf("%w: invalid host entry %q", ErrInvalidMediaHostAllowlist, raw)
		}
	}

	unbracketed := s
	if strings.HasPrefix(unbracketed, "[") && strings.HasSuffix(unbracketed, "]") {
		unbracketed = unbracketed[1 : len(unbracketed)-1]
	}
	if ip := net.ParseIP(unbracketed); ip != nil {
		if !mediaTestModeEnabled() && isUnsafeMediaIP(ip) {
			return "", fmt.Errorf("%w: private, link-local, or loopback IP host entry %q", ErrInvalidMediaHostAllowlist, raw)
		}

		return ip.String(), nil
	}

	if strings.Contains(s, ":") {
		return "", fmt.Errorf("%w: ports are not allowed in host entry %q", ErrInvalidMediaHostAllowlist, raw)
	}

	prefix := ""
	domain := s
	if strings.HasPrefix(domain, ".") {
		prefix = "."
		domain = domain[1:]
	}
	domain = strings.TrimSuffix(domain, ".")

	if !isValidDNSName(domain) {
		return "", fmt.Errorf("%w: invalid host entry %q", ErrInvalidMediaHostAllowlist, raw)
	}

	return prefix + domain, nil
}

func normalizeCandidateHost(raw string) (host string, isIP bool, ok bool) {
	h := strings.TrimSpace(raw)
	if h == "" {
		return "", false, false
	}

	if splitHost, _, err := net.SplitHostPort(h); err == nil {
		h = splitHost
	} else if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}

	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "" || strings.HasPrefix(h, ".") || strings.Contains(h, "..") {
		return "", false, false
	}

	if ip := net.ParseIP(h); ip != nil {
		return ip.String(), true, true
	}

	if !isValidDNSName(h) {
		return "", false, false
	}

	return h, false, true
}

func isValidDNSName(name string) bool {
	if name == "" || len(name) > 253 || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
		return false
	}

	for label := range strings.SplitSeq(name, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			isAlphaNum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
			if isAlphaNum {
				continue
			}
			if c == '-' && i > 0 && i < len(label)-1 {
				continue
			}
			return false
		}
	}

	return true
}

func isLoopbackHost(hostname string) bool {
	h := strings.ToLower(strings.TrimSpace(hostname))
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}

	return false
}
func mediaTestModeEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV"))) {
	case "testing", "local":
		return true
	default:
		return false
	}
}

func isUnsafeMediaIP(ip net.IP) bool {
	return ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsLoopback() || ip.IsUnspecified()
}
