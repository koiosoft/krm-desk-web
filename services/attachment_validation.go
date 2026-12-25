package services

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/config"
)

const (
	// DefaultMaxAttachmentBytes is the fallback attachment size limit (16 MiB)
	// used when MAX_ATTACHMENT_BYTES is unset or blank.
	DefaultMaxAttachmentBytes int64 = 16 << 20

	// DefaultAttachmentFilename is used when a supplied filename sanitizes to empty.
	DefaultAttachmentFilename = "attachment"

	// MaxAttachmentFilenameBytes caps sanitized attachment filenames.
	MaxAttachmentFilenameBytes = 255

	attachmentSniffBytes = 512
)

var (
	// ErrInvalidMaxAttachmentBytes indicates MAX_ATTACHMENT_BYTES is malformed or non-positive.
	ErrInvalidMaxAttachmentBytes = errors.New("attachment validation: invalid MAX_ATTACHMENT_BYTES")

	// ErrAttachmentTooLarge indicates an attachment exceeds MAX_ATTACHMENT_BYTES.
	ErrAttachmentTooLarge error = attachmentTooLargeError{}

	// ErrEmptyAttachment indicates an attachment payload is empty.
	ErrEmptyAttachment error = attachmentValidationError{
		msg: "attachment validation: attachment is empty",
	}

	// ErrDisallowedAttachmentType indicates an attachment's magic-byte MIME type is not allowed.
	ErrDisallowedAttachmentType error = attachmentValidationError{
		msg: "attachment validation: disallowed attachment content type",
	}

	// ErrDisguisedHTML indicates HTML, SVG, or active markup content was disguised as an attachment.
	ErrDisguisedHTML error = disguisedAttachmentError{
		msg: "attachment validation: HTML or active markup content is not allowed",
	}

	// ErrDisguisedExecutable indicates executable binary or script content was disguised as an attachment.
	ErrDisguisedExecutable error = disguisedAttachmentError{
		msg: "attachment validation: executable content is not allowed",
	}

	// ErrInvalidAttachmentStorageTarget indicates server-controlled identifiers for a storage key are invalid.
	ErrInvalidAttachmentStorageTarget error = attachmentValidationError{
		msg: "attachment validation: invalid attachment storage target",
	}
)

type attachmentTooLargeError struct{}

func (attachmentTooLargeError) Error() string {
	return "attachment validation: attachment exceeds maximum allowed size"
}
func (attachmentTooLargeError) StatusCode() int { return http.StatusRequestEntityTooLarge }
func (attachmentTooLargeError) Permanent() bool { return true }

type attachmentValidationError struct {
	msg string
}

func (e attachmentValidationError) Error() string   { return e.msg }
func (e attachmentValidationError) StatusCode() int { return http.StatusUnprocessableEntity }
func (e attachmentValidationError) Permanent() bool { return true }

type disguisedAttachmentError struct {
	msg string
}

func (e disguisedAttachmentError) Error() string   { return e.msg }
func (e disguisedAttachmentError) StatusCode() int { return http.StatusUnprocessableEntity }
func (e disguisedAttachmentError) Permanent() bool { return true }
func (e disguisedAttachmentError) Is(target error) bool {
	return target == ErrDisallowedAttachmentType
}

var allowedAttachmentMIMEs = map[string]string{
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/gif":       ".gif",
	"image/webp":      ".webp",
	"image/bmp":       ".bmp",
	"application/pdf": ".pdf",
	"application/ogg": ".ogg",
	"audio/ogg":       ".ogg",
	"audio/mpeg":      ".mp3",
	"audio/wave":      ".wav",
	"audio/aiff":      ".aiff",
	"audio/midi":      ".mid",
	"video/mp4":       ".mp4",
	"video/webm":      ".webm",
	"video/avi":       ".avi",
	"text/plain":      ".txt",
	"application/zip": ".zip",
}

// ValidatedAttachment holds the bounded payload, magic-byte MIME type, and
// sanitized filename metadata for an accepted attachment.
type ValidatedAttachment struct {
	Data               []byte
	MimeType           string
	SizeBytes          int64
	SanitizedName      string
	ContentDisposition string
}

// AttachmentValidator enforces attachment size bounds and magic-byte MIME policies.
type AttachmentValidator struct {
	maxBytes int64
}

