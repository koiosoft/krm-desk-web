package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

func TestDefaultRegistryRegistersSupportedDrivers(t *testing.T) {
	want := []string{models.AIProviderDriverOpenAICompatible}

	reg := NewRegistry()
	if got := reg.Drivers(); !reflect.DeepEqual(got, want) {
		t.Fatalf("NewRegistry().Drivers() = %v, want %v", got, want)
	}
	if got := SupportedDrivers(); !reflect.DeepEqual(got, want) {
		t.Fatalf("SupportedDrivers() = %v, want %v", got, want)
	}
	if !IsSupportedDriver(DriverOpenAICompatible) {
		t.Fatalf("IsSupportedDriver(%q) = false, want true", DriverOpenAICompatible)
	}
	if !reg.Has(DriverOpenAICompatible) {
		t.Fatalf("reg.Has(%q) = false, want true", DriverOpenAICompatible)
	}

	drv, err := Driver(DriverOpenAICompatible)
	if err != nil {
		t.Fatalf("Driver(%q) returned unexpected error: %v", DriverOpenAICompatible, err)
	}
	if drv.Driver() != DriverOpenAICompatible {
		t.Fatalf("drv.Driver() = %q, want %q", drv.Driver(), DriverOpenAICompatible)
	}
}

func TestUnknownDriversRejectedWith422Contract(t *testing.T) {
	unknowns := []string{
		"",
		"anthropic",
		"openai",
		"openrouter",
		"OPENAI_COMPATIBLE",
		" openai_compatible ",
	}

	for _, name := range unknowns {
		t.Run("reject/"+name, func(t *testing.T) {
			if IsSupportedDriver(name) {
				t.Fatalf("IsSupportedDriver(%q) = true, want false", name)
			}

			if _, err := Driver(name); !errors.Is(err, ErrUnknownDriver) {
				t.Fatalf("Driver(%q) error = %v, want ErrUnknownDriver", name, err)
			} else if status := web.StatusOf(err); status != http.StatusUnprocessableEntity {
				t.Fatalf("web.StatusOf(Driver(%q)) = %d, want %d", name, status, http.StatusUnprocessableEntity)
			}

			if _, err := DriverWithClient(name, &http.Client{}); !errors.Is(err, ErrUnknownDriver) {
				t.Fatalf("DriverWithClient(%q) error = %v, want ErrUnknownDriver", name, err)
			}

			if err := ValidateDriver(name); !errors.Is(err, ErrUnknownDriver) {
				t.Fatalf("ValidateDriver(%q) error = %v, want ErrUnknownDriver", name, err)
			} else if status := web.StatusOf(err); status != http.StatusUnprocessableEntity {
				t.Fatalf("web.StatusOf(ValidateDriver(%q)) = %d, want %d", name, status, http.StatusUnprocessableEntity)
			}

			var perm interface{ Permanent() bool }
			if !errors.As(ErrUnknownDriver, &perm) || !perm.Permanent() {
				t.Fatal("ErrUnknownDriver must report Permanent() == true")
			}
		})
	}
}

type driverValidationInput struct {
	Driver string `json:"driver"`
}

func (f *driverValidationInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Driver, rule.Required, DriverRule{}),
	)
}

func TestDriverRuleWithFrameworkValidation(t *testing.T) {
	ctx := context.Background()

	for _, name := range SupportedDrivers() {
		input := driverValidationInput{Driver: name}
		failed, err := validation.Validate(ctx, &input)
		if err != nil {
			t.Fatalf("validation.Validate(%q) error = %v", name, err)
		}
		if len(failed) != 0 {
			t.Fatalf("validation.Validate(%q) failed = %+v, want none", name, failed)
		}
	}

	for _, name := range []string{"", "anthropic", "OPENAI_COMPATIBLE"} {
		input := driverValidationInput{Driver: name}
		failed, err := validation.Validate(ctx, &input)
		if err != nil {
			t.Fatalf("validation.Validate(%q) error = %v", name, err)
		}
		if len(failed) == 0 {
			t.Fatalf("validation.Validate(%q) succeeded, want validation failure", name)
		}
	}
}

