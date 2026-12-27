package inbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/db"

	appconfig "app/config"
	"app/models"
	"app/services"
)

func buildEncryptedWhatsAppInbox(t *testing.T, ctx context.Context, cfg WhatsAppConfig) (models.Inbox, string) {
	t.Helper()

	inb := models.Inbox{
		ID:       101,
		TenantID: 1,
		UUID:     "10000000-0000-4000-8000-000000000101",
		Name:     "WhatsApp Support",
		Channel:  ChannelWhatsApp,
		IsActive: true,
	}
	webhookSecret, err := PrepareCreateWhatsApp(ctx, &inb, cfg)
	if err != nil {
		t.Fatalf("PrepareCreateWhatsApp error = %v", err)
	}

	return inb, webhookSecret
}

func TestWhatsAppDriverRegisteredAndSupportsTextSending(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newCryptTestClient(t, appKey)
	ctx := client.Context()

	driver, err := Driver(ChannelWhatsApp)
	if err != nil {
		t.Fatalf("Driver(%q) error = %v", ChannelWhatsApp, err)
	}
	if _, ok := driver.(*WhatsAppDriver); !ok {
		t.Fatalf("Driver(%q) = %T, want *WhatsAppDriver", ChannelWhatsApp, driver)
	}

	inb, _ := buildEncryptedWhatsAppInbox(t, ctx, WhatsAppConfig{
		PhoneNumberID: "1029384756",
		AccessToken:   "EAA-secret-access-token-123",
		VerifyToken:   "verify-secret-456",
		APIVersion:    "v21.0",
		AppSecret:     "app-secret-789",
	})

	var (
		gotMethod string
		gotPath   string
		gotAuth   string
		gotBody   map[string]any
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","contacts":[{"input":"5215551234567","wa_id":"5215551234567"}],"messages":[{"id":"wamid.HBgNNTIxNTU1MTIzNDU2NxUCABEYEjE"}]}`))
	}))
	defer server.Close()

	waDriver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(server.Client()),
		WithWhatsAppBaseURL(server.URL),
	)

	phone := "5215551234567"
	res, err := waDriver.Send(ctx, OutboundMessage{
		Inbox: inb,
		Conversation: models.Conversation{
			ID:       201,
			TenantID: 1,
			InboxID:  inb.ID,
		},
		Contact: models.Contact{
			ID:       301,
			TenantID: 1,
			Phone:    &phone,
		},
		Message: models.Message{
			ID:             401,
			TenantID:       1,
			ConversationID: 201,
			Body:           "Hello from KRM Desk",
		},
	})
	if err != nil {
		t.Fatalf("Send text error = %v", err)
	}
	if res.Stub {
		t.Fatal("expected res.Stub = false for WhatsAppDriver")
	}
	if res.Channel != ChannelWhatsApp {
		t.Fatalf("res.Channel = %q, want %q", res.Channel, ChannelWhatsApp)
	}
	if res.ExternalMessageID == nil || *res.ExternalMessageID != "wamid.HBgNNTIxNTU1MTIzNDU2NxUCABEYEjE" {
		t.Fatalf("res.ExternalMessageID = %v, want wamid.HBgNNTIxNTU1MTIzNDU2NxUCABEYEjE", res.ExternalMessageID)
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/v21.0/1029384756/messages" {
		t.Fatalf("path = %q, want /v21.0/1029384756/messages", gotPath)
	}
	if gotAuth != "Bearer EAA-secret-access-token-123" {
		t.Fatalf("Authorization = %q, want Bearer token", gotAuth)
	}
	if gotBody["messaging_product"] != "whatsapp" || gotBody["recipient_type"] != "individual" {
		t.Fatalf("unexpected messaging envelope: %#v", gotBody)
	}
	if gotBody["to"] != "5215551234567" || gotBody["type"] != "text" {
		t.Fatalf("unexpected request JSON: %#v", gotBody)
	}
	textObj, _ := gotBody["text"].(map[string]any)
	if textObj["body"] != "Hello from KRM Desk" || textObj["preview_url"] != false {
		t.Fatalf("unexpected text payload: %#v", textObj)
	}
	if res.ChannelMetadata["whatsapp_message_id"] != "wamid.HBgNNTIxNTU1MTIzNDU2NxUCABEYEjE" {
		t.Fatalf("ChannelMetadata[whatsapp_message_id] = %v, want wamid.HBgNNTIxNTU1MTIzNDU2NxUCABEYEjE", res.ChannelMetadata["whatsapp_message_id"])
	}

	rawMeta, _ := json.Marshal(res.ChannelMetadata)
	for _, secret := range []string{"EAA-secret-access-token-123", "verify-secret-456", "app-secret-789"} {
		if strings.Contains(string(rawMeta), secret) {
			t.Fatalf("ChannelMetadata leaked secret %q: %s", secret, string(rawMeta))
		}
	}

	// Missing or blank wamid in /messages response must fail explicitly.
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{name: "empty_messages", body: `{"messaging_product":"whatsapp","messages":[]}`, want: "missing messages"},
		{name: "blank_wamid", body: `{"messaging_product":"whatsapp","messages":[{"id":"  "}]}`, want: "missing message id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			badServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer badServer.Close()

			badDriver := NewWhatsAppDriver(
				WithWhatsAppHTTPClient(badServer.Client()),
				WithWhatsAppBaseURL(badServer.URL),
			)
			_, err := badDriver.Send(ctx, OutboundMessage{
				Inbox:   inb,
				Contact: models.Contact{Phone: &phone},
				Message: models.Message{Body: "Hello"},
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Send error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestWhatsAppDriverSingleAttachmentUploadThenMessageAndRejectsMultiple(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newCryptTestClient(t, appKey)
	ctx := client.Context()

	inb, _ := buildEncryptedWhatsAppInbox(t, ctx, WhatsAppConfig{
		PhoneNumberID: "99887766",
		AccessToken:   "EAA-media-token-xyz",
		VerifyToken:   "verify-token-xyz",
	})

	var (
		mu             sync.Mutex
		requestOrder   []string
		requestAuths   []string
		mediaProduct   string
		mediaFieldType string
		mediaFilename  string
		mediaPartType  string
		mediaPayload   []byte
		messagePayload map[string]any
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		requestOrder = append(requestOrder, r.Method+" "+r.URL.Path)
		requestAuths = append(requestAuths, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/v21.0/99887766/media":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Fatalf("ParseMultipartForm error = %v", err)
			}
			mediaProduct = r.FormValue("messaging_product")
			mediaFieldType = r.FormValue("type")
			file, header, err := r.FormFile("file")
			if err != nil {
				t.Fatalf("FormFile(file) error = %v", err)
			}
			defer func() { _ = file.Close() }()
			mediaFilename = header.Filename
			mediaPartType = header.Header.Get("Content-Type")
			mediaPayload, _ = io.ReadAll(file)
			_, _ = w.Write([]byte(`{"id":"wa-media-id-555"}`))
		case "/v21.0/99887766/messages":
			if err := json.NewDecoder(r.Body).Decode(&messagePayload); err != nil {
				t.Fatalf("decode /messages body: %v", err)
			}
			_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","messages":[{"id":"wamid.media.999"}]}`))
		default:
			t.Fatalf("unexpected request path: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	storage, err := services.NewLocalMediaStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalMediaStorage error = %v", err)
	}
	pdfBytes := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF\n")
	storagePath := "tenants/1/conversations/201/invoice.pdf"
	if err := storage.Save(ctx, storagePath, bytes.NewReader(pdfBytes)); err != nil {
		t.Fatalf("storage.Save error = %v", err)
	}

	waDriver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(server.Client()),
		WithWhatsAppBaseURL(server.URL),
		WithWhatsAppMediaStorage(storage),
	)

	extThread := "5215559876543"
	res, err := waDriver.Send(ctx, OutboundMessage{
		Inbox: inb,
		Conversation: models.Conversation{
			ID:               201,
			TenantID:         1,
			InboxID:          inb.ID,
			ExternalThreadID: &extThread,
		},
		Message: models.Message{
			ID:             402,
			TenantID:       1,
			ConversationID: 201,
			Body:           "Attached invoice",
		},
		Attachments: []OutboundAttachment{
			{
				UUID:             "90000000-0000-4000-8000-000000000001",
				OriginalFilename: "../evil/../../invoice;1.pdf",
				MimeType:         "application/pdf",
				SizeBytes:        int64(len(pdfBytes)),
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      storagePath,
				Status:           models.AttachmentStatusReady,
			},
		},
	})
	if err != nil {
		t.Fatalf("Send attachment error = %v", err)
	}

	wantOrder := []string{
		"POST /v21.0/99887766/media",
		"POST /v21.0/99887766/messages",
	}
	if len(requestOrder) != 2 || requestOrder[0] != wantOrder[0] || requestOrder[1] != wantOrder[1] {
		t.Fatalf("requestOrder = %v, want %v", requestOrder, wantOrder)
	}
	for i, auth := range requestAuths {
		if auth != "Bearer EAA-media-token-xyz" {
			t.Fatalf("request[%d] Authorization = %q, want Bearer token", i, auth)
		}
	}
	if mediaProduct != "whatsapp" {
		t.Fatalf("media messaging_product = %q, want whatsapp", mediaProduct)
	}
	if mediaFieldType != "application/pdf" || mediaPartType != "application/pdf" {
		t.Fatalf("media mime mismatch: field=%q part=%q", mediaFieldType, mediaPartType)
	}
	if mediaFilename != "invoice_1.pdf" {
		t.Fatalf("sanitized mediaFilename = %q, want invoice_1.pdf", mediaFilename)
	}
	if !bytes.Equal(mediaPayload, pdfBytes) {
		t.Fatalf("uploaded media bytes mismatch")
	}
	if messagePayload["type"] != "document" || messagePayload["to"] != extThread {
		t.Fatalf("unexpected /messages payload: %#v", messagePayload)
	}
	docObj, _ := messagePayload["document"].(map[string]any)
	if docObj["id"] != "wa-media-id-555" || docObj["filename"] != "invoice_1.pdf" || docObj["caption"] != "Attached invoice" {
		t.Fatalf("unexpected document payload: %#v", docObj)
	}
	if res.ExternalMessageID == nil || *res.ExternalMessageID != "wamid.media.999" {
		t.Fatalf("ExternalMessageID = %v, want wamid.media.999", res.ExternalMessageID)
	}
	if res.ChannelMetadata["whatsapp_media_id"] != "wa-media-id-555" {
		t.Fatalf("whatsapp_media_id = %v, want wa-media-id-555", res.ChannelMetadata["whatsapp_media_id"])
	}
	if res.ChannelMetadata["media_type"] != "document" {
		t.Fatalf("media_type = %v, want document", res.ChannelMetadata["media_type"])
	}

	// Multiple outgoing attachments must be rejected before any HTTP request is issued.
	beforeCalls := len(requestOrder)
	_, err = waDriver.Send(ctx, OutboundMessage{
		Inbox: inb,
		Conversation: models.Conversation{
			ID:               201,
			TenantID:         1,
			InboxID:          inb.ID,
			ExternalThreadID: &extThread,
		},
		Message: models.Message{Body: "Two files"},
		Attachments: []OutboundAttachment{
			{OriginalFilename: "a.png", MimeType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("a", 24))},
			{OriginalFilename: "b.png", MimeType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("b", 24))},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "multiple outgoing attachments") {
		t.Fatalf("expected multiple outgoing attachments error, got %v", err)
	}
	if len(requestOrder) != beforeCalls {
		t.Fatalf("expected no HTTP calls when rejecting multiple attachments, got %d new calls", len(requestOrder)-beforeCalls)
	}
}

func TestWhatsAppDriverTwoStepMediaRetrievalHostRedirectTimeoutAndSizeEnforcement(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newCryptTestClient(t, appKey)
	ctx := client.Context()

	inb, _ := buildEncryptedWhatsAppInbox(t, ctx, WhatsAppConfig{
		PhoneNumberID: "112233",
		AccessToken:   "EAA-download-secret-token",
		VerifyToken:   "verify-download-secret",
	})

	pngPayload := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x42}, 64)...)

	var (
		cdnAuth       string
		cdnHits       atomic.Int32
		redirectCount atomic.Int32
	)
	cdnServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnHits.Add(1)
		switch r.URL.Path {
		case "/redirect-ok":
			http.Redirect(w, r, "/media-ok", http.StatusFound)
		case "/redirect-evil":
			http.Redirect(w, r, "https://evil.example/steal-media", http.StatusFound)
		case "/redirect-http-remote":
			http.Redirect(w, r, "http://lookaside.fbsbx.com/insecure", http.StatusFound)
		case "/redirect-loop":
			redirectCount.Add(1)
			http.Redirect(w, r, "/redirect-loop", http.StatusFound)
		case "/media-ok":
			cdnAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngPayload)
		case "/media-html":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("<!DOCTYPE html><html><script>alert(1)</script></html>"))
		case "/media-oversize-chunked":
			// Stream chunked response without Content-Length so io.LimitReader enforces bound.
			flusher, _ := w.(http.Flusher)
			chunk := bytes.Repeat([]byte("A"), 256)
			for range 16 {
				_, _ = w.Write(chunk)
				if flusher != nil {
					flusher.Flush()
				}
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cdnServer.Close()

	var (
		currentDownloadPath atomic.Value
		currentFileSize     atomic.Int64
		redirectGraphAPI    atomic.Bool
	)
	currentDownloadPath.Store(cdnServer.URL + "/redirect-ok")
	currentFileSize.Store(int64(len(pngPayload)))

	graphServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer EAA-download-secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if redirectGraphAPI.Load() {
			http.Redirect(w, r, cdnServer.URL+"/media-ok", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		targetURL, _ := currentDownloadPath.Load().(string)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"messaging_product": "whatsapp",
			"id":                "media-777",
			"url":               targetURL,
			"mime_type":         "image/png",
			"sha256":            "deadbeef",
			"file_size":         currentFileSize.Load(),
		})
	}))
	defer graphServer.Close()

	allowlist, err := appconfig.NewMediaHostAllowlist("127.0.0.1")
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist error = %v", err)
	}

	waDriver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(graphServer.Client()),
		WithWhatsAppBaseURL(graphServer.URL),
		WithWhatsAppMediaHostAllowlist(allowlist),
		WithWhatsAppMaxAttachmentBytes(512),
	)

	// 1. Valid two-step retrieval across allowlisted redirect succeeds.
	media, err := waDriver.DownloadMedia(ctx, inb, "media-777")
	if err != nil {
		t.Fatalf("DownloadMedia redirect-ok error = %v", err)
	}
	if media.ID != "media-777" || media.MimeType != "image/png" || !bytes.Equal(media.Data, pngPayload) {
		t.Fatalf("unexpected media result: id=%q mime=%q len=%d", media.ID, media.MimeType, len(media.Data))
	}
	if cdnAuth != "Bearer EAA-download-secret-token" {
		t.Fatalf("expected Bearer auth header on allowlisted media download, got %q", cdnAuth)
	}

	// 2. Initial non-allowlisted host is rejected before Step 2.
	currentDownloadPath.Store("https://evil.example/media.png")
	if _, err := waDriver.DownloadMedia(ctx, inb, "media-777"); !errors.Is(err, appconfig.ErrDisallowedMediaHost) {
		t.Fatalf("disallowed initial host err = %v, want ErrDisallowedMediaHost", err)
	}

	// 3. Initial non-loopback HTTP scheme is rejected even for Meta domains.
	metaAllowlist := appconfig.DefaultMediaHostAllowlist()
	metaDriver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(graphServer.Client()),
		WithWhatsAppBaseURL(graphServer.URL),
		WithWhatsAppMediaHostAllowlist(metaAllowlist),
	)
	currentDownloadPath.Store("http://lookaside.fbsbx.com/whatsapp_business/attachments/?mid=1")
	if _, err := metaDriver.DownloadMedia(ctx, inb, "media-777"); !errors.Is(err, appconfig.ErrDisallowedMediaHost) {
		t.Fatalf("non-loopback http scheme err = %v, want ErrDisallowedMediaHost", err)
	}

	// 4. Redirect to non-allowlisted host is rejected by CheckRedirect.
	currentDownloadPath.Store(cdnServer.URL + "/redirect-evil")
	if _, err := waDriver.DownloadMedia(ctx, inb, "media-777"); !errors.Is(err, appconfig.ErrDisallowedMediaHost) {
		t.Fatalf("redirect to evil host err = %v, want ErrDisallowedMediaHost", err)
	}

	// 5. Redirect to non-loopback HTTP scheme is rejected by CheckRedirect.
	currentDownloadPath.Store(cdnServer.URL + "/redirect-http-remote")
	if _, err := waDriver.DownloadMedia(ctx, inb, "media-777"); !errors.Is(err, appconfig.ErrDisallowedMediaHost) {
		t.Fatalf("redirect to non-loopback http err = %v, want ErrDisallowedMediaHost", err)
	}

	// 6. Disguised HTML payload is rejected by magic-byte inspection.
	currentDownloadPath.Store(cdnServer.URL + "/media-html")
	if _, err := waDriver.DownloadMedia(ctx, inb, "media-777"); !errors.Is(err, services.ErrDisguisedHTML) {
		t.Fatalf("disguised HTML err = %v, want ErrDisguisedHTML", err)
	}

	// 7. Chunked stream exceeding MAX_ATTACHMENT_BYTES is bounded by io.LimitReader and fails with ErrAttachmentTooLarge.
	currentDownloadPath.Store(cdnServer.URL + "/media-oversize-chunked")
	if _, err := waDriver.DownloadMedia(ctx, inb, "media-777"); !errors.Is(err, services.ErrAttachmentTooLarge) {
		t.Fatalf("oversize chunked err = %v, want ErrAttachmentTooLarge", err)
	}

	// 8. Redirect loop exceeding maxWhatsAppRedirects is stopped.
	redirectCount.Store(0)
	currentDownloadPath.Store(cdnServer.URL + "/redirect-loop")
	if _, err := waDriver.DownloadMedia(ctx, inb, "media-777"); err == nil || !strings.Contains(err.Error(), "too many redirects") {
		t.Fatalf("redirect loop err = %v, want too many redirects", err)
	}
	if redirectCount.Load() != maxWhatsAppRedirects {
		t.Fatalf("redirectCount = %d, want %d", redirectCount.Load(), maxWhatsAppRedirects)
	}

	// 9. Metadata file_size exceeding MAX_ATTACHMENT_BYTES is rejected before Step 2 download.
	hitsBeforeOversize := cdnHits.Load()
	currentDownloadPath.Store(cdnServer.URL + "/media-ok")
	currentFileSize.Store(1024)
	if _, err := waDriver.DownloadMedia(ctx, inb, "media-777"); !errors.Is(err, services.ErrAttachmentTooLarge) {
		t.Fatalf("oversize metadata err = %v, want ErrAttachmentTooLarge", err)
	}
	if cdnHits.Load() != hitsBeforeOversize {
		t.Fatalf("expected no CDN download request when metadata file_size exceeds limit")
	}
	currentFileSize.Store(int64(len(pngPayload)))

	// 10. Step 1 Graph API redirects are rejected so Bearer tokens are never redirected from API endpoints.
	redirectGraphAPI.Store(true)
	if _, err := waDriver.DownloadMedia(ctx, inb, "media-777"); err == nil || !strings.Contains(err.Error(), "redirects are not allowed on API requests") {
		t.Fatalf("API redirect err = %v, want redirects are not allowed on API requests", err)
	}
	redirectGraphAPI.Store(false)

	// 11. Slow server enforces explicit HTTP timeout even when injected client has Timeout == 0.
	slowServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer slowServer.Close()

	timeoutDriver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(&http.Client{Timeout: 0}),
		WithWhatsAppBaseURL(slowServer.URL),
	)
	if timeoutDriver.baseHTTPClient().Timeout != DefaultWhatsAppHTTPTimeout {
		t.Fatalf("default timeout = %v, want %v", timeoutDriver.baseHTTPClient().Timeout, DefaultWhatsAppHTTPTimeout)
	}

	shortCtx, cancel := context.WithTimeout(ctx, 75*time.Millisecond)
	defer cancel()
	_, err = timeoutDriver.DownloadMedia(shortCtx, inb, "media-slow")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout err = %v, want context.DeadlineExceeded", err)
	}
}

