package inbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	appconfig "app/config"
	"app/models"
	"app/services"
)

const (
	// DefaultWhatsAppBaseURL is the default Meta Graph API base URL.
	DefaultWhatsAppBaseURL = "https://graph.facebook.com"

	// DefaultWhatsAppHTTPTimeout is applied to WhatsApp API and media requests
	// when no explicit timeout is configured on the HTTP client.
	DefaultWhatsAppHTTPTimeout = 30 * time.Second

	maxWhatsAppRedirects       = 5
	maxWhatsAppErrorBodyBytes  = 4096
	maxWhatsAppMetaBodyBytes   = 1 << 20
	maxWhatsAppErrorRunes      = 500
	defaultWhatsAppErrorDetail = "whatsapp delivery failed"
)

var (
	waURLUserInfoPattern = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/@\s]+@)`)
	waAuthHeaderPattern  = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*)(?:(?:bearer|basic|token)\s+)?([^\s,;]+)`)
	waBearerBasicPattern = regexp.MustCompile(`(?i)\b(bearer|basic)\s+([A-Za-z0-9._~+/=-]+)`)
	waJSONSecretPattern  = regexp.MustCompile(`(?i)("(?:api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|verify[_-]?token|webhook[_-]?secret|encrypted[_-]?config|app[_-]?secret|signing[_-]?secret|password|secret|token|authorization)"\s*:\s*)"[^"]*"`)
	waKVSecretPattern    = regexp.MustCompile(`(?i)\b((?:api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|verify[_-]?token|webhook[_-]?secret|encrypted[_-]?config|app[_-]?secret|signing[_-]?secret|password|secret|token)\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,&;)}\]]+)`)
)

// WhatsAppDriverOption configures a WhatsAppDriver instance.
type WhatsAppDriverOption func(*WhatsAppDriver)

// WithWhatsAppHTTPClient injects an HTTP client for WhatsApp Cloud API calls
// and media retrieval (timeouts and redirect validation remain enforced).
func WithWhatsAppHTTPClient(client *http.Client) WhatsAppDriverOption {
	return func(d *WhatsAppDriver) {
		d.httpClient = client
	}
}

// WithWhatsAppBaseURL overrides the Meta Graph API base URL for offline tests.
func WithWhatsAppBaseURL(baseURL string) WhatsAppDriverOption {
	return func(d *WhatsAppDriver) {
		d.baseURL = strings.TrimSpace(baseURL)
	}
}

// WithWhatsAppMediaHostAllowlist overrides the media-host allowlist used for
// two-step inbound media retrieval.
func WithWhatsAppMediaHostAllowlist(allowlist appconfig.MediaHostAllowlist) WhatsAppDriverOption {
	return func(d *WhatsAppDriver) {
		copied := allowlist
		d.mediaHostAllowlist = &copied
	}
}

// WithWhatsAppMaxAttachmentBytes overrides MAX_ATTACHMENT_BYTES on the driver.
func WithWhatsAppMaxAttachmentBytes(maxBytes int64) WhatsAppDriverOption {
	return func(d *WhatsAppDriver) {
		d.maxAttachmentBytes = maxBytes
	}
}

// WithWhatsAppAPIVersion overrides the fallback Meta Graph API version.
func WithWhatsAppAPIVersion(version string) WhatsAppDriverOption {
	return func(d *WhatsAppDriver) {
		d.apiVersion = strings.TrimSpace(version)
	}
}

// WithWhatsAppMediaStorage injects a MediaStorage backend for loading outgoing
// attachment binaries stored on disk.
func WithWhatsAppMediaStorage(storage services.MediaStorage) WhatsAppDriverOption {
	return func(d *WhatsAppDriver) {
		d.storage = storage
	}
}

// WhatsAppMedia holds the validated payload and metadata returned by two-step
// WhatsApp Cloud API media retrieval.
type WhatsAppMedia struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	MimeType string `json:"mime_type"`
	SHA256   string `json:"sha256,omitempty"`
	FileSize int64  `json:"file_size"`
	Data     []byte `json:"-"`
}

// WhatsAppDriver delivers outbound text and single-attachment messages and
// performs bounded two-step media retrieval against the WhatsApp Cloud API.
type WhatsAppDriver struct {
	httpClient         *http.Client
	baseURL            string
	mediaHostAllowlist *appconfig.MediaHostAllowlist
	maxAttachmentBytes int64
	apiVersion         string
	storage            services.MediaStorage
}

// NewWhatsAppDriver constructs a WhatsAppDriver configured with optional
// overrides for offline testing.
func NewWhatsAppDriver(opts ...WhatsAppDriverOption) *WhatsAppDriver {
	d := &WhatsAppDriver{
		baseURL: DefaultWhatsAppBaseURL,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(d)
		}
	}

	return d
}