// NewAttachmentValidator creates an AttachmentValidator enforcing maxBytes (> 0).
func NewAttachmentValidator(maxBytes int64) (*AttachmentValidator, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("%w: maxBytes must be positive", ErrInvalidMaxAttachmentBytes)
	}

	return &AttachmentValidator{maxBytes: maxBytes}, nil
}

// NewAttachmentValidatorFromEnv builds an AttachmentValidator configured from
// MAX_ATTACHMENT_BYTES (falling back to DefaultMaxAttachmentBytes when unset).
func NewAttachmentValidatorFromEnv(env *config.Env) (*AttachmentValidator, error) {
	maxBytes, err := MaxAttachmentBytesFromEnv(env)
	if err != nil {
		return nil, err
	}

	return NewAttachmentValidator(maxBytes)
}

// MaxBytes returns the maximum allowed attachment size in bytes.
func (v *AttachmentValidator) MaxBytes() int64 {
	if v == nil {
		return 0
	}

	return v.maxBytes
}

// MaxAttachmentBytes reads MAX_ATTACHMENT_BYTES from the process environment,
// returning DefaultMaxAttachmentBytes when unset or blank.
func MaxAttachmentBytes() (int64, error) {
	return ParseMaxAttachmentBytes(os.Getenv("MAX_ATTACHMENT_BYTES"))
}

// MaxAttachmentBytesFromEnv reads MAX_ATTACHMENT_BYTES from env (or the process
// environment when env is nil), returning DefaultMaxAttachmentBytes when unset or blank.
func MaxAttachmentBytesFromEnv(env *config.Env) (int64, error) {
	if env == nil {
		return MaxAttachmentBytes()
	}

	return ParseMaxAttachmentBytes(env.String("MAX_ATTACHMENT_BYTES"))
}

// ParseMaxAttachmentBytes parses a MAX_ATTACHMENT_BYTES configuration string.
// Blank values resolve to DefaultMaxAttachmentBytes; non-numeric or non-positive
// values fail closed with ErrInvalidMaxAttachmentBytes.
func ParseMaxAttachmentBytes(raw string) (int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultMaxAttachmentBytes, nil
	}

	parsed, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidMaxAttachmentBytes, raw)
	}

	return parsed, nil
}

// ValidateBytes checks size bounds and magic-byte MIME content on an in-memory payload.
// Filename and caller-supplied Content-Type are intentionally never consulted.
func (v *AttachmentValidator) ValidateBytes(data []byte) (string, error) {
	if v == nil || v.maxBytes <= 0 {
		return "", ErrInvalidMaxAttachmentBytes
	}
	if int64(len(data)) > v.maxBytes {
		return "", ErrAttachmentTooLarge
	}

	return DetectAttachmentMIME(data)
}

// ReadAndValidate reads at most v.maxBytes+1 bytes from r, rejects disguised
// HTML/executable or disallowed content after sniffing the initial header, and
// returns the validated payload with sanitized Content-Disposition metadata.
func (v *AttachmentValidator) ReadAndValidate(r io.Reader, originalFilename string) (ValidatedAttachment, error) {
	if v == nil || v.maxBytes <= 0 {
		return ValidatedAttachment{}, ErrInvalidMaxAttachmentBytes
	}
	if r == nil {
		return ValidatedAttachment{}, errors.New("attachment validation: reader is required")
	}

	sniffLimit := min(int64(attachmentSniffBytes), v.maxBytes+1)
	prefix, hitEOF, err := readSniffPrefix(r, int(sniffLimit))
	if err != nil {
		return ValidatedAttachment{}, fmt.Errorf("attachment validation: read header: %w", err)
	}
	if int64(len(prefix)) > v.maxBytes {
		return ValidatedAttachment{}, ErrAttachmentTooLarge
	}

	mimeType, err := DetectAttachmentMIME(prefix)
	if err != nil {
		return ValidatedAttachment{}, err
	}

	payload := prefix
	if !hitEOF {
		remaining := v.maxBytes - int64(len(prefix))
		rest, err := io.ReadAll(io.LimitReader(r, remaining+1))
		if err != nil {
			return ValidatedAttachment{}, fmt.Errorf("attachment validation: read body: %w", err)
		}
		if int64(len(prefix))+int64(len(rest)) > v.maxBytes {
			return ValidatedAttachment{}, ErrAttachmentTooLarge
		}
		payload = make([]byte, len(prefix)+len(rest))
		copy(payload, prefix)
		copy(payload[len(prefix):], rest)
	}

	sanitized := SanitizeAttachmentFilename(originalFilename)
	return ValidatedAttachment{
		Data:               payload,
		MimeType:           mimeType,
		SizeBytes:          int64(len(payload)),
		SanitizedName:      sanitized,
		ContentDisposition: AttachmentContentDisposition(sanitized),
	}, nil
}

