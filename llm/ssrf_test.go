package llm

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"sync/atomic"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

func TestIsProductionEnvironmentDetection(t *testing.T) {
	cases := []struct {
		appEnv string
		want   bool
	}{
		{"", true},
		{"production", true},
		{"PRODUCTION", true},
		{"staging", true},
		{"unknown", true},
		{"testing", false},
		{" TESTING ", false},
		{"local", false},
		{"Local", false},
	}

	for _, tc := range cases {
		t.Run("env="+tc.appEnv, func(t *testing.T) {
			t.Setenv("APP_ENV", tc.appEnv)
			if got := IsProduction(context.Background()); got != tc.want {
				t.Fatalf("IsProduction(background) with APP_ENV=%q = %v, want %v", tc.appEnv, got, tc.want)
			}
		})
	}

	// Laravel app context takes precedence over process env.
	t.Setenv("APP_ENV", "local")
	prodClient := laraveltest.New(t, laravel.Options{}, laraveltest.Env(map[string]string{
		"APP_ENV":              "production",
		"DATABASE_URL":         "",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"SESSION_DRIVER":       "memory",
		"QUEUE_CONNECTION":     "sync",
		"MAIL_MAILER":          "log",
	}))
	if !IsProduction(prodClient.Context()) {
		t.Fatal("IsProduction(prodClient.Context()) = false, want true")
	}

	t.Setenv("APP_ENV", "production")
	testClient := laraveltest.New(t, laravel.Options{}, laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"DATABASE_URL":         "",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"SESSION_DRIVER":       "memory",
		"QUEUE_CONNECTION":     "sync",
		"MAIL_MAILER":          "log",
	}))
	if IsProduction(testClient.Context()) {
		t.Fatal("IsProduction(testClient.Context()) = true, want false")
	}
}