// Channel returns models.InboxChannelWhatsApp.
func (d *WhatsAppDriver) Channel() string {
	return ChannelWhatsApp
}

// Send delivers an outbound text or single-attachment WhatsApp message and
// returns the external wamid in SendResult.ExternalMessageID.
func (d *WhatsAppDriver) Send(ctx context.Context, msg OutboundMessage) (SendResult, error) {
	if ctx == nil {
		return SendResult{}, errors.New("whatsapp: context is required")
	}
	if err := ctx.Err(); err != nil {
		return SendResult{}, err
	}
	if msg.Inbox.Channel != "" && msg.Inbox.Channel != ChannelWhatsApp {
		if !IsSupportedChannel(msg.Inbox.Channel) {
			return SendResult{}, unknownChannelErr(msg.Inbox.Channel)
		}

		return SendResult{}, fmt.Errorf("inbox: driver %q cannot send for channel %q", ChannelWhatsApp, msg.Inbox.Channel)
	}
	if len(msg.Attachments) > 1 {
		return SendResult{}, errors.New("whatsapp: multiple outgoing attachments are not supported")
	}

	secrets := collectWhatsAppInboxSecrets(ctx, msg.Inbox, WhatsAppConfig{})
	cfg, err := d.decryptInboxConfig(ctx, msg.Inbox)
	if err != nil {
		return SendResult{}, sanitizeWhatsAppError(err, secrets...)
	}
	secrets = collectWhatsAppInboxSecrets(ctx, msg.Inbox, cfg)

	if err := validateWhatsAppSendConfig(cfg); err != nil {
		return SendResult{}, sanitizeWhatsAppError(err, secrets...)
	}

	baseURL, err := d.resolveBaseURL()
	if err != nil {
		return SendResult{}, sanitizeWhatsAppError(err, secrets...)
	}

	apiVersion, err := d.resolveAPIVersion(ctx, cfg.APIVersion)
	if err != nil {
		return SendResult{}, sanitizeWhatsAppError(err, secrets...)
	}

	recipient := resolveWhatsAppRecipient(msg)
	if recipient == "" {
		return SendResult{}, errors.New("whatsapp: recipient phone or external thread id is required")
	}

	if len(msg.Attachments) == 1 {
		res, sendErr := d.sendSingleAttachment(ctx, baseURL, apiVersion, cfg, recipient, msg.Message.Body, msg.Attachments[0])
		if sendErr != nil {
			return SendResult{}, sanitizeWhatsAppError(sendErr, secrets...)
		}

		return res, nil
	}

	if strings.TrimSpace(msg.Message.Body) == "" {
		return SendResult{}, errors.New("whatsapp: message body is required")
	}

	payload := whatsAppMessageRequest{
		MessagingProduct: "whatsapp",
		RecipientType:    "individual",
		To:               recipient,
		Type:             "text",
		Text: &whatsAppTextPayload{
			PreviewURL: false,
			Body:       msg.Message.Body,
		},
	}

	wamid, err := d.postMessage(ctx, baseURL, apiVersion, cfg, payload)
	if err != nil {
		return SendResult{}, sanitizeWhatsAppError(err, secrets...)
	}

	return SendResult{
		Channel:           ChannelWhatsApp,
		ExternalMessageID: &wamid,
		ChannelMetadata: map[string]any{
			"provider":            "whatsapp",
			"api_version":         apiVersion,
			"phone_number_id":     cfg.PhoneNumberID,
			"whatsapp_message_id": wamid,
		},
		Stub: false,
	}, nil
}

// DownloadMedia executes WhatsApp Cloud API two-step media retrieval:
// 1. GET /{api_version}/{media_id} to obtain the signed download URL
// 2. GET <media_url> validating initial and redirect hosts/schemes via CheckRedirect
// with explicit HTTP timeouts and bounded reads enforcing MAX_ATTACHMENT_BYTES.
func (d *WhatsAppDriver) DownloadMedia(ctx context.Context, inb models.Inbox, mediaID string) (WhatsAppMedia, error) {
	if ctx == nil {
		return WhatsAppMedia{}, errors.New("whatsapp: context is required")
	}
	if err := ctx.Err(); err != nil {
		return WhatsAppMedia{}, err
	}
	if inb.Channel != "" && inb.Channel != ChannelWhatsApp {
		if !IsSupportedChannel(inb.Channel) {
			return WhatsAppMedia{}, unknownChannelErr(inb.Channel)
		}

		return WhatsAppMedia{}, fmt.Errorf("inbox: driver %q cannot download media for channel %q", ChannelWhatsApp, inb.Channel)
	}

	secrets := collectWhatsAppInboxSecrets(ctx, inb, WhatsAppConfig{})
	cfg, err := d.decryptInboxConfig(ctx, inb)
	if err != nil {
		return WhatsAppMedia{}, sanitizeWhatsAppError(err, secrets...)
	}
	secrets = collectWhatsAppInboxSecrets(ctx, inb, cfg)

	media, err := d.DownloadMediaWithConfig(ctx, cfg, mediaID)
	if err != nil {
		return WhatsAppMedia{}, sanitizeWhatsAppError(err, secrets...)
	}

	return media, nil
}

