package llm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/validation"
)

const (
	maxSSRFRedirects       = 5
	defaultSafeHTTPTimeout = 30 * time.Second
)

var disallowedDestinationPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT (RFC 6598)
	netip.MustParsePrefix("0.0.0.0/8"),       // This network (RFC 1122)
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1 (RFC 5737)
	netip.MustParsePrefix("192.88.99.0/24"),  // 6to4 Relay Anycast (RFC 7526)
	netip.MustParsePrefix("198.18.0.0/15"),   // Benchmarking (RFC 2544)
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2 (RFC 5737)
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3 (RFC 5737)
	netip.MustParsePrefix("240.0.0.0/4"),     // Reserved for future use (RFC 1112)
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("64:ff9b::/96"),   // NAT64 (RFC 6052)
	netip.MustParsePrefix("64:ff9b:1::/48"), // NAT64 local-use (RFC 8215)
	netip.MustParsePrefix("2002::/16"),      // 6to4 (RFC 3056)
	netip.MustParsePrefix("2001::/32"),      // Teredo (RFC 4380)
}

// ErrDisallowedDestination reports that an outbound LLM provider URL, DNS
// resolution result, redirect target, or dialed IP violates SSRF policy.
var ErrDisallowedDestination error = disallowedDestinationError{}

type disallowedDestinationError struct{}

func (disallowedDestinationError) Error() string   { return "disallowed llm destination" }
func (disallowedDestinationError) StatusCode() int { return http.StatusUnprocessableEntity }
func (disallowedDestinationError) Permanent() bool { return true }

type ipLookupFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

type testServerOrigin struct {
	scheme   string
	host     string
	port     string
	origin   string
	hostPort string
}

// DestinationOption configures a DestinationPolicy or SSRF-safe HTTP client.
type DestinationOption func(*DestinationPolicy)

// WithTestServerURL registers an explicit test-only override allowing a
// specific loopback httptest.Server origin (such as srv.URL) when running in a
// non-production environment (APP_ENV=testing or APP_ENV=local). It never
// permits non-HTTPS or local destinations in production.
func WithTestServerURL(serverURL string) DestinationOption {
	return func(p *DestinationPolicy) {
		p.testServerURLs = append(p.testServerURLs, serverURL)
	}
}

// WithBaseHTTPClient copies client settings (such as Timeout, Jar, and
// TLSClientConfig for httptest.NewTLSServer) into the SSRF-hardened HTTP client
// without mutating the supplied client.
func WithBaseHTTPClient(client *http.Client) DestinationOption {
	return func(p *DestinationPolicy) {
		p.baseClient = client
	}
}

func withIPLookup(fn ipLookupFunc) DestinationOption {
	return func(p *DestinationPolicy) {
		p.lookupIP = fn
	}
}

// DestinationPolicy validates outbound LLM provider URLs, DNS resolutions,
// socket connections, and HTTP redirects against anti-SSRF rules.
type DestinationPolicy struct {
	ctx               context.Context
	testServerURLs    []string
	testServerOrigins []testServerOrigin
	baseClient        *http.Client
	lookupIP          ipLookupFunc
}

// IsProduction reports whether ctx (falling back to APP_ENV) runs under
// production-strict destination safeguards. Unset, staging, production, or
// unknown environments all fail closed as production.
func IsProduction(ctx context.Context) bool {
	return !isTestEnvironment(effectiveEnvironment(ctx, nil))
}

