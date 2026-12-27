package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	maxOpenAIResponseBodyBytes int64 = 2 << 20
	maxOpenAIErrorDrainBytes   int64 = 64 << 10
	maxTimeoutMS                     = 600_000
)

var (
	// ErrInvalidRequest reports invalid ChatRequest inputs before any outbound request.
	ErrInvalidRequest error = classifiedError{
		message:    "llm invalid chat request",
		statusCode: http.StatusUnprocessableEntity,
		permanent:  true,
	}

	// ErrProviderTimeout reports a caller deadline, model timeout_ms, or network timeout.
	ErrProviderTimeout error = providerTimeoutError{}

	// ErrProviderAuth reports upstream 401/403 authentication or authorization failures.
	ErrProviderAuth error = classifiedError{
		message:    "llm provider authentication failed",
		statusCode: http.StatusBadGateway,
		permanent:  true,
	}

	// ErrProviderRateLimited reports upstream HTTP 429 rate-limit responses.
	ErrProviderRateLimited error = classifiedError{
		message:    "llm provider rate limit exceeded",
		statusCode: http.StatusTooManyRequests,
		permanent:  false,
	}

	// ErrProviderUpstream reports upstream HTTP 5xx responses.
	ErrProviderUpstream error = classifiedError{
		message:    "llm provider upstream error",
		statusCode: http.StatusBadGateway,
		permanent:  false,
	}

	// ErrProviderRejected reports other non-2xx upstream rejections (e.g., 400, 404, 422).
	ErrProviderRejected error = classifiedError{
		message:    "llm provider rejected request",
		statusCode: http.StatusBadGateway,
		permanent:  true,
	}

	// ErrProviderInvalidJSON reports malformed or unexpected JSON payloads from the provider.
	ErrProviderInvalidJSON error = classifiedError{
		message:    "llm provider returned invalid JSON",
		statusCode: http.StatusBadGateway,
		permanent:  false,
	}

	// ErrProviderInvalidResponse reports structurally valid JSON missing required completion data.
	ErrProviderInvalidResponse error = classifiedError{
		message:    "llm provider returned invalid response",
		statusCode: http.StatusBadGateway,
		permanent:  false,
	}

	// ErrProviderResponseTooLarge reports provider responses exceeding the 2 MiB read cap.
	ErrProviderResponseTooLarge error = classifiedError{
		message:    "llm provider response exceeded size limit",
		statusCode: http.StatusBadGateway,
		permanent:  false,
	}

	// ErrProviderTransport reports non-timeout, non-SSRF network or transport failures.
	ErrProviderTransport error = classifiedError{
		message:    "llm provider request failed",
		statusCode: http.StatusBadGateway,
		permanent:  false,
	}
)

type classifiedError struct {
	message    string
	statusCode int
	permanent  bool
}

func (e classifiedError) Error() string   { return e.message }
func (e classifiedError) StatusCode() int { return e.statusCode }
func (e classifiedError) Permanent() bool { return e.permanent }

type providerTimeoutError struct{}

func (providerTimeoutError) Error() string   { return "llm provider request timed out" }
func (providerTimeoutError) StatusCode() int { return http.StatusGatewayTimeout }
func (providerTimeoutError) Permanent() bool { return false }
func (providerTimeoutError) Is(target error) bool {
	return target == context.DeadlineExceeded
}

// OpenAICompatibleOption configures an OpenAICompatibleDriver instance.
type OpenAICompatibleOption func(*OpenAICompatibleDriver)

// WithDestinationOptions appends anti-SSRF DestinationOption values (such as
// WithTestServerURL in non-production tests) to the driver.
func WithDestinationOptions(opts ...DestinationOption) OpenAICompatibleOption {
	return func(d *OpenAICompatibleDriver) {
		for _, opt := range opts {
			if opt != nil {
				d.destOpts = append(d.destOpts, opt)
			}
		}
	}
}

// OpenAICompatibleDriver implements LLMDriver against OpenAI-compatible
// /chat/completions endpoints (OpenRouter, OpenAI, DeepSeek, Groq, vLLM,
// Ollama) with SSRF safeguards and sanitized error classification.
type OpenAICompatibleDriver struct {
	httpClient *http.Client
	destOpts   []DestinationOption
}