type stubHTTPDriver struct {
	name       string
	httpClient *http.Client
	reply      string
}

func (d *stubHTTPDriver) Driver() string { return d.name }
func (d *stubHTTPDriver) ChatCompletion(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if ctx == nil {
		return ChatResponse{}, errors.New("context is required")
	}
	if err := ctx.Err(); err != nil {
		return ChatResponse{}, err
	}

	return ChatResponse{
		Content:      d.reply,
		Model:        req.Model,
		FinishReason: "stop",
		Usage: TokenUsage{
			PromptTokens:     12,
			CompletionTokens: 8,
			TotalTokens:      20,
		},
	}, nil
}

func (d *stubHTTPDriver) Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, error) {
	if ctx == nil {
		return EmbedResponse{}, errors.New("context is required")
	}
	if err := ctx.Err(); err != nil {
		return EmbedResponse{}, err
	}

	return EmbedResponse{
		RawModel: req.Model,
	}, nil
}

func TestRegistryInjectableHTTPClientAndFactory(t *testing.T) {
	defaultClient := &http.Client{Timeout: 5 * time.Second}
	reg := NewRegistry(WithHTTPClient(defaultClient))

	drv, err := reg.Driver(DriverOpenAICompatible)
	if err != nil {
		t.Fatalf("reg.Driver error = %v", err)
	}
	impl, ok := drv.(*OpenAICompatibleDriver)
	if !ok {
		t.Fatalf("drv = %T, want *OpenAICompatibleDriver", drv)
	}
	if impl.httpClient != defaultClient {
		t.Fatalf("default driver httpClient = %p, want %p", impl.httpClient, defaultClient)
	}

	perCallClient := &http.Client{Timeout: 2 * time.Second}
	if err := reg.RegisterFactory(DriverOpenAICompatible, func(client *http.Client) LLMDriver {
		return &stubHTTPDriver{
			name:       DriverOpenAICompatible,
			httpClient: client,
			reply:      "ok",
		}
	}); err != nil {
		t.Fatalf("RegisterFactory error = %v", err)
	}

	builtDefault, err := reg.Driver(DriverOpenAICompatible)
	if err != nil {
		t.Fatalf("reg.Driver after RegisterFactory error = %v", err)
	}
	if builtDefault.(*stubHTTPDriver).httpClient != defaultClient {
		t.Fatalf("factory did not receive registry default client")
	}

	builtCustom, err := reg.DriverWithClient(DriverOpenAICompatible, perCallClient)
	if err != nil {
		t.Fatalf("reg.DriverWithClient error = %v", err)
	}
	if builtCustom.(*stubHTTPDriver).httpClient != perCallClient {
		t.Fatalf("DriverWithClient did not inject per-call client")
	}

	resp, err := builtCustom.ChatCompletion(context.Background(), ChatRequest{
		BaseURL:      "https://api.example.com/v1",
		APIKey:       "sk-test-secret",
		Model:        "gpt-4o-mini",
		SystemPrompt: "Be helpful",
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "Hello"},
		},
	})
	if err != nil {
		t.Fatalf("ChatCompletion error = %v", err)
	}
	if resp.Content != "ok" || resp.Usage.TotalTokens != 20 {
		t.Fatalf("unexpected ChatResponse: %+v", resp)
	}
}

func TestDefaultDriverRetainsContextGuards(t *testing.T) {
	drv, err := Driver(DriverOpenAICompatible)
	if err != nil {
		t.Fatalf("Driver error = %v", err)
	}

	if _, err := drv.ChatCompletion(nil, ChatRequest{}); err == nil {
		t.Fatal("ChatCompletion(nil, ...) = nil, want error")
	}

	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := drv.ChatCompletion(cancelledCtx, ChatRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ChatCompletion(cancelledCtx, ...) error = %v, want context.Canceled", err)
	}

	if _, err := drv.ChatCompletion(context.Background(), ChatRequest{}); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("ChatCompletion error = %v, want ErrDisallowedDestination", err)
	}

	if _, err := drv.Embed(nil, EmbedRequest{}); err == nil {
		t.Fatal("Embed(nil, ...) = nil, want error")
	}

	if _, err := drv.Embed(cancelledCtx, EmbedRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Embed(cancelledCtx, ...) error = %v, want context.Canceled", err)
	}
}