// NewDestinationPolicy constructs an anti-SSRF DestinationPolicy for ctx.
func NewDestinationPolicy(ctx context.Context, opts ...DestinationOption) (*DestinationPolicy, error) {
	p := &DestinationPolicy{
		ctx:      ctx,
		lookupIP: net.DefaultResolver.LookupIPAddr,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	if p.lookupIP == nil {
		p.lookupIP = net.DefaultResolver.LookupIPAddr
	}

	for _, raw := range p.testServerURLs {
		origin, err := parseTestServerOrigin(raw)
		if err != nil {
			return nil, err
		}
		p.testServerOrigins = append(p.testServerOrigins, origin)
	}

	return p, nil
}

// ValidateBaseURL validates an AI provider base_url against production
// HTTPS-only and anti-SSRF restrictions (rejecting query strings, fragments,
// userinfo, local hostnames, and private/loopback/link-local IPs).
func ValidateBaseURL(ctx context.Context, rawURL string, opts ...DestinationOption) (*url.URL, error) {
	p, err := NewDestinationPolicy(ctx, opts...)
	if err != nil {
		return nil, err
	}

	return p.ValidateBaseURL(ctx, rawURL)
}

// ValidateDestinationURL validates an outbound request or redirect URL against
// production HTTPS-only and anti-SSRF restrictions.
func ValidateDestinationURL(ctx context.Context, rawURL string, opts ...DestinationOption) (*url.URL, error) {
	p, err := NewDestinationPolicy(ctx, opts...)
	if err != nil {
		return nil, err
	}

	return p.ValidateDestinationURL(ctx, rawURL)
}

// NewSafeHTTPClient constructs an *http.Client hardened against SSRF across
// request validation, DNS resolution, socket dialing, and redirect handling.
func NewSafeHTTPClient(ctx context.Context, opts ...DestinationOption) (*http.Client, error) {
	p, err := NewDestinationPolicy(ctx, opts...)
	if err != nil {
		return nil, err
	}

	return p.HTTPClient(ctx), nil
}

// WrapHTTPClient returns a hardened clone of client enforcing SSRF checks on
// outbound requests, DNS resolution, socket dialing, and redirects.
func WrapHTTPClient(ctx context.Context, client *http.Client, opts ...DestinationOption) (*http.Client, error) {
	allOpts := make([]DestinationOption, 0, len(opts)+1)
	if client != nil {
		allOpts = append(allOpts, WithBaseHTTPClient(client))
	}
	allOpts = append(allOpts, opts...)

	return NewSafeHTTPClient(ctx, allOpts...)
}

// BaseURLRule validates a request input field as a safe public HTTPS LLM
// provider base URL.
type BaseURLRule struct{}

func (BaseURLRule) Validate(ctx context.Context, field validation.Field) error {
	if _, err := ValidateBaseURL(ctx, field.String()); err != nil {
		return field.Fail("The :attribute must be a valid public HTTPS URL.")
	}

	return nil
}

// ValidateBaseURL validates rawURL as a provider base_url using policy p.
func (p *DestinationPolicy) ValidateBaseURL(ctx context.Context, rawURL string) (*url.URL, error) {
	if p == nil {
		return nil, fmt.Errorf("llm: policy is nil: %w", ErrDisallowedDestination)
	}

	return p.validateURL(ctx, rawURL, false)
}

// ValidateDestinationURL validates rawURL as an outbound or redirect target
// using policy p.
func (p *DestinationPolicy) ValidateDestinationURL(ctx context.Context, rawURL string) (*url.URL, error) {
	if p == nil {
		return nil, fmt.Errorf("llm: policy is nil: %w", ErrDisallowedDestination)
	}

	return p.validateURL(ctx, rawURL, true)
}

// ResolveAndValidateHost resolves host (or parses an IP literal) and verifies
// that every resulting IP address is permitted for port in ctx.
func (p *DestinationPolicy) ResolveAndValidateHost(ctx context.Context, host string, port string) ([]netip.Addr, error) {
	if p == nil {
		return nil, fmt.Errorf("llm: policy is nil: %w", ErrDisallowedDestination)
	}

	normalizedHost := normalizeHostname(host)
	if normalizedHost == "" {
		return nil, fmt.Errorf("llm: empty destination host: %w", ErrDisallowedDestination)
	}

	testOrigin, isTestHost := p.matchTestDialTarget(ctx, normalizedHost, port)

	if addr, err := parseNormalizedAddr(normalizedHost); err == nil {
		if isTestHost && testOrigin.host == addr.String() {
			return []netip.Addr{addr}, nil
		}
		if !isPublicDestinationAddr(addr) {
			return nil, fmt.Errorf("llm: destination IP %q is not allowed: %w", addr.String(), ErrDisallowedDestination)
		}
		return []netip.Addr{addr}, nil
	}

	if isLocalHostname(normalizedHost) && !isTestHost {
		return nil, fmt.Errorf("llm: local hostname %q is not allowed: %w", normalizedHost, ErrDisallowedDestination)
	}

	ipAddrs, err := p.lookupIP(ctx, normalizedHost)
	if err != nil {
		return nil, fmt.Errorf("llm: failed to resolve host %q: %w", normalizedHost, err)
	}
	if len(ipAddrs) == 0 {
		return nil, fmt.Errorf("llm: host %q resolved to no addresses: %w", normalizedHost, ErrDisallowedDestination)
	}

	validated := make([]netip.Addr, 0, len(ipAddrs))
	for _, ipAddr := range ipAddrs {
		addr, ok := netIPAddrToNetip(ipAddr)
		if !ok {
			return nil, fmt.Errorf("llm: host %q resolved to invalid IP %q: %w", normalizedHost, ipAddr.String(), ErrDisallowedDestination)
		}
		if isTestHost {
			if !addr.IsLoopback() {
				return nil, fmt.Errorf("llm: test host %q resolved to non-loopback IP %q: %w", normalizedHost, addr.String(), ErrDisallowedDestination)
			}
			validated = append(validated, addr)
			continue
		}
		if !isPublicDestinationAddr(addr) {
			return nil, fmt.Errorf("llm: host %q resolved to disallowed IP %q: %w", normalizedHost, addr.String(), ErrDisallowedDestination)
		}
		validated = append(validated, addr)
	}

	return validated, nil
}

// HTTPClient returns a cloned *http.Client enforcing p's SSRF safeguards on
// requests, DNS resolution, TCP dialing, and redirects.
func (p *DestinationPolicy) HTTPClient(ctx context.Context) *http.Client {
	if p == nil {
		strict, _ := NewDestinationPolicy(ctx)
		return strict.HTTPClient(ctx)
	}

	client := http.Client{Timeout: defaultSafeHTTPTimeout}
	var baseTransport http.RoundTripper
	var prevCheckRedirect func(*http.Request, []*http.Request) error

	if p.baseClient != nil {
		client = *p.baseClient
		if client.Timeout <= 0 {
			client.Timeout = defaultSafeHTTPTimeout
		}
		baseTransport = p.baseClient.Transport
		prevCheckRedirect = p.baseClient.CheckRedirect
	}

	var transport http.RoundTripper
	switch tr := baseTransport.(type) {
	case nil:
		transport = p.hardenedTransport(defaultTransportClone())
	case *http.Transport:
		transport = p.hardenedTransport(tr.Clone())
	default:
		transport = tr
	}

	client.Transport = &ssrfRoundTripper{
		policy: p,
		base:   transport,
	}

	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxSSRFRedirects {
			return fmt.Errorf("llm: too many redirects: %w", ErrDisallowedDestination)
		}
		if req == nil || req.URL == nil {
			return fmt.Errorf("llm: missing redirect URL: %w", ErrDisallowedDestination)
		}
		if _, err := p.ValidateDestinationURL(req.Context(), req.URL.String()); err != nil {
			return fmt.Errorf("llm: redirect rejected: %w", err)
		}
		if len(via) > 0 && !isSameOrigin(via[0].URL, req.URL) {
			stripSensitiveHeaders(req.Header)
		}
		if prevCheckRedirect != nil {
			return prevCheckRedirect(req, via)
		}

		return nil
	}

	return &client
}

