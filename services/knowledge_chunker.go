package services

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"strings"
	"unicode"
)

const (
	knowledgeChunkMinChars        = 900
	knowledgeChunkMaxChars        = 1200
	knowledgeChunkOverlapChars    = 150
	knowledgeChunkSnapWindowChars = 30
)

// ChunkKnowledgeText splits a knowledge item's title and content into
// deterministic, UTF-8-safe chunks of approximately 900-1200 characters with
// approximately 150 characters of overlap. Valid non-empty input always
// produces at least one non-empty chunk.
func ChunkKnowledgeText(title, content string) []string {
	normalizedTitle := normalizeKnowledgeText(title)
	normalizedContent := normalizeKnowledgeText(content)

	var combined string
	switch {
	case normalizedTitle != "" && normalizedContent != "":
		combined = normalizedTitle + "\n\n" + normalizedContent
	case normalizedTitle != "":
		combined = normalizedTitle
	case normalizedContent != "":
		combined = normalizedContent
	default:
		return nil
	}

	runes := []rune(combined)
	total := len(runes)
	if total <= knowledgeChunkMaxChars {
		return []string{combined}
	}

	var chunks []string
	start := 0

	for start < total {
		for start < total && unicode.IsSpace(runes[start]) {
			start++
		}
		if start >= total {
			break
		}

		if total-start <= knowledgeChunkMaxChars {
			chunk := strings.TrimSpace(string(runes[start:total]))
			if chunk != "" {
				chunks = append(chunks, chunk)
			}
			break
		}

		minEnd := start + knowledgeChunkMinChars
		maxEnd := min(start+knowledgeChunkMaxChars, total)
		end := findKnowledgeChunkEnd(runes, minEnd, maxEnd)

		trimmedEnd := end
		for trimmedEnd > start && unicode.IsSpace(runes[trimmedEnd-1]) {
			trimmedEnd--
		}

		if trimmedEnd == start {
			start = end
			continue
		}

		chunk := strings.TrimSpace(string(runes[start:trimmedEnd]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}

		// Skip overlap when a giant whitespace gap truncated the chunk below minEnd.
		if trimmedEnd < minEnd {
			start = end
			continue
		}

		nextStart := findKnowledgeChunkNextStart(runes, start, trimmedEnd)
		if nextStart <= start {
			start = end
			continue
		}
		start = nextStart
	}

	return chunks
}

// ComputeKnowledgeContentHash returns a stable SHA-256 hexadecimal hash over
// title, content, and injectionMode so stale indexing work can be detected.
func ComputeKnowledgeContentHash(title, content, injectionMode string) string {
	h := sha256.New()
	writeKnowledgeHashField(h, title)
	writeKnowledgeHashField(h, content)
	writeKnowledgeHashField(h, injectionMode)
	return hex.EncodeToString(h.Sum(nil))
}

func normalizeKnowledgeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimSpace(s)
}

func findKnowledgeChunkEnd(runes []rune, minEnd, maxEnd int) int {
	for i := maxEnd; i >= minEnd; i-- {
		if i+1 < len(runes) && runes[i] == '\n' && runes[i+1] == '\n' {
			return i
		}
	}

	for i := maxEnd; i >= minEnd; i-- {
		if i < len(runes) && runes[i] == '\n' {
			return i
		}
	}

	for i := maxEnd - 1; i >= minEnd; i-- {
		if isSentenceTerminator(runes[i]) && i+1 < len(runes) && unicode.IsSpace(runes[i+1]) {
			return i + 1
		}
	}

	for i := maxEnd; i >= minEnd; i-- {
		if i < len(runes) && unicode.IsSpace(runes[i]) {
			return i
		}
	}

	return maxEnd
}

func findKnowledgeChunkNextStart(runes []rune, start, trimmedEnd int) int {
	idealNext := trimmedEnd - knowledgeChunkOverlapChars
	if idealNext <= start {
		return trimmedEnd
	}

	for offset := 0; offset <= knowledgeChunkSnapWindowChars; offset++ {
		if pos := idealNext - offset; pos > start && pos < trimmedEnd {
			if unicode.IsSpace(runes[pos-1]) && !unicode.IsSpace(runes[pos]) {
				return pos
			}
		}
		if offset > 0 {
			if pos := idealNext + offset; pos > start && pos < trimmedEnd {
				if unicode.IsSpace(runes[pos-1]) && !unicode.IsSpace(runes[pos]) {
					return pos
				}
			}
		}
	}

	return idealNext
}

func isSentenceTerminator(r rune) bool {
	return r == '.' || r == '!' || r == '?'
}

func writeKnowledgeHashField(w io.Writer, value string) {
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(value)))
	_, _ = w.Write(lenBuf[:])
	_, _ = io.WriteString(w, value)
}