func TestWhatsAppDriverInjectableAPIVersionAndBaseURL(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newCryptTestClient(t, appKey)
	ctx := client.Context()

	var (
		mu       sync.Mutex
		requests []string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()

		if r.Header.Get("Authorization") != "Bearer EAA-version-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/media"):
			_, _ = w.Write([]byte(`{"id":"wa-media-v22"}`))
		case strings.HasSuffix(r.URL.Path, "/messages"):
			_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","messages":[{"id":"wamid.v22.1"}]}`))
		case strings.HasSuffix(r.URL.Path, "/media-dl-1"):
			_, _ = w.Write([]byte(`{"id":"media-dl-1","url":"` + "http://" + r.Host + `/cdn-file","mime_type":"image/png","file_size":32}`))
		case r.URL.Path == "/cdn-file":
			_, _ = w.Write(append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x11}, 24)...))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	allowlist, err := appconfig.NewMediaHostAllowlist("127.0.0.1")
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist error = %v", err)
	}

	// Trailing slash in base URL is trimmed, and injected API version applies when stored config omits api_version.
	inbDefaultVer := models.Inbox{
		ID:       102,
		TenantID: 1,
		UUID:     "10000000-0000-4000-8000-000000000102",
		Name:     "WhatsApp Fallback Version",
		Channel:  ChannelWhatsApp,
		IsActive: true,
	}
	if _, err := PrepareCreate(ctx, &inbDefaultVer, Config{
		"phone_number_id": "445566",
		"access_token":    "EAA-version-token",
		"verify_token":    "verify-version-token",
	}); err != nil {
		t.Fatalf("PrepareCreate error = %v", err)
	}

	driverV22 := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(server.Client()),
		WithWhatsAppBaseURL(server.URL+"/"),
		WithWhatsAppAPIVersion("v22.0"),
		WithWhatsAppMediaHostAllowlist(allowlist),
	)

	phone := "5215551112233"
	if _, err := driverV22.Send(ctx, OutboundMessage{
		Inbox:   inbDefaultVer,
		Contact: models.Contact{Phone: &phone},
		Message: models.Message{Body: "Version check"},
	}); err != nil {
		t.Fatalf("Send text v22 error = %v", err)
	}
	if _, err := driverV22.Send(ctx, OutboundMessage{
		Inbox:   inbDefaultVer,
		Contact: models.Contact{Phone: &phone},
		Message: models.Message{Body: "Media check"},
		Attachments: []OutboundAttachment{
			{
				OriginalFilename: "pic.png",
				MimeType:         "image/png",
				Data:             append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x22}, 24)...),
				Status:           models.AttachmentStatusReady,
			},
		},
	}); err != nil {
		t.Fatalf("Send media v22 error = %v", err)
	}
	if _, err := driverV22.DownloadMedia(ctx, inbDefaultVer, "media-dl-1"); err != nil {
		t.Fatalf("DownloadMedia v22 error = %v", err)
	}
	if _, err := driverV22.DownloadMediaWithConfig(ctx, WhatsAppConfig{
		AccessToken: "EAA-version-token",
	}, "media-dl-1"); err != nil {
		t.Fatalf("DownloadMediaWithConfig v22 error = %v", err)
	}

	// Explicit inbox config APIVersion takes precedence over WithWhatsAppAPIVersion fallback.
	inbExplicitVer, _ := buildEncryptedWhatsAppInbox(t, ctx, WhatsAppConfig{
		PhoneNumberID: "445566",
		AccessToken:   "EAA-version-token",
		VerifyToken:   "verify-version-token",
		APIVersion:    "v20.0",
	})
	if _, err := driverV22.Send(ctx, OutboundMessage{
		Inbox:   inbExplicitVer,
		Contact: models.Contact{Phone: &phone},
		Message: models.Message{Body: "Explicit v20"},
	}); err != nil {
		t.Fatalf("Send text explicit v20 error = %v", err)
	}

	wantRequests := []string{
		"POST /v22.0/445566/messages",
		"POST /v22.0/445566/media",
		"POST /v22.0/445566/messages",
		"GET /v22.0/media-dl-1",
		"GET /cdn-file",
		"GET /v22.0/media-dl-1",
		"GET /cdn-file",
		"POST /v20.0/445566/messages",
	}
	if len(requests) != len(wantRequests) {
		t.Fatalf("requests = %v, want %v", requests, wantRequests)
	}
	for i := range wantRequests {
		if requests[i] != wantRequests[i] {
			t.Fatalf("requests[%d] = %q, want %q", i, requests[i], wantRequests[i])
		}
	}

	// Invalid injected base URLs, invalid API version, API redirects, and missing credentials fail before network/redirect exposure.
	reqCountBeforeErrors := len(requests)
	for _, tc := range []struct {
		name string
		opts []WhatsAppDriverOption
		want string
	}{
		{
			name: "non_loopback_http_base_url",
			opts: []WhatsAppDriverOption{WithWhatsAppBaseURL("http://graph.facebook.com")},
			want: "must use https",
		},
		{
			name: "userinfo_base_url",
			opts: []WhatsAppDriverOption{WithWhatsAppBaseURL("https://user:pass@graph.facebook.com")},
			want: "must not contain userinfo",
		},
		{
			name: "query_base_url",
			opts: []WhatsAppDriverOption{WithWhatsAppBaseURL("https://graph.facebook.com?foo=bar")},
			want: "must not contain query or fragment",
		},
		{
			name: "invalid_api_version",
			opts: []WhatsAppDriverOption{WithWhatsAppBaseURL(server.URL), WithWhatsAppAPIVersion("../evil")},
			want: "invalid api_version",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := NewWhatsAppDriver(tc.opts...)
			_, err := d.Send(ctx, OutboundMessage{
				Inbox:   inbDefaultVer,
				Contact: models.Contact{Phone: &phone},
				Message: models.Message{Body: "Should fail"},
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
	if len(requests) != reqCountBeforeErrors {
		t.Fatalf("expected no HTTP calls on invalid base URL / API version, got %d new calls", len(requests)-reqCountBeforeErrors)
	}

	// Graph API redirect on POST /messages must be rejected.
	redirectServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, server.URL+"/v22.0/445566/messages", http.StatusFound)
	}))
	defer redirectServer.Close()

	redirectDriver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(redirectServer.Client()),
		WithWhatsAppBaseURL(redirectServer.URL),
	)
	if _, err := redirectDriver.Send(ctx, OutboundMessage{
		Inbox:   inbDefaultVer,
		Contact: models.Contact{Phone: &phone},
		Message: models.Message{Body: "Redirected API"},
	}); err == nil || !strings.Contains(err.Error(), "redirects are not allowed on API requests") {
		t.Fatalf("API redirect err = %v, want redirects are not allowed on API requests", err)
	}

	// Missing inbox configuration fails cleanly without issuing HTTP requests.
	if _, err := driverV22.Send(ctx, OutboundMessage{
		Inbox:   models.Inbox{ID: 999, Channel: ChannelWhatsApp},
		Contact: models.Contact{Phone: &phone},
		Message: models.Message{Body: "Missing config"},
	}); err == nil || !strings.Contains(err.Error(), "configuration is missing") {
		t.Fatalf("missing config err = %v, want configuration is missing", err)
	}
	if len(requests) != reqCountBeforeErrors {
		t.Fatalf("expected no HTTP calls for missing config, got %d new calls", len(requests)-reqCountBeforeErrors)
	}
}

