package services

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestChunkKnowledgeText_EmptyAndWhitespace(t *testing.T) {
	cases := []struct {
		name    string
		title   string
		content string
	}{
		{name: "both empty", title: "", content: ""},
		{name: "both whitespace", title: "  \t\n ", content: "\r\n  \t "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chunks := ChunkKnowledgeText(tc.title, tc.content)
			if len(chunks) != 0 {
				t.Fatalf("expected 0 chunks for empty input, got %d (%v)", len(chunks), chunks)
			}
		})
	}
}

func TestChunkKnowledgeText_ShortAndTitleOnly(t *testing.T) {
	t.Run("title only", func(t *testing.T) {
		chunks := ChunkKnowledgeText("  Política de envíos  ", "   ")
		if len(chunks) != 1 {
			t.Fatalf("expected 1 chunk, got %d", len(chunks))
		}
		if chunks[0] != "Política de envíos" {
			t.Fatalf("unexpected chunk: %q", chunks[0])
		}
	})

	t.Run("content only", func(t *testing.T) {
		chunks := ChunkKnowledgeText("", "  Soporte disponible de lunes a viernes.  ")
		if len(chunks) != 1 {
			t.Fatalf("expected 1 chunk, got %d", len(chunks))
		}
		if chunks[0] != "Soporte disponible de lunes a viernes." {
			t.Fatalf("unexpected chunk: %q", chunks[0])
		}
	})

	t.Run("short title and content normalized", func(t *testing.T) {
		chunks := ChunkKnowledgeText("Horarios\r\n", "Lunes a viernes\r\n9:00 a 18:00")
		if len(chunks) != 1 {
			t.Fatalf("expected 1 chunk, got %d", len(chunks))
		}
		want := "Horarios\n\nLunes a viernes\n9:00 a 18:00"
		if chunks[0] != want {
			t.Fatalf("got %q, want %q", chunks[0], want)
		}
	})
}

func TestChunkKnowledgeText_DeterministicSizeAndOverlap(t *testing.T) {
	paragraph := "Nuestros planes empresariales incluyen soporte prioritario, integración con WhatsApp Cloud API, panel multiagente y trazabilidad completa de conversaciones para equipos de atención al cliente. "
	var sb strings.Builder
	for i := range 22 {
		sb.WriteString(paragraph)
		if i%4 == 3 {
			sb.WriteString("\n\n")
		}
	}

	title := "Guía de Planes Empresariales"
	content := sb.String()

	first := ChunkKnowledgeText(title, content)
	second := ChunkKnowledgeText(title, content)

	if !slices.Equal(first, second) {
		t.Fatalf("expected deterministic output across calls")
	}
	if len(first) < 3 {
		t.Fatalf("expected at least 3 chunks, got %d", len(first))
	}

	for i, chunk := range first {
		if strings.TrimSpace(chunk) == "" {
			t.Fatalf("chunk %d is empty", i)
		}
		if !utf8.ValidString(chunk) {
			t.Fatalf("chunk %d is invalid UTF-8", i)
		}
		runeLen := utf8.RuneCountInString(chunk)
		if i < len(first)-1 {
			if runeLen < 900 || runeLen > 1200 {
				t.Fatalf("non-final chunk %d rune length = %d, want [900, 1200]", i, runeLen)
			}
		} else if runeLen == 0 || runeLen > 1200 {
			t.Fatalf("final chunk %d rune length = %d, want (0, 1200]", i, runeLen)
		}
	}

	for i := range len(first) - 1 {
		overlapRunes := longestSuffixPrefixRunes(first[i], first[i+1], 250)
		if overlapRunes < 120 || overlapRunes > 180 {
			t.Fatalf("overlap between chunk %d and %d = %d runes, want ~150 ([120, 180])", i, i+1, overlapRunes)
		}
	}
}

func TestChunkKnowledgeText_UnicodeRunes(t *testing.T) {
	var sb strings.Builder
	for i := range 55 {
		fmt.Fprintf(&sb, "Sección %02d: Información rápida sobre café, niño, ¿cómo estás? 🚀✅ 日本語テスト. ", i)
	}
	content := sb.String()

	chunks := ChunkKnowledgeText("Catálogo Ñandú 🌐", content)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks for long unicode text, got %d", len(chunks))
	}

	for i, chunk := range chunks {
		if !utf8.ValidString(chunk) {
			t.Fatalf("chunk %d contains invalid UTF-8", i)
		}
		if strings.TrimSpace(chunk) == "" {
			t.Fatalf("chunk %d is empty", i)
		}
		runeLen := utf8.RuneCountInString(chunk)
		if i < len(chunks)-1 && (runeLen < 900 || runeLen > 1200) {
			t.Fatalf("non-final unicode chunk %d rune length = %d, want [900, 1200]", i, runeLen)
		}
		if runeLen > 1200 {
			t.Fatalf("unicode chunk %d rune length = %d exceeds 1200", i, runeLen)
		}
	}

	for i := range len(chunks) - 1 {
		overlapRunes := longestSuffixPrefixRunes(chunks[i], chunks[i+1], 250)
		if overlapRunes < 120 || overlapRunes > 180 {
			t.Fatalf("unicode overlap between chunk %d and %d = %d runes, want ~150 ([120, 180])", i, i+1, overlapRunes)
		}
	}
}

