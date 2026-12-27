package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestOpenAICompatibleSupportsConfiguredProvidersAndProductionPolicy(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	ctx := context.Background()

	cases := []struct {
		name        string
		baseURL     string
		wantRequest string
	}{
		{
			name:        "openrouter",
			baseURL:     "https://openrouter.ai/api/v1",
			wantRequest: "https://openrouter.ai/api/v1/chat/completions",
		},
		{
			name:        "openai",
			baseURL:     "https://api.openai.com/v1/",
			wantRequest: "https://api.openai.com/v1/chat/completions",
		},
		{
			name:        "deepseek",
			baseURL:     "https://api.deepseek.com/v1",
			wantRequest: "https://api.deepseek.com/v1/chat/completions",
		},
		{
			name:        "groq",
			baseURL:     "https://api.groq.com/openai/v1",
			wantRequest: "https://api.groq.com/openai/v1/chat/completions",
		},
		{
			name:        "vllm_compatible",
			baseURL:     "https://vllm.example.com/v1",
			wantRequest: "https://vllm.example.com/v1/chat/completions",
		},
		{
			name:        "ollama_compatible",
			baseURL:     "https://ollama.example.com/v1/chat/completions",
			wantRequest: "https://ollama.example.com/v1/chat/completions",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotURL string
			var gotMethod string
			client := &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					gotURL = r.URL.String()
					gotMethod = r.Method
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body: io.NopCloser(strings.NewReader(`{
							"model": "provider-model-id",
							"choices": [{"finish_reason": "stop", "message": {"role": "assistant", "content": "ok"}}],
							"usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}
						}`)),
					}, nil
				}),
			}

			drv, err := DriverWithClient(DriverOpenAICompatible, client)
			if err != nil {
				t.Fatalf("DriverWithClient error = %v", err)
			}

			resp, err := drv.ChatCompletion(ctx, ChatRequest{
				BaseURL: tc.baseURL,
				APIKey:  "sk-provider-secret",
				Model:   "configured/model-slug",
				Messages: []ChatMessage{
					{Role: RoleUser, Content: "ping"},
				},
			})
			if err != nil {
				t.Fatalf("ChatCompletion error = %v", err)
			}
			if gotMethod != http.MethodPost || gotURL != tc.wantRequest {
				t.Fatalf("request = %s %s, want POST %s", gotMethod, gotURL, tc.wantRequest)
			}
			if resp.Content != "ok" || resp.Model != "provider-model-id" || resp.FinishReason != "stop" {
				t.Fatalf("unexpected ChatResponse: %+v", resp)
			}
			if resp.Usage.PromptTokens != 10 || resp.Usage.CompletionTokens != 5 || resp.Usage.TotalTokens != 15 {
				t.Fatalf("unexpected usage: %+v", resp.Usage)
			}
		})
	}

	// Production policy must reject non-HTTPS and local/private endpoints even with test overrides.
	disallowed := []string{
		"http://localhost:11434/v1",
		"http://127.0.0.1:8000/v1",
		"http://api.openai.com/v1",
		"https://169.254.169.254/latest/meta-data",
		"https://ollama.local/v1",
		"https://api.openai.com/v1?api_key=leak",
	}
	for _, rawURL := range disallowed {
		var hit atomic.Bool
		drv := NewOpenAICompatibleDriver(
			&http.Client{
				Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					hit.Store(true)
					return nil, errors.New("should not execute")
				}),
			},
			WithDestinationOptions(WithTestServerURL("http://127.0.0.1:8000")),
		)
		_, err := drv.ChatCompletion(ctx, ChatRequest{
			BaseURL: rawURL,
			Model:   "llama3.1",
			Messages: []ChatMessage{
				{Role: RoleUser, Content: "hello"},
			},
		})
		if !errors.Is(err, ErrDisallowedDestination) {
			t.Fatalf("ChatCompletion(%q) err = %v, want ErrDisallowedDestination", rawURL, err)
		}
		if hit.Load() {
			t.Fatalf("disallowed URL %q reached transport", rawURL)
		}
	}
}

