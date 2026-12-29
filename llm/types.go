package llm

import (
	"fmt"
	"log/slog"
	"strings"
)

const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"

	ResponseFormatText       = "text"
	ResponseFormatJSONObject = "json_object"
	ResponseFormatJSONSchema = "json_schema"
)

// MediaInput carries an inbound image or media payload attached to a chat
// message for multimodal completion calls.
type MediaInput struct {
	MimeType string `json:"mime_type"`
	Filename string `json:"filename,omitempty"`
	URL      string `json:"url,omitempty"`
	Data     []byte `json:"-"`
}

// LogValue redacts raw binary media payloads from slog output.
func (m MediaInput) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("mime_type", m.MimeType),
		slog.String("filename", m.Filename),
		slog.Bool("has_url", strings.TrimSpace(m.URL) != ""),
		slog.Int("byte_len", len(m.Data)),
	)
}

// Format prevents fmt formatting verbs from dumping binary media bytes.
func (m MediaInput) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"MediaInput{mime_type:%q, filename:%q, has_url:%t, byte_len:%d}",
		m.MimeType,
		m.Filename,
		strings.TrimSpace(m.URL) != "",
		len(m.Data),
	)
}

// ChatMessage represents a single turn in the conversation history passed to an
// LLMDriver.
type ChatMessage struct {
	Role    string       `json:"role"`
	Content string       `json:"content"`
	Media   []MediaInput `json:"media,omitempty"`
}

// ResponseFormat constrains the output format requested from the model (for
// example, strict JSON output for the JEV supervisor pass).
type ResponseFormat struct {
	Type       string         `json:"type"`
	JSONSchema map[string]any `json:"json_schema,omitempty"`
}

// ChatRequest carries provider endpoint/auth configuration, system prompt,
// conversation history, media inputs, and model settings for ChatCompletion.
type ChatRequest struct {
	BaseURL        string            `json:"base_url"`
	APIKey         string            `json:"-"`
	ExtraHeaders   map[string]string `json:"-"`
	Model          string            `json:"model"`
	SystemPrompt   string            `json:"system_prompt"`
	Messages       []ChatMessage     `json:"messages"`
	Temperature    *float64          `json:"temperature,omitempty"`
	MaxTokens      *int              `json:"max_tokens,omitempty"`
	TimeoutMS      *int              `json:"timeout_ms,omitempty"`
	ResponseFormat *ResponseFormat   `json:"response_format,omitempty"`
}

// HasAPIKey reports whether a non-empty API key is set on the request.
func (r ChatRequest) HasAPIKey() bool {
	return strings.TrimSpace(r.APIKey) != ""
}

// LogValue redacts APIKey, ExtraHeaders, and message content from slog output.
func (r ChatRequest) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("base_url", r.BaseURL),
		slog.String("model", r.Model),
		slog.Bool("has_api_key", r.HasAPIKey()),
		slog.Int("extra_header_count", len(r.ExtraHeaders)),
		slog.Int("message_count", len(r.Messages)),
		slog.Bool("has_system_prompt", strings.TrimSpace(r.SystemPrompt) != ""),
	)
}

// Format prevents fmt formatting verbs from leaking APIKey or ExtraHeaders.
func (r ChatRequest) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"ChatRequest{base_url:%q, model:%q, has_api_key:%t, extra_header_count:%d, message_count:%d}",
		r.BaseURL,
		r.Model,
		r.HasAPIKey(),
		len(r.ExtraHeaders),
		len(r.Messages),
	)
}

// TokenUsage records prompt, completion, and total token counts returned by an
// LLM provider.
type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ChatResponse carries generated content, model metadata, latency, and token
// usage returned by LLMDriver.ChatCompletion.
type ChatResponse struct {
	Content      string     `json:"content"`
	Model        string     `json:"model,omitempty"`
	FinishReason string     `json:"finish_reason,omitempty"`
	Usage        TokenUsage `json:"usage"`
	LatencyMS    int        `json:"latency_ms,omitempty"`
}

// EmbedRequest carries provider endpoint/auth configuration, model identifier,
// input texts, and optional dimension/timeout settings for Embed.
type EmbedRequest struct {
	BaseURL            string            `json:"base_url"`
	APIKey             string            `json:"-"`
	ExtraHeaders       map[string]string `json:"-"`
	Model              string            `json:"model"`
	Inputs             []string          `json:"inputs"`
	ExpectedDimensions int               `json:"expected_dimensions,omitempty"`
	TimeoutMS          *int              `json:"timeout_ms,omitempty"`
}

// HasAPIKey reports whether a non-empty API key is set on the request.
func (r EmbedRequest) HasAPIKey() bool {
	return strings.TrimSpace(r.APIKey) != ""
}

// LogValue redacts APIKey, ExtraHeaders, and input texts from slog output.
func (r EmbedRequest) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("base_url", r.BaseURL),
		slog.String("model", r.Model),
		slog.Bool("has_api_key", r.HasAPIKey()),
		slog.Int("extra_header_count", len(r.ExtraHeaders)),
		slog.Int("input_count", len(r.Inputs)),
		slog.Int("expected_dimensions", r.ExpectedDimensions),
	)
}

// Format prevents fmt formatting verbs from leaking APIKey or ExtraHeaders.
func (r EmbedRequest) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"EmbedRequest{base_url:%q, model:%q, has_api_key:%t, extra_header_count:%d, input_count:%d}",
		r.BaseURL,
		r.Model,
		r.HasAPIKey(),
		len(r.ExtraHeaders),
		len(r.Inputs),
	)
}

// EmbedResponse carries generated embedding vectors, token usage, latency, and
// provider-reported model metadata returned by LLMDriver.Embed.
type EmbedResponse struct {
	Vectors   [][]float32 `json:"vectors"`
	Usage     TokenUsage  `json:"usage"`
	LatencyMS int         `json:"latency_ms"`
	RawModel  string      `json:"raw_model"`
}