func TestValidateBaseURLProductionRules(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	ctx := context.Background()

	allowed := []string{
		"https://api.openai.com/v1",
		"https://openrouter.ai/api/v1",
		"https://gateway.example.com:8443/v1",
		"https://8.8.8.8/v1",
		"https://192.0.3.1/v1",
		"https://192.88.100.1/v1",
		"https://198.17.255.254/v1",
		"https://198.20.0.1/v1",
		"https://198.51.101.1/v1",
		"https://203.0.114.1/v1",
		"https://223.255.255.1/v1",
		"https://[2606:4700::1111]/v1",
	}
	for _, raw := range allowed {
		u, err := ValidateBaseURL(ctx, raw)
		if err != nil {
			t.Fatalf("ValidateBaseURL(%q) unexpected error: %v", raw, err)
		}
		if u.Scheme != "https" {
			t.Fatalf("ValidateBaseURL(%q) scheme = %q, want https", raw, u.Scheme)
		}
	}

	disallowed := []string{
		"",
		"   ",
		"http://api.openai.com/v1",
		"ftp://api.openai.com/v1",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"https:api.openai.com/v1",
		"https://user:pass@api.openai.com/v1",
		"https://api.openai.com/v1?foo=bar",
		"https://api.openai.com/v1#fragment",
		"https://api.openai.com\\@127.0.0.1/v1",
		"https://api.openai.com/v1\n",
		"https://api.openai.com:0/v1",
		"https://api.openai.com:70000/v1",
		"https://localhost/v1",
		"https://localhost:8443/v1",
		"https://sub.localhost/v1",
		"https://metadata.google.internal/computeMetadata/v1",
		"https://service.local/v1",
		"https://redis:6379/v1",
		"https://127.0.0.1/v1",
		"https://127.0.0.1./v1",
		"https://127.8.9.10/v1",
		"https://[::1]/v1",
		"https://10.0.0.1/v1",
		"https://172.16.0.1/v1",
		"https://192.168.1.1/v1",
		"https://169.254.169.254/latest/meta-data",
		"https://[fe80::1]/v1",
		"https://[fe80::1%25eth0]/v1",
		"https://[fc00::1]/v1",
		"https://[fd00::1]/v1",
		"https://0.0.0.0/v1",
		"https://0.1.2.3/v1",
		"https://[::]/v1",
		"https://100.64.0.1/v1",
		"https://100.100.100.200/latest/meta-data",
		"https://192.0.2.1/v1",
		"https://192.88.99.1/v1",
		"https://198.18.0.1/v1",
		"https://198.19.255.254/v1",
		"https://198.51.100.1/v1",
		"https://203.0.113.1/v1",
		"https://224.0.0.1/v1",
		"https://240.0.0.1/v1",
		"https://254.0.0.1/v1",
		"https://255.255.255.255/v1",
		"https://[ff02::1]/v1",
		"https://[::ffff:127.0.0.1]/v1",
		"https://[::ffff:169.254.169.254]/v1",
		"https://[::ffff:10.0.0.1]/v1",
		"https://[::ffff:192.0.2.1]/v1",
		"https://[::ffff:198.18.0.1]/v1",
		"https://[::ffff:203.0.113.1]/v1",
		"https://[64:ff9b::127.0.0.1]/v1",
		"https://[2002:7f00:1::]/v1",
		"https://[2001::1]/v1",
		"https://0177.0.0.1/v1",
		"https://127.1/v1",
		"https://2130706433/v1",
	}
	for _, raw := range disallowed {
		if _, err := ValidateBaseURL(ctx, raw); !errors.Is(err, ErrDisallowedDestination) {
			t.Fatalf("ValidateBaseURL(%q) err = %v, want ErrDisallowedDestination", raw, err)
		} else if status := web.StatusOf(err); status != http.StatusUnprocessableEntity {
			t.Fatalf("web.StatusOf(ValidateBaseURL(%q)) = %d, want %d", raw, status, http.StatusUnprocessableEntity)
		}
	}

	var perm interface{ Permanent() bool }
	if !errors.As(ErrDisallowedDestination, &perm) || !perm.Permanent() {
		t.Fatal("ErrDisallowedDestination must report Permanent() == true")
	}

	// Nil policy fails closed.
	var nilPolicy *DestinationPolicy
	if _, err := nilPolicy.ValidateBaseURL(ctx, "https://api.openai.com/v1"); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("nilPolicy.ValidateBaseURL err = %v, want ErrDisallowedDestination", err)
	}
	if _, err := nilPolicy.ValidateDestinationURL(ctx, "https://api.openai.com/v1"); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("nilPolicy.ValidateDestinationURL err = %v, want ErrDisallowedDestination", err)
	}
	if _, err := nilPolicy.ResolveAndValidateHost(ctx, "api.openai.com", "443"); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("nilPolicy.ResolveAndValidateHost err = %v, want ErrDisallowedDestination", err)
	}
}

type baseURLValidationInput struct {
	BaseURL string `json:"base_url"`
}

func (f *baseURLValidationInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.BaseURL, rule.Required, BaseURLRule{}),
	)
}

func TestBaseURLRuleWithFrameworkValidation(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	ctx := context.Background()

	valid := baseURLValidationInput{BaseURL: "https://openrouter.ai/api/v1"}
	failed, err := validation.Validate(ctx, &valid)
	if err != nil {
		t.Fatalf("validation.Validate(valid) error = %v", err)
	}
	if len(failed) != 0 {
		t.Fatalf("validation.Validate(valid) failed = %+v, want none", failed)
	}

	for _, bad := range []string{
		"http://openrouter.ai/api/v1",
		"http://127.0.0.1:8080/v1",
		"https://169.254.169.254/latest",
		"https://10.0.0.1/v1",
	} {
		input := baseURLValidationInput{BaseURL: bad}
		failed, err := validation.Validate(ctx, &input)
		if err != nil {
			t.Fatalf("validation.Validate(%q) error = %v", bad, err)
		}
		if len(failed) == 0 {
			t.Fatalf("validation.Validate(%q) succeeded, want validation failure", bad)
		}
	}
}