func TestWhatsAppDriverPreventsCredentialLeakageInErrors(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newCryptTestClient(t, appKey)
	ctx := client.Context()

	const (
		accessToken = "EAA-very-secret-access-token-999"
		verifyToken = "verify-very-secret-token-888"
		appSecret   = "app-very-secret-key-777"
	)

	inb, webhookSecret := buildEncryptedWhatsAppInbox(t, ctx, WhatsAppConfig{
		PhoneNumberID: "555666",
		AccessToken:   accessToken,
		VerifyToken:   verifyToken,
		AppSecret:     appSecret,
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"message": "Invalid token " + accessToken + " app_secret=" + appSecret +
					" webhook_secret=" + webhookSecret + " Authorization: Bearer " + accessToken +
					" https://user:" + appSecret + "@graph.example/v21.0?access_token=" + accessToken,
				"type": "OAuthException",
				"code": 190,
			},
		})
	}))
	defer server.Close()

	waDriver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(server.Client()),
		WithWhatsAppBaseURL(server.URL),
	)

	phone := "5215550001111"
	_, sendErr := waDriver.Send(ctx, OutboundMessage{
		Inbox: inb,
		Contact: models.Contact{
			Phone: &phone,
		},
		Message: models.Message{
			Body: "Hello",
		},
	})
	if sendErr == nil {
		t.Fatal("expected error on 401 response")
	}

	_, dlErr := waDriver.DownloadMedia(ctx, inb, "media-401")
	if dlErr == nil {
		t.Fatal("expected error on 401 media lookup")
	}
	for _, apiErr := range []error{sendErr, dlErr} {
		msg := apiErr.Error()
		if !strings.Contains(msg, "status 401") || !strings.Contains(msg, "OAuthException") || !strings.Contains(msg, "code=190") || !strings.Contains(msg, "[REDACTED]") {
			t.Fatalf("expected sanitized error to preserve safe status/type/code and [REDACTED], got %q", msg)
		}
	}

	// Non-JSON upstream error responses are bounded and sanitized as well.
	longBodyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream error access_token=" + accessToken + " Bearer " + accessToken + " " + strings.Repeat("x", 800)))
	}))
	defer longBodyServer.Close()

	longBodyDriver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(longBodyServer.Client()),
		WithWhatsAppBaseURL(longBodyServer.URL),
	)
	_, longErr := longBodyDriver.Send(ctx, OutboundMessage{
		Inbox:   inb,
		Contact: models.Contact{Phone: &phone},
		Message: models.Message{Body: "Hello"},
	})
	if longErr == nil {
		t.Fatal("expected 502 error")
	}
	if utf8.RuneCountInString(longErr.Error()) > maxWhatsAppErrorRunes {
		t.Fatalf("sanitized error exceeded max runes (%d): %d", maxWhatsAppErrorRunes, utf8.RuneCountInString(longErr.Error()))
	}

	// Ensure *url.Error query params from Step 2 media retrieval never leak in error strings either.
	closedCDN := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedCDNURL := closedCDN.URL
	closedCDN.Close()

	graphStep1Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":        "media-url-err",
			"url":       closedCDNURL + "/media?access_token=" + accessToken + "&app_secret=" + appSecret,
			"mime_type": "image/png",
			"file_size": 64,
		})
	}))
	defer graphStep1Server.Close()

	allowlist, err := appconfig.NewMediaHostAllowlist("127.0.0.1")
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist error = %v", err)
	}
	transportDriver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(graphStep1Server.Client()),
		WithWhatsAppBaseURL(graphStep1Server.URL),
		WithWhatsAppMediaHostAllowlist(allowlist),
	)
	_, netErr := transportDriver.DownloadMedia(ctx, inb, "media-url-err")
	if netErr == nil {
		t.Fatal("expected closed httptest.Server transport error")
	}

	forbidden := []string{
		accessToken,
		verifyToken,
		appSecret,
		webhookSecret,
		inb.EncryptedConfig,
		inb.WebhookSecret,
	}
	for _, errCandidate := range []error{sendErr, dlErr, longErr, netErr} {
		msg := errCandidate.Error()
		for _, secret := range forbidden {
			if strings.Contains(msg, secret) {
				t.Fatalf("error leaked secret %q: %q", secret, msg)
			}
		}
	}
}