func TestOpenAICompatibleAppliesModelConfigVisionAndFiltersReservedHeaders(t *testing.T) {
	t.Setenv("APP_ENV", "testing")

	var capturedHeaders http.Header
	var capturedHost string
	var capturedBody map[string]any
	var capturedContentLength int64

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedHeaders = r.Header.Clone()
		capturedHost = r.Host
		capturedContentLength = r.ContentLength

		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body error: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := json.Unmarshal(raw, &capturedBody); err != nil {
			t.Errorf("unmarshal request body error: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{
				"finish_reason": "stop",
				"message": {
					"role": "assistant",
					"content": [{"type": "text", "text": "Part 1. "}, {"type": "text", "text": "Part 2."}]
				}
			}],
			"usage": {"prompt_tokens": 40, "completion_tokens": 12}
		}`))
	}))
	t.Cleanup(srv.Close)

	drv := NewOpenAICompatibleDriver(
		srv.Client(),
		WithDestinationOptions(WithTestServerURL(srv.URL)),
	)

	temp := 0.0
	maxTokens := 384
	timeoutMS := 5000
	imageBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}

	resp, err := drv.ChatCompletion(context.Background(), ChatRequest{
		BaseURL: srv.URL + "/v1",
		APIKey:  "sk-real-key",
		ExtraHeaders: map[string]string{
			"Authorization":   "Bearer attacker-override",
			"authorization":   "Bearer lower-override",
			"Content-Type":    "text/plain",
			"Host":            "evil.internal",
			"Content-Length":  "999999",
			" Authorization ": "Bearer padded-override",
			"HTTP-Referer":    "https://krm-desk.example",
			"X-Title":         "KRM-Desk",
		},
		Model:        "openai/gpt-4o",
		SystemPrompt: "Be concise.",
		Messages: []ChatMessage{
			{
				Role:    RoleUser,
				Content: "Inspect both images.",
				Media: []MediaInput{
					{
						MimeType: "image/png",
						Filename: "inline.png",
						Data:     imageBytes,
					},
					{
						MimeType: "image/jpeg",
						URL:      "https://cdn.example.com/photo.jpg",
					},
				},
			},
		},
		Temperature: &temp,
		MaxTokens:   &maxTokens,
		TimeoutMS:   &timeoutMS,
		ResponseFormat: &ResponseFormat{
			Type: ResponseFormatJSONObject,
		},
	})
	if err != nil {
		t.Fatalf("ChatCompletion error = %v", err)
	}

	if resp.Content != "Part 1. Part 2." {
		t.Fatalf("resp.Content = %q, want %q", resp.Content, "Part 1. Part 2.")
	}
	if resp.Model != "openai/gpt-4o" {
		t.Fatalf("resp.Model = %q, want fallback %q", resp.Model, "openai/gpt-4o")
	}
	if resp.Usage.TotalTokens != 52 {
		t.Fatalf("resp.Usage.TotalTokens = %d, want 52", resp.Usage.TotalTokens)
	}

	if got := capturedHeaders.Get("Authorization"); got != "Bearer sk-real-key" {
		t.Fatalf("Authorization header = %q, want %q", got, "Bearer sk-real-key")
	}
	if values := capturedHeaders.Values("Authorization"); len(values) != 1 {
		t.Fatalf("Authorization header count = %d (%v), want 1", len(values), values)
	}
	if got := capturedHeaders.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type header = %q, want application/json", got)
	}
	if got := capturedHeaders.Get("HTTP-Referer"); got != "https://krm-desk.example" {
		t.Fatalf("HTTP-Referer header = %q, want https://krm-desk.example", got)
	}
	if got := capturedHeaders.Get("X-Title"); got != "KRM-Desk" {
		t.Fatalf("X-Title header = %q, want KRM-Desk", got)
	}
	if capturedHost == "evil.internal" {
		t.Fatalf("Host header was overridden to %q", capturedHost)
	}
	if capturedContentLength == 999999 {
		t.Fatalf("Content-Length was overridden to 999999")
	}

	if capturedBody["model"] != "openai/gpt-4o" {
		t.Fatalf("body.model = %v, want openai/gpt-4o", capturedBody["model"])
	}
	if capturedBody["temperature"] != float64(0) {
		t.Fatalf("body.temperature = %v, want 0", capturedBody["temperature"])
	}
	if capturedBody["max_tokens"] != float64(384) {
		t.Fatalf("body.max_tokens = %v, want 384", capturedBody["max_tokens"])
	}
	rf, ok := capturedBody["response_format"].(map[string]any)
	if !ok || rf["type"] != ResponseFormatJSONObject {
		t.Fatalf("body.response_format = %v, want json_object", capturedBody["response_format"])
	}

	msgs, ok := capturedBody["messages"].([]any)
	if !ok || len(msgs) != 2 {
		t.Fatalf("body.messages = %#v, want 2 messages (system + user)", capturedBody["messages"])
	}
	sysMsg := msgs[0].(map[string]any)
	if sysMsg["role"] != RoleSystem || sysMsg["content"] != "Be concise." {
		t.Fatalf("system message = %#v", sysMsg)
	}
	userMsg := msgs[1].(map[string]any)
	parts, ok := userMsg["content"].([]any)
	if !ok || len(parts) != 3 {
		t.Fatalf("user vision content = %#v, want 3 parts (text + 2 images)", userMsg["content"])
	}
	if parts[0].(map[string]any)["type"] != "text" || parts[0].(map[string]any)["text"] != "Inspect both images." {
		t.Fatalf("part[0] = %#v", parts[0])
	}
	wantDataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageBytes)
	if got := parts[1].(map[string]any)["image_url"].(map[string]any)["url"]; got != wantDataURI {
		t.Fatalf("part[1] image_url = %v, want %v", got, wantDataURI)
	}
	if got := parts[2].(map[string]any)["image_url"].(map[string]any)["url"]; got != "https://cdn.example.com/photo.jpg" {
		t.Fatalf("part[2] image_url = %v, want https://cdn.example.com/photo.jpg", got)
	}
}

func TestOpenAICompatibleDoesNotLeakExtraHeaderAuthorizationWhenAPIKeyEmpty(t *testing.T) {
	t.Setenv("APP_ENV", "testing")

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"local ok"}}]}`))
	}))
	t.Cleanup(srv.Close)

	drv := NewOpenAICompatibleDriver(
		srv.Client(),
		WithDestinationOptions(WithTestServerURL(srv.URL)),
	)

	resp, err := drv.ChatCompletion(context.Background(), ChatRequest{
		BaseURL: srv.URL + "/v1",
		APIKey:  "",
		ExtraHeaders: map[string]string{
			"Authorization": "Bearer injected-secret",
		},
		Model: "llama3.1",
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "hi"},
		},
	})
	if err != nil {
		t.Fatalf("ChatCompletion error = %v", err)
	}
	if resp.Content != "local ok" {
		t.Fatalf("resp.Content = %q, want local ok", resp.Content)
	}
	if gotAuth != "" {
		t.Fatalf("Authorization header = %q, want empty when APIKey is empty", gotAuth)
	}
}