func TestChunkKnowledgeText_ContinuousTextAndWhitespaceGaps(t *testing.T) {
	t.Run("continuous text without whitespace", func(t *testing.T) {
		alphabet := []rune("áéíóúñüαβγδεζηθλμ漢語日本語🚀✅")
		runes := make([]rune, 2600)
		for i := range runes {
			runes[i] = alphabet[(i*7+i/len(alphabet))%len(alphabet)]
		}
		continuous := string(runes)
		chunks := ChunkKnowledgeText("", continuous)
		if len(chunks) != 3 {
			t.Fatalf("expected 3 chunks, got %d", len(chunks))
		}
		if got := utf8.RuneCountInString(chunks[0]); got != 1200 {
			t.Fatalf("chunk 0 rune len = %d, want 1200", got)
		}
		if got := utf8.RuneCountInString(chunks[1]); got != 1200 {
			t.Fatalf("chunk 1 rune len = %d, want 1200", got)
		}
		if got := utf8.RuneCountInString(chunks[2]); got != 500 {
			t.Fatalf("chunk 2 rune len = %d, want 500", got)
		}
		if overlap := longestSuffixPrefixRunes(chunks[0], chunks[1], 250); overlap != 150 {
			t.Fatalf("continuous overlap = %d, want 150", overlap)
		}
	})

	t.Run("large internal whitespace gap", func(t *testing.T) {
		text := strings.Repeat("palabra ", 120) + strings.Repeat(" ", 1400) + strings.Repeat("cierre ", 60)
		chunks := ChunkKnowledgeText("Título", text)
		if len(chunks) < 2 {
			t.Fatalf("expected at least 2 chunks across large whitespace gap, got %d", len(chunks))
		}
		for i, chunk := range chunks {
			if strings.TrimSpace(chunk) == "" {
				t.Fatalf("chunk %d is empty", i)
			}
		}
	})
}

func TestComputeKnowledgeContentHash(t *testing.T) {
	base := ComputeKnowledgeContentHash("Horarios", "Lunes a viernes", "on_demand")
	again := ComputeKnowledgeContentHash("Horarios", "Lunes a viernes", "on_demand")

	if base != again {
		t.Fatalf("hash is not deterministic: %q != %q", base, again)
	}
	if len(base) != 64 {
		t.Fatalf("expected 64-char SHA-256 hex digest, got len=%d (%q)", len(base), base)
	}
	if base != strings.ToLower(base) {
		t.Fatalf("expected lowercase hex digest, got %q", base)
	}
	if _, err := hex.DecodeString(base); err != nil {
		t.Fatalf("expected valid hex digest, got decode error: %v", err)
	}

	if h := ComputeKnowledgeContentHash("Horarios v2", "Lunes a viernes", "on_demand"); h == base {
		t.Fatalf("expected title change to alter hash")
	}
	if h := ComputeKnowledgeContentHash("Horarios", "Lunes a sábado", "on_demand"); h == base {
		t.Fatalf("expected content change to alter hash")
	}
	if h := ComputeKnowledgeContentHash("Horarios", "Lunes a viernes", "always_include"); h == base {
		t.Fatalf("expected injectionMode change to alter hash")
	}

	h1 := ComputeKnowledgeContentHash("ab", "c", "on_demand")
	h2 := ComputeKnowledgeContentHash("a", "bc", "on_demand")
	if h1 == h2 {
		t.Fatalf("expected length-delimited fields to prevent boundary collision (%q == %q)", h1, h2)
	}
}

func longestSuffixPrefixRunes(prev, next string, maxCheck int) int {
	prevRunes := []rune(prev)
	nextRunes := []rune(next)
	limit := min(maxCheck, len(prevRunes), len(nextRunes))
	for k := limit; k >= 1; k-- {
		if slices.Equal(prevRunes[len(prevRunes)-k:], nextRunes[:k]) {
			return k
		}
	}
	return 0
}