// mediaRoundTripFunc adapts a plain function to http.RoundTripper so media
// download tests can run fully offline (no network, no httptest server).
type mediaRoundTripFunc func(*http.Request) (*http.Response, error)

func (f mediaRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mediaRedirectResponse(req *http.Request, location string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusFound,
		Header:     http.Header{"Location": []string{location}},
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    req,
	}
}

func mediaPNGResponse(req *http.Request, payload []byte) *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": []string{"image/png"}},
		Body:          io.NopCloser(bytes.NewReader(payload)),
		ContentLength: int64(len(payload)),
		Request:       req,
	}
}

// TestWhatsAppMediaDownloadRedirectAuthorizationAndRevalidation verifies the
// hardened media download path: the initial validated GET carries the bearer
// token, same-host redirects with equivalent effective ports keep it, while
// different hosts, subdomains, and effective ports are stripped of it, and
// every redirect hop is revalidated against the allowlist before any request.
func TestWhatsAppMediaDownloadRedirectAuthorizationAndRevalidation(t *testing.T) {
	t.Setenv("APP_ENV", "testing")

	allowlist, err := appconfig.NewMediaHostAllowlist("media.example", "cdn.example", "sub.media.example", "127.0.0.1")
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist error = %v", err)
	}

	pngPayload := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x42}, 64)...)
	const accessToken = "EAA-unit002-media-token"

	cases := []struct {
		name            string
		initialURL      string
		redirects       []string
		wantAuthOnFinal bool
		wantErr         error
		blockedHost     string
	}{
		{
			name:            "initial validated request carries bearer token",
			initialURL:      "https://media.example/start",
			wantAuthOnFinal: true,
		},
		{
			name:            "same host explicit 443 to implicit 443 keeps bearer",
			initialURL:      "https://media.example:443/start",
			redirects:       []string{"https://media.example/final"},
			wantAuthOnFinal: true,
		},
		{
			name:            "same host implicit 443 to explicit 443 keeps bearer",
			initialURL:      "https://media.example/start",
			redirects:       []string{"https://media.example:443/final"},
			wantAuthOnFinal: true,
		},
		{
			name:            "hostname case difference keeps bearer",
			initialURL:      "https://MEDIA.example/start",
			redirects:       []string{"https://media.example/final"},
			wantAuthOnFinal: true,
		},
		{
			name:            "loopback http implicit 80 to explicit 80 keeps bearer",
			initialURL:      "http://127.0.0.1/start",
			redirects:       []string{"http://127.0.0.1:80/final"},
			wantAuthOnFinal: true,
		},
		{
			name:       "different allowlisted host strips bearer",
			initialURL: "https://media.example/start",
			redirects:  []string{"https://cdn.example/final"},
		},
		{
			name:       "subdomain of initial host strips bearer",
			initialURL: "https://media.example/start",
			redirects:  []string{"https://sub.media.example/final"},
		},
		{
			name:       "same host different effective port strips bearer",
			initialURL: "http://127.0.0.1:8080/start",
			redirects:  []string{"http://127.0.0.1:9090/final"},
		},
		{
			name:        "non-allowlisted redirect host rejected before request",
			initialURL:  "https://media.example/start",
			redirects:   []string{"https://evil.example/final"},
			wantErr:     appconfig.ErrDisallowedMediaHost,
			blockedHost: "evil.example",
		},
		{
			name:        "every hop revalidated after benign first hop",
			initialURL:  "https://media.example/start",
			redirects:   []string{"https://media.example/mid", "https://evil.example/final"},
			wantErr:     appconfig.ErrDisallowedMediaHost,
			blockedHost: "evil.example",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var seen []string
			var initialAuth, finalAuth string
			transport := mediaRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				seen = append(seen, r.URL.String())
				if tc.blockedHost != "" && strings.EqualFold(r.URL.Hostname(), tc.blockedHost) {
					t.Errorf("redirect to disallowed host %q was not revalidated before the request", r.URL)
				}
				hop := len(seen) - 1
				if hop == 0 {
					initialAuth = r.Header.Get("Authorization")
				}
				if hop < len(tc.redirects) {
					return mediaRedirectResponse(r, tc.redirects[hop]), nil
				}
				finalAuth = r.Header.Get("Authorization")
				return mediaPNGResponse(r, pngPayload), nil
			})

			driver := NewWhatsAppDriver(
				WithWhatsAppHTTPClient(&http.Client{Transport: transport}),
				WithWhatsAppMediaHostAllowlist(allowlist),
			)

			media, err := driver.downloadValidatedMedia(context.Background(), tc.initialURL, accessToken, allowlist, 512)
			if initialAuth != "Bearer "+accessToken {
				t.Fatalf("initial Authorization = %q, want bearer token on the validated GET", initialAuth)
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("downloadValidatedMedia err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("downloadValidatedMedia error = %v", err)
			}
			if !bytes.Equal(media.Data, pngPayload) || media.MimeType != "image/png" {
				t.Fatalf("unexpected validated media: mime=%q len=%d", media.MimeType, len(media.Data))
			}
			if len(seen) != len(tc.redirects)+1 {
				t.Fatalf("served %d requests, want %d", len(seen), len(tc.redirects)+1)
			}
			if tc.wantAuthOnFinal {
				if finalAuth != "Bearer "+accessToken {
					t.Fatalf("final Authorization = %q, want bearer token preserved on same-origin redirect", finalAuth)
				}
			} else if finalAuth != "" {
				t.Fatalf("final Authorization = %q, want stripped for cross-origin redirect", finalAuth)
			}
		})
	}
}