func TestOpenAICompatibleCapsResponseReadAtTwoMiB(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	ctx := context.Background()

	buildJSONOfSize := func(targetBytes int) []byte {
		prefix := `{"choices":[{"finish_reason":"stop","message":{"content":"`
		suffix := `"}}]}`
		padLen := targetBytes - len(prefix) - len(suffix)
		var buf bytes.Buffer
		buf.Grow(targetBytes)
		buf.WriteString(prefix)
		buf.Write(bytes.Repeat([]byte("a"), padLen))
		buf.WriteString(suffix)
		return buf.Bytes()
	}

	exactLimit := buildJSONOfSize(int(maxOpenAIResponseBodyBytes))
	if len(exactLimit) != int(maxOpenAIResponseBodyBytes) {
		t.Fatalf("exactLimit len = %d, want %d", len(exactLimit), maxOpenAIResponseBodyBytes)
	}

	exactClient := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(exactLimit)),
			}, nil
		}),
	}
	drv := NewOpenAICompatibleDriver(exactClient)
	resp, err := drv.ChatCompletion(ctx, ChatRequest{
		BaseURL: "https://api.openai.com/v1",
		Model:   "gpt-4o-mini",
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "hi"},
		},
	})
	if err != nil {
		t.Fatalf("exact 2 MiB response returned unexpected error: %v", err)
	}
	if len(resp.Content) == 0 {
		t.Fatal("exact 2 MiB response returned empty content")
	}

	// Oversized (2 MiB + 1 byte) must be rejected and stop reading past the cap.
	oversized := buildJSONOfSize(int(maxOpenAIResponseBodyBytes) + 1)
	oversizedClient := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(oversized)),
			}, nil
		}),
	}
	oversizedDrv := NewOpenAICompatibleDriver(oversizedClient)
	_, err = oversizedDrv.ChatCompletion(ctx, ChatRequest{
		BaseURL: "https://api.openai.com/v1",
		Model:   "gpt-4o-mini",
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "hi"},
		},
	})
	if !errors.Is(err, ErrProviderResponseTooLarge) {
		t.Fatalf("oversized response err = %v, want ErrProviderResponseTooLarge", err)
	}
}