func (p *DestinationPolicy) validateURL(ctx context.Context, rawURL string, allowQuery bool) (*url.URL, error) {
	if hasControlOrBackslash(rawURL) {
		return nil, fmt.Errorf("llm: destination URL contains invalid characters: %w", ErrDisallowedDestination)
	}

	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("llm: destination URL is required: %w", ErrDisallowedDestination)
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("llm: invalid destination URL: %w", ErrDisallowedDestination)
	}
	if u.Opaque != "" {
		return nil, fmt.Errorf("llm: opaque destination URL is not allowed: %w", ErrDisallowedDestination)
	}
	if u.User != nil {
		return nil, fmt.Errorf("llm: destination URL must not contain userinfo: %w", ErrDisallowedDestination)
	}
	if u.Fragment != "" {
		return nil, fmt.Errorf("llm: destination URL must not contain fragment: %w", ErrDisallowedDestination)
	}
	if !allowQuery && u.RawQuery != "" {
		return nil, fmt.Errorf("llm: provider base URL must not contain query: %w", ErrDisallowedDestination)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return nil, fmt.Errorf("llm: unsupported scheme %q: %w", u.Scheme, ErrDisallowedDestination)
	}

	hostname := normalizeHostname(u.Hostname())
	if hostname == "" {
		return nil, fmt.Errorf("llm: destination host is required: %w", ErrDisallowedDestination)
	}

	port, err := validatePort(u.Port())
	if err != nil {
		return nil, err
	}
	effectivePort := port
	if effectivePort == "" {
		effectivePort = defaultPortForScheme(scheme)
	}

	if p.matchesTestOrigin(ctx, scheme, hostname, effectivePort) {
		return u, nil
	}

	if scheme != "https" {
		return nil, fmt.Errorf("llm: destination URL must use https: %w", ErrDisallowedDestination)
	}

	if addr, err := parseNormalizedAddr(hostname); err == nil {
		if !isPublicDestinationAddr(addr) {
			return nil, fmt.Errorf("llm: destination IP %q is not allowed: %w", addr.String(), ErrDisallowedDestination)
		}
		return u, nil
	}

	if isLocalHostname(hostname) {
		return nil, fmt.Errorf("llm: local hostname %q is not allowed: %w", hostname, ErrDisallowedDestination)
	}
	if !isPublicDNSName(hostname) {
		return nil, fmt.Errorf("llm: invalid destination hostname %q: %w", hostname, ErrDisallowedDestination)
	}

	return u, nil
}