// NewOpenAICompatibleDriver constructs an OpenAICompatibleDriver using an
// optional injectable *http.Client and destination policy options.
func NewOpenAICompatibleDriver(client *http.Client, opts ...OpenAICompatibleOption) *OpenAICompatibleDriver {
	d := &OpenAICompatibleDriver{
		httpClient: client,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(d)
		}
	}

	return d
}

// Driver returns models.AIProviderDriverOpenAICompatible.
func (d *OpenAICompatibleDriver) Driver() string {
	return DriverOpenAICompatible
}

// ChatCompletion executes an OpenAI-compatible chat completion request subject
// to production URL/SSRF validation, header sanitization, 2 MiB response caps,
// and sanitized error classification.
func (d *OpenAICompatibleDriver) ChatCompletion(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if d == nil {
		return ChatResponse{}, errors.New("llm: driver is nil")
	}
	if ctx == nil {
		return ChatResponse{}, errors.New("llm: context is required")
	}
	if err := ctx.Err(); err != nil {
		return ChatResponse{}, classifyContextError(err)
	}

	policy, err := d.destinationPolicy(ctx)
	if err != nil {
		return ChatResponse{}, err
	}

	baseURL, err := policy.ValidateBaseURL(ctx, req.BaseURL)
	if err != nil {
		return ChatResponse{}, err
	}

	endpointURL := buildChatCompletionsURL(baseURL)
	if _, err := policy.ValidateDestinationURL(ctx, endpointURL); err != nil {
		return ChatResponse{}, err
	}

	payloadBytes, modelSlug, err := buildOpenAIChatPayload(ctx, policy, req)
	if err != nil {
		return ChatResponse{}, err
	}

	reqCtx := ctx
	var cancel context.CancelFunc
	safeClient := policy.HTTPClient(ctx)
	if req.TimeoutMS != nil {
		if *req.TimeoutMS <= 0 {
			return ChatResponse{}, invalidRequestErr("timeout_ms must be positive")
		}
		if *req.TimeoutMS > maxTimeoutMS {
			return ChatResponse{}, invalidRequestErr("timeout_ms exceeds maximum")
		}
		timeout := time.Duration(*req.TimeoutMS) * time.Millisecond
		reqCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
		safeClient.Timeout = timeout
	}

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpointURL, bytes.NewReader(payloadBytes))
	if err != nil {
		return ChatResponse{}, invalidRequestErr("failed to build outbound request")
	}

	if err := applyRequestHeaders(httpReq, req); err != nil {
		return ChatResponse{}, err
	}

	startedAt := time.Now()
	resp, err := safeClient.Do(httpReq)
	if err != nil {
		return ChatResponse{}, classifyTransportError(ctx, reqCtx, err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxOpenAIErrorDrainBytes))
		return ChatResponse{}, classifyHTTPStatus(resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOpenAIResponseBodyBytes+1))
	if err != nil {
		return ChatResponse{}, classifyTransportError(ctx, reqCtx, err)
	}
	if int64(len(body)) > maxOpenAIResponseBodyBytes {
		return ChatResponse{}, ErrProviderResponseTooLarge
	}

	latencyMS := int(max(0, time.Since(startedAt).Milliseconds()))
	return parseOpenAIChatResponse(body, modelSlug, latencyMS)
}

func (d *OpenAICompatibleDriver) destinationPolicy(ctx context.Context) (*DestinationPolicy, error) {
	opts := make([]DestinationOption, 0, len(d.destOpts)+1)
	if d.httpClient != nil {
		opts = append(opts, WithBaseHTTPClient(d.httpClient))
	}
	opts = append(opts, d.destOpts...)

	return NewDestinationPolicy(ctx, opts...)
}

func buildChatCompletionsURL(baseURL *url.URL) string {
	u := *baseURL
	trimmedPath := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(trimmedPath, "/chat/completions") {
		trimmedPath += "/chat/completions"
	}
	u.Path = trimmedPath
	u.RawPath = ""

	return u.String()
}

type openAIChatRequestPayload struct {
	Model          string              `json:"model"`
	Messages       []openAIChatMessage `json:"messages"`
	Temperature    *float64            `json:"temperature,omitempty"`
	MaxTokens      *int                `json:"max_tokens,omitempty"`
	ResponseFormat *ResponseFormat     `json:"response_format,omitempty"`
}

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