func TestDNSResolutionAndRebindingProtection(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	ctx := context.Background()

	// Unsafe DNS resolution results must all be rejected.
	unsafeLookups := map[string][]net.IPAddr{
		"loopback.example":    {{IP: net.ParseIP("127.0.0.1")}},
		"loopback6.example":   {{IP: net.ParseIP("::1")}},
		"metadata.example":    {{IP: net.ParseIP("169.254.169.254")}},
		"private10.example":   {{IP: net.ParseIP("10.1.2.3")}},
		"private172.example":  {{IP: net.ParseIP("172.16.0.5")}},
		"private192.example":  {{IP: net.ParseIP("192.168.1.20")}},
		"cgnat.example":       {{IP: net.ParseIP("100.64.1.1")}},
		"testnet1.example":    {{IP: net.ParseIP("192.0.2.10")}},
		"sixtofour4.example":  {{IP: net.ParseIP("192.88.99.1")}},
		"benchmark.example":   {{IP: net.ParseIP("198.18.0.10")}},
		"benchmark2.example":  {{IP: net.ParseIP("198.19.255.254")}},
		"testnet2.example":    {{IP: net.ParseIP("198.51.100.10")}},
		"testnet3.example":    {{IP: net.ParseIP("203.0.113.10")}},
		"reserved240.example": {{IP: net.ParseIP("240.0.0.1")}},
		"v4mapped.example":    {{IP: net.ParseIP("::ffff:127.0.0.1")}},
		"linklocal6.example":  {{IP: net.ParseIP("fe80::1"), Zone: "eth0"}},
		"mixed-sneak.example": {{IP: net.ParseIP("8.8.8.8")}, {IP: net.ParseIP("127.0.0.1")}},
	}

	for host, addrs := range unsafeLookups {
		t.Run("reject_dns/"+host, func(t *testing.T) {
			policy, err := NewDestinationPolicy(ctx, withIPLookup(func(_ context.Context, h string) ([]net.IPAddr, error) {
				return addrs, nil
			}))
			if err != nil {
				t.Fatalf("NewDestinationPolicy error = %v", err)
			}

			if _, err := policy.ResolveAndValidateHost(ctx, host, "443"); !errors.Is(err, ErrDisallowedDestination) {
				t.Fatalf("ResolveAndValidateHost(%q) err = %v, want ErrDisallowedDestination", host, err)
			}

			client := policy.HTTPClient(ctx)
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/v1/chat/completions", nil)
			if _, err := client.Do(req); !errors.Is(err, ErrDisallowedDestination) {
				t.Fatalf("client.Do(https://%s) err = %v, want ErrDisallowedDestination", host, err)
			}
		})
	}

	// DNS rebinding: first resolution (e.g., pre-flight) is public, dial-time resolution flips to loopback.
	var calls atomic.Int32
	rebindPolicy, err := NewDestinationPolicy(ctx, withIPLookup(func(_ context.Context, _ string) ([]net.IPAddr, error) {
		if calls.Add(1) == 1 {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}))
	if err != nil {
		t.Fatalf("NewDestinationPolicy error = %v", err)
	}

	addrs, err := rebindPolicy.ResolveAndValidateHost(ctx, "rebind.example", "443")
	if err != nil || len(addrs) != 1 || addrs[0] != netip.MustParseAddr("93.184.216.34") {
		t.Fatalf("initial ResolveAndValidateHost = (%v, %v), want [93.184.216.34]", addrs, err)
	}

	client := rebindPolicy.HTTPClient(ctx)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://rebind.example/v1/chat/completions", nil)
	if _, err := client.Do(req); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("rebind dial err = %v, want ErrDisallowedDestination", err)
	}

	// Socket-level Control check rejects private/loopback/link-local/special-use IPs even directly.
	for _, sockAddr := range []string{
		"127.0.0.1:443",
		"[::1]:443",
		"[::ffff:127.0.0.1]:443",
		"169.254.169.254:80",
		"10.0.0.1:443",
		"192.0.2.1:443",
		"192.88.99.1:443",
		"198.18.0.1:443",
		"198.51.100.1:443",
		"203.0.113.1:443",
		"240.0.0.1:443",
	} {
		if err := rebindPolicy.validateSocketAddress(ctx, sockAddr); !errors.Is(err, ErrDisallowedDestination) {
			t.Fatalf("validateSocketAddress(%q) err = %v, want ErrDisallowedDestination", sockAddr, err)
		}
	}
	for _, publicSockAddr := range []string{
		"8.8.8.8:443",
		"93.184.216.34:443",
	} {
		if err := rebindPolicy.validateSocketAddress(ctx, publicSockAddr); err != nil {
			t.Fatalf("validateSocketAddress(%q) unexpected error: %v", publicSockAddr, err)
		}
	}

	// Literal and DNS-resolved checks preserve legitimate public addresses (including 8.8.8.8).
	publicPolicy, err := NewDestinationPolicy(ctx, withIPLookup(func(_ context.Context, _ string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
	}))
	if err != nil {
		t.Fatalf("NewDestinationPolicy error = %v", err)
	}
	if got, err := publicPolicy.ResolveAndValidateHost(ctx, "8.8.8.8", "443"); err != nil || len(got) != 1 || got[0] != netip.MustParseAddr("8.8.8.8") {
		t.Fatalf("ResolveAndValidateHost(8.8.8.8) = (%v, %v), want [8.8.8.8]", got, err)
	}
	if got, err := publicPolicy.ResolveAndValidateHost(ctx, "dns.google", "443"); err != nil || len(got) != 1 || got[0] != netip.MustParseAddr("8.8.8.8") {
		t.Fatalf("ResolveAndValidateHost(dns.google) = (%v, %v), want [8.8.8.8]", got, err)
	}
	for _, specialLiteral := range []string{
		"192.0.2.1",
		"192.88.99.1",
		"198.18.0.1",
		"198.19.255.254",
		"198.51.100.1",
		"203.0.113.1",
		"240.0.0.1",
	} {
		if _, err := publicPolicy.ResolveAndValidateHost(ctx, specialLiteral, "443"); !errors.Is(err, ErrDisallowedDestination) {
			t.Fatalf("ResolveAndValidateHost(%q) err = %v, want ErrDisallowedDestination", specialLiteral, err)
		}
		if _, err := publicPolicy.ValidateDestinationURL(ctx, "https://"+specialLiteral+"/v1"); !errors.Is(err, ErrDisallowedDestination) {
			t.Fatalf("ValidateDestinationURL(https://%s/v1) err = %v, want ErrDisallowedDestination", specialLiteral, err)
		}
	}
}

