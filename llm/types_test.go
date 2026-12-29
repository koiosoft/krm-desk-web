package llm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestEmbedRequestJSONExcludesSecretsAndPreservesPublicFields(t *testing.T) {
	timeoutMS := 8000
	req := EmbedRequest{
		BaseURL: "https://openrouter.ai/api/v1",
		APIKey:  "sk-or-embed-secret-token",
		ExtraHeaders: map[string]string{
			"X-Embed-Secret": "embed-header-secret",
		},
		Model:              "openai/text-embedding-3-small",
		Inputs:             []string{"customer inquiry text"},
		ExpectedDimensions: 1536,
		TimeoutMS:          &timeoutMS,
	}

	rawJSON, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("json.Marshal(EmbedRequest) error = %v", err)
	}

	jsonStr := string(rawJSON)
	for _, secret := range []string{
		"sk-or-embed-secret-token",
		"embed-header-secret",
		"X-Embed-Secret",
		"api_key",
		"extra_headers",
		"APIKey",
		"ExtraHeaders",
	} {
		if strings.Contains(jsonStr, secret) {
			t.Fatalf("json output leaked %q: %s", secret, jsonStr)
		}
	}

	var decoded map[string]any
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(EmbedRequest) error = %v", err)
	}
	for _, key := range []string{"base_url", "model", "inputs", "expected_dimensions", "timeout_ms"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("json output missing %q: %s", key, jsonStr)
		}
	}
}

func TestEmbedRequestFmtAndSlogRedactSecretsAndInputs(t *testing.T) {
	timeoutMS := 5000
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

	var textBuf, jsonBuf bytes.Buffer
	slog.New(slog.NewTextHandler(&textBuf, nil)).Info("embed", "req", req, "req_ptr", &req)
	slog.New(slog.NewJSONHandler(&jsonBuf, nil)).Info("embed", "req", req, "req_ptr", &req)

	formatted := fmt.Sprintf("%v | %+v | %#v | %s", req, req, req, req)

	for name, out := range map[string]string{
		"slog text": textBuf.String(),
		"slog json": jsonBuf.String(),
		"fmt":       formatted,
	} {
		for _, secret := range []string{
			"sk-or-embed-secret-token",
			"embed-header-secret",
			"X-Embed-Secret",
			"sensitive customer query text",
		} {
			if strings.Contains(out, secret) {
				t.Fatalf("%s leaked %q: %s", name, secret, out)
			}
		}
		for _, safeAttr := range []string{
			"https://openrouter.ai/api/v1",
			"openai/text-embedding-3-small",
		} {
			if !strings.Contains(out, safeAttr) {
				t.Fatalf("%s missing expected safe field %q: %s", name, safeAttr, out)
			}
		}
	}

	if !strings.Contains(jsonBuf.String(), `"has_api_key":true`) ||
		!strings.Contains(jsonBuf.String(), `"extra_header_count":1`) ||
		!strings.Contains(jsonBuf.String(), `"input_count":1`) {
		t.Fatalf("slog json missing redacted metadata counters: %s", jsonBuf.String())
	}

	if !(EmbedRequest{APIKey: "  sk-key  "}).HasAPIKey() {
		t.Fatal("HasAPIKey() = false for non-empty APIKey")
	}
	if (EmbedRequest{APIKey: "   \t\n "}).HasAPIKey() {
		t.Fatal("HasAPIKey() = true for whitespace-only APIKey")
	}
}