func TestRegistryValidationAndConcurrency(t *testing.T) {
	reg := NewRegistry()

	if err := reg.Register(nil); err == nil {
		t.Fatal("Register(nil) = nil, want error")
	}
	if err := reg.Register(&stubHTTPDriver{name: "anthropic"}); !errors.Is(err, ErrUnknownDriver) {
		t.Fatalf("Register(anthropic) error = %v, want ErrUnknownDriver", err)
	}
	if err := reg.RegisterFactory(DriverOpenAICompatible, nil); err == nil {
		t.Fatal("RegisterFactory(..., nil) = nil, want error")
	}
	if err := reg.RegisterFactory("anthropic", func(c *http.Client) LLMDriver {
		return &stubHTTPDriver{name: "anthropic", httpClient: c}
	}); !errors.Is(err, ErrUnknownDriver) {
		t.Fatalf("RegisterFactory(anthropic) error = %v, want ErrUnknownDriver", err)
	}
	if err := reg.RegisterFactory(DriverOpenAICompatible, func(*http.Client) LLMDriver { return nil }); err == nil {
		t.Fatal("RegisterFactory returning nil driver = nil, want error")
	}
	if err := reg.RegisterFactory(DriverOpenAICompatible, func(c *http.Client) LLMDriver {
		return &stubHTTPDriver{name: "mismatched", httpClient: c}
	}); err == nil {
		t.Fatal("RegisterFactory with mismatched driver name = nil, want error")
	}

	var nilReg *Registry
	if nilReg.Has(DriverOpenAICompatible) {
		t.Fatal("nilReg.Has = true, want false")
	}
	if nilReg.Drivers() != nil {
		t.Fatal("nilReg.Drivers != nil")
	}
	if _, err := nilReg.Driver(DriverOpenAICompatible); !errors.Is(err, ErrUnknownDriver) {
		t.Fatalf("nilReg.Driver error = %v, want ErrUnknownDriver", err)
	}
	if _, err := nilReg.DriverWithClient(DriverOpenAICompatible, nil); !errors.Is(err, ErrUnknownDriver) {
		t.Fatalf("nilReg.DriverWithClient error = %v, want ErrUnknownDriver", err)
	}
	if err := nilReg.Register(&stubHTTPDriver{name: DriverOpenAICompatible}); err == nil {
		t.Fatal("nilReg.Register = nil, want error")
	}
	if err := nilReg.RegisterFactory(DriverOpenAICompatible, func(c *http.Client) LLMDriver {
		return &stubHTTPDriver{name: DriverOpenAICompatible, httpClient: c}
	}); err == nil {
		t.Fatal("nilReg.RegisterFactory = nil, want error")
	}

	if err := reg.Register(&stubHTTPDriver{name: DriverOpenAICompatible, reply: "registered"}); err != nil {
		t.Fatalf("Register error = %v", err)
	}
	// When concrete driver replaced factory, DriverWithClient falls back to registered driver.
	fallback, err := reg.DriverWithClient(DriverOpenAICompatible, &http.Client{})
	if err != nil {
		t.Fatalf("DriverWithClient fallback error = %v", err)
	}
	if res, err := fallback.ChatCompletion(context.Background(), ChatRequest{}); err != nil || res.Content != "registered" {
		t.Fatalf("fallback ChatCompletion = (%+v, %v), want content=registered", res, err)
	}

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				_ = reg.Register(&stubHTTPDriver{name: DriverOpenAICompatible, reply: "concurrent"})
				return
			}
			d, err := reg.Driver(DriverOpenAICompatible)
			if err != nil {
				t.Errorf("concurrent Driver error: %v", err)
				return
			}
			if _, err := d.ChatCompletion(context.Background(), ChatRequest{}); err != nil {
				t.Errorf("concurrent ChatCompletion error: %v", err)
			}
		}(i)
	}
	wg.Wait()
}