// TestWhatsAppMediaDownloadRedirectLimitAndSharedClientIsolation verifies the
// redirect cap fails closed with "too many redirects" after exactly
// maxWhatsAppRedirects requests, that the shared client's prevCheckRedirect is
// chained on every allowed hop, and that the shared client's fields and
// redirect policy are never mutated by the hardened download client.
func TestWhatsAppMediaDownloadRedirectLimitAndSharedClientIsolation(t *testing.T) {
	t.Setenv("APP_ENV", "testing")

	allowlist, err := appconfig.NewMediaHostAllowlist("media.example")
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist error = %v", err)
	}

	pngPayload := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x42}, 64)...)
	const accessToken = "EAA-unit002-limit-token"

	var (
		looping      atomic.Bool
		loopHits     atomic.Int32
		chainedCalls atomic.Int32
		finalAuth    string
	)
	looping.Store(true)

	transport := mediaRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if looping.Load() {
			loopHits.Add(1)
			return mediaRedirectResponse(r, "https://media.example/loop"), nil
		}
		if r.URL.Path == "/start" {
			return mediaRedirectResponse(r, "https://media.example/final"), nil
		}
		finalAuth = r.Header.Get("Authorization")
		return mediaPNGResponse(r, pngPayload), nil
	})

	sharedCheckRedirect := func(_ *http.Request, _ []*http.Request) error {
		chainedCalls.Add(1)
		return nil
	}
	shared := &http.Client{
		Transport:     transport,
		Timeout:       7 * time.Second,
		CheckRedirect: sharedCheckRedirect,
	}
	sharedCheckPointer := reflect.ValueOf(sharedCheckRedirect).Pointer()
	sharedTransportPointer := reflect.ValueOf(transport).Pointer()

	driver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(shared),
		WithWhatsAppMediaHostAllowlist(allowlist),
	)

	// Excessive redirects fail closed; the cap fires before chaining the
	// shared policy on the rejected hop.
	_, err = driver.downloadValidatedMedia(context.Background(), "https://media.example/start", accessToken, allowlist, 512)
	if err == nil || !strings.Contains(err.Error(), "too many redirects") {
		t.Fatalf("redirect loop err = %v, want too many redirects", err)
	}
	if loopHits.Load() != maxWhatsAppRedirects {
		t.Fatalf("loop requests served = %d, want %d", loopHits.Load(), maxWhatsAppRedirects)
	}
	if chainedCalls.Load() != maxWhatsAppRedirects-1 {
		t.Fatalf("prevCheckRedirect calls = %d, want %d", chainedCalls.Load(), maxWhatsAppRedirects-1)
	}

	// A benign same-origin redirect still succeeds, keeps the bearer token,
	// and chains the shared policy exactly once.
	looping.Store(false)
	media, err := driver.downloadValidatedMedia(context.Background(), "https://media.example/start", accessToken, allowlist, 512)
	if err != nil {
		t.Fatalf("same-origin redirect download error = %v", err)
	}
	if !bytes.Equal(media.Data, pngPayload) {
		t.Fatalf("unexpected media payload len=%d", len(media.Data))
	}
	if finalAuth != "Bearer "+accessToken {
		t.Fatalf("same-origin final Authorization = %q, want bearer preserved", finalAuth)
	}
	if chainedCalls.Load() != maxWhatsAppRedirects {
		t.Fatalf("prevCheckRedirect calls after success = %d, want %d", chainedCalls.Load(), maxWhatsAppRedirects)
	}

	// The shared client's fields and redirect policy remain untouched.
	if driver.httpClient != shared {
		t.Fatal("driver no longer references the injected shared client")
	}
	if shared.Timeout != 7*time.Second {
		t.Fatalf("shared Timeout = %v, want 7s", shared.Timeout)
	}
	if reflect.ValueOf(shared.CheckRedirect).Pointer() != sharedCheckPointer {
		t.Fatal("shared CheckRedirect policy was replaced")
	}
	if reflect.ValueOf(shared.Transport).Pointer() != sharedTransportPointer {
		t.Fatal("shared Transport was replaced")
	}

	// The media client carries its own hardened CheckRedirect, distinct from
	// the shared policy.
	mediaClient := driver.mediaDownloadHTTPClient(allowlist)
	if reflect.ValueOf(mediaClient.CheckRedirect).Pointer() == sharedCheckPointer {
		t.Fatal("media client reused the shared CheckRedirect instead of a hardened clone")
	}
}