// DownloadMediaWithConfig executes two-step media retrieval using cfg directly.
func (d *WhatsAppDriver) DownloadMediaWithConfig(ctx context.Context, cfg WhatsAppConfig, mediaID string) (WhatsAppMedia, error) {
	if ctx == nil {
		return WhatsAppMedia{}, errors.New("whatsapp: context is required")
	}
	if err := ctx.Err(); err != nil {
		return WhatsAppMedia{}, err
	}

	cfg.Normalize()
	secrets := collectWhatsAppConfigSecrets(cfg)

	cleanMediaID := strings.TrimSpace(mediaID)
	if !isValidWhatsAppPathSegment(cleanMediaID) {
		return WhatsAppMedia{}, errors.New("whatsapp: valid media_id is required")
	}
	if cfg.AccessToken == "" {
		return WhatsAppMedia{}, errors.New("whatsapp: access token is required")
	}

	baseURL, err := d.resolveBaseURL()
	if err != nil {
		return WhatsAppMedia{}, sanitizeWhatsAppError(err, secrets...)
	}

	apiVersion, err := d.resolveAPIVersion(ctx, cfg.APIVersion)
	if err != nil {
		return WhatsAppMedia{}, sanitizeWhatsAppError(err, secrets...)
	}

	allowlist, err := d.resolveMediaHostAllowlist(ctx)
	if err != nil {
		return WhatsAppMedia{}, sanitizeWhatsAppError(err, secrets...)
	}

	maxBytes, err := d.resolveMaxAttachmentBytes(ctx)
	if err != nil {
		return WhatsAppMedia{}, sanitizeWhatsAppError(err, secrets...)
	}

	meta, err := d.fetchMediaMetadata(ctx, baseURL, apiVersion, cfg.AccessToken, cleanMediaID)
	if err != nil {
		return WhatsAppMedia{}, sanitizeWhatsAppError(err, secrets...)
	}

	if meta.FileSize > maxBytes {
		return WhatsAppMedia{}, fmt.Errorf("whatsapp: media exceeds maximum size: %w", services.ErrAttachmentTooLarge)
	}

	downloadURL, err := allowlist.ValidateURL(meta.URL)
	if err != nil {
		return WhatsAppMedia{}, sanitizeWhatsAppError(fmt.Errorf("whatsapp: media download URL rejected: %w", err), secrets...)
	}

	validated, err := d.downloadValidatedMedia(ctx, downloadURL.String(), cfg.AccessToken, allowlist, maxBytes)
	if err != nil {
		return WhatsAppMedia{}, sanitizeWhatsAppError(err, secrets...)
	}

	resolvedID := strings.TrimSpace(meta.ID)
	if resolvedID == "" {
		resolvedID = cleanMediaID
	}

	return WhatsAppMedia{
		ID:       resolvedID,
		URL:      downloadURL.String(),
		MimeType: validated.MimeType,
		SHA256:   strings.TrimSpace(meta.SHA256),
		FileSize: validated.SizeBytes,
		Data:     validated.Data,
	}, nil
}

func (d *WhatsAppDriver) sendSingleAttachment(
	ctx context.Context,
	baseURL string,
	apiVersion string,
	cfg WhatsAppConfig,
	recipient string,
	caption string,
	att OutboundAttachment,
) (SendResult, error) {
	maxBytes, err := d.resolveMaxAttachmentBytes(ctx)
	if err != nil {
		return SendResult{}, err
	}

	data, mimeType, filename, err := d.loadAndValidateOutboundAttachment(ctx, att, maxBytes)
	if err != nil {
		return SendResult{}, err
	}

	mediaID, err := d.uploadMedia(ctx, baseURL, apiVersion, cfg, mimeType, filename, data)
	if err != nil {
		return SendResult{}, err
	}

	mediaType, req := buildMediaMessageRequest(recipient, mediaID, mimeType, filename, caption)
	wamid, err := d.postMessage(ctx, baseURL, apiVersion, cfg, req)
	if err != nil {
		return SendResult{}, err
	}

	return SendResult{
		Channel:           ChannelWhatsApp,
		ExternalMessageID: &wamid,
		ChannelMetadata: map[string]any{
			"provider":            "whatsapp",
			"api_version":         apiVersion,
			"phone_number_id":     cfg.PhoneNumberID,
			"whatsapp_message_id": wamid,
			"whatsapp_media_id":   mediaID,
			"media_type":          mediaType,
		},
		Stub: false,
	}, nil
}