func (p *DestinationPolicy) hardenedTransport(tr *http.Transport) *http.Transport {
	// Disable proxy env/overrides and custom dialers so requests cannot bypass DialContext validation.
	tr.Proxy = nil
	tr.Dial = nil
	tr.DialTLS = nil
	tr.DialTLSContext = nil
	tr.DialContext = p.dialContext
	return tr
}

func (p *DestinationPolicy) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if !isAllowedTCPNetwork(network) {
		return nil, fmt.Errorf("llm: unsupported network %q: %w", network, ErrDisallowedDestination)
	}

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("llm: invalid dial address %q: %w", addr, ErrDisallowedDestination)
	}
	if _, err := validatePort(port); err != nil || port == "" {
		return nil, fmt.Errorf("llm: invalid dial port %q: %w", port, ErrDisallowedDestination)
	}

	resolved, err := p.ResolveAndValidateHost(ctx, host, port)
	if err != nil {
		return nil, err
	}

	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_ string, address string, _ syscall.RawConn) error {
			return p.validateSocketAddress(ctx, address)
		},
	}

	// Dial validated resolved IPs directly to eliminate DNS rebinding between
	// resolution and connect(2).
	var lastErr error
	for _, ipAddr := range resolved {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}

	return nil, lastErr
}

func (p *DestinationPolicy) validateSocketAddress(ctx context.Context, address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("llm: invalid socket address %q: %w", address, ErrDisallowedDestination)
	}

	addr, err := parseNormalizedAddr(host)
	if err != nil {
		return fmt.Errorf("llm: invalid socket IP %q: %w", host, ErrDisallowedDestination)
	}

	if p.allowsTestLoopbackSocket(ctx, addr, port) {
		return nil
	}
	if !isPublicDestinationAddr(addr) {
		return fmt.Errorf("llm: socket IP %q is not allowed: %w", addr.String(), ErrDisallowedDestination)
	}

	return nil
}