func TestRFC6890SpecialUseRangesAndBoundaries(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	ctx := context.Background()

	cases := []struct {
		name    string
		ip      string
		allowed bool
	}{
		// Public reference address
		{name: "public_dns_8_8_8_8", ip: "8.8.8.8", allowed: true},

		// 1. 192.0.2.0/24 (TEST-NET-1)
		{name: "testnet1_below", ip: "192.0.1.255", allowed: true},
		{name: "testnet1_start", ip: "192.0.2.0", allowed: false},
		{name: "testnet1_end", ip: "192.0.2.255", allowed: false},
		{name: "testnet1_above", ip: "192.0.3.0", allowed: true},

		// 2. 192.88.99.0/24 (6to4 Relay Anycast)
		{name: "sixtofour_below", ip: "192.88.98.255", allowed: true},
		{name: "sixtofour_start", ip: "192.88.99.0", allowed: false},
		{name: "sixtofour_end", ip: "192.88.99.255", allowed: false},
		{name: "sixtofour_above", ip: "192.88.100.0", allowed: true},

		// 3. 198.18.0.0/15 (Benchmarking)
		{name: "benchmark_below", ip: "198.17.255.255", allowed: true},
		{name: "benchmark_start", ip: "198.18.0.0", allowed: false},
		{name: "benchmark_end", ip: "198.19.255.255", allowed: false},
		{name: "benchmark_above", ip: "198.20.0.0", allowed: true},

		// 4. 198.51.100.0/24 (TEST-NET-2)
		{name: "testnet2_below", ip: "198.51.99.255", allowed: true},
		{name: "testnet2_start", ip: "198.51.100.0", allowed: false},
		{name: "testnet2_end", ip: "198.51.100.255", allowed: false},
		{name: "testnet2_above", ip: "198.51.101.0", allowed: true},

		// 5. 203.0.113.0/24 (TEST-NET-3)
		{name: "testnet3_below", ip: "203.0.112.255", allowed: true},
		{name: "testnet3_start", ip: "203.0.113.0", allowed: false},
		{name: "testnet3_end", ip: "203.0.113.255", allowed: false},
		{name: "testnet3_above", ip: "203.0.114.0", allowed: true},

		// 6. 240.0.0.0/4 (Reserved for future use, preceded by multicast 224.0.0.0/4)
		{name: "reserved_below_multicast", ip: "239.255.255.255", allowed: false},
		{name: "reserved_start", ip: "240.0.0.0", allowed: false},
		{name: "reserved_high", ip: "255.255.255.254", allowed: false},
		{name: "reserved_broadcast", ip: "255.255.255.255", allowed: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed := netip.MustParseAddr(tc.ip)
			policy, err := NewDestinationPolicy(ctx, withIPLookup(func(_ context.Context, _ string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP(tc.ip)}}, nil
			}))
			if err != nil {
				t.Fatalf("NewDestinationPolicy error = %v", err)
			}

			// Literal IP checks (host resolution, URL validation, and socket-level check).
			gotLiteral, literalErr := policy.ResolveAndValidateHost(ctx, tc.ip, "443")
			_, urlErr := policy.ValidateDestinationURL(ctx, "https://"+tc.ip+"/v1")
			sockErr := policy.validateSocketAddress(ctx, tc.ip+":443")

			// Offline fake-DNS checks.
			gotDNS, dnsErr := policy.ResolveAndValidateHost(ctx, "boundary.example", "443")

			if tc.allowed {
				if literalErr != nil || len(gotLiteral) != 1 || gotLiteral[0] != parsed {
					t.Fatalf("literal ResolveAndValidateHost(%s) = (%v, %v), want [%s]", tc.ip, gotLiteral, literalErr, tc.ip)
				}
				if urlErr != nil {
					t.Fatalf("literal ValidateDestinationURL(%s) err = %v, want nil", tc.ip, urlErr)
				}
				if sockErr != nil {
					t.Fatalf("literal validateSocketAddress(%s) err = %v, want nil", tc.ip, sockErr)
				}
				if dnsErr != nil || len(gotDNS) != 1 || gotDNS[0] != parsed {
					t.Fatalf("fake-DNS ResolveAndValidateHost(%s) = (%v, %v), want [%s]", tc.ip, gotDNS, dnsErr, tc.ip)
				}
				return
			}

			if !errors.Is(literalErr, ErrDisallowedDestination) {
				t.Fatalf("literal ResolveAndValidateHost(%s) err = %v, want ErrDisallowedDestination", tc.ip, literalErr)
			}
			if !errors.Is(urlErr, ErrDisallowedDestination) {
				t.Fatalf("literal ValidateDestinationURL(%s) err = %v, want ErrDisallowedDestination", tc.ip, urlErr)
			}
			if !errors.Is(sockErr, ErrDisallowedDestination) {
				t.Fatalf("literal validateSocketAddress(%s) err = %v, want ErrDisallowedDestination", tc.ip, sockErr)
			}
			if !errors.Is(dnsErr, ErrDisallowedDestination) {
				t.Fatalf("fake-DNS ResolveAndValidateHost(%s) err = %v, want ErrDisallowedDestination", tc.ip, dnsErr)
			}

			client := policy.HTTPClient(ctx)
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://boundary.example/v1/chat/completions", nil)
			if _, err := client.Do(req); !errors.Is(err, ErrDisallowedDestination) {
				t.Fatalf("fake-DNS client.Do(%s) err = %v, want ErrDisallowedDestination", tc.ip, err)
			}
		})
	}
}