func (d *WhatsAppDriver) loadAndValidateOutboundAttachment(
	ctx context.Context,
	att OutboundAttachment,
	maxBytes int64,
) ([]byte, string, string, error) {
	if att.Status != "" && att.Status != models.AttachmentStatusReady {
		return nil, "", "", fmt.Errorf("whatsapp: attachment status %q is not ready for delivery", att.Status)
	}

	var data []byte
	switch {
	case len(att.Data) > 0:
		if int64(len(att.Data)) > maxBytes {
			return nil, "", "", services.ErrAttachmentTooLarge
		}
		data = att.Data
	case strings.TrimSpace(att.StoragePath) != "":
		storage := d.resolveMediaStorage(ctx)
		if storage == nil {
			return nil, "", "", errors.New("whatsapp: media storage is required to load attachment")
		}
		rc, err := storage.Open(ctx, att.StoragePath)
		if err != nil {
			return nil, "", "", fmt.Errorf("whatsapp: open attachment: %w", err)
		}
		defer func() { _ = rc.Close() }()

		readData, err := io.ReadAll(io.LimitReader(rc, maxBytes+1))
		if err != nil {
			return nil, "", "", fmt.Errorf("whatsapp: read attachment: %w", err)
		}
		if int64(len(readData)) > maxBytes {
			return nil, "", "", services.ErrAttachmentTooLarge
		}
		data = readData
	default:
		return nil, "", "", services.ErrEmptyAttachment
	}

	validator, err := services.NewAttachmentValidator(maxBytes)
	if err != nil {
		return nil, "", "", err
	}

	mimeType, err := validator.ValidateBytes(data)
	if err != nil {
		return nil, "", "", err
	}

	filename := services.SanitizeAttachmentFilename(att.OriginalFilename)
	return data, mimeType, filename, nil
}

func (d *WhatsAppDriver) uploadMedia(
	ctx context.Context,
	baseURL string,
	apiVersion string,
	cfg WhatsAppConfig,
	mimeType string,
	filename string,
	data []byte,
) (string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	if err := writer.WriteField("messaging_product", "whatsapp"); err != nil {
		return "", fmt.Errorf("whatsapp: build media form: %w", err)
	}
	if err := writer.WriteField("type", mimeType); err != nil {
		return "", fmt.Errorf("whatsapp: build media form: %w", err)
	}

	partHeader := make(textproto.MIMEHeader)
	partHeader.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, escapeMultipartParam(filename)))
	partHeader.Set("Content-Type", mimeType)
	part, err := writer.CreatePart(partHeader)
	if err != nil {
		return "", fmt.Errorf("whatsapp: create media file part: %w", err)
	}
	if _, err := part.Write(data); err != nil {
		return "", fmt.Errorf("whatsapp: write media file part: %w", err)
	}
	if err := writer.Close(); err != nil {
		return "", fmt.Errorf("whatsapp: finalize media form: %w", err)
	}

	endpoint := fmt.Sprintf("%s/%s/%s/media", baseURL, url.PathEscape(apiVersion), url.PathEscape(cfg.PhoneNumberID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", fmt.Errorf("whatsapp: build media upload request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+cfg.AccessToken)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")

	client := d.apiHTTPClient()
	resp, err := client.Do(req)
	if err != nil {
		return "", wrapWhatsAppHTTPFailure("media upload", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", readWhatsAppAPIError("media upload", resp)
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxWhatsAppMetaBodyBytes))
	if err != nil {
		return "", fmt.Errorf("whatsapp: read media upload response: %w", err)
	}

	var parsed struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("whatsapp: decode media upload response: %w", err)
	}

	mediaID := strings.TrimSpace(parsed.ID)
	if mediaID == "" {
		return "", errors.New("whatsapp: media upload response missing id")
	}

	return mediaID, nil
}

