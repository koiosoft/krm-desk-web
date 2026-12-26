package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/inbox"
	"app/jobs"
	"app/models"
	"app/services"
)

// MaxBodyBytes bounds webhook POST payloads to 2 MB before JSON decoding.
const MaxBodyBytes = 2 << 20

const (
	whatsAppHubModeSubscribe = "subscribe"
	whatsAppWebhookObject    = "whatsapp_business_account"
	hubSignaturePrefix       = "sha256="
)

var errBodyTooLarge = errors.New("webhook: request body exceeds 2 MB limit")

type resolvedEndpoint struct {
	InboxID    int64  `db:"inbox_id"`
	TenantID   int64  `db:"tenant_id"`
	TenantUUID string `db:"tenant_uuid"`
	InboxUUID  string `db:"inbox_uuid"`
	Channel    string `db:"channel"`

	// Identity fields come from the resolved inbox's decrypted WhatsApp config
	// and gate which webhook items may be queued for this endpoint.
	PhoneNumberID string
	WABAID        string
}

// Verify handles GET /webhooks/{channel}/{tenant_uuid}/{inbox_uuid} for channel
// verification challenges such as WhatsApp Cloud API hub.verify_token checks.
func Verify(r *web.Request) *web.Response {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	endpoint, ok, err := resolveEndpoint(r)
	if err != nil {
		return web.Fail(err)
	}
	if !ok || endpoint.Channel != models.InboxChannelWhatsApp {
		return web.Abort(http.StatusNotFound)
	}

	query := r.URL.Query()
	mode := query.Get("hub.mode")
	providedToken := query.Get("hub.verify_token")
	challenge := query.Get("hub.challenge")

	var (
		notFound  bool
		forbidden bool
	)

	err = (services.TenantContext{}).WithTenantOnlyTx(r, endpoint.TenantID, func(txCtx context.Context) error {
		inb, findErr := loadActiveInbox(txCtx, endpoint)
		if findErr != nil {
			if db.IsNotFound(findErr) {
				notFound = true
				return nil
			}
			return findErr
		}

		if strings.TrimSpace(inb.EncryptedConfig) == "" {
			forbidden = true
			return nil
		}

		cfg, decErr := inbox.DecryptWhatsAppConfig(txCtx, inb.EncryptedConfig)
		if decErr != nil {
			return decErr
		}

		if mode != whatsAppHubModeSubscribe || cfg.VerifyToken == "" || !hmac.Equal([]byte(providedToken), []byte(cfg.VerifyToken)) {
			forbidden = true
			return nil
		}

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	if notFound {
		return web.Abort(http.StatusNotFound)
	}
	if forbidden {
		return web.Abort(http.StatusForbidden)
	}

	return web.Text(challenge)
}

// Receive handles POST /webhooks/{channel}/{tenant_uuid}/{inbox_uuid},
// enforcing the 2 MB raw body limit, verifying X-Hub-Signature-256 before JSON
// parsing, and dispatching normalized jobs after the transaction commits.
func Receive(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	rawBody, err := readBoundedBody(r.Body, MaxBodyBytes)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) || web.StatusOf(err) == http.StatusRequestEntityTooLarge {
			return web.Abort(http.StatusRequestEntityTooLarge)
		}
		return web.Fail(err)
	}

	endpoint, ok, err := resolveEndpoint(r)
	if err != nil {
		return web.Fail(err)
	}
	if !ok || endpoint.Channel != models.InboxChannelWhatsApp {
		return web.Abort(http.StatusNotFound)
	}

	sigHeader := strings.TrimSpace(r.Header.Get("X-Hub-Signature-256"))

	var (
		notFound     bool
		unauthorized bool
		forbidden    bool
		badJSON      bool
	)

	var incomingJobs []jobs.ProcessIncomingMessageJob
	var statusJobs []jobs.ProcessWhatsAppStatusJob
	err = (services.TenantContext{}).WithTenantOnlyTx(r, endpoint.TenantID, func(txCtx context.Context) error {
		inb, findErr := loadActiveInbox(txCtx, endpoint)
		if findErr != nil {
			if db.IsNotFound(findErr) {
				notFound = true
				return nil
			}
			return findErr
		}

		if sigHeader == "" {
			unauthorized = true
			return nil
		}

		signingSecret, secErr := resolveWhatsAppSigningSecret(txCtx, inb)
		if secErr != nil {
			return secErr
		}
		if signingSecret == "" || !verifyHubSignature256(sigHeader, rawBody, signingSecret) {
			forbidden = true
			return nil
		}

		if len(bytes.TrimSpace(rawBody)) == 0 {
			return nil
		}

		var payload whatsAppWebhookPayload
		if unmarshalErr := json.Unmarshal(rawBody, &payload); unmarshalErr != nil {
			badJSON = true
			return nil
		}

		cfg, decErr := inbox.DecryptWhatsAppConfig(txCtx, inb.EncryptedConfig)
		if decErr != nil {
			return decErr
		}
		endpoint.PhoneNumberID = cfg.PhoneNumberID
		endpoint.WABAID = cfg.WABAID

		var incoming, status = normalizeWhatsAppPayload(endpoint, payload)
		incomingJobs = append(incomingJobs, incoming...)
		statusJobs = append(statusJobs, status...)

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	if notFound {
		return web.Abort(http.StatusNotFound)
	}
	if unauthorized {
		return web.Abort(http.StatusUnauthorized)
	}
	if forbidden {
		return web.Abort(http.StatusForbidden)
	}
	if badJSON {
		return web.Abort(http.StatusBadRequest)
	}

	queuedCount := 0
	for _, job := range incomingJobs {
		if _, err := queue.Dispatch(r, job); err != nil {
			return web.Fail(err)
		}
		queuedCount++
	}
	for _, job := range statusJobs {
		if _, err := queue.Dispatch(r, job); err != nil {
			return web.Fail(err)
		}
		queuedCount++
	}

	if queuedCount == 0 {
		return web.JSON(map[string]any{
			"status": "ok",
			"queued": 0,
		})
	}

	return web.JSON(map[string]any{
		"status": "accepted",
		"queued": queuedCount,
	}).WithStatus(http.StatusAccepted)
}

func resolveEndpoint(r *web.Request) (resolvedEndpoint, bool, error) {
	channel := strings.TrimSpace(r.PathValue("channel"))
	tenantUUID := strings.TrimSpace(r.PathValue("tenant_uuid"))
	inboxUUID := strings.TrimSpace(r.PathValue("inbox_uuid"))

	if channel == "" || !routing.UUID(tenantUUID) || !routing.UUID(inboxUUID) {
		return resolvedEndpoint{}, false, nil
	}

	endpoint, err := db.SelectOne[resolvedEndpoint](r, `
		SELECT
			we.inbox_id,
			we.tenant_id,
			wt.tenant_uuid::text AS tenant_uuid,
			we.inbox_uuid::text AS inbox_uuid,
			we.channel
		FROM webhook_endpoints we
		INNER JOIN webhook_tenants wt ON wt.tenant_id = we.tenant_id
		WHERE wt.tenant_uuid = ?
		  AND we.inbox_uuid = ?
		  AND we.channel = ?
		  AND wt.is_active = TRUE
		  AND we.is_active = TRUE
		  AND we.deleted_at IS NULL
	`, tenantUUID, inboxUUID, channel)
	if err != nil {
		if db.IsNotFound(err) {
			return resolvedEndpoint{}, false, nil
		}
		return resolvedEndpoint{}, false, fmt.Errorf("webhook: resolve endpoint: %w", err)
	}

	return endpoint, true, nil
}

func loadActiveInbox(ctx context.Context, endpoint resolvedEndpoint) (models.Inbox, error) {
	return model.Query[models.Inbox]().
		WhereEq("tenant_id", endpoint.TenantID).
		WhereEq("id", endpoint.InboxID).
		WhereEq("channel", endpoint.Channel).
		WhereEq("is_active", true).
		WhereNull("deleted_at").
		First(ctx)
}

func resolveWhatsAppSigningSecret(ctx context.Context, inb models.Inbox) (string, error) {
	if strings.TrimSpace(inb.EncryptedConfig) != "" {
		cfg, err := inbox.DecryptWhatsAppConfig(ctx, inb.EncryptedConfig)
		if err != nil {
			return "", err
		}
		if cfg.AppSecret != "" {
			return cfg.AppSecret, nil
		}
	}

	if strings.TrimSpace(inb.WebhookSecret) != "" {
		secret, err := inbox.DecryptWebhookSecret(ctx, inb.WebhookSecret)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(secret), nil
	}

	return "", nil
}

func verifyHubSignature256(header string, rawBody []byte, secret string) bool {
	if !strings.HasPrefix(header, hubSignaturePrefix) {
		return false
	}

	providedHex := strings.TrimPrefix(header, hubSignaturePrefix)
	providedMAC, err := hex.DecodeString(providedHex)
	if err != nil || len(providedMAC) != sha256.Size {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	expectedMAC := mac.Sum(nil)

	return hmac.Equal(providedMAC, expectedMAC)
}

func readBoundedBody(body io.Reader, maxBytes int64) ([]byte, error) {
	if body == nil || body == http.NoBody {
		return nil, nil
	}

	raw, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, errBodyTooLarge
	}

	return raw, nil
}

func normalizeWhatsAppPayload(endpoint resolvedEndpoint, payload whatsAppWebhookPayload) ([]jobs.ProcessIncomingMessageJob, []jobs.ProcessWhatsAppStatusJob) {
	if payload.Object != "" && payload.Object != whatsAppWebhookObject {
		return nil, nil
	}

	var (
		incoming []jobs.ProcessIncomingMessageJob
		statuses []jobs.ProcessWhatsAppStatusJob
	)

	for _, entry := range payload.Entry {
		if !entryMatchesInbox(entry, endpoint) {
			continue
		}

		for _, change := range entry.Changes {
			if change.Field != "" && change.Field != "messages" {
				continue
			}

			val := change.Value
			phoneNumberID := strings.TrimSpace(val.Metadata.PhoneNumberID)
			if !changeMatchesInbox(phoneNumberID, endpoint) {
				continue
			}

			contactNames := indexWhatsAppContacts(val.Contacts)
			displayPhone := strings.TrimSpace(val.Metadata.DisplayPhoneNumber)

			for _, msg := range val.Messages {
				if job, ok := normalizeWhatsAppMessage(endpoint, msg, contactNames, phoneNumberID, displayPhone); ok {
					incoming = append(incoming, job)
				}
			}

			for _, st := range val.Statuses {
				if job, ok := normalizeWhatsAppStatus(endpoint, st, phoneNumberID, displayPhone); ok {
					statuses = append(statuses, job)
				}
			}
		}
	}

	return incoming, statuses
}

func entryMatchesInbox(entry whatsAppWebhookEntry, endpoint resolvedEndpoint) bool {
	configuredWABAID := strings.TrimSpace(endpoint.WABAID)
	if configuredWABAID == "" {
		return true
	}

	entryID := strings.TrimSpace(entry.ID)
	if !isNumericString(entryID) || len(entryID) < 10 {
		return true
	}

	return entryID == configuredWABAID
}

func isNumericString(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func changeMatchesInbox(phoneNumberID string, endpoint resolvedEndpoint) bool {
	configured := strings.TrimSpace(endpoint.PhoneNumberID)
	if configured == "" || phoneNumberID == "" {
		return true
	}

	return phoneNumberID == configured
}

func indexWhatsAppContacts(contacts []whatsAppWebhookContact) map[string]string {
	if len(contacts) == 0 {
		return nil
	}

	names := make(map[string]string, len(contacts))
	for _, c := range contacts {
		waID := strings.TrimSpace(c.WAID)
		if waID == "" {
			continue
		}
		if name := strings.TrimSpace(c.Profile.Name); name != "" {
			names[waID] = name
		}
	}

	return names
}

func normalizeWhatsAppMessage(
	endpoint resolvedEndpoint,
	msg whatsAppWebhookMessage,
	contactNames map[string]string,
	phoneNumberID string,
	displayPhone string,
) (jobs.ProcessIncomingMessageJob, bool) {
	from := strings.TrimSpace(msg.From)
	if from == "" {
		return jobs.ProcessIncomingMessageJob{}, false
	}

	msgType := strings.ToLower(strings.TrimSpace(msg.Type))
	metadata := map[string]any{
		"provider":     "whatsapp",
		"message_type": msgType,
		"wa_id":        from,
	}
	if phoneNumberID != "" {
		metadata["phone_number_id"] = phoneNumberID
	}
	if displayPhone != "" {
		metadata["display_phone_number"] = displayPhone
	}
	if ts := strings.TrimSpace(msg.Timestamp); ts != "" {
		metadata["timestamp"] = ts
	}

	var body string
	switch msgType {
	case "text":
		if msg.Text == nil || strings.TrimSpace(msg.Text.Body) == "" {
			return jobs.ProcessIncomingMessageJob{}, false
		}
		body = msg.Text.Body
	case "image":
		if msg.Image == nil || strings.TrimSpace(msg.Image.ID) == "" {
			return jobs.ProcessIncomingMessageJob{}, false
		}
		body = strings.TrimSpace(msg.Image.Caption)
		if body == "" {
			body = "[image]"
		}
		applyMediaMetadata(metadata, msg.Image.ID, msg.Image.MimeType, msg.Image.SHA256, "")
	case "audio":
		if msg.Audio == nil || strings.TrimSpace(msg.Audio.ID) == "" {
			return jobs.ProcessIncomingMessageJob{}, false
		}
		body = "[audio]"
		applyMediaMetadata(metadata, msg.Audio.ID, msg.Audio.MimeType, msg.Audio.SHA256, "")
		if msg.Audio.Voice {
			metadata["voice"] = true
		}
	case "video":
		if msg.Video == nil || strings.TrimSpace(msg.Video.ID) == "" {
			return jobs.ProcessIncomingMessageJob{}, false
		}
		body = strings.TrimSpace(msg.Video.Caption)
		if body == "" {
			body = "[video]"
		}
		applyMediaMetadata(metadata, msg.Video.ID, msg.Video.MimeType, msg.Video.SHA256, "")
	case "document":
		if msg.Document == nil || strings.TrimSpace(msg.Document.ID) == "" {
			return jobs.ProcessIncomingMessageJob{}, false
		}
		filename := strings.TrimSpace(msg.Document.Filename)
		body = strings.TrimSpace(msg.Document.Caption)
		if body == "" {
			if filename != "" {
				body = "[document: " + filename + "]"
			} else {
				body = "[document]"
			}
		}
		applyMediaMetadata(metadata, msg.Document.ID, msg.Document.MimeType, msg.Document.SHA256, filename)
	default:
		return jobs.ProcessIncomingMessageJob{}, false
	}

	contactName := contactNames[from]
	if contactName == "" {
		contactName = from
	}

	phone := from
	extThreadID := from

	return jobs.ProcessIncomingMessageJob{
		TenantID:   endpoint.TenantID,
		TenantUUID: endpoint.TenantUUID,
		InboxID:    endpoint.InboxID,
		InboxUUID:  endpoint.InboxUUID,
		Contact: services.ContactInput{
			Name:  contactName,
			Phone: &phone,
		},
		ExternalThreadID:  &extThreadID,
		ExternalMessageID: optionalTrimmed(msg.ID),
		Body:              body,
		ChannelMetadata:   metadata,
	}, true
}

func applyMediaMetadata(metadata map[string]any, mediaID, mimeType, sha256Sum, filename string) {
	if id := strings.TrimSpace(mediaID); id != "" {
		metadata["whatsapp_media_id"] = id
	}
	if mt := strings.TrimSpace(mimeType); mt != "" {
		metadata["whatsapp_media_mime_type"] = mt
	}
	if sum := strings.TrimSpace(sha256Sum); sum != "" {
		metadata["whatsapp_media_sha256"] = sum
	}
	if filename != "" {
		metadata["whatsapp_media_filename"] = filename
	}
}

func normalizeWhatsAppStatus(
	endpoint resolvedEndpoint,
	st whatsAppWebhookStatus,
	phoneNumberID string,
	displayPhone string,
) (jobs.ProcessWhatsAppStatusJob, bool) {
	extMsgID := strings.TrimSpace(st.ID)
	status := strings.ToLower(strings.TrimSpace(st.Status))
	if extMsgID == "" {
		return jobs.ProcessWhatsAppStatusJob{}, false
	}

	switch status {
	case "sent", "delivered", "read", "failed":
	default:
		return jobs.ProcessWhatsAppStatusJob{}, false
	}

	metadata := map[string]any{
		"provider":        "whatsapp",
		"whatsapp_status": status,
	}
	if phoneNumberID != "" {
		metadata["phone_number_id"] = phoneNumberID
	}
	if displayPhone != "" {
		metadata["display_phone_number"] = displayPhone
	}

	var (
		errCode int
		errMsg  *string
	)
	if len(st.Errors) > 0 {
		errCode = st.Errors[0].Code
		errMsg = formatWhatsAppStatusError(st.Errors[0])
	}

	return jobs.ProcessWhatsAppStatusJob{
		TenantID:          endpoint.TenantID,
		TenantUUID:        endpoint.TenantUUID,
		InboxID:           endpoint.InboxID,
		InboxUUID:         endpoint.InboxUUID,
		ExternalMessageID: extMsgID,
		Status:            status,
		RecipientID:       strings.TrimSpace(st.RecipientID),
		Timestamp:         strings.TrimSpace(st.Timestamp),
		ErrorCode:         errCode,
		ErrorMessage:      errMsg,
		ChannelMetadata:   metadata,
	}, true
}

func formatWhatsAppStatusError(we whatsAppWebhookError) *string {
	parts := make([]string, 0, 3)
	if title := strings.TrimSpace(we.Title); title != "" {
		parts = append(parts, title)
	}
	if msg := strings.TrimSpace(we.Message); msg != "" && msg != strings.TrimSpace(we.Title) {
		parts = append(parts, msg)
	}
	if details := strings.TrimSpace(we.ErrorData.Details); details != "" {
		parts = append(parts, details)
	}
	if len(parts) == 0 && we.Code == 0 {
		return nil
	}

	summary := strings.Join(parts, ": ")
	if summary == "" {
		summary = fmt.Sprintf("whatsapp error %d", we.Code)
	} else if we.Code != 0 {
		summary = fmt.Sprintf("%s (code %d)", summary, we.Code)
	}

	return &summary
}

func optionalTrimmed(raw string) *string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}

type whatsAppWebhookPayload struct {
	Object string                 `json:"object"`
	Entry  []whatsAppWebhookEntry `json:"entry"`
}

type whatsAppWebhookEntry struct {
	ID      string                  `json:"id"`
	Changes []whatsAppWebhookChange `json:"changes"`
}

type whatsAppWebhookChange struct {
	Field string               `json:"field"`
	Value whatsAppWebhookValue `json:"value"`
}

type whatsAppWebhookValue struct {
	MessagingProduct string                   `json:"messaging_product"`
	Metadata         whatsAppWebhookMetadata  `json:"metadata"`
	Contacts         []whatsAppWebhookContact `json:"contacts"`
	Messages         []whatsAppWebhookMessage `json:"messages"`
	Statuses         []whatsAppWebhookStatus  `json:"statuses"`
}

type whatsAppWebhookMetadata struct {
	DisplayPhoneNumber string `json:"display_phone_number"`
	PhoneNumberID      string `json:"phone_number_id"`
}

type whatsAppWebhookContact struct {
	Profile struct {
		Name string `json:"name"`
	} `json:"profile"`
	WAID string `json:"wa_id"`
}

type whatsAppWebhookMessage struct {
	From      string                   `json:"from"`
	ID        string                   `json:"id"`
	Timestamp string                   `json:"timestamp"`
	Type      string                   `json:"type"`
	Text      *whatsAppWebhookText     `json:"text,omitempty"`
	Image     *whatsAppWebhookMedia    `json:"image,omitempty"`
	Audio     *whatsAppWebhookAudio    `json:"audio,omitempty"`
	Video     *whatsAppWebhookMedia    `json:"video,omitempty"`
	Document  *whatsAppWebhookDocument `json:"document,omitempty"`
}

type whatsAppWebhookText struct {
	Body string `json:"body"`
}

type whatsAppWebhookMedia struct {
	ID       string `json:"id"`
	MimeType string `json:"mime_type"`
	SHA256   string `json:"sha256"`
	Caption  string `json:"caption"`
}

type whatsAppWebhookAudio struct {
	ID       string `json:"id"`
	MimeType string `json:"mime_type"`
	SHA256   string `json:"sha256"`
	Voice    bool   `json:"voice"`
}

type whatsAppWebhookDocument struct {
	ID       string `json:"id"`
	MimeType string `json:"mime_type"`
	SHA256   string `json:"sha256"`
	Caption  string `json:"caption"`
	Filename string `json:"filename"`
}

type whatsAppWebhookStatus struct {
	ID          string                 `json:"id"`
	Status      string                 `json:"status"`
	Timestamp   string                 `json:"timestamp"`
	RecipientID string                 `json:"recipient_id"`
	Errors      []whatsAppWebhookError `json:"errors"`
}

type whatsAppWebhookError struct {
	Code      int    `json:"code"`
	Title     string `json:"title"`
	Message   string `json:"message"`
	ErrorData struct {
		Details string `json:"details"`
	} `json:"error_data"`
}