// TestWhatsAppDriverOutboundMIMEUsesDetectedNotDeclared verifies that the
// magic-byte MIME detected by services.AttachmentValidator is the sole
// authority for outbound WhatsApp media: even when att.MimeType declares a
// different allowlisted MIME, the detected MIME flows unchanged into the
// multipart upload (type field + file-part Content-Type) and the /messages
// media category. Regression guard for the removed declared-MIME override in
// loadAndValidateOutboundAttachment.
func TestWhatsAppDriverOutboundMIMEUsesDetectedNotDeclared(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newCryptTestClient(t, appKey)
	ctx := client.Context()

	inb, _ := buildEncryptedWhatsAppInbox(t, ctx, WhatsAppConfig{
		PhoneNumberID: "44556677",
		AccessToken:   "EAA-mime-authority-token",
		VerifyToken:   "verify-mime-authority",
	})

	pngBytes := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x42}, 64)...)
	jpegBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{0x11}, 64)...)
	gifBytes := append([]byte("GIF89a"), bytes.Repeat([]byte{0x33}, 64)...)
	pdfBytes := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF\n")
	textBytes := []byte("plain text attachment content for outbound delivery\n")
	mp3Bytes := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), bytes.Repeat([]byte{0x55}, 64)...)

	cases := []struct {
		name         string
		data         []byte
		declaredMIME string
		filename     string
		useStorage   bool
		wantMIME     string
		wantType     string
	}{
		{name: "pdf_bytes_declared_png", data: pdfBytes, declaredMIME: "image/png", filename: "report.pdf", wantMIME: "application/pdf", wantType: "document"},
		{name: "png_bytes_declared_pdf", data: pngBytes, declaredMIME: "application/pdf", filename: "photo.png", wantMIME: "image/png", wantType: "image"},
		{name: "jpeg_bytes_declared_png", data: jpegBytes, declaredMIME: "image/png", filename: "photo.jpg", wantMIME: "image/jpeg", wantType: "image"},
		{name: "gif_bytes_declared_jpeg", data: gifBytes, declaredMIME: "image/jpeg", filename: "anim.gif", wantMIME: "image/gif", wantType: "image"},
		{name: "mp3_bytes_declared_pdf", data: mp3Bytes, declaredMIME: "application/pdf", filename: "voice.mp3", wantMIME: "audio/mpeg", wantType: "audio"},
		{name: "text_bytes_declared_pdf", data: textBytes, declaredMIME: "application/pdf", filename: "notes.txt", wantMIME: "text/plain", wantType: "document"},
		{name: "png_bytes_declared_with_params", data: pngBytes, declaredMIME: "application/pdf; charset=binary", filename: "photo.png", wantMIME: "image/png", wantType: "image"},
		{name: "png_bytes_declared_disallowed_html", data: pngBytes, declaredMIME: "text/html", filename: "photo.png", wantMIME: "image/png", wantType: "image"},
		{name: "storage_pdf_bytes_declared_png", data: pdfBytes, declaredMIME: "image/png", filename: "report.pdf", useStorage: true, wantMIME: "application/pdf", wantType: "document"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				mu             sync.Mutex
				requestOrder   []string
				mediaFieldType string
				mediaPartType  string
				mediaPayload   []byte
				messagePayload map[string]any
			)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				requestOrder = append(requestOrder, r.Method+" "+r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v21.0/44556677/media":
					if err := r.ParseMultipartForm(1 << 20); err != nil {
						t.Errorf("ParseMultipartForm error = %v", err)
						return
					}
					mediaFieldType = r.FormValue("type")
					file, header, err := r.FormFile("file")
					if err != nil {
						t.Errorf("FormFile(file) error = %v", err)
						return
					}
					defer func() { _ = file.Close() }()
					mediaPartType = header.Header.Get("Content-Type")
					mediaPayload, _ = io.ReadAll(file)
					_, _ = w.Write([]byte(`{"id":"wa-media-mime-777"}`))
				case "/v21.0/44556677/messages":
					if err := json.NewDecoder(r.Body).Decode(&messagePayload); err != nil {
						t.Errorf("decode /messages body: %v", err)
						return
					}
					_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","messages":[{"id":"wamid.mime.777"}]}`))
				default:
					t.Errorf("unexpected request path: %s", r.URL.Path)
				}
			}))
			defer server.Close()

			att := OutboundAttachment{
				OriginalFilename: tc.filename,
				MimeType:         tc.declaredMIME,
				SizeBytes:        int64(len(tc.data)),
				Status:           models.AttachmentStatusReady,
			}
			opts := []WhatsAppDriverOption{
				WithWhatsAppHTTPClient(server.Client()),
				WithWhatsAppBaseURL(server.URL),
			}
			if tc.useStorage {
				storage, err := services.NewLocalMediaStorage(t.TempDir())
				if err != nil {
					t.Fatalf("NewLocalMediaStorage error = %v", err)
				}
				storagePath := "tenants/1/conversations/201/" + tc.filename
				if err := storage.Save(ctx, storagePath, bytes.NewReader(tc.data)); err != nil {
					t.Fatalf("storage.Save error = %v", err)
				}
				att.StorageDisk = models.AttachmentStorageDiskLocal
				att.StoragePath = storagePath
				opts = append(opts, WithWhatsAppMediaStorage(storage))
			} else {
				att.Data = tc.data
			}

			phone := "5215550001111"
			res, err := NewWhatsAppDriver(opts...).Send(ctx, OutboundMessage{
				Inbox:       inb,
				Contact:     models.Contact{Phone: &phone},
				Message:     models.Message{Body: "caption"},
				Attachments: []OutboundAttachment{att},
			})
			if err != nil {
				t.Fatalf("Send error = %v", err)
			}

			wantOrder := []string{"POST /v21.0/44556677/media", "POST /v21.0/44556677/messages"}
			if !reflect.DeepEqual(requestOrder, wantOrder) {
				t.Fatalf("requestOrder = %v, want %v", requestOrder, wantOrder)
			}
			if mediaFieldType != tc.wantMIME {
				t.Fatalf("multipart type field = %q, want detected MIME %q (declared %q must be ignored)", mediaFieldType, tc.wantMIME, tc.declaredMIME)
			}
			if mediaPartType != tc.wantMIME {
				t.Fatalf("file part Content-Type = %q, want detected MIME %q (declared %q must be ignored)", mediaPartType, tc.wantMIME, tc.declaredMIME)
			}
			if !bytes.Equal(mediaPayload, tc.data) {
				t.Fatal("uploaded media bytes mismatch")
			}
			if messagePayload["type"] != tc.wantType {
				t.Fatalf("/messages type = %v, want %q derived from detected MIME", messagePayload["type"], tc.wantType)
			}
			mediaObj, _ := messagePayload[tc.wantType].(map[string]any)
			if mediaObj["id"] != "wa-media-mime-777" {
				t.Fatalf("/messages %s payload = %#v, want uploaded media id", tc.wantType, mediaObj)
			}
			if res.ChannelMetadata["media_type"] != tc.wantType {
				t.Fatalf("ChannelMetadata[media_type] = %v, want %q", res.ChannelMetadata["media_type"], tc.wantType)
			}
		})
	}

	// A declared allowlisted MIME must not rescue content whose detected MIME
	// is rejected: validation fails before any HTTP request is issued.
	t.Run("disguised_html_declared_png_rejected", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		driver := NewWhatsAppDriver(
			WithWhatsAppHTTPClient(server.Client()),
			WithWhatsAppBaseURL(server.URL),
		)
		phone := "5215550001111"
		_, err := driver.Send(ctx, OutboundMessage{
			Inbox:   inb,
			Contact: models.Contact{Phone: &phone},
			Message: models.Message{Body: "caption"},
			Attachments: []OutboundAttachment{
				{
					OriginalFilename: "page.png",
					MimeType:         "image/png",
					Data:             []byte("<!DOCTYPE html><html><body>disguised</body></html>"),
					Status:           models.AttachmentStatusReady,
				},
			},
		})
		if !errors.Is(err, services.ErrDisguisedHTML) {
			t.Fatalf("Send err = %v, want ErrDisguisedHTML", err)
		}
		if calls.Load() != 0 {
			t.Fatalf("expected no HTTP calls for rejected content, got %d", calls.Load())
		}
	})
}