func (d *WhatsAppDriver) postMessage(
	ctx context.Context,
	baseURL string,
	apiVersion string,
	cfg WhatsAppConfig,
	payload whatsAppMessageRequest,
) (string, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("whatsapp: encode message payload: %w", err)
	}

	endpoint := fmt.Sprintf("%s/%s/%s/messages", baseURL, url.PathEscape(apiVersion), url.PathEscape(cfg.PhoneNumberID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return "", fmt.Errorf("whatsapp: build message request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+cfg.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	client := d.apiHTTPClient()
	resp, err := client.Do(req)
	if err != nil {
		return "", wrapWhatsAppHTTPFailure("send message", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", readWhatsAppAPIError("send message", resp)
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxWhatsAppMetaBodyBytes))
	if err != nil {
		return "", fmt.Errorf("whatsapp: read send message response: %w", err)
	}

	var parsed struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("whatsapp: decode send message response: %w", err)
	}

	if len(parsed.Messages) == 0 {
		return "", errors.New("whatsapp: response missing messages")
	}

	wamid := strings.TrimSpace(parsed.Messages[0].ID)
	if wamid == "" {
		return "", errors.New("whatsapp: response missing message id")
	}

	return wamid, nil
}

func (d *WhatsAppDriver) fetchMediaMetadata(
	ctx context.Context,
	baseURL string,
	apiVersion string,
	accessToken string,
	mediaID string,
) (whatsAppMediaMetadataResponse, error) {
	endpoint := fmt.Sprintf("%s/%s/%s", baseURL, url.PathEscape(apiVersion), url.PathEscape(mediaID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return whatsAppMediaMetadataResponse{}, fmt.Errorf("whatsapp: build media metadata request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	client := d.apiHTTPClient()
	resp, err := client.Do(req)
	if err != nil {
		return whatsAppMediaMetadataResponse{}, wrapWhatsAppHTTPFailure("media metadata lookup", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return whatsAppMediaMetadataResponse{}, readWhatsAppAPIError("media metadata lookup", resp)
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxWhatsAppMetaBodyBytes))
	if err != nil {
		return whatsAppMediaMetadataResponse{}, fmt.Errorf("whatsapp: read media metadata response: %w", err)
	}

	var meta whatsAppMediaMetadataResponse
	if err := json.Unmarshal(respBytes, &meta); err != nil {
		return whatsAppMediaMetadataResponse{}, fmt.Errorf("whatsapp: decode media metadata response: %w", err)
	}
	if strings.TrimSpace(meta.URL) == "" {
		return whatsAppMediaMetadataResponse{}, errors.New("whatsapp: media metadata response missing url")
	}

	return meta, nil
}

func (d *WhatsAppDriver) downloadValidatedMedia(
	ctx context.Context,
	rawURL string,
	accessToken string,
	allowlist appconfig.MediaHostAllowlist,
	maxBytes int64,
) (services.ValidatedAttachment, error) {
	initialURL, err := allowlist.ValidateURL(rawURL)
	if err != nil {
		return services.ValidatedAttachment{}, fmt.Errorf("whatsapp: media download URL rejected: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, initialURL.String(), nil)
	if err != nil {
		return services.ValidatedAttachment{}, fmt.Errorf("whatsapp: build media download request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	client := d.mediaDownloadHTTPClient(allowlist)
	resp, err := client.Do(req)
	if err != nil {
		return services.ValidatedAttachment{}, wrapWhatsAppHTTPFailure("media download", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return services.ValidatedAttachment{}, readWhatsAppAPIError("media download", resp)
	}
	if resp.ContentLength > maxBytes {
		return services.ValidatedAttachment{}, fmt.Errorf("whatsapp: media content length %d exceeds limit: %w", resp.ContentLength, services.ErrAttachmentTooLarge)
	}

	validator, err := services.NewAttachmentValidator(maxBytes)
	if err != nil {
		return services.ValidatedAttachment{}, err
	}

	limited := io.LimitReader(resp.Body, maxBytes+1)
	validated, err := validator.ReadAndValidate(limited, "whatsapp-media")
	if err != nil {
		return services.ValidatedAttachment{}, err
	}

	return validated, nil
}

func (d *WhatsAppDriver) apiHTTPClient() *http.Client {
	client := d.baseHTTPClient()
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return errors.New("whatsapp: redirects are not allowed on API requests")
	}

	return &client
}

func (d *WhatsAppDriver) mediaDownloadHTTPClient(allowlist appconfig.MediaHostAllowlist) *http.Client {
	client := d.baseHTTPClient()

	var prevCheckRedirect func(*http.Request, []*http.Request) error
	if d != nil && d.httpClient != nil {
		prevCheckRedirect = d.httpClient.CheckRedirect
	}

	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxWhatsAppRedirects {
			return errors.New("whatsapp: too many redirects during media download")
		}
		if req == nil || req.URL == nil {
			return fmt.Errorf("%w: missing redirect URL", appconfig.ErrDisallowedMediaHost)
		}
		if _, err := allowlist.ValidateURL(req.URL.String()); err != nil {
			return fmt.Errorf("whatsapp: media download redirect rejected: %w", err)
		}
		if len(via) > 0 && !isSameMediaOrigin(via[0].URL, req.URL) {
			req.Header.Del("Authorization")
		}
		if prevCheckRedirect != nil {
			return prevCheckRedirect(req, via)
		}

		return nil
	}

	return &client
}

func isSameMediaOrigin(initial, target *url.URL) bool {
	if initial == nil || target == nil {
		return false
	}
	if !strings.EqualFold(initial.Hostname(), target.Hostname()) {
		return false
	}

	return effectivePort(initial) == effectivePort(target)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

func (d *WhatsAppDriver) baseHTTPClient() http.Client {
	if d == nil || d.httpClient == nil {
		return http.Client{Timeout: DefaultWhatsAppHTTPTimeout}
	}

	copied := *d.httpClient
	if copied.Timeout <= 0 {
		copied.Timeout = DefaultWhatsAppHTTPTimeout
	}

	return copied
}

func (d *WhatsAppDriver) decryptInboxConfig(ctx context.Context, inb models.Inbox) (WhatsAppConfig, error) {
	if strings.TrimSpace(inb.EncryptedConfig) == "" {
		return WhatsAppConfig{}, errors.New("whatsapp: inbox configuration is missing")
	}

	cfg, err := DecryptWhatsAppConfig(ctx, inb.EncryptedConfig)
	if err != nil {
		return WhatsAppConfig{}, errors.New("whatsapp: failed to decrypt inbox configuration")
	}

	return cfg, nil
}

func (d *WhatsAppDriver) resolveBaseURL() (string, error) {
	raw := DefaultWhatsAppBaseURL
	if d != nil && strings.TrimSpace(d.baseURL) != "" {
		raw = strings.TrimSpace(d.baseURL)
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("whatsapp: invalid base URL: %w", err)
	}
	if u.User != nil {
		return "", errors.New("whatsapp: base URL must not contain userinfo")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("whatsapp: base URL must not contain query or fragment")
	}

	hostname := u.Hostname()
	if hostname == "" {
		return "", errors.New("whatsapp: base URL host is required")
	}

	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !isLoopbackHostname(hostname) {
			return "", errors.New("whatsapp: non-loopback base URL must use https")
		}
	default:
		return "", fmt.Errorf("whatsapp: unsupported base URL scheme %q", u.Scheme)
	}

	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

func (d *WhatsAppDriver) resolveAPIVersion(ctx context.Context, configVersion string) (string, error) {
	version := strings.TrimSpace(configVersion)
	if version == "" && d != nil {
		version = strings.TrimSpace(d.apiVersion)
	}
	if version == "" {
		if mediaCfg := lookupMediaConfig(ctx); mediaCfg != nil {
			version = strings.TrimSpace(mediaCfg.WhatsAppAPIVersion)
		}
	}
	if version == "" {
		version = appconfig.DefaultWhatsAppAPIVersion
	}
	if !isValidWhatsAppAPIVersion(version) {
		return "", fmt.Errorf("whatsapp: invalid api_version %q", version)
	}

	return version, nil
}

func (d *WhatsAppDriver) resolveMediaHostAllowlist(ctx context.Context) (appconfig.MediaHostAllowlist, error) {
	if d != nil && d.mediaHostAllowlist != nil && !d.mediaHostAllowlist.IsZero() {
		return *d.mediaHostAllowlist, nil
	}
	if mediaCfg := lookupMediaConfig(ctx); mediaCfg != nil && len(mediaCfg.WhatsAppMediaAllowedHosts) > 0 {
		return mediaCfg.MediaHostAllowlist()
	}

	return appconfig.MediaHostAllowlistFromEnv(nil)
}

func (d *WhatsAppDriver) resolveMaxAttachmentBytes(ctx context.Context) (int64, error) {
	if d != nil && d.maxAttachmentBytes > 0 {
		return d.maxAttachmentBytes, nil
	}
	if mediaCfg := lookupMediaConfig(ctx); mediaCfg != nil && mediaCfg.MaxAttachmentBytes > 0 {
		return mediaCfg.MaxAttachmentBytes, nil
	}

	return services.MaxAttachmentBytes()
}

func (d *WhatsAppDriver) resolveMediaStorage(ctx context.Context) services.MediaStorage {
	if d != nil && d.storage != nil {
		return d.storage
	}
	if mediaCfg := lookupMediaConfig(ctx); mediaCfg != nil {
		return mediaCfg.Storage
	}

	return nil
}

func lookupMediaConfig(ctx context.Context) (cfg *appconfig.Media) {
	if ctx == nil {
		return nil
	}

	defer func() {
		if recover() != nil {
			cfg = nil
		}
	}()

	return appconfig.MediaFrom(ctx)
}

type whatsAppMediaMetadataResponse struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	MimeType string `json:"mime_type"`
	SHA256   string `json:"sha256"`
	FileSize int64  `json:"file_size"`
}

type whatsAppMessageRequest struct {
	MessagingProduct string                   `json:"messaging_product"`
	RecipientType    string                   `json:"recipient_type"`
	To               string                   `json:"to"`
	Type             string                   `json:"type"`
	Text             *whatsAppTextPayload     `json:"text,omitempty"`
	Image            *whatsAppMediaPayload    `json:"image,omitempty"`
	Audio            *whatsAppAudioPayload    `json:"audio,omitempty"`
	Video            *whatsAppMediaPayload    `json:"video,omitempty"`
	Document         *whatsAppDocumentPayload `json:"document,omitempty"`
}

type whatsAppTextPayload struct {
	PreviewURL bool   `json:"preview_url"`
	Body       string `json:"body"`
}

type whatsAppMediaPayload struct {
	ID      string `json:"id"`
	Caption string `json:"caption,omitempty"`
}

type whatsAppAudioPayload struct {
	ID string `json:"id"`
}

type whatsAppDocumentPayload struct {
	ID       string `json:"id"`
	Filename string `json:"filename,omitempty"`
	Caption  string `json:"caption,omitempty"`
}

func buildMediaMessageRequest(recipient, mediaID, mimeType, filename, caption string) (string, whatsAppMessageRequest) {
	trimmedCaption := strings.TrimSpace(caption)
	if trimmedCaption == "" {
		caption = ""
	}

	req := whatsAppMessageRequest{
		MessagingProduct: "whatsapp",
		RecipientType:    "individual",
		To:               recipient,
	}

	baseMIME := normalizeDeclaredMIME(mimeType)
	switch {
	case strings.HasPrefix(baseMIME, "image/"):
		req.Type = "image"
		req.Image = &whatsAppMediaPayload{ID: mediaID, Caption: caption}
	case strings.HasPrefix(baseMIME, "audio/"), baseMIME == "application/ogg":
		req.Type = "audio"
		req.Audio = &whatsAppAudioPayload{ID: mediaID}
	case strings.HasPrefix(baseMIME, "video/"):
		req.Type = "video"
		req.Video = &whatsAppMediaPayload{ID: mediaID, Caption: caption}
	default:
		req.Type = "document"
		req.Document = &whatsAppDocumentPayload{
			ID:       mediaID,
			Filename: filename,
			Caption:  caption,
		}
	}

	return req.Type, req
}

func validateWhatsAppSendConfig(cfg WhatsAppConfig) error {
	if !isValidWhatsAppPathSegment(cfg.PhoneNumberID) {
		return errors.New("whatsapp: valid phone_number_id is required")
	}
	if strings.TrimSpace(cfg.AccessToken) == "" {
		return errors.New("whatsapp: access token is required")
	}

	return nil
}

func resolveWhatsAppRecipient(msg OutboundMessage) string {
	candidates := []*string{
		msg.Contact.Phone,
		msg.Contact.ExternalID,
	}
	if msg.Conversation.Contact != nil {
		candidates = append(candidates, msg.Conversation.Contact.Phone, msg.Conversation.Contact.ExternalID)
	}
	candidates = append(candidates, msg.Conversation.ExternalThreadID)

	for _, candidate := range candidates {
		if candidate != nil {
			if trimmed := strings.TrimSpace(*candidate); trimmed != "" {
				return trimmed
			}
		}
	}

	return ""
}

func readWhatsAppAPIError(op string, resp *http.Response) error {
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxWhatsAppErrorBodyBytes))

	var apiErr struct {
		Error struct {
			Message      string `json:"message"`
			Type         string `json:"type"`
			Code         int    `json:"code"`
			ErrorSubcode int    `json:"error_subcode"`
		} `json:"error"`
	}
	if len(bodyBytes) > 0 && json.Unmarshal(bodyBytes, &apiErr) == nil && strings.TrimSpace(apiErr.Error.Message) != "" {
		if apiErr.Error.Type != "" || apiErr.Error.Code != 0 {
			return fmt.Errorf(
				"whatsapp: %s failed with status %d (type=%s code=%d): %s",
				op,
				resp.StatusCode,
				strings.TrimSpace(apiErr.Error.Type),
				apiErr.Error.Code,
				strings.TrimSpace(apiErr.Error.Message),
			)
		}
		return fmt.Errorf("whatsapp: %s failed with status %d: %s", op, resp.StatusCode, strings.TrimSpace(apiErr.Error.Message))
	}

	snippet := strings.Join(strings.Fields(string(bodyBytes)), " ")
	if snippet == "" {
		return fmt.Errorf("whatsapp: %s failed with status %d", op, resp.StatusCode)
	}

	return fmt.Errorf("whatsapp: %s failed with status %d: %s", op, resp.StatusCode, snippet)
}

func wrapWhatsAppHTTPFailure(op string, err error) error {
	if err == nil {
		return nil
	}

	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		cause := preserveSafeWhatsAppSentinel(urlErr.Err)
		if cause != nil {
			return fmt.Errorf("whatsapp: %s failed: %w", op, cause)
		}
		return fmt.Errorf("whatsapp: %s failed: %s", op, sanitizeWhatsAppText(urlErr.Err.Error()))
	}

	if cause := preserveSafeWhatsAppSentinel(err); cause != nil {
		return fmt.Errorf("whatsapp: %s failed: %w", op, cause)
	}

	return fmt.Errorf("whatsapp: %s failed: %s", op, err.Error())
}

type sanitizedWhatsAppError struct {
	msg   string
	cause error
}

func (e sanitizedWhatsAppError) Error() string { return e.msg }
func (e sanitizedWhatsAppError) Unwrap() error { return e.cause }

func sanitizeWhatsAppError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}

	msg := sanitizeWhatsAppText(err.Error(), secrets...)
	cause := preserveSafeWhatsAppSentinel(err)
	if cause == nil {
		return errors.New(msg)
	}

	return sanitizedWhatsAppError{
		msg:   msg,
		cause: cause,
	}
}

func preserveSafeWhatsAppSentinel(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, services.ErrAttachmentTooLarge):
		return services.ErrAttachmentTooLarge
	case errors.Is(err, services.ErrEmptyAttachment):
		return services.ErrEmptyAttachment
	case errors.Is(err, services.ErrDisguisedHTML):
		return services.ErrDisguisedHTML
	case errors.Is(err, services.ErrDisguisedExecutable):
		return services.ErrDisguisedExecutable
	case errors.Is(err, services.ErrDisallowedAttachmentType):
		return services.ErrDisallowedAttachmentType
	case errors.Is(err, services.ErrInvalidMaxAttachmentBytes):
		return services.ErrInvalidMaxAttachmentBytes
	case errors.Is(err, appconfig.ErrDisallowedMediaHost):
		return appconfig.ErrDisallowedMediaHost
	case errors.Is(err, appconfig.ErrInvalidMediaHostAllowlist):
		return appconfig.ErrInvalidMediaHostAllowlist
	case errors.Is(err, ErrUnknownChannel):
		return ErrUnknownChannel
	default:
		return nil
	}
}