// OpenValidatedReader sniffs up to 512 bytes from r to validate magic-byte MIME
// content immediately, then returns a bounded reader that fails with
// ErrAttachmentTooLarge if the stream exceeds v.maxBytes.
func (v *AttachmentValidator) OpenValidatedReader(r io.Reader) (string, io.Reader, error) {
	if v == nil || v.maxBytes <= 0 {
		return "", nil, ErrInvalidMaxAttachmentBytes
	}
	if r == nil {
		return "", nil, errors.New("attachment validation: reader is required")
	}

	sniffLimit := min(int64(attachmentSniffBytes), v.maxBytes+1)
	prefix, hitEOF, err := readSniffPrefix(r, int(sniffLimit))
	if err != nil {
		return "", nil, fmt.Errorf("attachment validation: read header: %w", err)
	}
	if int64(len(prefix)) > v.maxBytes {
		return "", nil, ErrAttachmentTooLarge
	}

	mimeType, err := DetectAttachmentMIME(prefix)
	if err != nil {
		return "", nil, err
	}

	if hitEOF {
		return mimeType, bytes.NewReader(prefix), nil
	}

	remaining := v.maxBytes - int64(len(prefix))
	bounded := io.MultiReader(
		bytes.NewReader(prefix),
		&boundedStreamReader{r: r, remaining: remaining},
	)

	return mimeType, bounded, nil
}

// DetectAttachmentMIME determines and validates the MIME type of data solely from
// magic bytes via http.DetectContentType plus executable and HTML/SVG guards.
func DetectAttachmentMIME(data []byte) (string, error) {
	if len(data) == 0 {
		return "", ErrEmptyAttachment
	}

	sniff := data
	if len(sniff) > attachmentSniffBytes {
		sniff = sniff[:attachmentSniffBytes]
	}

	if hasExecutableMagic(sniff) {
		return "", ErrDisguisedExecutable
	}

	detected := http.DetectContentType(sniff)
	baseMIME := normalizeMIME(detected)

	switch baseMIME {
	case "text/html", "application/xhtml+xml", "image/svg+xml":
		return "", ErrDisguisedHTML
	case "application/wasm", "application/postscript":
		return "", ErrDisguisedExecutable
	case "text/xml", "application/xml":
		if looksLikeHTMLOrSVG(extractSniffText(sniff)) {
			return "", ErrDisguisedHTML
		}
		return "", fmt.Errorf("%w: %s", ErrDisallowedAttachmentType, baseMIME)
	case "text/plain":
		text := extractSniffText(sniff)
		if hasScriptShebang(text) {
			return "", ErrDisguisedExecutable
		}
		if looksLikeHTMLOrSVG(text) {
			return "", ErrDisguisedHTML
		}
	}

	if !IsAllowedAttachmentMIME(baseMIME) {
		return "", fmt.Errorf("%w: %s", ErrDisallowedAttachmentType, baseMIME)
	}

	return baseMIME, nil
}

// IsAllowedAttachmentMIME reports whether mimeType is in the attachment allowlist.
func IsAllowedAttachmentMIME(mimeType string) bool {
	_, ok := allowedAttachmentMIMEs[normalizeMIME(mimeType)]
	return ok
}

// ExtensionForAttachmentMIME returns the canonical file extension (including leading dot)
// for a validated MIME type, or ".bin" when unknown.
func ExtensionForAttachmentMIME(mimeType string) string {
	if ext, ok := allowedAttachmentMIMEs[normalizeMIME(mimeType)]; ok {
		return ext
	}

	return ".bin"
}