func TestTestServerOverrideAndProductionFailClosed(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"tls":true}`))
	}))
	t.Cleanup(tlsSrv.Close)

	// 1. Even in testing mode, httptest.Server is REJECTED by default without the explicit override.
	t.Setenv("APP_ENV", "testing")
	ctx := context.Background()

	if _, err := ValidateBaseURL(ctx, srv.URL+"/v1"); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("default ValidateBaseURL(httptest) err = %v, want ErrDisallowedDestination", err)
	}
	defaultClient, err := NewSafeHTTPClient(ctx)
	if err != nil {
		t.Fatalf("NewSafeHTTPClient error = %v", err)
	}
	if _, err := defaultClient.Get(srv.URL + "/v1"); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("defaultClient.Get(httptest) err = %v, want ErrDisallowedDestination", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("httptest server received %d hits without override, want 0", hits.Load())
	}

	// 2. Explicit test-only override permits ONLY the registered httptest.Server origin in testing env.
	if _, err := ValidateBaseURL(ctx, srv.URL+"/v1", WithTestServerURL(srv.URL)); err != nil {
		t.Fatalf("ValidateBaseURL with WithTestServerURL err = %v", err)
	}
	testClient, err := NewSafeHTTPClient(ctx, WithTestServerURL(srv.URL))
	if err != nil {
		t.Fatalf("NewSafeHTTPClient with WithTestServerURL err = %v", err)
	}
	resp, err := testClient.Get(srv.URL + "/v1")
	if err != nil {
		t.Fatalf("testClient.Get(srv) err = %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("testClient.Get(srv) status = %d, want 200", resp.StatusCode)
	}

	// WrapHTTPClient preserves httptest.NewTLSServer's root CA while enforcing SSRF checks.
	tlsClient, err := WrapHTTPClient(ctx, tlsSrv.Client(), WithTestServerURL(tlsSrv.URL))
	if err != nil {
		t.Fatalf("WrapHTTPClient(tlsSrv.Client()) err = %v", err)
	}
	tlsResp, err := tlsClient.Get(tlsSrv.URL + "/v1")
	if err != nil {
		t.Fatalf("tlsClient.Get(tlsSrv) err = %v", err)
	}
	_ = tlsResp.Body.Close()
	if tlsResp.StatusCode != http.StatusOK {
		t.Fatalf("tlsClient.Get(tlsSrv) status = %d, want 200", tlsResp.StatusCode)
	}

	// Other loopback ports, private IPs, and non-HTTPS URLs remain blocked even with override.
	for _, otherURL := range []string{
		tlsSrv.URL + "/v1", // not registered on testClient
		"http://127.0.0.1:1/v1",
		"http://169.254.169.254/latest/meta-data",
		"https://10.0.0.1/v1",
		"http://api.openai.com/v1",
	} {
		if _, err := testClient.Get(otherURL); !errors.Is(err, ErrDisallowedDestination) {
			t.Fatalf("testClient.Get(%q) err = %v, want ErrDisallowedDestination", otherURL, err)
		}
	}

	// Non-loopback URLs cannot be registered via WithTestServerURL even in test mode.
	for _, badOverride := range []string{
		"https://example.com:443",
		"http://10.0.0.1:8080",
		"http://169.254.169.254:80",
		"http://127.0.0.1", // missing explicit port
	} {
		if _, err := NewSafeHTTPClient(ctx, WithTestServerURL(badOverride)); !errors.Is(err, ErrDisallowedDestination) {
			t.Fatalf("WithTestServerURL(%q) err = %v, want ErrDisallowedDestination", badOverride, err)
		}
	}

	// 3. In production (or staging / unset APP_ENV), WithTestServerURL NEVER enables non-HTTPS or local destinations.
	hitsBeforeProd := hits.Load()
	for _, prodEnv := range []string{"production", "staging", ""} {
		t.Run("prod_env="+prodEnv, func(t *testing.T) {
			t.Setenv("APP_ENV", prodEnv)

			if _, err := ValidateBaseURL(ctx, srv.URL+"/v1", WithTestServerURL(srv.URL)); !errors.Is(err, ErrDisallowedDestination) {
				t.Fatalf("production ValidateBaseURL(srv) err = %v, want ErrDisallowedDestination", err)
			}
			if _, err := ValidateBaseURL(ctx, tlsSrv.URL+"/v1", WithTestServerURL(tlsSrv.URL)); !errors.Is(err, ErrDisallowedDestination) {
				t.Fatalf("production ValidateBaseURL(tlsSrv) err = %v, want ErrDisallowedDestination", err)
			}

			prodClient, err := NewSafeHTTPClient(ctx, WithTestServerURL(srv.URL))
			if err != nil {
				t.Fatalf("NewSafeHTTPClient err = %v", err)
			}
			if _, err := prodClient.Get(srv.URL + "/v1"); !errors.Is(err, ErrDisallowedDestination) {
				t.Fatalf("production client.Get(srv) err = %v, want ErrDisallowedDestination", err)
			}

			// Even a client created earlier in testing must reject once env is production.
			if _, err := testClient.Get(srv.URL + "/v1"); !errors.Is(err, ErrDisallowedDestination) {
				t.Fatalf("testClient.Get(srv) after env=production err = %v, want ErrDisallowedDestination", err)
			}
		})
	}

	// Laravel production App context also disables override even if process APP_ENV=testing.
	t.Setenv("APP_ENV", "testing")
	prodApp := laraveltest.New(t, laravel.Options{}, laraveltest.Env(map[string]string{
		"APP_ENV":              string(config.Production),
		"DATABASE_URL":         "",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"SESSION_DRIVER":       "memory",
		"QUEUE_CONNECTION":     "sync",
		"MAIL_MAILER":          "log",
	}))
	prodAppClient, err := NewSafeHTTPClient(prodApp.Context(), WithTestServerURL(srv.URL))
	if err != nil {
		t.Fatalf("NewSafeHTTPClient(prodApp) err = %v", err)
	}
	if _, err := prodAppClient.Get(srv.URL + "/v1"); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("prodAppClient.Get(srv) err = %v, want ErrDisallowedDestination", err)
	}
	if hits.Load() != hitsBeforeProd {
		t.Fatalf("production attempts reached httptest server (%d new hits), want 0", hits.Load()-hitsBeforeProd)
	}
}

func TestRedirectProtectionBlocksSSRFAndStripsCrossOriginCredentials(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	ctx := context.Background()

	var targetAuthHeader string
	var targetAPIKeyHeader string
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetAuthHeader = r.Header.Get("Authorization")
		targetAPIKeyHeader = r.Header.Get("X-Api-Key")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"redirected":true}`))
	}))
	t.Cleanup(targetSrv.Close)

	unlistedLocalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("unlisted local server must never be contacted via redirect")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(unlistedLocalSrv.Close)

	var redirector *httptest.Server
	redirector = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-metadata":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		case "/to-private":
			http.Redirect(w, r, "https://10.0.0.1/internal", http.StatusFound)
		case "/to-http-public":
			http.Redirect(w, r, "http://api.openai.com/v1/chat/completions", http.StatusFound)
		case "/to-unlisted-local":
			http.Redirect(w, r, unlistedLocalSrv.URL+"/secret", http.StatusFound)
		case "/to-dns-rebind":
			http.Redirect(w, r, "https://rebind.example/v1", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, redirector.URL+"/loop", http.StatusFound)
		case "/to-same-origin":
			http.Redirect(w, r, redirector.URL+"/same-final", http.StatusFound)
		case "/same-final":
			w.Header().Set("X-Seen-Auth", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusOK)
		case "/to-allowed-cross":
			http.Redirect(w, r, targetSrv.URL+"/final", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(redirector.Close)

	client, err := NewSafeHTTPClient(
		ctx,
		WithTestServerURL(redirector.URL),
		WithTestServerURL(targetSrv.URL),
		withIPLookup(func(_ context.Context, host string) ([]net.IPAddr, error) {
			if host == "rebind.example" {
				return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
			}
			return net.DefaultResolver.LookupIPAddr(ctx, host)
		}),
	)
	if err != nil {
		t.Fatalf("NewSafeHTTPClient err = %v", err)
	}

	// All unsafe redirects must fail with ErrDisallowedDestination.
	for _, path := range []string{
		"/to-metadata",
		"/to-private",
		"/to-http-public",
		"/to-unlisted-local",
		"/to-dns-rebind",
		"/loop",
	} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, redirector.URL+path, nil)
		if _, err := client.Do(req); !errors.Is(err, ErrDisallowedDestination) {
			t.Fatalf("redirect %s err = %v, want ErrDisallowedDestination", path, err)
		}
	}

	// Same-origin redirect preserves Authorization.
	sameReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, redirector.URL+"/to-same-origin", nil)
	sameReq.Header.Set("Authorization", "Bearer sk-same-origin")
	sameResp, err := client.Do(sameReq)
	if err != nil {
		t.Fatalf("same-origin redirect err = %v", err)
	}
	_ = sameResp.Body.Close()
	if got := sameResp.Header.Get("X-Seen-Auth"); got != "Bearer sk-same-origin" {
		t.Fatalf("same-origin X-Seen-Auth = %q, want Bearer sk-same-origin", got)
	}

	// Cross-origin redirect to allowed origin strips Authorization and X-Api-Key.
	crossReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, redirector.URL+"/to-allowed-cross", nil)
	crossReq.Header.Set("Authorization", "Bearer sk-secret-token")
	crossReq.Header.Set("X-Api-Key", "secret-x-api-key")
	crossResp, err := client.Do(crossReq)
	if err != nil {
		t.Fatalf("cross-origin redirect err = %v", err)
	}
	_ = crossResp.Body.Close()
	if targetAuthHeader != "" || targetAPIKeyHeader != "" {
		t.Fatalf("cross-origin redirect leaked credentials: auth=%q x-api-key=%q", targetAuthHeader, targetAPIKeyHeader)
	}
}