func (p *DestinationPolicy) activeTestOrigins(ctx context.Context) []testServerOrigin {
	if p == nil || len(p.testServerOrigins) == 0 {
		return nil
	}
	if env, ok := appEnvFromContext(p.ctx); ok && !isTestEnvironment(env) {
		return nil
	}
	if isTestEnvironment(effectiveEnvironment(ctx, p.ctx)) {
		return p.testServerOrigins
	}
	return nil
}

func (p *DestinationPolicy) matchesTestOrigin(ctx context.Context, scheme, host, port string) bool {
	for _, origin := range p.activeTestOrigins(ctx) {
		if origin.scheme == scheme && origin.host == host && origin.port == port {
			return true
		}
	}
	return false
}

func (p *DestinationPolicy) matchTestDialTarget(ctx context.Context, host, port string) (testServerOrigin, bool) {
	for _, origin := range p.activeTestOrigins(ctx) {
		if origin.host == host && origin.port == port {
			return origin, true
		}
	}
	return testServerOrigin{}, false
}

func (p *DestinationPolicy) allowsTestLoopbackSocket(ctx context.Context, addr netip.Addr, port string) bool {
	if !addr.IsLoopback() {
		return false
	}
	for _, origin := range p.activeTestOrigins(ctx) {
		if origin.port != port {
			continue
		}
		if origin.host == "localhost" || origin.host == addr.String() {
			return true
		}
	}
	return false
}

type ssrfRoundTripper struct {
	policy *DestinationPolicy
	base   http.RoundTripper
}

func (rt *ssrfRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, fmt.Errorf("llm: request URL is required: %w", ErrDisallowedDestination)
	}
	if _, err := rt.policy.ValidateDestinationURL(req.Context(), req.URL.String()); err != nil {
		return nil, err
	}

	return rt.base.RoundTrip(req)
}

func defaultTransportClone() *http.Transport {
	if tr, ok := http.DefaultTransport.(*http.Transport); ok && tr != nil {
		return tr.Clone()
	}

	return &http.Transport{
		ForceAttemptHTTP2: true,
	}
}

func parseTestServerOrigin(rawURL string) (testServerOrigin, error) {
	if hasControlOrBackslash(rawURL) {
		return testServerOrigin{}, fmt.Errorf("llm: invalid test server URL %q: %w", rawURL, ErrDisallowedDestination)
	}

	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return testServerOrigin{}, fmt.Errorf("llm: invalid test server URL %q: %w", rawURL, ErrDisallowedDestination)
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return testServerOrigin{}, fmt.Errorf("llm: invalid test server URL %q: %w", rawURL, ErrDisallowedDestination)
	}
	if u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return testServerOrigin{}, fmt.Errorf("llm: test server URL must be a plain origin: %w", ErrDisallowedDestination)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return testServerOrigin{}, fmt.Errorf("llm: test server URL scheme %q is not allowed: %w", u.Scheme, ErrDisallowedDestination)
	}

	port, err := validatePort(u.Port())
	if err != nil || port == "" {
		return testServerOrigin{}, fmt.Errorf("llm: test server URL must specify a port: %w", ErrDisallowedDestination)
	}

	host := normalizeHostname(u.Hostname())
	if !isLoopbackHostnameOrIP(host) {
		return testServerOrigin{}, fmt.Errorf("llm: test server URL %q must target a loopback host: %w", rawURL, ErrDisallowedDestination)
	}
	if addr, err := parseNormalizedAddr(host); err == nil {
		host = addr.String()
	}

	hostPort := net.JoinHostPort(host, port)
	return testServerOrigin{
		scheme:   scheme,
		host:     host,
		port:     port,
		origin:   scheme + "://" + hostPort,
		hostPort: hostPort,
	}, nil
}

func effectiveEnvironment(primaryCtx, fallbackCtx context.Context) string {
	if env, ok := appEnvFromContext(primaryCtx); ok {
		return env
	}
	if env, ok := appEnvFromContext(fallbackCtx); ok {
		return env
	}

	return strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))
}