func TestDriverWithClientEnforcesMatchingAndMismatchedIdentities(t *testing.T) {
	reg := NewRegistry()
	var calls atomic.Int32
	if err := reg.RegisterFactory(DriverOpenAICompatible, func(c *http.Client) LLMDriver {
		if calls.Add(1) <= 2 {
			return &stubHTTPDriver{name: DriverOpenAICompatible, httpClient: c, reply: "matched"}
		}
		return &stubHTTPDriver{name: "mismatched-driver", httpClient: c}
	}); err != nil {
		t.Fatalf("RegisterFactory error = %v", err)
	}

	matched, err := reg.DriverWithClient(DriverOpenAICompatible, &http.Client{})
	if err != nil {
		t.Fatalf("DriverWithClient matching identity error = %v", err)
	}
	if matched == nil || matched.Driver() != DriverOpenAICompatible {
		t.Fatalf("DriverWithClient matching identity = %v, want %s", matched, DriverOpenAICompatible)
	}
	if res, err := matched.ChatCompletion(context.Background(), ChatRequest{}); err != nil || res.Content != "matched" {
		t.Fatalf("matched.ChatCompletion = (%+v, %v), want content=matched", res, err)
	}

	drv, err := reg.DriverWithClient(DriverOpenAICompatible, &http.Client{})
	if !errors.Is(err, ErrDriverIdentityMismatch) {
		t.Fatalf("DriverWithClient error = %v, want ErrDriverIdentityMismatch", err)
	}
	if drv != nil {
		t.Fatalf("DriverWithClient returned driver %v on mismatch, want nil", drv)
	}
	if status := web.StatusOf(err); status != http.StatusInternalServerError {
		t.Fatalf("web.StatusOf(err) = %d, want %d", status, http.StatusInternalServerError)
	}
	var perm interface{ Permanent() bool }
	if !errors.As(err, &perm) || !perm.Permanent() {
		t.Fatal("ErrDriverIdentityMismatch must report Permanent() == true")
	}
	if !strings.Contains(err.Error(), "mismatched-driver") || !strings.Contains(err.Error(), DriverOpenAICompatible) {
		t.Fatalf("error %q should describe actual and requested driver names", err.Error())
	}

	// Also reject mismatched concrete driver in fallback lookup.
	reg.mu.Lock()
	delete(reg.factories, DriverOpenAICompatible)
	reg.drivers[DriverOpenAICompatible] = &stubHTTPDriver{name: "fallback-mismatch"}
	reg.mu.Unlock()

	if fallbackDrv, err := reg.DriverWithClient(DriverOpenAICompatible, &http.Client{}); !errors.Is(err, ErrDriverIdentityMismatch) || fallbackDrv != nil {
		t.Fatalf("DriverWithClient fallback = (%v, %v), want (nil, ErrDriverIdentityMismatch)", fallbackDrv, err)
	}
}