func sanitizeWhatsAppText(raw string, secrets ...string) string {
	msg := raw

	sorted := append([]string(nil), secrets...)
	sort.Slice(sorted, func(i, j int) bool {
		if len(sorted[i]) != len(sorted[j]) {
			return len(sorted[i]) > len(sorted[j])
		}
		return sorted[i] < sorted[j]
	})

	for _, secret := range sorted {
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "[REDACTED]")
		}
	}

	msg = waURLUserInfoPattern.ReplaceAllString(msg, "${1}[REDACTED]@")
	msg = waAuthHeaderPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = waBearerBasicPattern.ReplaceAllString(msg, "${1} [REDACTED]")
	msg = waJSONSecretPattern.ReplaceAllString(msg, `${1}"[REDACTED]"`)
	msg = waKVSecretPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = strings.Join(strings.Fields(msg), " ")

	if msg == "" {
		return defaultWhatsAppErrorDetail
	}
	if utf8.RuneCountInString(msg) <= maxWhatsAppErrorRunes {
		return msg
	}

	runes := []rune(msg)
	return string(runes[:maxWhatsAppErrorRunes-3]) + "..."
}

func collectWhatsAppInboxSecrets(ctx context.Context, inb models.Inbox, cfg WhatsAppConfig) []string {
	seen := map[string]struct{}{}
	add := func(val string, minLen int) {
		trimmed := strings.TrimSpace(val)
		if len(val) >= minLen {
			seen[val] = struct{}{}
		}
		if len(trimmed) >= minLen {
			seen[trimmed] = struct{}{}
		}
	}

	add(inb.EncryptedConfig, 6)
	add(inb.WebhookSecret, 6)
	if ctx != nil && strings.TrimSpace(inb.WebhookSecret) != "" {
		if plainSecret, err := DecryptWebhookSecret(ctx, inb.WebhookSecret); err == nil {
			add(plainSecret, 3)
		}
	}
	for _, s := range collectWhatsAppConfigSecrets(cfg) {
		add(s, 3)
	}

	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	return out
}

func collectWhatsAppConfigSecrets(cfg WhatsAppConfig) []string {
	var out []string
	for _, candidate := range []string{cfg.AccessToken, cfg.AppSecret, cfg.VerifyToken} {
		if trimmed := strings.TrimSpace(candidate); len(trimmed) >= 3 {
			out = append(out, candidate, trimmed)
		}
	}
	return out
}

func isValidWhatsAppPathSegment(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, "/\\?# \t\r\n") {
		return false
	}
	for _, r := range trimmed {
		if r < 0x21 || r == 0x7f {
			return false
		}
	}

	return true
}

func isLoopbackHostname(hostname string) bool {
	h := strings.ToLower(strings.TrimSpace(hostname))
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}

	return false
}

func normalizeDeclaredMIME(raw string) string {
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

func escapeMultipartParam(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}