// SanitizeAttachmentFilename strips directory components, control characters,
// bidirectional overrides, and header-breaking delimiters so the returned name
// is safe for Content-Disposition headers and display metadata.
func SanitizeAttachmentFilename(raw string) string {
	trimmed := strings.TrimLeft(raw, " \t\r\n\x00")
	if idx := strings.IndexAny(trimmed, "\r\n\x00"); idx >= 0 {
		trimmed = trimmed[:idx]
	}

	normalized := strings.ReplaceAll(trimmed, "\\", "/")
	normalized = strings.TrimRight(normalized, "/")
	if idx := strings.LastIndexByte(normalized, '/'); idx >= 0 {
		normalized = normalized[idx+1:]
	}

	var b strings.Builder
	b.Grow(len(normalized))
	for _, r := range normalized {
		if isUnsafeFilenameRune(r) {
			if isFilenameDelimiter(r) {
				b.WriteByte('_')
			}
			continue
		}
		b.WriteRune(r)
	}

	cleaned := strings.Trim(b.String(), " .\t")
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return DefaultAttachmentFilename
	}

	return truncateFilename(cleaned, MaxAttachmentFilenameBytes)
}

// AttachmentContentDisposition builds a safe RFC 6266 attachment Content-Disposition
// header value from a sanitized filename.
func AttachmentContentDisposition(filename string) string {
	safe := SanitizeAttachmentFilename(filename)
	formatted := mime.FormatMediaType("attachment", map[string]string{
		"filename": safe,
	})
	if formatted == "" {
		return `attachment; filename="` + DefaultAttachmentFilename + `"`
	}

	return formatted
}

// BuildAttachmentStoragePath constructs a confined, server-controlled storage key
// from tenantID, conversationID, a validated attachmentUUID, and the magic-byte
// detected MIME type. Attacker-controlled filenames are never accepted here.
func BuildAttachmentStoragePath(tenantID, conversationID int64, attachmentUUID, detectedMIME string) (string, error) {
	if tenantID <= 0 || conversationID <= 0 || !isValidUUID(attachmentUUID) {
		return "", ErrInvalidAttachmentStorageTarget
	}

	baseMIME := normalizeMIME(detectedMIME)
	if !IsAllowedAttachmentMIME(baseMIME) {
		return "", fmt.Errorf("%w: %s", ErrDisallowedAttachmentType, baseMIME)
	}

	relPath := fmt.Sprintf(
		"tenants/%d/conversations/%d/%s%s",
		tenantID,
		conversationID,
		strings.ToLower(attachmentUUID),
		ExtensionForAttachmentMIME(baseMIME),
	)

	cleanPath, err := validateMediaPath(relPath)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidAttachmentStorageTarget, err)
	}

	return cleanPath, nil
}

func readSniffPrefix(r io.Reader, limit int) ([]byte, bool, error) {
	if limit <= 0 {
		return nil, false, nil
	}

	buf := make([]byte, limit)
	n, err := io.ReadFull(r, buf)
	switch {
	case err == nil:
		return buf[:n], false, nil
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return buf[:n], true, nil
	default:
		return nil, false, err
	}
}

type boundedStreamReader struct {
	r         io.Reader
	remaining int64
}

func (b *boundedStreamReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	if b.remaining <= 0 {
		var probe [1]byte
		for range 8 {
			n, err := b.r.Read(probe[:])
			if n > 0 {
				return 0, ErrAttachmentTooLarge
			}
			if err != nil {
				return 0, err
			}
		}
		return 0, io.ErrNoProgress
	}

	target := p
	if int64(len(target)) > b.remaining {
		target = p[:int(b.remaining)]
	}

	n, err := b.r.Read(target)
	b.remaining -= int64(n)
	return n, err
}

func normalizeMIME(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	if mediaType, _, err := mime.ParseMediaType(trimmed); err == nil {
		return strings.ToLower(strings.TrimSpace(mediaType))
	}

	if semi := strings.IndexByte(trimmed, ';'); semi >= 0 {
		trimmed = trimmed[:semi]
	}

	return strings.ToLower(strings.TrimSpace(trimmed))
}

func hasExecutableMagic(sniff []byte) bool {
	switch {
	case bytes.HasPrefix(sniff, []byte("\x7fELF")):
		return true
	case bytes.HasPrefix(sniff, []byte("MZ")):
		return true
	case bytes.HasPrefix(sniff, []byte("\x00asm")):
		return true
	case bytes.HasPrefix(sniff, []byte("\xfe\xed\xfa\xce")),
		bytes.HasPrefix(sniff, []byte("\xfe\xed\xfa\xcf")),
		bytes.HasPrefix(sniff, []byte("\xce\xfa\xed\xfe")),
		bytes.HasPrefix(sniff, []byte("\xcf\xfa\xed\xfe")),
		bytes.HasPrefix(sniff, []byte("\xca\xfe\xba\xbe")),
		bytes.HasPrefix(sniff, []byte("\xca\xfe\xba\xbf")):
		return true
	default:
		return false
	}
}