func TestChatRequestRedactsSecretsAndMediaBytes(t *testing.T) {
	temp := 0.2
	maxTokens := 512
	timeoutMS := 15000

	req := ChatRequest{
		BaseURL: "https://openrouter.ai/api/v1",
		APIKey:  "sk-or-super-secret-token-value",
		ExtraHeaders: map[string]string{
			"X-Custom-Auth": "secret-header-value",
		},
		Model:        "openai/gpt-4o-mini",
		SystemPrompt: "Follow tenant rules.",
		Messages: []ChatMessage{
			{
				Role:    RoleUser,
				Content: "What is in this receipt?",
				Media: []MediaInput{
					{
						MimeType: "image/png",
						Filename: "receipt.png",
						Data:     []byte("binary-image-bytes-secret"),
					},
				},
			},
		},
		Temperature:    &temp,
		MaxTokens:      &maxTokens,
		TimeoutMS:      &timeoutMS,
		ResponseFormat: &ResponseFormat{Type: ResponseFormatJSONObject},
	}

	rawJSON, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("json.Marshal(ChatRequest) error = %v", err)
	}
	for _, secret := range []string{"sk-or-super-secret-token-value", "secret-header-value", "binary-image-bytes-secret"} {
		if strings.Contains(string(rawJSON), secret) {
			t.Fatalf("json output leaked %q: %s", secret, rawJSON)
		}
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	logger.Info("llm request", "req", req, "media", req.Messages[0].Media[0])
	logOut := logBuf.String()
	for _, secret := range []string{"sk-or-super-secret-token-value", "secret-header-value", "binary-image-bytes-secret", "Follow tenant rules.", "What is in this receipt?"} {
		if strings.Contains(logOut, secret) {
			t.Fatalf("slog output leaked %q: %s", secret, logOut)
		}
	}

	formatted := fmt.Sprintf("%v %v", req, req.Messages[0].Media[0])
	for _, secret := range []string{"sk-or-super-secret-token-value", "secret-header-value", "binary-image-bytes-secret"} {
		if strings.Contains(formatted, secret) {
			t.Fatalf("fmt output leaked %q: %s", secret, formatted)
		}
	}
}

func TestEmbedRequestRedactsSecretsAndPreservesJSONContract(t *testing.T) {
	timeoutMS := 8000
	req := EmbedRequest{
		BaseURL: "https://openrouter.ai/api/v1",
		APIKey:  "sk-or-embed-secret-token",
		ExtraHeaders: map[string]string{
			"X-Embed-Secret": "embed-header-secret",
		},
		Model:              "openai/text-embedding-3-small",
		Inputs:             []string{"sensitive customer query text"},
		ExpectedDimensions: 1536,
		TimeoutMS:          &timeoutMS,
	}

	rawJSON, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("json.Marshal(EmbedRequest) error = %v", err)
	}
	for _, secret := range []string{"sk-or-embed-secret-token", "embed-header-secret"} {
		if strings.Contains(string(rawJSON), secret) {
			t.Fatalf("json output leaked %q: %s", secret, rawJSON)
		}
	}

	var decoded map[string]any
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("json.Unmarshal error = %v", err)
	}
	for _, key := range []string{"base_url", "model", "inputs", "expected_dimensions", "timeout_ms"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("json output missing %q: %s", key, rawJSON)
		}
	}

	omittedJSON, err := json.Marshal(EmbedRequest{
		BaseURL: "https://openrouter.ai/api/v1",
		Model:   "openai/text-embedding-3-small",
		Inputs:  []string{"hello"},
	})
	if err != nil {
		t.Fatalf("json.Marshal minimal EmbedRequest error = %v", err)
	}
	var minimal map[string]any
	if err := json.Unmarshal(omittedJSON, &minimal); err != nil {
		t.Fatalf("json.Unmarshal minimal error = %v", err)
	}
	for _, key := range []string{"expected_dimensions", "timeout_ms"} {
		if _, ok := minimal[key]; ok {
			t.Fatalf("json output unexpectedly included %q: %s", key, omittedJSON)
		}
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	logger.Info("llm embed request", "req", req)
	logOut := logBuf.String()
	for _, secret := range []string{"sk-or-embed-secret-token", "embed-header-secret", "sensitive customer query text"} {
		if strings.Contains(logOut, secret) {
			t.Fatalf("slog output leaked %q: %s", secret, logOut)
		}
	}

	formatted := fmt.Sprintf("%v", req)
	for _, secret := range []string{"sk-or-embed-secret-token", "embed-header-secret", "sensitive customer query text"} {
		if strings.Contains(formatted, secret) {
			t.Fatalf("fmt output leaked %q: %s", secret, formatted)
		}
	}

	resp := EmbedResponse{
		Vectors:   [][]float32{{0.1, -0.2}},
		Usage:     TokenUsage{PromptTokens: 4, TotalTokens: 4},
		LatencyMS: 42,
		RawModel:  "openai/text-embedding-3-small",
	}
	respJSON, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("json.Marshal(EmbedResponse) error = %v", err)
	}
	var respDecoded map[string]any
	if err := json.Unmarshal(respJSON, &respDecoded); err != nil {
		t.Fatalf("json.Unmarshal(EmbedResponse) error = %v", err)
	}
	for _, key := range []string{"vectors", "usage", "latency_ms", "raw_model"} {
		if _, ok := respDecoded[key]; !ok {
			t.Fatalf("EmbedResponse json missing %q: %s", key, respJSON)
		}
	}
}

type driverRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn driverRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestIndependentPrimaryAndDecisionDriversWithoutCrossContamination(t *testing.T) {
	type capturedCall struct {
		url          string
		authHeader   string
		roleHeader   string
		primaryOnly  string
		decisionOnly string
		payload      map[string]any
	}

	var (
		mu            sync.Mutex
		primaryCalls  []capturedCall
		decisionCalls []capturedCall
		primaryCount  atomic.Int32
		decisionCount atomic.Int32
	)

	capture := func(r *http.Request) capturedCall {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		return capturedCall{
			url:          r.URL.String(),
			authHeader:   r.Header.Get("Authorization"),
			roleHeader:   r.Header.Get("X-Driver-Role"),
			primaryOnly:  r.Header.Get("X-Primary-Only"),
			decisionOnly: r.Header.Get("X-Decision-Only"),
			payload:      payload,
		}
	}

	primaryClient := &http.Client{
		Timeout: 8 * time.Second,
		Transport: driverRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			n := primaryCount.Add(1)
			mu.Lock()
			primaryCalls = append(primaryCalls, capture(r))
			mu.Unlock()
			body := fmt.Sprintf(`{
				"model": "anthropic/claude-3.5-sonnet",
				"choices": [{"finish_reason": "stop", "message": {"role": "assistant", "content": "primary-reply-%d"}}],
				"usage": {"prompt_tokens": 120, "completion_tokens": 30, "total_tokens": 150}
			}`, n)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}

	decisionClient := &http.Client{
		Timeout: 3 * time.Second,
		Transport: driverRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			n := decisionCount.Add(1)
			mu.Lock()
			decisionCalls = append(decisionCalls, capture(r))
			mu.Unlock()
			body := fmt.Sprintf(`{
				"model": "openai/gpt-4o-mini",
				"choices": [{"finish_reason": "stop", "message": {"role": "assistant", "content": "{\"verdict\":\"APPROVE\",\"reason\":\"decision-ok-%d\"}"}}],
				"usage": {"prompt_tokens": 55, "completion_tokens": 15, "total_tokens": 70}
			}`, n)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}

	reg := NewRegistry()
	primaryDriver, err := reg.DriverWithClient(DriverOpenAICompatible, primaryClient)
	if err != nil {
		t.Fatalf("DriverWithClient(primary) error = %v", err)
	}
	decisionDriver, err := reg.DriverWithClient(DriverOpenAICompatible, decisionClient)
	if err != nil {
		t.Fatalf("DriverWithClient(decision) error = %v", err)
	}

	primaryImpl, ok := primaryDriver.(*OpenAICompatibleDriver)
	if !ok {
		t.Fatalf("primaryDriver = %T, want *OpenAICompatibleDriver", primaryDriver)
	}
	decisionImpl, ok := decisionDriver.(*OpenAICompatibleDriver)
	if !ok {
		t.Fatalf("decisionDriver = %T, want *OpenAICompatibleDriver", decisionDriver)
	}
	if primaryImpl == decisionImpl {
		t.Fatal("primary and decision drivers must be distinct instances")
	}
	if primaryImpl.httpClient != primaryClient || decisionImpl.httpClient != decisionClient || primaryImpl.httpClient == decisionImpl.httpClient {
		t.Fatal("primary and decision drivers must retain independent HTTP clients")
	}

	primaryTemp := 0.5
	primaryMaxTokens := 512
	primaryReq := ChatRequest{
		BaseURL:      "https://primary.example.com/v1",
		APIKey:       "sk-primary-role-secret",
		ExtraHeaders: map[string]string{"X-Driver-Role": "primary", "X-Primary-Only": "primary-token"},
		Model:        "anthropic/claude-3.5-sonnet",
		SystemPrompt: "Primary assistant instructions",
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "Where is my shipment?"},
		},
		Temperature: &primaryTemp,
		MaxTokens:   &primaryMaxTokens,
	}

	decisionTemp := 0.0
	decisionMaxTokens := 128
	decisionReq := ChatRequest{
		BaseURL:      "https://decision.example.com/v1",
		APIKey:       "sk-decision-role-secret",
		ExtraHeaders: map[string]string{"X-Driver-Role": "decision", "X-Decision-Only": "decision-token"},
		Model:        "openai/gpt-4o-mini",
		SystemPrompt: "JEV decision supervisor instructions",
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "Audit draft reply"},
		},
		Temperature: &decisionTemp,
		MaxTokens:   &decisionMaxTokens,
		ResponseFormat: &ResponseFormat{
			Type: ResponseFormatJSONSchema,
			JSONSchema: map[string]any{
				"name":   "jev_verdict",
				"strict": true,
				"schema": map[string]any{"type": "object"},
			},
		},
	}

	ctx := context.Background()
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			resp, err := primaryDriver.ChatCompletion(ctx, primaryReq)
			if err != nil {
				t.Errorf("primaryDriver.ChatCompletion error = %v", err)
				return
			}
			if !strings.HasPrefix(resp.Content, "primary-reply-") || resp.Model != "anthropic/claude-3.5-sonnet" || resp.Usage.TotalTokens != 150 {
				t.Errorf("unexpected primary ChatResponse: %+v", resp)
			}
		}()
		go func() {
			defer wg.Done()
			resp, err := decisionDriver.ChatCompletion(ctx, decisionReq)
			if err != nil {
				t.Errorf("decisionDriver.ChatCompletion error = %v", err)
				return
			}
			if !strings.Contains(resp.Content, `"verdict":"APPROVE"`) || resp.Model != "openai/gpt-4o-mini" || resp.Usage.TotalTokens != 70 {
				t.Errorf("unexpected decision ChatResponse: %+v", resp)
			}
		}()
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(primaryCalls) != 4 || len(decisionCalls) != 4 {
		t.Fatalf("call counts primary=%d decision=%d, want 4 and 4", len(primaryCalls), len(decisionCalls))
	}

	for i, c := range primaryCalls {
		if c.url != "https://primary.example.com/v1/chat/completions" {
			t.Fatalf("primary call %d url = %q, want primary endpoint", i, c.url)
		}
		if c.authHeader != "Bearer sk-primary-role-secret" || c.roleHeader != "primary" || c.primaryOnly != "primary-token" || c.decisionOnly != "" {
			t.Fatalf("primary call %d headers contaminated: %+v", i, c)
		}
		if c.payload["model"] != "anthropic/claude-3.5-sonnet" {
			t.Fatalf("primary call %d model = %v", i, c.payload["model"])
		}
		if _, hasRF := c.payload["response_format"]; hasRF {
			t.Fatalf("primary call %d unexpectedly received response_format: %v", i, c.payload["response_format"])
		}
	}

	for i, c := range decisionCalls {
		if c.url != "https://decision.example.com/v1/chat/completions" {
			t.Fatalf("decision call %d url = %q, want decision endpoint", i, c.url)
		}
		if c.authHeader != "Bearer sk-decision-role-secret" || c.roleHeader != "decision" || c.decisionOnly != "decision-token" || c.primaryOnly != "" {
			t.Fatalf("decision call %d headers contaminated: %+v", i, c)
		}
		if c.payload["model"] != "openai/gpt-4o-mini" {
			t.Fatalf("decision call %d model = %v", i, c.payload["model"])
		}
		rf, _ := c.payload["response_format"].(map[string]any)
		if rf == nil || rf["type"] != ResponseFormatJSONSchema {
			t.Fatalf("decision call %d missing json_schema response_format: %v", i, c.payload["response_format"])
		}
	}
}