func buildOpenAIChatPayload(ctx context.Context, policy *DestinationPolicy, req ChatRequest) ([]byte, string, error) {
	modelSlug := strings.TrimSpace(req.Model)
	if modelSlug == "" {
		return nil, "", invalidRequestErr("model is required")
	}

	if req.Temperature != nil && (math.IsNaN(*req.Temperature) || math.IsInf(*req.Temperature, 0)) {
		return nil, "", invalidRequestErr("temperature must be a finite number")
	}
	if req.MaxTokens != nil && *req.MaxTokens <= 0 {
		return nil, "", invalidRequestErr("max_tokens must be positive")
	}

	var responseFormat *ResponseFormat
	if req.ResponseFormat != nil {
		rfType := strings.TrimSpace(req.ResponseFormat.Type)
		switch rfType {
		case ResponseFormatText, ResponseFormatJSONObject:
			responseFormat = &ResponseFormat{Type: rfType}
		case ResponseFormatJSONSchema:
			if len(req.ResponseFormat.JSONSchema) == 0 {
				return nil, "", invalidRequestErr("json_schema is required for json_schema response_format")
			}
			responseFormat = &ResponseFormat{
				Type:       rfType,
				JSONSchema: req.ResponseFormat.JSONSchema,
			}
		default:
			return nil, "", invalidRequestErr("unsupported response_format type")
		}
	}

	messages := make([]openAIChatMessage, 0, len(req.Messages)+1)
	if strings.TrimSpace(req.SystemPrompt) != "" {
		messages = append(messages, openAIChatMessage{
			Role:    RoleSystem,
			Content: req.SystemPrompt,
		})
	}

	for _, msg := range req.Messages {
		role := strings.TrimSpace(msg.Role)
		switch role {
		case RoleSystem, RoleUser, RoleAssistant:
		default:
			return nil, "", invalidRequestErr("unsupported chat message role")
		}

		if len(msg.Media) == 0 {
			messages = append(messages, openAIChatMessage{
				Role:    role,
				Content: msg.Content,
			})
			continue
		}

		parts := make([]openAIContentPart, 0, len(msg.Media)+1)
		if msg.Content != "" {
			parts = append(parts, openAIContentPart{
				Type: "text",
				Text: msg.Content,
			})
		}

		for _, media := range msg.Media {
			mediaURL, err := resolveMediaURL(ctx, policy, media)
			if err != nil {
				return nil, "", err
			}
			parts = append(parts, openAIContentPart{
				Type: "image_url",
				ImageURL: &openAIImageURL{
					URL: mediaURL,
				},
			})
		}

		messages = append(messages, openAIChatMessage{
			Role:    role,
			Content: parts,
		})
	}

	if len(messages) == 0 {
		return nil, "", invalidRequestErr("at least one message is required")
	}

	payload := openAIChatRequestPayload{
		Model:          modelSlug,
		Messages:       messages,
		Temperature:    req.Temperature,
		MaxTokens:      req.MaxTokens,
		ResponseFormat: responseFormat,
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, "", invalidRequestErr("failed to encode chat request")
	}

	return raw, modelSlug, nil
}

func resolveMediaURL(ctx context.Context, policy *DestinationPolicy, media MediaInput) (string, error) {
	if len(media.Data) > 0 {
		mimeType := strings.TrimSpace(media.MimeType)
		if mimeType == "" {
			mimeType = http.DetectContentType(media.Data)
		}
		if hasHeaderUnsafeChars(mimeType) {
			return "", invalidRequestErr("invalid media mime_type")
		}

		return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(media.Data), nil
	}

	rawURL := strings.TrimSpace(media.URL)
	if rawURL == "" {
		return "", invalidRequestErr("media input requires data or url")
	}
	if strings.HasPrefix(strings.ToLower(rawURL), "data:") {
		if hasControlOrBackslash(rawURL) {
			return "", invalidRequestErr("invalid media data url")
		}
		return rawURL, nil
	}
	if _, err := policy.ValidateDestinationURL(ctx, rawURL); err != nil {
		return "", err
	}

	return rawURL, nil
}