func extractSniffText(sniff []byte) string {
	switch {
	case bytes.HasPrefix(sniff, []byte("\xEF\xBB\xBF")):
		return string(sniff[3:])
	case bytes.HasPrefix(sniff, []byte("\xFF\xFE")):
		return decodeUTF16ASCII(sniff[2:], true)
	case bytes.HasPrefix(sniff, []byte("\xFE\xFF")):
		return decodeUTF16ASCII(sniff[2:], false)
	default:
		return string(sniff)
	}
}

func decodeUTF16ASCII(data []byte, littleEndian bool) string {
	var b strings.Builder
	b.Grow(len(data) / 2)
	for i := 0; i+1 < len(data); i += 2 {
		var codeUnit uint16
		if littleEndian {
			codeUnit = uint16(data[i]) | uint16(data[i+1])<<8
		} else {
			codeUnit = uint16(data[i])<<8 | uint16(data[i+1])
		}
		if codeUnit == 0 {
			continue
		}
		if codeUnit < 0x80 {
			b.WriteByte(byte(codeUnit))
		} else {
			b.WriteRune(rune(codeUnit))
		}
	}
	return b.String()
}

func hasScriptShebang(text string) bool {
	trimmed := strings.TrimLeft(text, " \t\r\n\f")
	return strings.HasPrefix(trimmed, "#!") || strings.HasPrefix(strings.ToLower(trimmed), "<?php")
}

func looksLikeHTMLOrSVG(text string) bool {
	lower := strings.ToLower(strings.TrimLeft(text, " \t\r\n\f"))
	if lower == "" {
		return false
	}

	prefixTags := []string{
		"<!doctype",
		"<html",
		"<head",
		"<body",
		"<script",
		"<iframe",
		"<svg",
		"<object",
		"<embed",
		"<applet",
		"<meta",
		"<link",
		"<style",
		"<form",
		"<img",
		"<video",
		"<audio",
		"<base",
		"<frame",
		"<frameset",
		"<?xml",
		"<!--",
	}
	for _, tag := range prefixTags {
		if hasTagAt(lower, 0, tag) {
			return true
		}
	}

	embeddedTags := []string{
		"<!doctype html",
		"<html",
		"<script",
		"<iframe",
		"<svg",
		"<object",
		"<embed",
	}
	for _, tag := range embeddedTags {
		idx := strings.Index(lower, tag)
		if idx >= 0 && hasTagAt(lower, idx, tag) {
			return true
		}
	}

	return false
}

func hasTagAt(s string, idx int, tag string) bool {
	if idx < 0 || idx+len(tag) > len(s) || s[idx:idx+len(tag)] != tag {
		return false
	}
	if idx+len(tag) == len(s) {
		return true
	}

	next := s[idx+len(tag)]
	return next == ' ' || next == '\t' || next == '\r' || next == '\n' || next == '\f' || next == '>' || next == '/'
}

func isUnsafeFilenameRune(r rune) bool {
	if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
		return true
	}
	// Strip Unicode bidirectional override and isolate controls (e.g. RLO U+202E).
	if (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || r == 0x200E || r == 0x200F {
		return true
	}
	return isFilenameDelimiter(r)
}

func isFilenameDelimiter(r rune) bool {
	switch r {
	case '"', '\'', ';', ':', '*', '?', '<', '>', '|', '/', '\\':
		return true
	default:
		return false
	}
}

func truncateFilename(name string, maxBytes int) string {
	if len(name) <= maxBytes {
		return name
	}

	ext := ""
	if dot := strings.LastIndexByte(name, '.'); dot > 0 && len(name)-dot <= 16 {
		ext = name[dot:]
	}

	stemLimit := maxBytes - len(ext)
	if stemLimit <= 0 {
		return truncateUTF8(name, maxBytes)
	}

	stem := truncateUTF8(name[:len(name)-len(ext)], stemLimit)
	stem = strings.TrimRight(stem, " .")
	if stem == "" {
		return truncateUTF8(name, maxBytes)
	}

	return stem + ext
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}

	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func isValidUUID(s string) bool {
	if len(s) != 36 {
		return false
	}

	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
			if !isHex {
				return false
			}
		}
	}

	return true
}