func appEnvFromContext(ctx context.Context) (env string, ok bool) {
	if ctx == nil {
		return "", false
	}

	defer func() {
		if recover() != nil {
			env = ""
			ok = false
		}
	}()

	cfg := config.From(ctx)
	if cfg == nil {
		return "", false
	}

	val := strings.ToLower(strings.TrimSpace(string(cfg.App.Env)))
	if val == "" {
		return string(config.Production), true
	}

	return val, true
}

func isTestEnvironment(env string) bool {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case string(config.Testing), string(config.Local):
		return true
	default:
		return false
	}
}

func normalizeHostname(raw string) string {
	h := strings.TrimSpace(raw)
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}

	return strings.ToLower(strings.TrimSuffix(h, "."))
}

func parseNormalizedAddr(host string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, err
	}
	if addr.Zone() != "" {
		return netip.Addr{}, errors.New("ip zone is not allowed")
	}

	return addr.Unmap(), nil
}

func netIPAddrToNetip(ipAddr net.IPAddr) (netip.Addr, bool) {
	if strings.TrimSpace(ipAddr.Zone) != "" {
		return netip.Addr{}, false
	}
	addr, ok := netip.AddrFromSlice(ipAddr.IP)
	if !ok {
		return netip.Addr{}, false
	}
	if addr.Zone() != "" {
		return netip.Addr{}, false
	}

	return addr.Unmap(), true
}

func isPublicDestinationAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.Zone() != "" {
		return false
	}
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return false
	}
	for _, prefix := range disallowedDestinationPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}

	return true
}

func isLoopbackHostnameOrIP(host string) bool {
	if host == "localhost" {
		return true
	}
	addr, err := parseNormalizedAddr(host)
	if err != nil {
		return false
	}

	return addr.IsLoopback()
}

func isLocalHostname(host string) bool {
	if host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".home.arpa") ||
		strings.HasSuffix(host, ".lan") {
		return true
	}

	return false
}

func isPublicDNSName(name string) bool {
	if name == "" || len(name) > 253 || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
		return false
	}

	labels := strings.Split(name, ".")
	if len(labels) < 2 {
		return false
	}

	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
				continue
			}
			if c == '-' && i > 0 && i < len(label)-1 {
				continue
			}
			return false
		}
	}

	// Reject non-alphabetic TLDs (blocks octal/decimal/hex IP encodings like
	// 0177.0.0.1 or 127.1 that do not parse as standard IPv4 literals).
	tld := labels[len(labels)-1]
	hasAlpha := false
	for i := 0; i < len(tld); i++ {
		if tld[i] >= 'a' && tld[i] <= 'z' {
			hasAlpha = true
			break
		}
	}

	return hasAlpha
}

func validatePort(port string) (string, error) {
	if port == "" {
		return "", nil
	}
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return "", fmt.Errorf("llm: invalid port %q: %w", port, ErrDisallowedDestination)
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("llm: invalid port %q: %w", port, ErrDisallowedDestination)
	}

	return port, nil
}

func defaultPortForScheme(scheme string) string {
	switch scheme {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

func hasControlOrBackslash(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return true
		}
	}
	return false
}

func isAllowedTCPNetwork(network string) bool {
	switch network {
	case "tcp", "tcp4", "tcp6":
		return true
	default:
		return false
	}
}

func isSameOrigin(initial, target *url.URL) bool {
	if initial == nil || target == nil {
		return false
	}
	if !strings.EqualFold(initial.Scheme, target.Scheme) {
		return false
	}
	if normalizeHostname(initial.Hostname()) != normalizeHostname(target.Hostname()) {
		return false
	}

	initPort := initial.Port()
	if initPort == "" {
		initPort = defaultPortForScheme(strings.ToLower(initial.Scheme))
	}
	targetPort := target.Port()
	if targetPort == "" {
		targetPort = defaultPortForScheme(strings.ToLower(target.Scheme))
	}

	return initPort == targetPort
}

func stripSensitiveHeaders(h http.Header) {
	h.Del("Authorization")
	h.Del("X-Api-Key")
	h.Del("Api-Key")
}