func TestWrapHTTPClientOverridesCustomDialersAndProxy(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	ctx := context.Background()

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"tls":true}`))
	}))
	t.Cleanup(tlsSrv.Close)

	var proxyCalls atomic.Int32
	var dialCalls atomic.Int32
	var dialTLSCalls atomic.Int32
	var dialTLSContextCalls atomic.Int32

	baseTr := tlsSrv.Client().Transport.(*http.Transport).Clone()
	baseTr.Proxy = func(_ *http.Request) (*url.URL, error) {
		proxyCalls.Add(1)
		return url.Parse("http://127.0.0.1:1")
	}
	baseTr.Dial = func(_, _ string) (net.Conn, error) {
		dialCalls.Add(1)
		return nil, errors.New("custom Dial must not be invoked")
	}
	baseTr.DialTLS = func(_, _ string) (net.Conn, error) {
		dialTLSCalls.Add(1)
		return nil, errors.New("custom DialTLS must not be invoked")
	}
	baseTr.DialTLSContext = func(_ context.Context, _, _ string) (net.Conn, error) {
		dialTLSContextCalls.Add(1)
		return nil, errors.New("custom DialTLSContext must not be invoked")
	}

	baseClient := &http.Client{Transport: baseTr}
	wrapped, err := WrapHTTPClient(
		ctx,
		baseClient,
		WithTestServerURL(tlsSrv.URL),
		withIPLookup(func(_ context.Context, host string) ([]net.IPAddr, error) {
			if host == "rebind.example" {
				return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
			}
			return net.DefaultResolver.LookupIPAddr(ctx, host)
		}),
	)
	if err != nil {
		t.Fatalf("WrapHTTPClient err = %v", err)
	}

	rt, ok := wrapped.Transport.(*ssrfRoundTripper)
	if !ok {
		t.Fatalf("wrapped.Transport type = %T, want *ssrfRoundTripper", wrapped.Transport)
	}
	hardenedTr, ok := rt.base.(*http.Transport)
	if !ok {
		t.Fatalf("rt.base type = %T, want *http.Transport", rt.base)
	}
	if hardenedTr.Proxy != nil || hardenedTr.Dial != nil || hardenedTr.DialTLS != nil || hardenedTr.DialTLSContext != nil {
		t.Fatalf("hardened transport did not clear overrides: Proxy=%v Dial=%v DialTLS=%v DialTLSContext=%v",
			hardenedTr.Proxy != nil, hardenedTr.Dial != nil, hardenedTr.DialTLS != nil, hardenedTr.DialTLSContext != nil)
	}
	if hardenedTr.DialContext == nil {
		t.Fatal("hardenedTr.DialContext = nil, want non-nil")
	}

	// Allowed TLS test server succeeds through hardened DialContext while preserving TLSClientConfig.
	resp, err := wrapped.Get(tlsSrv.URL + "/v1")
	if err != nil {
		t.Fatalf("wrapped.Get(tlsSrv) err = %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("wrapped.Get(tlsSrv) status = %d, want 200", resp.StatusCode)
	}

	// DNS rebinding over HTTPS is blocked by DialContext without invoking any custom dialer/proxy.
	if _, err := wrapped.Get("https://rebind.example/v1"); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("wrapped.Get(https://rebind.example/v1) err = %v, want ErrDisallowedDestination", err)
	}

	if proxyCalls.Load() != 0 || dialCalls.Load() != 0 || dialTLSCalls.Load() != 0 || dialTLSContextCalls.Load() != 0 {
		t.Fatalf("custom transport hooks invoked: proxy=%d dial=%d dialTLS=%d dialTLSContext=%d",
			proxyCalls.Load(), dialCalls.Load(), dialTLSCalls.Load(), dialTLSContextCalls.Load())
	}
}
