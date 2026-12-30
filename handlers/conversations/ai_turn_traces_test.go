package conversations

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
)

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }

func TestProjectAITurnTraceRowSanitizesAndProjectsExactFields(t *testing.T) {
	now := time.Date(2026, time.December, 29, 20, 0, 0, 0, time.UTC)

	var scannedChunks db.JSON[[]AITurnTraceChunkProp]
	rawChunkJSON := `[{
		"item_uuid": "00000000-0000-4000-8000-000000000011",
		"item_title": "untrusted raw json title should be ignored",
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
	expectedChunkKeys := []string{"item_uuid", "item_title", "collection_uuid", "chunk_index", "source", "score"}
	if len(chunkMap) != len(expectedChunkKeys) {
		t.Fatalf("chunk key count = %d, want %d; got %#v", len(chunkMap), len(expectedChunkKeys), chunkMap)
	}
	for _, key := range expectedChunkKeys {
		if _, ok := chunkMap[key]; !ok {
			t.Fatalf("chunk missing key %q", key)
		}
	}
	if chunkMap["item_title"] != "Snippet #4" {
		t.Fatalf("chunk item_title = %#v, want Snippet #4", chunkMap["item_title"])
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
	if len(prop.RetrievedChunks) != 1 || prop.RetrievedChunks[0].Score != 0 || prop.RetrievedChunks[0].Source != "always_include" || prop.RetrievedChunks[0].ItemTitle != "Snippet #1" {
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

func TestChunkTitleFallback(t *testing.T) {
	if got := chunkTitleFallback(-1); got != "Snippet" {
		t.Fatalf("chunkTitleFallback(-1) = %q, want Snippet", got)
	}
	if got := chunkTitleFallback(-42); got != "Snippet" {
		t.Fatalf("chunkTitleFallback(-42) = %q, want Snippet", got)
	}
	if got := chunkTitleFallback(0); got != "Snippet #1" {
		t.Fatalf("chunkTitleFallback(0) = %q, want Snippet #1", got)
	}
	if got := chunkTitleFallback(4); got != "Snippet #5" {
		t.Fatalf("chunkTitleFallback(4) = %q, want Snippet #5", got)
	}
}

func TestCollectAITurnTraceItemUUIDsDeduplicatesGuardsAndCaps(t *testing.T) {
	u1 := "00000000-0000-4000-8000-000000000001"
	u2 := "00000000-0000-4000-8000-000000000002"
	u3 := "00000000-0000-4000-8000-000000000003"

	traces := []AITurnTraceProp{
		{
			RetrievedChunks: []AITurnTraceChunkProp{
				{ItemUUID: ""},
				{ItemUUID: "not-a-uuid"},
				{ItemUUID: "tenants/1/knowledge/manual.pdf"},
				{ItemUUID: " " + strings.ToUpper(u1) + " "},
				{ItemUUID: u1},
				{ItemUUID: u2},
			},
		},
		{
			RetrievedChunks: []AITurnTraceChunkProp{
				{ItemUUID: u2},
				{ItemUUID: u3},
			},
		},
	}

	got := collectAITurnTraceItemUUIDs(traces, 2)
	if len(got) != 2 || got[0] != u1 || got[1] != u2 {
		t.Fatalf("collectAITurnTraceItemUUIDs(limit=2) = %#v, want [%q, %q]", got, u1, u2)
	}

	// Verify defensive global cap in production constant range (500..1000).
	if maxAITurnTraceItemLookupUUIDs < 500 || maxAITurnTraceItemLookupUUIDs > 1000 {
		t.Fatalf("maxAITurnTraceItemLookupUUIDs = %d, want in [500, 1000]", maxAITurnTraceItemLookupUUIDs)
	}

	manyTraces := make([]AITurnTraceProp, 0, 12)
	for traceIdx := 0; traceIdx < 12; traceIdx++ {
		chunks := make([]AITurnTraceChunkProp, 0, 50)
		for chunkIdx := 0; chunkIdx < 50; chunkIdx++ {
			id := traceIdx*50 + chunkIdx + 1
			chunks = append(chunks, AITurnTraceChunkProp{
				ItemUUID: fmt.Sprintf("00000000-0000-4000-8000-%012d", id),
			})
		}
		manyTraces = append(manyTraces, AITurnTraceProp{RetrievedChunks: chunks})
	}

	capped := collectAITurnTraceItemUUIDs(manyTraces, maxAITurnTraceItemLookupUUIDs)
	if len(capped) != maxAITurnTraceItemLookupUUIDs {
		t.Fatalf("capped len = %d, want %d", len(capped), maxAITurnTraceItemLookupUUIDs)
	}
}

func TestApplyAITurnTraceItemTitlesAndRuneSanitization(t *testing.T) {
	u1 := "00000000-0000-4000-8000-000000000011"
	uMissing := "00000000-0000-4000-8000-000000000099"

	traces := []AITurnTraceProp{
		{
			RetrievedChunks: []AITurnTraceChunkProp{
				{ItemUUID: strings.ToUpper(u1), ChunkIndex: 0},
				{ItemUUID: uMissing, ChunkIndex: 2},
				{ItemUUID: "malformed-item-uuid", ChunkIndex: -1},
			},
		},
	}

	applyAITurnTraceItemTitles(traces, map[string]string{
		u1: "Política de Devoluciones",
	})

	chunks := traces[0].RetrievedChunks
	if chunks[0].ItemTitle != "Política de Devoluciones" {
		t.Fatalf("chunks[0].ItemTitle = %q, want Política de Devoluciones", chunks[0].ItemTitle)
	}
	if chunks[1].ItemTitle != "Snippet #3" {
		t.Fatalf("chunks[1].ItemTitle = %q, want Snippet #3", chunks[1].ItemTitle)
	}
	if chunks[2].ItemTitle != "Snippet" {
		t.Fatalf("chunks[2].ItemTitle = %q, want Snippet", chunks[2].ItemTitle)
	}

	longTitle := strings.Repeat("á", 175)
	sanitized := sanitizeTraceText(&longTitle, maxAITurnTraceItemTitleRunes)
	if sanitized == nil {
		t.Fatal("expected non-nil sanitized title")
	}
	if utf8.RuneCountInString(*sanitized) != 160 || !strings.HasSuffix(*sanitized, "...") {
		t.Fatalf("sanitized title rune count = %d (%q), want 160 ending in ...", utf8.RuneCountInString(*sanitized), *sanitized)
	}
}