// TestResolveWhatsAppRecipientIgnoresLegacyChannelMetadata is the UNIT007
// regression guard for TASK007: the legacy ChannelMetadata fallbacks
// (conversation "wa_id" and message "to") were removed, so persisted legacy
// metadata must never influence recipient selection. Only authoritative
// application data is consulted, in order: Contact.Phone -> Contact.ExternalID
// -> Conversation.Contact.{Phone,ExternalID} -> Conversation.ExternalThreadID.
func TestResolveWhatsAppRecipientIgnoresLegacyChannelMetadata(t *testing.T) {
	sp := func(s string) *string { return &s }

	conflictingConvMeta := db.JSON[map[string]any]{V: map[string]any{"wa_id": "5210000000001"}}
	conflictingMsgMeta := db.JSON[map[string]any]{V: map[string]any{"to": "5210000000002"}}

	tests := []struct {
		name string
		msg  OutboundMessage
		want string
	}{
		{
			name: "contact phone wins over conflicting legacy metadata and lower-priority fields",
			msg: OutboundMessage{
				Contact: models.Contact{Phone: sp("5215551234567"), ExternalID: sp("5219999999999")},
				Conversation: models.Conversation{
					ExternalThreadID: sp("5218888888888"),
					ChannelMetadata:  conflictingConvMeta,
					Contact:          &models.Contact{Phone: sp("5217777777777"), ExternalID: sp("5216666666666")},
				},
				Message: models.Message{ChannelMetadata: conflictingMsgMeta},
			},
			want: "5215551234567",
		},
		{
			name: "contact external id used when phone blank despite legacy metadata",
			msg: OutboundMessage{
				Contact:      models.Contact{Phone: sp("   "), ExternalID: sp("5215550000001")},
				Conversation: models.Conversation{ChannelMetadata: conflictingConvMeta},
				Message:      models.Message{ChannelMetadata: conflictingMsgMeta},
			},
			want: "5215550000001",
		},
		{
			name: "conversation contact phone fallback despite legacy metadata",
			msg: OutboundMessage{
				Conversation: models.Conversation{
					ChannelMetadata: conflictingConvMeta,
					Contact:         &models.Contact{Phone: sp("5215550000002")},
				},
				Message: models.Message{ChannelMetadata: conflictingMsgMeta},
			},
			want: "5215550000002",
		},
		{
			name: "conversation contact external id fallback despite legacy metadata",
			msg: OutboundMessage{
				Conversation: models.Conversation{
					ChannelMetadata: conflictingConvMeta,
					Contact:         &models.Contact{Phone: sp("  "), ExternalID: sp("wa-conv-ext-42")},
				},
				Message: models.Message{ChannelMetadata: conflictingMsgMeta},
			},
			want: "wa-conv-ext-42",
		},
		{
			name: "external thread id is the last authoritative resort",
			msg: OutboundMessage{
				Conversation: models.Conversation{
					ExternalThreadID: sp("5215550000003"),
					ChannelMetadata:  conflictingConvMeta,
				},
				Message: models.Message{ChannelMetadata: conflictingMsgMeta},
			},
			want: "5215550000003",
		},
		{
			name: "conflicting legacy to and wa_id alone resolve to empty",
			msg: OutboundMessage{
				Conversation: models.Conversation{ChannelMetadata: conflictingConvMeta},
				Message:      models.Message{ChannelMetadata: conflictingMsgMeta},
			},
			want: "",
		},
		{
			name: "legacy wa_id alone is ignored",
			msg: OutboundMessage{
				Conversation: models.Conversation{ChannelMetadata: conflictingConvMeta},
			},
			want: "",
		},
		{
			name: "legacy to alone is ignored",
			msg: OutboundMessage{
				Message: models.Message{ChannelMetadata: conflictingMsgMeta},
			},
			want: "",
		},
		{
			name: "blank authoritative values are skipped and metadata never backfills",
			msg: OutboundMessage{
				Contact: models.Contact{Phone: sp(" "), ExternalID: sp("\t")},
				Conversation: models.Conversation{
					ExternalThreadID: sp("  "),
					ChannelMetadata:  conflictingConvMeta,
					Contact:          &models.Contact{Phone: sp(""), ExternalID: sp(" ")},
				},
				Message: models.Message{ChannelMetadata: conflictingMsgMeta},
			},
			want: "",
		},
		{
			name: "authoritative phone is whitespace-trimmed",
			msg: OutboundMessage{
				Contact:      models.Contact{Phone: sp("  5215551112233  ")},
				Conversation: models.Conversation{ChannelMetadata: conflictingConvMeta},
				Message:      models.Message{ChannelMetadata: conflictingMsgMeta},
			},
			want: "5215551112233",
		},
		{
			name: "non-string legacy metadata values are ignored too",
			msg: OutboundMessage{
				Conversation: models.Conversation{ChannelMetadata: db.JSON[map[string]any]{V: map[string]any{"wa_id": 5210000000003}}},
				Message:      models.Message{ChannelMetadata: db.JSON[map[string]any]{V: map[string]any{"to": map[string]any{"nested": "5210000000004"}}}},
			},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveWhatsAppRecipient(tc.msg); got != tc.want {
				t.Fatalf("resolveWhatsAppRecipient() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestWhatsAppDriverSendUsesAuthoritativeRecipientDespiteLegacyMetadata drives
// the real WhatsAppDriver.Send path (UNIT007) against an offline httptest
// server: with conflicting legacy "wa_id"/"to" metadata persisted on the
// conversation and message, the wire request must address the authoritative
// Contact.Phone, and a metadata-only message must fail before any HTTP call.
func TestWhatsAppDriverSendUsesAuthoritativeRecipientDespiteLegacyMetadata(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newCryptTestClient(t, appKey)
	ctx := client.Context()

	inb, _ := buildEncryptedWhatsAppInbox(t, ctx, WhatsAppConfig{
		PhoneNumberID: "1029384756",
		AccessToken:   "EAA-secret-access-token-123",
		VerifyToken:   "verify-secret-456",
		APIVersion:    "v21.0",
		AppSecret:     "app-secret-789",
	})

	var (
		gotBody map[string]any
		calls   atomic.Int32
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","messages":[{"id":"wamid.unit007"}]}`))
	}))
	defer server.Close()

	waDriver := NewWhatsAppDriver(
		WithWhatsAppHTTPClient(server.Client()),
		WithWhatsAppBaseURL(server.URL),
	)

	phone := "5215551234567"
	msg := OutboundMessage{
		Inbox: inb,
		Conversation: models.Conversation{
			ID:              201,
			TenantID:        1,
			InboxID:         inb.ID,
			ChannelMetadata: db.JSON[map[string]any]{V: map[string]any{"wa_id": "5210000000001"}},
		},
		Contact: models.Contact{ID: 301, TenantID: 1, Phone: &phone},
		Message: models.Message{
			ID:              401,
			TenantID:        1,
			ConversationID:  201,
			Body:            "Authoritative recipient only",
			ChannelMetadata: db.JSON[map[string]any]{V: map[string]any{"to": "5210000000002"}},
		},
	}

	res, err := waDriver.Send(ctx, msg)
	if err != nil {
		t.Fatalf("Send error = %v", err)
	}
	if res.Channel != ChannelWhatsApp {
		t.Fatalf("res.Channel = %q, want %q", res.Channel, ChannelWhatsApp)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected exactly 1 HTTP call, got %d", calls.Load())
	}
	if gotBody["to"] != phone {
		t.Fatalf("request to = %v, want authoritative contact phone %q; legacy metadata must not influence recipient selection", gotBody["to"], phone)
	}

	// A message whose only "recipient" data is legacy ChannelMetadata must be
	// rejected before any HTTP request is made.
	calls.Store(0)
	gotBody = nil
	legacyOnly := msg
	legacyOnly.Contact = models.Contact{ID: 301, TenantID: 1}
	if _, err := waDriver.Send(ctx, legacyOnly); err == nil {
		t.Fatal("Send with only legacy ChannelMetadata succeeded, want recipient-required error")
	} else if !strings.Contains(err.Error(), "recipient") {
		t.Fatalf("Send error = %v, want recipient-required error", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("expected no HTTP calls for metadata-only message, got %d", calls.Load())
	}
}
