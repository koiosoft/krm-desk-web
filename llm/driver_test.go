package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync"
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

func TestDefaultDriverContextAndNotConfiguredGuard(t *testing.T) {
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
