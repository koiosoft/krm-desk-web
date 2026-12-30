package conversations

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
)

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }

func TestProjectAITurnTraceRowSanitizesAndProjectsExactFields(t *testing.T) {
	now := time.Date(2026, time.December, 29, 20, 0, 0, 0, time.UTC)

	var scannedChunks db.JSON[[]AITurnTraceChunkProp]
	rawChunkJSON := `[{
		"item_uuid": "00000000-0000-4000-8000-000000000011",
		"collection_uuid": "00000000-0000-4000-8000-000000000022",
		"chunk_index": 3,
		"source": "tenants/1/knowledge/42/secret.pdf Authorization: Bearer sk-or-v1-chunksecret12345 /var/data/private.txt [0.11, -0.22, 0.33, 0.44]",
		"score": 0.9125,
		"item_id": 9001,
		"collection_id": 9002,
		"embedding": [0.123, 0.456, 0.789],
		"vector": [0.999, 0.888],
		"storage_path": "/srv/krm/uploads/secret.pdf",
		"api_key": "sk-proj-forbiddenchunkkey",
		"last_error": "raw stack trace /app/jobs/index.go:42",
		"content": "secret raw chunk content"
	}]`
	if err := scannedChunks.Scan(rawChunkJSON); err != nil {
		t.Fatalf("scan dirty retrieved_chunks JSON: %v", err)
	}

	row := aiTurnTraceRow{
		UUID:                "00000000-0000-4000-8000-000000000101",
		TriggerMessageUUID:  strPtr("00000000-0000-4000-8000-000000000201"),
		ResponseMessageUUID: strPtr("00000000-0000-4000-8000-000000000202"),
		AgentName:           strPtr("Sofía\n"),
		Outcome:             "handoff_human",
		JEVVerdict:          strPtr("handoff_human"),
		Reason: strPtr("Escalated: tenant_id=77 agent_id=88 https://user:topsecret@api.example.com/v1 " +
			"Authorization: Bearer sk-or-v1-reasonsecret999 /app/services/secret.go " +
			`C:\secrets\key.pem {"error":{"message":"upstream raw"}}`),
		RetrievalMode:   strPtr("hybrid"),
		RetrievedChunks: &scannedChunks,
		RetryCount:      1,
		TotalTokens:     intPtr(420),
		TotalLatencyMS:  intPtr(815),
		CreatedAt:       now,
	}

	prop := projectAITurnTraceRow(row)
	raw, err := json.Marshal(prop)
	if err != nil {
		t.Fatalf("marshal AITurnTraceProp: %v", err)
	}
	body := string(raw)

	for _, leaked := range []string{
		"9001",
		"9002",
		"0.123",
		"0.999",
		"sk-proj-forbiddenchunkkey",
		"secret raw chunk content",
		"/srv/krm/uploads/secret.pdf",
		"sk-or-v1-chunksecret12345",
		"/var/data/private.txt",
		"tenants/1/knowledge/42/secret.pdf",
		"0.11, -0.22, 0.33, 0.44",
		"tenant_id=77",
		"agent_id=88",
		"user:topsecret",
		"sk-or-v1-reasonsecret999",
		"/app/services/secret.go",
		`C:\secrets\key.pem`,
		"upstream raw",
		"/app/jobs/index.go:42",
	} {
		if strings.Contains(body, leaked) {
			t.Fatalf("serialized AITurnTraceProp leaked %q in %s", leaked, body)
		}
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal AITurnTraceProp: %v", err)
	}

	expectedTopKeys := []string{
		"uuid",
		"trigger_message_uuid",
		"response_message_uuid",
		"agent_name",
		"outcome",
		"jev_verdict",
		"reason",
		"retrieval_mode",
		"retrieved_chunks",
		"retry_count",
		"total_tokens",
		"total_latency_ms",
		"created_at",
	}
	if len(decoded) != len(expectedTopKeys) {
		t.Fatalf("AITurnTraceProp key count = %d, want %d; got %#v", len(decoded), len(expectedTopKeys), decoded)
	}
	for _, key := range expectedTopKeys {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("AITurnTraceProp missing key %q", key)
		}
	}
	if decoded["agent_name"] != "Sofía" {
		t.Fatalf("agent_name = %#v, want Sofía", decoded["agent_name"])
	}

	chunks, ok := decoded["retrieved_chunks"].([]any)
	if !ok || len(chunks) != 1 {
		t.Fatalf("retrieved_chunks = %#v, want 1 chunk", decoded["retrieved_chunks"])
	}
	chunkMap := chunks[0].(map[string]any)
	expectedChunkKeys := []string{"item_uuid", "collection_uuid", "chunk_index", "source", "score"}
	if len(chunkMap) != len(expectedChunkKeys) {
		t.Fatalf("chunk key count = %d, want %d; got %#v", len(chunkMap), len(expectedChunkKeys), chunkMap)
	}
	for _, key := range expectedChunkKeys {
		if _, ok := chunkMap[key]; !ok {
			t.Fatalf("chunk missing key %q", key)
		}
	}
}

func TestProjectAITurnTraceRowHandlesNilAndNaN(t *testing.T) {
	row := aiTurnTraceRow{
		UUID: "00000000-0000-4000-8000-000000000102",
		RetrievedChunks: &db.JSON[[]AITurnTraceChunkProp]{
			V: []AITurnTraceChunkProp{
				{
					ItemUUID:       "00000000-0000-4000-8000-000000000031",
					CollectionUUID: "00000000-0000-4000-8000-000000000032",
					ChunkIndex:     0,
					Source:         "always_include",
					Score:          math.NaN(),
				},
			},
		},
	}

	prop := projectAITurnTraceRow(row)
	if len(prop.RetrievedChunks) != 1 || prop.RetrievedChunks[0].Score != 0 || prop.RetrievedChunks[0].Source != "always_include" {
		t.Fatalf("unexpected projected chunks: %+v", prop.RetrievedChunks)
	}

	emptyRow := aiTurnTraceRow{UUID: "00000000-0000-4000-8000-000000000103"}
	emptyProp := projectAITurnTraceRow(emptyRow)
	if emptyProp.RetrievedChunks == nil || len(emptyProp.RetrievedChunks) != 0 {
		t.Fatalf("expected non-nil empty slice for RetrievedChunks, got %#v", emptyProp.RetrievedChunks)
	}
}

func TestSanitizeTraceTextRedactsLongRawEmbeddingVectorBeforeTruncation(t *testing.T) {
	dims := make([]string, 0, 80)
	for i := 0; i < 80; i++ {
		dims = append(dims, "0.123456")
	}
	rawVector := "[" + strings.Join(dims, ", ") + "]"
	if len(rawVector) <= 500 {
		t.Fatalf("expected raw vector > 500 chars, got %d", len(rawVector))
	}

	input := "Retrieval failed for vector " + rawVector + " during similarity search"
	got := sanitizeTraceText(&input, maxAITurnTraceReasonRunes)
	if got == nil {
		t.Fatal("expected non-nil sanitized trace text")
	}
	if strings.Contains(*got, "0.123456") {
		t.Fatalf("sanitized trace text leaked raw embedding vector: %q", *got)
	}
	want := "Retrieval failed for vector [REDACTED] during similarity search"
	if *got != want {
		t.Fatalf("sanitizeTraceText() = %q, want %q", *got, want)
	}
}