func TestOpenAICompatibleClassifiesAndSanitizesErrors(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	ctx := context.Background()

	const rawLeakToken = "RAW_PROVIDER_BODY_SECRET_TOKEN_XYZ"

	cases := []struct {
		name       string
		statusCode int
		body       string
		wantErr    error
		wantMsg    string
	}{
		{
			name:       "unauthorized_401",
			statusCode: http.StatusUnauthorized,
			body:       `{"error":{"message":"invalid key ` + rawLeakToken + `"}}`,
			wantErr:    ErrProviderAuth,
			wantMsg:    "llm provider authentication failed",
		},
		{
			name:       "forbidden_403",
			statusCode: http.StatusForbidden,
			body:       `forbidden details ` + rawLeakToken,
			wantErr:    ErrProviderAuth,
			wantMsg:    "llm provider authentication failed",
		},
		{
			name:       "rate_limit_429",
			statusCode: http.StatusTooManyRequests,
			body:       `rate limit reached ` + rawLeakToken,
			wantErr:    ErrProviderRateLimited,
			wantMsg:    "llm provider rate limit exceeded",
		},
		{
			name:       "upstream_500",
			statusCode: http.StatusInternalServerError,
			body:       `internal traceback ` + rawLeakToken,
			wantErr:    ErrProviderUpstream,
			wantMsg:    "llm provider upstream error",
		},
		{
			name:       "upstream_503",
			statusCode: http.StatusServiceUnavailable,
			body:       `upstream down ` + rawLeakToken,
			wantErr:    ErrProviderUpstream,
			wantMsg:    "llm provider upstream error",
		},
		{
			name:       "invalid_json",
			statusCode: http.StatusOK,
			body:       `{not-valid-json ` + rawLeakToken,
			wantErr:    ErrProviderInvalidJSON,
			wantMsg:    "llm provider returned invalid JSON",
		},
		{
			name:       "empty_json_body",
			statusCode: http.StatusOK,
			body:       `   `,
			wantErr:    ErrProviderInvalidJSON,
			wantMsg:    "llm provider returned invalid JSON",
		},
		{
			name:       "empty_choices",
			statusCode: http.StatusOK,
			body:       `{"id":"123","choices":[],"raw":"` + rawLeakToken + `"}`,
			wantErr:    ErrProviderInvalidResponse,
			wantMsg:    "llm provider returned invalid response",
		},
		{
			name:       "embedded_200_error_object",
			statusCode: http.StatusOK,
			body:       `{"error":{"code":502,"message":"` + rawLeakToken + `"}}`,
			wantErr:    ErrProviderUpstream,
			wantMsg:    "llm provider upstream error",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{
				Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: tc.statusCode,
						Body:       io.NopCloser(strings.NewReader(tc.body)),
					}, nil
				}),
			}
			drv := NewOpenAICompatibleDriver(client)

			_, err := drv.ChatCompletion(ctx, ChatRequest{
				BaseURL: "https://api.openai.com/v1",
				APIKey:  "sk-secret",
				Model:   "gpt-4o-mini",
				Messages: []ChatMessage{
					{Role: RoleUser, Content: "hello"},
				},
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err.Error() != tc.wantMsg {
				t.Fatalf("err.Error() = %q, want fixed string %q", err.Error(), tc.wantMsg)
			}
			if strings.Contains(err.Error(), rawLeakToken) {
				t.Fatalf("err.Error() leaked raw provider body: %q", err.Error())
			}
		})
	}
}