func applyRequestHeaders(httpReq *http.Request, req ChatRequest) error {
	if len(req.ExtraHeaders) > 0 {
		keys := make([]string, 0, len(req.ExtraHeaders))
		for k := range req.ExtraHeaders {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, rawKey := range keys {
			trimmedKey := strings.TrimSpace(rawKey)
			if trimmedKey == "" {
				continue
			}
			if hasHeaderUnsafeChars(trimmedKey) || hasHeaderUnsafeChars(req.ExtraHeaders[rawKey]) {
				return invalidRequestErr("invalid extra header")
			}
			if isReservedRequestHeader(trimmedKey) {
				continue
			}
			httpReq.Header.Set(textproto.CanonicalMIMEHeaderKey(trimmedKey), req.ExtraHeaders[rawKey])
		}
	}

	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Content-Type", "application/json")
	if apiKey := strings.TrimSpace(req.APIKey); apiKey != "" {
		if hasHeaderUnsafeChars(apiKey) {
			return invalidRequestErr("invalid api key")
		}
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	} else {
		httpReq.Header.Del("Authorization")
	}

	return nil
}

func isReservedRequestHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "authorization", "content-type", "host", "content-length":
		return true
	default:
		return false
	}
}

func hasHeaderUnsafeChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\r' || c == '\n' || c == 0 {
			return true
		}
	}
	return false
}

type openAIChatResponsePayload struct {
	Model   string `json:"model"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage TokenUsage `json:"usage"`
	Error *struct {
		Code any `json:"code"`
	} `json:"error"`
}

type openAIResponseContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func parseOpenAIChatResponse(body []byte, fallbackModel string, latencyMS int) (ChatResponse, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ChatResponse{}, ErrProviderInvalidJSON
	}

	var payload openAIChatResponsePayload
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return ChatResponse{}, ErrProviderInvalidJSON
	}

	if len(payload.Choices) == 0 {
		if payload.Error != nil {
			if code, ok := extractNumericErrorCode(payload.Error.Code); ok && (code < 200 || code >= 300) {
				return ChatResponse{}, classifyHTTPStatus(code)
			}
		}
		return ChatResponse{}, ErrProviderInvalidResponse
	}

	content, err := decodeChoiceContent(payload.Choices[0].Message.Content)
	if err != nil {
		return ChatResponse{}, err
	}

	usage := payload.Usage
	if usage.TotalTokens == 0 && (usage.PromptTokens > 0 || usage.CompletionTokens > 0) {
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}

	model := strings.TrimSpace(payload.Model)
	if model == "" {
		model = fallbackModel
	}

	return ChatResponse{
		Content:      content,
		Model:        model,
		FinishReason: strings.TrimSpace(payload.Choices[0].FinishReason),
		Usage:        usage,
		LatencyMS:    latencyMS,
	}, nil
}

func decodeChoiceContent(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", ErrProviderInvalidResponse
	}

	switch trimmed[0] {
	case '"':
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return "", ErrProviderInvalidJSON
		}
		return text, nil
	case '[':
		var parts []openAIResponseContentPart
		if err := json.Unmarshal(trimmed, &parts); err != nil {
			return "", ErrProviderInvalidJSON
		}
		var b strings.Builder
		for _, part := range parts {
			if part.Type == "" || part.Type == "text" {
				b.WriteString(part.Text)
			}
		}
		return b.String(), nil
	default:
		return "", ErrProviderInvalidResponse
	}
}

func extractNumericErrorCode(code any) (int, bool) {
	switch v := code.(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	default:
		return 0, false
	}
}

func classifyHTTPStatus(statusCode int) error {
	switch {
	case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
		return ErrProviderAuth
	case statusCode == http.StatusTooManyRequests:
		return ErrProviderRateLimited
	case statusCode >= 500 && statusCode <= 599:
		return ErrProviderUpstream
	default:
		return ErrProviderRejected
	}
}

func classifyContextError(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrProviderTimeout
	}

	return err
}

func classifyTransportError(callerCtx, reqCtx context.Context, err error) error {
	if errors.Is(err, ErrDisallowedDestination) {
		return err
	}
	if callerErr := callerCtx.Err(); callerErr != nil {
		return classifyContextError(callerErr)
	}
	if reqErr := reqCtx.Err(); reqErr != nil {
		return classifyContextError(reqErr)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return ErrProviderTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ErrProviderTimeout
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}

	return ErrProviderTransport
}

func invalidRequestErr(detail string) error {
	return fmt.Errorf("llm: %s: %w", detail, ErrInvalidRequest)
}