func TestOpenAICompatiblePreservesCallerCancellationAndModelTimeoutMS(t *testing.T) {
	t.Setenv("APP_ENV", "testing")

	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"late"}}]}`))
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(slowSrv.Close)

	drv := NewOpenAICompatibleDriver(
		slowSrv.Client(),
		WithDestinationOptions(WithTestServerURL(slowSrv.URL)),
	)

	// 1. Model timeout_ms triggers sanitized ErrProviderTimeout (and matches DeadlineExceeded).
	timeoutMS := 25
	_, err := drv.ChatCompletion(context.Background(), ChatRequest{
		BaseURL:   slowSrv.URL + "/v1",
		Model:     "gpt-4o-mini",
		TimeoutMS: &timeoutMS,
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "slow"},
		},
	})
	if !errors.Is(err, ErrProviderTimeout) {
		t.Fatalf("timeout_ms err = %v, want ErrProviderTimeout", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout_ms err = %v, want errors.Is(DeadlineExceeded)", err)
	}
	if err.Error() != "llm provider request timed out" {
		t.Fatalf("timeout_ms err.Error() = %q, want fixed string", err.Error())
	}

	// 2. Caller cancellation is preserved as context.Canceled even when timeout_ms is larger.
	callerCtx, cancel := context.WithCancel(context.Background())
	longTimeoutMS := 5000
	time.AfterFunc(20*time.Millisecond, cancel)

	_, err = drv.ChatCompletion(callerCtx, ChatRequest{
		BaseURL:   slowSrv.URL + "/v1",
		Model:     "gpt-4o-mini",
		TimeoutMS: &longTimeoutMS,
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "cancel me"},
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancel err = %v, want context.Canceled", err)
	}
	if errors.Is(err, ErrProviderTimeout) {
		t.Fatalf("caller cancel err = %v, must not be misclassified as ErrProviderTimeout", err)
	}
}

func TestOpenAICompatibleEnforcesSSRFOnRedirectsAndMediaURLs(t *testing.T) {
	t.Setenv("APP_ENV", "testing")

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
	}))
	t.Cleanup(redirectSrv.Close)

	drv := NewOpenAICompatibleDriver(
		redirectSrv.Client(),
		WithDestinationOptions(WithTestServerURL(redirectSrv.URL)),
	)

	_, err := drv.ChatCompletion(context.Background(), ChatRequest{
		BaseURL: redirectSrv.URL + "/v1",
		Model:   "gpt-4o-mini",
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "redirect"},
		},
	})
	if !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("redirect to metadata IP err = %v, want ErrDisallowedDestination", err)
	}

	// Vision media URL must also respect SSRF policy.
	_, err = drv.ChatCompletion(context.Background(), ChatRequest{
		BaseURL: redirectSrv.URL + "/v1",
		Model:   "gpt-4o",
		Messages: []ChatMessage{
			{
				Role:    RoleUser,
				Content: "look",
				Media: []MediaInput{
					{MimeType: "image/png", URL: "http://169.254.169.254/latest/meta-data"},
				},
			},
		},
	})
	if !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("unsafe media URL err = %v, want ErrDisallowedDestination", err)
	}

	// Production Laravel context blocks test-only override even if process APP_ENV=testing.
	prodApp := laraveltest.New(t, laravel.Options{}, laraveltest.Env(map[string]string{
		"APP_ENV":              string(config.Production),
		"DATABASE_URL":         "",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"SESSION_DRIVER":       "memory",
		"QUEUE_CONNECTION":     "sync",
		"MAIL_MAILER":          "log",
	}))
	if _, err := drv.ChatCompletion(prodApp.Context(), ChatRequest{
		BaseURL: redirectSrv.URL + "/v1",
		Model:   "gpt-4o-mini",
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "prod"},
		},
	}); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("production context with test override err = %v, want ErrDisallowedDestination", err)
	}
}

func TestOpenAICompatibleBoundsTimeoutMS(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	ctx := context.Background()

	invalidCases := []struct {
		name      string
		timeoutMS int
	}{
		{name: "zero", timeoutMS: 0},
		{name: "negative", timeoutMS: -1},
		{name: "above_max_600001", timeoutMS: 600_001},
		{name: "duration_overflow", timeoutMS: 4611686018427387903},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			var hit atomic.Bool
			drv := NewOpenAICompatibleDriver(&http.Client{
				Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					hit.Store(true)
					return nil, errors.New("should not execute")
				}),
			})

			timeoutMS := tc.timeoutMS
			_, err := drv.ChatCompletion(ctx, ChatRequest{
				BaseURL:   "https://api.openai.com/v1",
				Model:     "gpt-4o-mini",
				TimeoutMS: &timeoutMS,
				Messages: []ChatMessage{
					{Role: RoleUser, Content: "ping"},
				},
			})
			if !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("timeout_ms=%d err = %v, want ErrInvalidRequest", tc.timeoutMS, err)
			}
			if errors.Is(err, ErrProviderTimeout) || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("timeout_ms=%d err = %v, must not be treated as timeout", tc.timeoutMS, err)
			}
			if strings.Contains(err.Error(), "4611686018427387903") || strings.Contains(err.Error(), "600001") {
				t.Fatalf("timeout_ms=%d err = %q leaked raw input value", tc.timeoutMS, err.Error())
			}
			if hit.Load() {
				t.Fatalf("timeout_ms=%d dispatched outbound HTTP request", tc.timeoutMS)
			}
		})
	}

	t.Run("exact_max_600000_allowed", func(t *testing.T) {
		var gotDeadline bool
		var deadlineInFuture bool
		drv := NewOpenAICompatibleDriver(&http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				var deadline time.Time
				deadline, gotDeadline = r.Context().Deadline()
				deadlineInFuture = deadline.After(time.Now())
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body: io.NopCloser(strings.NewReader(`{
						"choices": [{"finish_reason": "stop", "message": {"content": "ok"}}]
					}`)),
				}, nil
			}),
		})

		timeoutMS := 600_000
		resp, err := drv.ChatCompletion(ctx, ChatRequest{
			BaseURL:   "https://api.openai.com/v1",
			Model:     "gpt-4o-mini",
			TimeoutMS: &timeoutMS,
			Messages: []ChatMessage{
				{Role: RoleUser, Content: "ping"},
			},
		})
		if err != nil {
			t.Fatalf("timeout_ms=%d unexpected err = %v", timeoutMS, err)
		}
		if resp.Content != "ok" {
			t.Fatalf("resp.Content = %q, want ok", resp.Content)
		}
		if !gotDeadline || !deadlineInFuture {
			t.Fatalf("gotDeadline=%t deadlineInFuture=%t, want true/true", gotDeadline, deadlineInFuture)
		}
	})
}

func TestOpenAICompatibleResponseFormatJSONSchemaRoundTrip(t *testing.T) {
	t.Setenv("APP_ENV", "testing")

	var decodedBody struct {
		ResponseFormat struct {
			Type       string `json:"type"`
			JSONSchema struct {
				Name   string         `json:"name"`
				Strict bool           `json:"strict"`
				Schema map[string]any `json:"schema"`
			} `json:"json_schema"`
		} `json:"response_format"`
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body error: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := json.Unmarshal(raw, &decodedBody); err != nil {
			t.Errorf("unmarshal request body error: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{
				"finish_reason": "stop",
				"message": {"role": "assistant", "content": "{\"verdict\":\"APPROVE\",\"reason\":\"ok\"}"}
			}],
			"usage": {"prompt_tokens": 12, "completion_tokens": 8, "total_tokens": 20}
		}`))
	}))
	t.Cleanup(srv.Close)

	submittedSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"verdict": map[string]any{
				"type": "string",
				"enum": []any{"APPROVE", "RETRY", "CLARIFY", "HANDOFF_HUMAN"},
			},
			"reason": map[string]any{"type": "string"},
		},
		"required":             []any{"verdict", "reason"},
		"additionalProperties": false,
	}

	drv := NewOpenAICompatibleDriver(
		srv.Client(),
		WithDestinationOptions(WithTestServerURL(srv.URL)),
	)

	resp, err := drv.ChatCompletion(context.Background(), ChatRequest{
		BaseURL: srv.URL + "/v1",
		APIKey:  "sk-schema-test",
		Model:   "openai/gpt-4o-mini",
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "Evaluate draft."},
		},
		ResponseFormat: &ResponseFormat{
			Type: ResponseFormatJSONSchema,
			JSONSchema: map[string]any{
				"name":   "jev_verdict",
				"strict": true,
				"schema": submittedSchema,
			},
		},
	})
	if err != nil {
		t.Fatalf("ChatCompletion error = %v", err)
	}
	if resp.Content != `{"verdict":"APPROVE","reason":"ok"}` {
		t.Fatalf("resp.Content = %q", resp.Content)
	}

	if decodedBody.ResponseFormat.Type != ResponseFormatJSONSchema {
		t.Fatalf("response_format.type = %q, want %q", decodedBody.ResponseFormat.Type, ResponseFormatJSONSchema)
	}
	if decodedBody.ResponseFormat.JSONSchema.Name != "jev_verdict" {
		t.Fatalf("response_format.json_schema.name = %q, want jev_verdict", decodedBody.ResponseFormat.JSONSchema.Name)
	}
	if !decodedBody.ResponseFormat.JSONSchema.Strict {
		t.Fatal("response_format.json_schema.strict = false, want true")
	}
	if !reflect.DeepEqual(decodedBody.ResponseFormat.JSONSchema.Schema, submittedSchema) {
		t.Fatalf("response_format.json_schema.schema = %#v, want %#v", decodedBody.ResponseFormat.JSONSchema.Schema, submittedSchema)
	}
}
