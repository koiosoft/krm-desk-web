package jobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"

	appconfig "app/config"
	"app/conversation"
	"app/inbox"
	"app/jobs"
	"app/llm"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func createPendingWhatsAppAttachment(
	t *testing.T,
	ctx context.Context,
	fix outgoingJobFixture,
	extMediaID string,
	filename string,
	declaredMIME string,
) (models.Message, models.Attachment) {
	t.Helper()

	var (
		msg models.Message
		att models.Attachment
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		msg = models.Message{
			TenantID:        fix.tenantID,
			UUID:            str.UUID7(),
			ConversationID:  fix.conv.ID,
			Direction:       models.MessageDirectionInbound,
			SenderType:      models.MessageSenderTypeContact,
			Body:            "",
			DeliveryStatus:  models.MessageDeliveryStatusSent,
			ChannelMetadata: db.NewJSON(map[string]any{"provider": "whatsapp", "whatsapp_media_id": extMediaID}),
		}
		if err := model.Create(txCtx, &msg); err != nil {
			return err
		}

		att = models.Attachment{
			TenantID:         fix.tenantID,
			UUID:             str.UUID7(),
			ConversationID:   fix.conv.ID,
			MessageID:        msg.ID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      "",
			OriginalFilename: filename,
			MimeType:         declaredMIME,
			SizeBytes:        0,
			ExternalMediaID:  &extMediaID,
			Status:           models.AttachmentStatusPending,
		}
		return model.Create(txCtx, &att)
	}); err != nil {
		t.Fatalf("create pending attachment: %v", err)
	}

	return msg, att
}

// recordedAttachmentUpdatedEvents returns the recorded attachment.updated
// broadcasts. Job post-COMMIT publishes go through jobs.resolveBroadcaster()
// (see newOfflineJobRecorder), bypassing the Laravel broadcast driver that
// broadcasttest intercepts, so the RecordingBroadcaster is the only observer.
func recordedAttachmentUpdatedEvents(recorder *ws.RecordingBroadcaster) []ws.RecordedEvent {
	var out []ws.RecordedEvent
	for _, ev := range recorder.Events() {
		if ev.EventName == ws.EventAttachmentUpdated {
			out = append(out, ev)
		}
	}
	return out
}

func assertRecordedAttachmentUpdatedCount(t *testing.T, recorder *ws.RecordingBroadcaster, want int) {
	t.Helper()

	if got := len(recordedAttachmentUpdatedEvents(recorder)); got != want {
		t.Fatalf("attachment.updated broadcasts = %d, want %d: %+v", got, want, recorder.Events())
	}
}

// formatRecordedPayload renders a recorded broadcast payload for diagnostics.
func formatRecordedPayload(payload map[string]any) string {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Sprintf("%+v", payload)
	}
	return string(data)
}

func TestDownloadWhatsAppMediaJobTwoStepSuccessOggAndMediaStorage(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	cfg := inbox.Config{
		"phone_number_id": "77889900",
		"access_token":    "EAA-media-download-secret-token",
		"verify_token":    "media-verify-token",
		"api_version":     "v21.0",
		"app_secret":      "media-app-secret",
	}
	fix, _ := seedOutgoingJobFixture(t, ctx, "wa-dl-ogg", models.InboxChannelWhatsApp, cfg)

	oggPayload := append([]byte("OggS\x00\x02"), bytes.Repeat([]byte{0x5a}, 128)...)
	var (
		step1Auth string
		step2Auth string
		cdnURL    string
	)
	cdnServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect-ok":
			http.Redirect(w, r, "/media-ogg", http.StatusFound)
		case "/media-ogg":
			step2Auth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(oggPayload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cdnServer.Close()
	cdnURL = cdnServer.URL + "/redirect-ok"

	graphServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v21.0/wa-ogg-101" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		step1Auth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"messaging_product": "whatsapp",
			"id":                "wa-ogg-101",
			"url":               cdnURL,
			"mime_type":         "audio/ogg; codecs=opus",
			"file_size":         len(oggPayload),
		})
	}))
	defer graphServer.Close()

	allowlist, err := appconfig.NewMediaHostAllowlist("127.0.0.1")
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist: %v", err)
	}

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(graphServer.Client()),
		inbox.WithWhatsAppBaseURL(graphServer.URL),
		inbox.WithWhatsAppMediaHostAllowlist(allowlist),
	)); err != nil {
		t.Fatalf("register WhatsAppDriver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	storage, err := services.NewLocalMediaStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	mediaCfg := appconfig.MediaFrom(ctx)
	prevStorage := mediaCfg.Storage
	mediaCfg.Storage = storage
	t.Cleanup(func() { mediaCfg.Storage = prevStorage })

	msg, att := createPendingWhatsAppAttachment(t, ctx, fix, "wa-ogg-101", "voice-note.ogg", "application/octet-stream")

	now := time.Date(2026, 12, 24, 18, 30, 0, 0, time.UTC)
	client.TravelTo(now)
	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	client.Attempt(jobs.DownloadWhatsAppMediaJob{
		TenantID:        fix.tenantID,
		TenantUUID:      fix.tenantUUID,
		AttachmentID:    att.ID,
		AttachmentUUID:  att.UUID,
		InboxID:         fix.inbox.ID,
		InboxUUID:       fix.inbox.UUID,
		ConversationID:  fix.conv.ID,
		MessageID:       msg.ID,
		ExternalMediaID: "wa-ogg-101",
	}).AssertSucceeded()

	if step1Auth != "Bearer EAA-media-download-secret-token" || step2Auth != "Bearer EAA-media-download-secret-token" {
		t.Fatalf("unexpected auth headers: step1=%q step2=%q", step1Auth, step2Auth)
	}

	var updated models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		updated, err = model.Query[models.Attachment]().WhereEq("id", att.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload attachment: %v", err)
	}

	wantPath := fmt.Sprintf("tenants/%d/conversations/%d/%s.ogg", fix.tenantID, fix.conv.ID, att.UUID)
	if updated.Status != models.AttachmentStatusReady {
		t.Fatalf("status = %q, want ready (last_error=%v)", updated.Status, updated.LastError)
	}
	if updated.StorageDisk != models.AttachmentStorageDiskLocal {
		t.Fatalf("storage_disk = %q, want local", updated.StorageDisk)
	}
	if updated.StoragePath != wantPath {
		t.Fatalf("storage_path = %q, want %q", updated.StoragePath, wantPath)
	}
	if updated.MimeType != "application/ogg" {
		t.Fatalf("mime_type = %q, want application/ogg", updated.MimeType)
	}
	if updated.SizeBytes != int64(len(oggPayload)) {
		t.Fatalf("size_bytes = %d, want %d", updated.SizeBytes, len(oggPayload))
	}
	if updated.LastError != nil {
		t.Fatalf("expected nil last_error on ready attachment, got %q", *updated.LastError)
	}

	rc, err := storage.Open(ctx, wantPath)
	if err != nil {
		t.Fatalf("storage.Open(%q): %v", wantPath, err)
	}
	savedBytes, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("read stored file: %v", err)
	}
	if !bytes.Equal(savedBytes, oggPayload) {
		t.Fatalf("stored bytes mismatch: got %d bytes, want %d", len(savedBytes), len(oggPayload))
	}

	dispatched.AssertDispatchedTimes[conversation.AttachmentUpdated](1)
	dispatched.AssertDispatched(func(ev conversation.AttachmentUpdated) bool {
		return ev.TenantUUID == fix.tenantUUID &&
			ev.ConversationUUID == fix.conv.UUID &&
			ev.InboxUUID == fix.inbox.UUID &&
			ev.MessageUUID == msg.UUID &&
			ev.AttachmentUUID == att.UUID &&
			ev.MimeType == "application/ogg" &&
			ev.SizeBytes == int64(len(oggPayload)) &&
			ev.Status == models.AttachmentStatusReady
	})

	recorded := recordedAttachmentUpdatedEvents(recorder)
	if len(recorded) != 1 {
		t.Fatalf("attachment.updated broadcasts = %d, want 1: %+v", len(recorded), recorded)
	}
	broadcast := recorded[0]
	if len(broadcast.Channels) != 2 {
		t.Fatalf("broadcast channels = %v, want 2 (tenant inboxes + conversation)", broadcast.Channels)
	}
	payload := broadcast.Payload
	for _, forbidden := range []string{"id", "tenant_id", "attachment_id", "message_id", "conversation_id", "inbox_id", "storage_path", "storage_disk", "last_error"} {
		if _, exists := payload[forbidden]; exists {
			t.Fatalf("broadcast payload leaked %q: %s", forbidden, formatRecordedPayload(payload))
		}
	}
	if payload["attachment_uuid"] != att.UUID ||
		payload["status"] != models.AttachmentStatusReady ||
		payload["mime_type"] != "application/ogg" ||
		payload["size_bytes"] != float64(len(oggPayload)) {
		t.Fatalf("unexpected attachment.updated payload: %s", formatRecordedPayload(payload))
	}

	// Spoofed MIME headers cannot override magic-byte detection on valid media (JPEG claiming image/png).
	jpegPayload := append([]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"), bytes.Repeat([]byte{0x33}, 64)...)
	var spoofMediaURL string
	spoofServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v21.0/wa-jpeg-spoof":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messaging_product": "whatsapp",
				"id":                "wa-jpeg-spoof",
				"url":               spoofMediaURL,
				"mime_type":         "image/png",
				"file_size":         len(jpegPayload),
			})
		case "/media-jpeg-spoof":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(jpegPayload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer spoofServer.Close()
	spoofMediaURL = spoofServer.URL + "/media-jpeg-spoof"

	spoofReg := inbox.NewRegistry()
	if err := spoofReg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(spoofServer.Client()),
		inbox.WithWhatsAppBaseURL(spoofServer.URL),
		inbox.WithWhatsAppMediaHostAllowlist(allowlist),
	)); err != nil {
		t.Fatalf("register spoof WhatsAppDriver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(spoofReg))

	msgSpoof, attSpoof := createPendingWhatsAppAttachment(t, ctx, fix, "wa-jpeg-spoof", "fake.png", "image/png")
	client.Attempt(jobs.DownloadWhatsAppMediaJob{
		TenantID:        fix.tenantID,
		TenantUUID:      fix.tenantUUID,
		AttachmentID:    attSpoof.ID,
		AttachmentUUID:  attSpoof.UUID,
		InboxID:         fix.inbox.ID,
		InboxUUID:       fix.inbox.UUID,
		ConversationID:  fix.conv.ID,
		MessageID:       msgSpoof.ID,
		ExternalMediaID: "wa-jpeg-spoof",
	}).AssertSucceeded()

	var updatedSpoof models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		updatedSpoof, err = model.Query[models.Attachment]().WhereEq("id", attSpoof.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload spoofed attachment: %v", err)
	}
	wantSpoofPath := fmt.Sprintf("tenants/%d/conversations/%d/%s.jpg", fix.tenantID, fix.conv.ID, attSpoof.UUID)
	if updatedSpoof.MimeType != "image/jpeg" || updatedSpoof.StoragePath != wantSpoofPath {
		t.Fatalf("expected magic-byte image/jpeg at %q, got mime=%q path=%q", wantSpoofPath, updatedSpoof.MimeType, updatedSpoof.StoragePath)
	}
}

func TestDownloadWhatsAppMediaJobEnforcesAllowlistRedirectsTimeoutSizeAndMagicBytes(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY":              appKey,
		"MAX_ATTACHMENT_BYTES": "256",
	}))
	ctx := client.Context()

	cfg := inbox.Config{
		"phone_number_id": "11220033",
		"access_token":    "EAA-guard-token",
		"verify_token":    "guard-verify",
		"api_version":     "v21.0",
	}
	fix, _ := seedOutgoingJobFixture(t, ctx, "wa-dl-guards", models.InboxChannelWhatsApp, cfg)

	var (
		currentDownloadURL atomic.Value
		currentFileSize    atomic.Int64
	)
	currentFileSize.Store(64)
	cdnServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect-evil":
			http.Redirect(w, r, "https://evil.example/payload.png", http.StatusFound)
		case "/redirect-http-remote":
			http.Redirect(w, r, "http://cdn.whatsapp.net/payload.png", http.StatusFound)
		case "/media-html":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("<!doctype html><html><script>alert(1)</script></html>"))
		case "/media-svg":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
		case "/media-exe":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write(append([]byte("\x7fELF\x02\x01\x01\x00"), bytes.Repeat([]byte{0x00}, 32)...))
		case "/media-oversize-header":
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Length", "512")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0xbb}, 504)...))
		case "/media-oversize":
			w.Header().Set("Content-Type", "image/png")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n"))
			if flusher != nil {
				flusher.Flush()
			}
			_, _ = w.Write(bytes.Repeat([]byte{0xaa}, 300))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cdnServer.Close()

	graphServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		targetURL, _ := currentDownloadURL.Load().(string)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"messaging_product": "whatsapp",
			"id":                strings.TrimPrefix(r.URL.Path, "/v21.0/"),
			"url":               targetURL,
			"mime_type":         "image/png",
			"file_size":         currentFileSize.Load(),
		})
	}))
	defer graphServer.Close()

	allowlist, err := appconfig.NewMediaHostAllowlist("127.0.0.1", "lookaside.fbsbx.com", ".whatsapp.net")
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist: %v", err)
	}

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(graphServer.Client()),
		inbox.WithWhatsAppBaseURL(graphServer.URL),
		inbox.WithWhatsAppMediaHostAllowlist(allowlist),
	)); err != nil {
		t.Fatalf("register WhatsAppDriver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	storage, err := services.NewLocalMediaStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	t.Cleanup(jobs.WithMediaStorage(storage))

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	cases := []struct {
		name      string
		mediaID   string
		targetURL string
		fileSize  int64
	}{
		{name: "non-allowlisted host", mediaID: "m-evil-host", targetURL: "https://evil.example/a.png", fileSize: 64},
		{name: "non-loopback http initial host", mediaID: "m-http-initial", targetURL: "http://lookaside.fbsbx.com/a.png", fileSize: 64},
		{name: "redirect to non-allowlisted host", mediaID: "m-redir-evil", targetURL: cdnServer.URL + "/redirect-evil", fileSize: 64},
		{name: "redirect to non-loopback http", mediaID: "m-redir-http", targetURL: cdnServer.URL + "/redirect-http-remote", fileSize: 64},
		{name: "disguised html", mediaID: "m-html", targetURL: cdnServer.URL + "/media-html", fileSize: 64},
		{name: "disguised svg", mediaID: "m-svg", targetURL: cdnServer.URL + "/media-svg", fileSize: 64},
		{name: "disguised executable", mediaID: "m-exe", targetURL: cdnServer.URL + "/media-exe", fileSize: 64},
		{name: "oversize metadata file_size", mediaID: "m-oversize-meta", targetURL: cdnServer.URL + "/media-oversize", fileSize: 512},
		{name: "oversize content-length header", mediaID: "m-oversize-header", targetURL: cdnServer.URL + "/media-oversize-header", fileSize: 64},
		{name: "oversize chunked limitreader", mediaID: "m-oversize", targetURL: cdnServer.URL + "/media-oversize", fileSize: 64},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			currentDownloadURL.Store(tc.targetURL)
			currentFileSize.Store(tc.fileSize)
			msg, att := createPendingWhatsAppAttachment(t, ctx, fix, tc.mediaID, "payload.png", "image/png")

			client.Attempt(jobs.DownloadWhatsAppMediaJob{
				TenantID:        fix.tenantID,
				TenantUUID:      fix.tenantUUID,
				AttachmentID:    att.ID,
				AttachmentUUID:  att.UUID,
				InboxID:         fix.inbox.ID,
				InboxUUID:       fix.inbox.UUID,
				ConversationID:  fix.conv.ID,
				MessageID:       msg.ID,
				ExternalMediaID: tc.mediaID,
			}).AssertFailed()

			var reloaded models.Attachment
			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				var err error
				reloaded, err = model.Query[models.Attachment]().WhereEq("id", att.ID).First(txCtx)
				return err
			}); err != nil {
				t.Fatalf("reload attachment: %v", err)
			}
			if reloaded.Status != models.AttachmentStatusFailed {
				t.Fatalf("status = %q, want failed", reloaded.Status)
			}
			if reloaded.LastError == nil || strings.TrimSpace(*reloaded.LastError) == "" {
				t.Fatal("expected non-empty last_error on failed download")
			}
			if reloaded.StoragePath != "" {
				t.Fatalf("expected empty storage_path on failure, got %q", reloaded.StoragePath)
			}
		})
	}

	dispatched.AssertDispatchedTimes[conversation.AttachmentUpdated](len(cases))
	assertRecordedAttachmentUpdatedCount(t, recorder, len(cases))

	// Explicit HTTP client timeout on step-2 media download transitions the attachment to failed.
	var slowMediaServerURL string
	slowMediaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v21.0/m-client-timeout":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messaging_product": "whatsapp",
				"id":                "m-client-timeout",
				"url":               slowMediaServerURL + "/slow-media",
				"mime_type":         "image/png",
				"file_size":         64,
			})
		case "/slow-media":
			select {
			case <-r.Context().Done():
			case <-time.After(500 * time.Millisecond):
			}
		default:
			select {
			case <-r.Context().Done():
			case <-time.After(500 * time.Millisecond):
			}
		}
	}))
	defer slowMediaServer.Close()
	slowMediaServerURL = slowMediaServer.URL

	explicitTimeoutReg := inbox.NewRegistry()
	if err := explicitTimeoutReg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(&http.Client{Timeout: 50 * time.Millisecond}),
		inbox.WithWhatsAppBaseURL(slowMediaServer.URL),
		inbox.WithWhatsAppMediaHostAllowlist(allowlist),
	)); err != nil {
		t.Fatalf("register explicit timeout driver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(explicitTimeoutReg))

	msgClientTimeout, attClientTimeout := createPendingWhatsAppAttachment(t, ctx, fix, "m-client-timeout", "slow.png", "image/png")
	client.Attempt(jobs.DownloadWhatsAppMediaJob{
		TenantID:        fix.tenantID,
		TenantUUID:      fix.tenantUUID,
		AttachmentID:    attClientTimeout.ID,
		AttachmentUUID:  attClientTimeout.UUID,
		InboxID:         fix.inbox.ID,
		InboxUUID:       fix.inbox.UUID,
		ConversationID:  fix.conv.ID,
		MessageID:       msgClientTimeout.ID,
		ExternalMediaID: "m-client-timeout",
	}).AssertFailed()

	var clientTimeoutReloaded models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		clientTimeoutReloaded, err = model.Query[models.Attachment]().WhereEq("id", attClientTimeout.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload client-timed-out attachment: %v", err)
	}
	if clientTimeoutReloaded.Status != models.AttachmentStatusFailed {
		t.Fatalf("client-timed-out status = %q, want failed", clientTimeoutReloaded.Status)
	}
	if clientTimeoutReloaded.LastError == nil || strings.TrimSpace(*clientTimeoutReloaded.LastError) == "" {
		t.Fatal("expected last_error to be persisted after explicit HTTP client timeout")
	}

	// Context timeout on slow server still transitions the pending attachment to failed via WithoutCancel.
	timeoutReg := inbox.NewRegistry()
	if err := timeoutReg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(&http.Client{Timeout: 0}),
		inbox.WithWhatsAppBaseURL(slowMediaServer.URL),
		inbox.WithWhatsAppMediaHostAllowlist(allowlist),
	)); err != nil {
		t.Fatalf("register timeout driver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(timeoutReg))

	msgSlow, attSlow := createPendingWhatsAppAttachment(t, ctx, fix, "m-slow", "slow.png", "image/png")
	shortCtx, cancel := context.WithTimeout(ctx, 75*time.Millisecond)
	defer cancel()

	err = (jobs.DownloadWhatsAppMediaJob{
		TenantID:        fix.tenantID,
		TenantUUID:      fix.tenantUUID,
		AttachmentID:    attSlow.ID,
		AttachmentUUID:  attSlow.UUID,
		InboxID:         fix.inbox.ID,
		InboxUUID:       fix.inbox.UUID,
		ConversationID:  fix.conv.ID,
		MessageID:       msgSlow.ID,
		ExternalMediaID: "m-slow",
	}).Handle(shortCtx)
	if err == nil {
		t.Fatal("expected timeout error")
	}

	var slowReloaded models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		slowReloaded, err = model.Query[models.Attachment]().WhereEq("id", attSlow.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload timed-out attachment: %v", err)
	}
	if slowReloaded.Status != models.AttachmentStatusFailed {
		t.Fatalf("timed-out status = %q, want failed", slowReloaded.Status)
	}
	if slowReloaded.LastError == nil || strings.TrimSpace(*slowReloaded.LastError) == "" {
		t.Fatal("expected last_error to be persisted after timeout")
	}

	dispatched.AssertDispatchedTimes[conversation.AttachmentUpdated](len(cases) + 2)
	assertRecordedAttachmentUpdatedCount(t, recorder, len(cases) + 2)
}

func TestDownloadWhatsAppMediaJobSanitizesCredentialsInLastErrorAndBroadcasts(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	const (
		accessToken = "EAA-dl-leak-access-token-111"
		verifyToken = "dl-leak-verify-token-222"
		appSecret   = "dl-leak-app-secret-333"
	)

	cfg := inbox.Config{
		"phone_number_id": "99887766",
		"access_token":    accessToken,
		"verify_token":    verifyToken,
		"app_secret":      appSecret,
	}
	fix, webhookSecret := seedOutgoingJobFixture(t, ctx, "wa-dl-secret", models.InboxChannelWhatsApp, cfg)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"message": "Invalid access_token=" + accessToken + " app_secret=" + appSecret +
					" webhook_secret=" + webhookSecret + " Authorization: Bearer " + accessToken +
					" https://bot:" + appSecret + "@graph.example/v21.0?access_token=" + accessToken,
				"type": "OAuthException",
				"code": 190,
			},
		})
	}))
	defer server.Close()

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(server.Client()),
		inbox.WithWhatsAppBaseURL(server.URL),
	)); err != nil {
		t.Fatalf("register WhatsAppDriver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	storage, err := services.NewLocalMediaStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	t.Cleanup(jobs.WithMediaStorage(storage))

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	msg, att := createPendingWhatsAppAttachment(t, ctx, fix, "wa-401-media", "doc.pdf", "application/pdf")

	client.Attempt(jobs.DownloadWhatsAppMediaJob{
		TenantID:        fix.tenantID,
		TenantUUID:      fix.tenantUUID,
		AttachmentID:    att.ID,
		AttachmentUUID:  att.UUID,
		InboxID:         fix.inbox.ID,
		InboxUUID:       fix.inbox.UUID,
		ConversationID:  fix.conv.ID,
		MessageID:       msg.ID,
		ExternalMediaID: "wa-401-media",
	}).AssertFailed()

	var reloaded models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		reloaded, err = model.Query[models.Attachment]().WhereEq("id", att.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload attachment: %v", err)
	}

	if reloaded.Status != models.AttachmentStatusFailed {
		t.Fatalf("status = %q, want failed", reloaded.Status)
	}
	if reloaded.LastError == nil {
		t.Fatal("expected sanitized last_error")
	}
	for _, secret := range []string{accessToken, verifyToken, appSecret, webhookSecret, fix.inbox.EncryptedConfig, fix.inbox.WebhookSecret} {
		if strings.Contains(*reloaded.LastError, secret) {
			t.Fatalf("last_error leaked secret %q: %q", secret, *reloaded.LastError)
		}
	}
	if !strings.Contains(*reloaded.LastError, "401") {
		t.Fatalf("expected HTTP status diagnostic preserved in last_error, got %q", *reloaded.LastError)
	}

	dispatched.AssertDispatchedTimes[conversation.AttachmentUpdated](1)
	assertRecordedAttachmentUpdatedCount(t, recorder, 1)
	if got := len(recordedAttachmentUpdatedEvents(recorder)); got != 1 {
		t.Fatalf("attachment.updated broadcasts = %d, want 1", got)
	}
	raw := formatRecordedPayload(recorder.Events()[0].Payload)
	for _, secret := range []string{accessToken, verifyToken, appSecret, webhookSecret} {
		if strings.Contains(raw, secret) {
			t.Fatalf("broadcast leaked secret %q: %s", secret, raw)
		}
	}
	if _, hasLastErr := recorder.Events()[0].Payload["last_error"]; hasLastErr {
		t.Fatalf("broadcast must not expose last_error: %s", raw)
	}
	if payload := recorder.Events()[0].Payload; payload["attachment_uuid"] != att.UUID || payload["status"] != models.AttachmentStatusFailed {
		t.Fatalf("unexpected attachment.updated payload: %s", raw)
	}
}

func TestDownloadWhatsAppMediaJobEnforcesTenantIsolationIdempotencyAndAfterCommitRollback(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	foundRegistered := false
	for _, job := range jobs.All {
		if reflect.TypeOf(job) == reflect.TypeOf(jobs.DownloadWhatsAppMediaJob{}) {
			foundRegistered = true
			break
		}
	}
	if !foundRegistered {
		t.Fatal("expected DownloadWhatsAppMediaJob to be registered in jobs.All")
	}

	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	fixA, _ := seedOutgoingJobFixture(t, ctx, "wa-iso-a", models.InboxChannelWhatsApp, inbox.Config{
		"phone_number_id": "10001",
		"access_token":    "EAA-iso-a",
	})
	fixB, _ := seedOutgoingJobFixture(t, ctx, "wa-iso-b", models.InboxChannelWhatsApp, inbox.Config{
		"phone_number_id": "10002",
		"access_token":    "EAA-iso-b",
	})

	var httpCalls atomic.Int32
	pngPayload := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x21}, 32)...)
	var mediaURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpCalls.Add(1)
		switch r.URL.Path {
		case "/v21.0/wa-iso-media":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messaging_product": "whatsapp",
				"id":                "wa-iso-media",
				"url":               mediaURL,
				"mime_type":         "image/png",
				"file_size":         len(pngPayload),
			})
		case "/cdn/wa-iso-media":
			_, _ = w.Write(pngPayload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	mediaURL = server.URL + "/cdn/wa-iso-media"

	allowlist, err := appconfig.NewMediaHostAllowlist("127.0.0.1")
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist: %v", err)
	}
	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(server.Client()),
		inbox.WithWhatsAppBaseURL(server.URL),
		inbox.WithWhatsAppMediaHostAllowlist(allowlist),
	)); err != nil {
		t.Fatalf("register WhatsAppDriver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	storage, err := services.NewLocalMediaStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	t.Cleanup(jobs.WithMediaStorage(storage))

	msgB, attB := createPendingWhatsAppAttachment(t, ctx, fixB, "wa-iso-media", "b.png", "image/png")

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	// Cross-tenant attempt using tenant A credentials against tenant B attachment must fail without touching tenant B or HTTP.
	client.Attempt(jobs.DownloadWhatsAppMediaJob{
		TenantID:        fixA.tenantID,
		TenantUUID:      fixA.tenantUUID,
		AttachmentID:    attB.ID,
		AttachmentUUID:  attB.UUID,
		InboxID:         fixA.inbox.ID,
		InboxUUID:       fixA.inbox.UUID,
		ConversationID:  fixB.conv.ID,
		MessageID:       msgB.ID,
		ExternalMediaID: "wa-iso-media",
	}).AssertFailed()
	if httpCalls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls on cross-tenant failure, got %d", httpCalls.Load())
	}

	// Invalid job payloads fail immediately without HTTP calls.
	for _, invalid := range []jobs.DownloadWhatsAppMediaJob{
		{TenantID: 0, TenantUUID: fixB.tenantUUID, AttachmentID: attB.ID, InboxID: fixB.inbox.ID, ExternalMediaID: "wa-iso-media"},
		{TenantID: fixB.tenantID, TenantUUID: " ", AttachmentID: attB.ID, InboxID: fixB.inbox.ID, ExternalMediaID: "wa-iso-media"},
		{TenantID: fixB.tenantID, TenantUUID: fixB.tenantUUID, AttachmentID: 0, InboxID: fixB.inbox.ID, ExternalMediaID: "wa-iso-media"},
		{TenantID: fixB.tenantID, TenantUUID: fixB.tenantUUID, AttachmentID: attB.ID, InboxID: 0, ExternalMediaID: "wa-iso-media"},
		{TenantID: fixB.tenantID, TenantUUID: fixB.tenantUUID, AttachmentID: attB.ID, InboxID: fixB.inbox.ID, ExternalMediaID: " "},
	} {
		client.Attempt(invalid).AssertFailed()
	}
	if httpCalls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls on invalid job inputs, got %d", httpCalls.Load())
	}

	// Rolled-back outer transaction must not commit attachment status or publish AfterCommit updates.
	validJob := jobs.DownloadWhatsAppMediaJob{
		TenantID:        fixB.tenantID,
		TenantUUID:      fixB.tenantUUID,
		AttachmentID:    attB.ID,
		AttachmentUUID:  attB.UUID,
		InboxID:         fixB.inbox.ID,
		InboxUUID:       fixB.inbox.UUID,
		ConversationID:  fixB.conv.ID,
		MessageID:       msgB.ID,
		ExternalMediaID: "wa-iso-media",
	}
	err = db.Transaction(ctx, func(txCtx context.Context) error {
		if err := validJob.Handle(txCtx); err != nil {
			return err
		}
		return errors.New("abort outer tx")
	})
	if err == nil {
		t.Fatal("expected rollback error")
	}
	dispatched.AssertNothingDispatched()
	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
	}

	var afterRollback models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fixB.tenantID, func(txCtx context.Context) error {
		var err error
		afterRollback, err = model.Query[models.Attachment]().WhereEq("id", attB.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload after rollback: %v", err)
	}
	if afterRollback.Status != models.AttachmentStatusPending {
		t.Fatalf("status after rollback = %q, want pending", afterRollback.Status)
	}

	// Real execution succeeds and subsequent re-delivery is an idempotent no-op.
	callsBeforeSuccess := httpCalls.Load()
	client.Attempt(validJob).AssertSucceeded()
	callsAfterSuccess := httpCalls.Load()
	if callsAfterSuccess-callsBeforeSuccess != 2 {
		t.Fatalf("expected 2 HTTP calls for two-step download, got %d", callsAfterSuccess-callsBeforeSuccess)
	}

	client.Attempt(validJob).AssertSucceeded()
	if httpCalls.Load() != callsAfterSuccess {
		t.Fatalf("expected idempotent no-op on already-ready attachment, got %d extra HTTP calls", httpCalls.Load()-callsAfterSuccess)
	}

	dispatched.AssertDispatchedTimes[conversation.AttachmentUpdated](1)
	assertRecordedAttachmentUpdatedCount(t, recorder, 1)
}

// raceMediaDriver is an offline ChannelDriver that also satisfies the
// whatsAppMediaDownloader contract, letting tests script what a concurrent
// winner does between loadDownloadTarget and the ready-state update.
type raceMediaDriver struct {
	channel    string
	downloadFn func(ctx context.Context, inb models.Inbox, mediaID string) (inbox.WhatsAppMedia, error)
}

func (d raceMediaDriver) Channel() string { return d.channel }

func (d raceMediaDriver) Send(context.Context, inbox.OutboundMessage) (inbox.SendResult, error) {
	return inbox.SendResult{Channel: d.channel, Stub: true}, nil
}

func (d raceMediaDriver) DownloadMedia(ctx context.Context, inb models.Inbox, mediaID string) (inbox.WhatsAppMedia, error) {
	return d.downloadFn(ctx, inb, mediaID)
}

func assertMediaFileBytes(t *testing.T, root, relPath string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, relPath))
	if err != nil {
		t.Fatalf("read media file %q: %v", relPath, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("media file %q content mismatch: got %d bytes, want %d", relPath, len(got), len(want))
	}
}

func TestDownloadWhatsAppMediaJobLostRaceRemovesOnlyNewlyWrittenFile(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	fix, _ := seedOutgoingJobFixture(t, ctx, "wa-dl-race", models.InboxChannelWhatsApp, inbox.Config{
		"phone_number_id": "55667788",
		"access_token":    "EAA-race-token",
	})

	mediaRoot := t.TempDir()
	storage, err := services.NewLocalMediaStorage(mediaRoot)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	t.Cleanup(jobs.WithMediaStorage(storage))

	loserPayload := append([]byte("OggS\x00\x02"), bytes.Repeat([]byte{0x5a}, 128)...)
	winnerPayload := append([]byte("OggS\x00\x02"), bytes.Repeat([]byte{0x77}, 96)...)

	msg, att := createPendingWhatsAppAttachment(t, ctx, fix, "wa-race-loser", "voice.ogg", "application/octet-stream")
	loserPath := fmt.Sprintf("tenants/%d/conversations/%d/%s.ogg", fix.tenantID, fix.conv.ID, att.UUID)
	winnerPath := fmt.Sprintf("tenants/%d/conversations/%d/%s-winner.ogg", fix.tenantID, fix.conv.ID, att.UUID)

	// The winning worker already stored its file before this run downloads.
	if err := storage.Save(ctx, winnerPath, bytes.NewReader(winnerPayload)); err != nil {
		t.Fatalf("save winner media file: %v", err)
	}

	var winnerClaims atomic.Int32
	reg := inbox.NewRegistry()
	if err := reg.Register(raceMediaDriver{
		channel: models.InboxChannelWhatsApp,
		downloadFn: func(ctx context.Context, inb models.Inbox, mediaID string) (inbox.WhatsAppMedia, error) {
			switch mediaID {
			case "wa-race-loser":
				// Simulate the concurrent winner claiming the pending row after
				// loadDownloadTarget validated it but before this worker's
				// ready-state update, so that update matches zero rows.
				err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					affected, err := db.Table("attachments").
						WhereEq("tenant_id", fix.tenantID).
						WhereEq("id", att.ID).
						WhereEq("status", models.AttachmentStatusPending).
						Update(txCtx, db.Values{
							"storage_disk": models.AttachmentStorageDiskLocal,
							"storage_path": winnerPath,
							"mime_type":    "application/ogg",
							"size_bytes":   int64(len(winnerPayload)),
							"status":       models.AttachmentStatusReady,
							"last_error":   nil,
							"updated_at":   time.Now().UTC(),
						})
					if err != nil {
						return err
					}
					if affected != 1 {
						return fmt.Errorf("winner claim affected %d rows, want 1", affected)
					}
					winnerClaims.Add(1)
					return nil
				})
				if err != nil {
					return inbox.WhatsAppMedia{}, err
				}
				return inbox.WhatsAppMedia{
					ID:       mediaID,
					MimeType: "audio/ogg; codecs=opus",
					FileSize: int64(len(loserPayload)),
					Data:     loserPayload,
				}, nil
			case "wa-race-solo":
				return inbox.WhatsAppMedia{
					ID:       mediaID,
					MimeType: "audio/ogg; codecs=opus",
					FileSize: int64(len(loserPayload)),
					Data:     loserPayload,
				}, nil
			default:
				return inbox.WhatsAppMedia{}, fmt.Errorf("unexpected media id %q", mediaID)
			}
		},
	}); err != nil {
		t.Fatalf("register raceMediaDriver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	// Losing worker: affected == 0 must succeed quietly and delete only the
	// file this run just wrote, never the winner's committed file.
	client.Attempt(jobs.DownloadWhatsAppMediaJob{
		TenantID:        fix.tenantID,
		TenantUUID:      fix.tenantUUID,
		AttachmentID:    att.ID,
		AttachmentUUID:  att.UUID,
		InboxID:         fix.inbox.ID,
		InboxUUID:       fix.inbox.UUID,
		ConversationID:  fix.conv.ID,
		MessageID:       msg.ID,
		ExternalMediaID: "wa-race-loser",
	}).AssertSucceeded()
	if winnerClaims.Load() != 1 {
		t.Fatalf("winner claimed %d times, want exactly 1", winnerClaims.Load())
	}

	if _, err := os.Stat(filepath.Join(mediaRoot, loserPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("loser file %q still on disk (stat err=%v), want it deleted", loserPath, err)
	}
	assertMediaFileBytes(t, mediaRoot, winnerPath, winnerPayload)

	var afterRace models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		afterRace, err = model.Query[models.Attachment]().WhereEq("id", att.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload raced attachment: %v", err)
	}
	if afterRace.Status != models.AttachmentStatusReady {
		t.Fatalf("raced status = %q, want ready (winner's claim preserved)", afterRace.Status)
	}
	if afterRace.StoragePath != winnerPath {
		t.Fatalf("raced storage_path = %q, want winner path %q", afterRace.StoragePath, winnerPath)
	}
	if afterRace.SizeBytes != int64(len(winnerPayload)) {
		t.Fatalf("raced size_bytes = %d, want winner size %d", afterRace.SizeBytes, len(winnerPayload))
	}

	// The losing worker must not publish a ready update for the winner's row.
	dispatched.AssertNothingDispatched()
	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
	}

	// Successful attachment update retains its newly written file.
	msgSolo, attSolo := createPendingWhatsAppAttachment(t, ctx, fix, "wa-race-solo", "voice-solo.ogg", "application/octet-stream")
	soloPath := fmt.Sprintf("tenants/%d/conversations/%d/%s.ogg", fix.tenantID, fix.conv.ID, attSolo.UUID)
	client.Attempt(jobs.DownloadWhatsAppMediaJob{
		TenantID:        fix.tenantID,
		TenantUUID:      fix.tenantUUID,
		AttachmentID:    attSolo.ID,
		AttachmentUUID:  attSolo.UUID,
		InboxID:         fix.inbox.ID,
		InboxUUID:       fix.inbox.UUID,
		ConversationID:  fix.conv.ID,
		MessageID:       msgSolo.ID,
		ExternalMediaID: "wa-race-solo",
	}).AssertSucceeded()

	assertMediaFileBytes(t, mediaRoot, soloPath, loserPayload)
	assertMediaFileBytes(t, mediaRoot, winnerPath, winnerPayload)
	if _, err := os.Stat(filepath.Join(mediaRoot, loserPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("loser file %q reappeared or survived (stat err=%v)", loserPath, err)
	}

	var afterSolo models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		afterSolo, err = model.Query[models.Attachment]().WhereEq("id", attSolo.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload solo attachment: %v", err)
	}
	if afterSolo.Status != models.AttachmentStatusReady {
		t.Fatalf("solo status = %q, want ready (last_error=%v)", afterSolo.Status, afterSolo.LastError)
	}
	if afterSolo.StoragePath != soloPath {
		t.Fatalf("solo storage_path = %q, want %q", afterSolo.StoragePath, soloPath)
	}

	dispatched.AssertDispatchedTimes[conversation.AttachmentUpdated](1)
	dispatched.AssertDispatched(func(ev conversation.AttachmentUpdated) bool {
		return ev.AttachmentUUID == attSolo.UUID && ev.Status == models.AttachmentStatusReady
	})
	assertRecordedAttachmentUpdatedCount(t, recorder, 1)
}

func seedDownloadAITurnFixture(
	t *testing.T,
	ctx context.Context,
	slug string,
	mediaPolicy string,
	supportsVision bool,
) (aiTurnJobFixture, models.Attachment) {
	t.Helper()

	fix := seedAIJobFixture(t, ctx, slug)
	t0 := time.Date(2026, 12, 26, 22, 0, 0, 0, time.UTC)
	setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

	extMediaID := "wa-ai-dl-" + slug
	var att models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		if err := model.Update(txCtx, &fix.primaryModel, db.Values{
			"supports_vision": supportsVision,
		}); err != nil {
			return err
		}
		if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
			"media_policy": mediaPolicy,
		}); err != nil {
			return err
		}
		att = models.Attachment{
			TenantID:         fix.tenantID,
			UUID:             str.UUID7(),
			ConversationID:   fix.conversation.ID,
			MessageID:        fix.triggerMessageID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      "",
			OriginalFilename: "receipt.png",
			MimeType:         "image/png",
			SizeBytes:        0,
			ExternalMediaID:  &extMediaID,
			Status:           models.AttachmentStatusPending,
		}
		return model.Create(txCtx, &att)
	}); err != nil {
		t.Fatalf("configure download AI fixture %s: %v", slug, err)
	}

	return fix, att
}

func TestDownloadWhatsAppMediaJobReEnqueuesAITurnPostCommit(t *testing.T) {
	pngPayload := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x42}, 64)...)

	t.Run("ready transition re-enqueues ProcessAITurnJob post-commit only for analyze_with_ai and supports_vision", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		t0 := time.Date(2026, 12, 26, 22, 5, 0, 0, time.UTC)
		client.TravelTo(t0)

		fix, att := seedDownloadAITurnFixture(t, ctx, "dl-ai-ready-override", models.AIProfileMediaPolicyHandoffHuman, true)

		// Verify effective media_policy honors agent_ai_configs.overrides["media_policy"].
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.defaultConfig, db.Values{
				"overrides": db.NewJSON(map[string]any{
					"media_policy":       models.AIProfileMediaPolicyAnalyzeWithAI,
					"coalesce_window_ms": 1500,
				}),
			}); err != nil {
				return err
			}
			fix.defaultProfile.MediaPolicy = models.AIProfileMediaPolicyHandoffHuman
			return nil
		}); err != nil {
			t.Fatalf("set agent override: %v", err)
		}

		storage, err := services.NewLocalMediaStorage(t.TempDir())
		if err != nil {
			t.Fatalf("NewLocalMediaStorage: %v", err)
		}
		t.Cleanup(jobs.WithMediaStorage(storage))

		reg := inbox.NewRegistry()
		if err := reg.Register(raceMediaDriver{
			channel: models.InboxChannelWhatsApp,
			downloadFn: func(context.Context, models.Inbox, string) (inbox.WhatsAppMedia, error) {
				return inbox.WhatsAppMedia{
					ID:       *att.ExternalMediaID,
					MimeType: "image/png",
					FileSize: int64(len(pngPayload)),
					Data:     pngPayload,
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		t.Cleanup(jobs.WithChannelDriverRegistry(reg))

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)

		client.Attempt(jobs.DownloadWhatsAppMediaJob{
			TenantID:        fix.tenantID,
			TenantUUID:      fix.tenantUUID,
			AttachmentID:    att.ID,
			AttachmentUUID:  att.UUID,
			InboxID:         fix.inbox.ID,
			InboxUUID:       fix.inbox.UUID,
			ConversationID:  fix.conversation.ID,
			MessageID:       fix.triggerMessageID,
			ExternalMediaID: *att.ExternalMediaID,
		}).AssertSucceeded()

		dispatched.AssertDispatchedTimes[conversation.AttachmentUpdated](1)
		assertRecordedAttachmentUpdatedCount(t, recorder, 1)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
		queued.AssertPushed(func(pushed queuetest.Job[jobs.ProcessAITurnJob]) bool {
			return pushed.Delay == 1500*time.Millisecond &&
				pushed.Job.TenantID == fix.tenantID &&
				pushed.Job.TenantUUID == fix.tenantUUID &&
				pushed.Job.ConversationID == fix.conversation.ID &&
				pushed.Job.ConversationUUID == fix.conversation.UUID &&
				pushed.Job.TriggerMessageID == fix.triggerMessageID &&
				pushed.Job.EnqueuedAt.Equal(t0)
		})
	})

	t.Run("failed transition re-enqueues ProcessAITurnJob post-commit and triggers 0-token attachment_failed_fallback", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		t0 := time.Date(2026, 12, 26, 22, 10, 0, 0, time.UTC)
		client.TravelTo(t0)

		fix, att := seedDownloadAITurnFixture(t, ctx, "dl-ai-failed", models.AIProfileMediaPolicyAnalyzeWithAI, true)

		storage, err := services.NewLocalMediaStorage(t.TempDir())
		if err != nil {
			t.Fatalf("NewLocalMediaStorage: %v", err)
		}
		t.Cleanup(jobs.WithMediaStorage(storage))

		reg := inbox.NewRegistry()
		if err := reg.Register(raceMediaDriver{
			channel: models.InboxChannelWhatsApp,
			downloadFn: func(context.Context, models.Inbox, string) (inbox.WhatsAppMedia, error) {
				return inbox.WhatsAppMedia{}, errors.New("upstream media CDN timeout")
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		t.Cleanup(jobs.WithChannelDriverRegistry(reg))

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)

		client.Attempt(jobs.DownloadWhatsAppMediaJob{
			TenantID:        fix.tenantID,
			TenantUUID:      fix.tenantUUID,
			AttachmentID:    att.ID,
			AttachmentUUID:  att.UUID,
			InboxID:         fix.inbox.ID,
			InboxUUID:       fix.inbox.UUID,
			ConversationID:  fix.conversation.ID,
			MessageID:       fix.triggerMessageID,
			ExternalMediaID: *att.ExternalMediaID,
		}).AssertFailed()

		dispatched.AssertDispatchedTimes[conversation.AttachmentUpdated](1)
		assertRecordedAttachmentUpdatedCount(t, recorder, 1)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
		pushed := queued.Pushed[jobs.ProcessAITurnJob]()
		if len(pushed) != 1 || pushed[0].Job.TriggerMessageID != fix.triggerMessageID {
			t.Fatalf("unexpected pushed ProcessAITurnJob list: %+v", pushed)
		}

		// Execute the re-enqueued ProcessAITurnJob and verify it skips the LLM and executes 0-token handoff_human.
		var llmCalls atomic.Int32
		llmReg := llm.NewRegistry()
		if err := llmReg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
				llmCalls.Add(1)
				return llm.ChatResponse{Content: "should not be called"}, nil
			},
		}); err != nil {
			t.Fatalf("llmReg.Register: %v", err)
		}
		t.Cleanup(jobs.WithLLMRegistry(llmReg))

		if err := pushed[0].Job.Handle(ctx); err != nil {
			t.Fatalf("ProcessAITurnJob.Handle after failed download: %v", err)
		}
		if llmCalls.Load() != 0 {
			t.Fatalf("expected 0 LLM calls on attachment_failed_fallback, got %d", llmCalls.Load())
		}

		conv := reloadAIJobConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if !conv.AIPaused || conv.AIPauseReason == nil || *conv.AIPauseReason != "attachment_failed_fallback" {
			t.Fatalf("expected ai_paused=true with reason attachment_failed_fallback, got paused=%t reason=%v", conv.AIPaused, conv.AIPauseReason)
		}
		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 ||
			logs[0].Outcome != models.AITurnLogOutcomeHandoffHuman ||
			logs[0].Reason == nil || *logs[0].Reason != "attachment_failed_fallback" ||
			logs[0].TotalTokens == nil || *logs[0].TotalTokens != 0 {
			t.Fatalf("unexpected turn logs on attachment_failed_fallback: %+v", logs)
		}
	})

	t.Run("does not re-enqueue for handoff_human, ask_text, or vision-disabled configs on ready or failed", func(t *testing.T) {
		cases := []struct {
			name           string
			mediaPolicy    string
			supportsVision bool
			failDownload   bool
		}{
			{"handoff_human ready", models.AIProfileMediaPolicyHandoffHuman, true, false},
			{"handoff_human failed", models.AIProfileMediaPolicyHandoffHuman, true, true},
			{"ask_text ready", models.AIProfileMediaPolicyAskText, true, false},
			{"ask_text failed", models.AIProfileMediaPolicyAskText, true, true},
			{"vision disabled ready", models.AIProfileMediaPolicyAnalyzeWithAI, false, false},
			{"vision disabled failed", models.AIProfileMediaPolicyAnalyzeWithAI, false, true},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client := newAIJobTestClient(t)
				ctx := client.Context()
				fix, att := seedDownloadAITurnFixture(t, ctx, "no-reenq-"+strings.ReplaceAll(tc.name, " ", "-"), tc.mediaPolicy, tc.supportsVision)

				storage, err := services.NewLocalMediaStorage(t.TempDir())
				if err != nil {
					t.Fatalf("NewLocalMediaStorage: %v", err)
				}
				t.Cleanup(jobs.WithMediaStorage(storage))

				reg := inbox.NewRegistry()
				if err := reg.Register(raceMediaDriver{
					channel: models.InboxChannelWhatsApp,
					downloadFn: func(context.Context, models.Inbox, string) (inbox.WhatsAppMedia, error) {
						if tc.failDownload {
							return inbox.WhatsAppMedia{}, errors.New("download error")
						}
						return inbox.WhatsAppMedia{
							ID:       *att.ExternalMediaID,
							MimeType: "image/png",
							FileSize: int64(len(pngPayload)),
							Data:     pngPayload,
						}, nil
					},
				}); err != nil {
					t.Fatalf("reg.Register: %v", err)
				}
				t.Cleanup(jobs.WithChannelDriverRegistry(reg))

				queued := queuetest.New(client)
				attempt := client.Attempt(jobs.DownloadWhatsAppMediaJob{
					TenantID:        fix.tenantID,
					TenantUUID:      fix.tenantUUID,
					AttachmentID:    att.ID,
					AttachmentUUID:  att.UUID,
					InboxID:         fix.inbox.ID,
					InboxUUID:       fix.inbox.UUID,
					ConversationID:  fix.conversation.ID,
					MessageID:       fix.triggerMessageID,
					ExternalMediaID: *att.ExternalMediaID,
				})
				if tc.failDownload {
					attempt.AssertFailed()
				} else {
					attempt.AssertSucceeded()
				}
				queued.AssertPushedTimes[jobs.ProcessAITurnJob](0)
			})
		}
	})

	t.Run("uses latest inbound trigger in same turn and skips re-enqueue if outbound reply already sent", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		t0 := time.Date(2026, 12, 26, 22, 15, 0, 0, time.UTC)
		client.TravelTo(t0)

		fix, att := seedDownloadAITurnFixture(t, ctx, "dl-coalesce-msg", models.AIProfileMediaPolicyAnalyzeWithAI, true)

		var newerInboundID int64
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			msg2 := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "Please check this screenshot",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			if err := model.Create(txCtx, &msg2); err != nil {
				return err
			}
			newerInboundID = msg2.ID
			return nil
		}); err != nil {
			t.Fatalf("insert newer inbound: %v", err)
		}

		storage, err := services.NewLocalMediaStorage(t.TempDir())
		if err != nil {
			t.Fatalf("NewLocalMediaStorage: %v", err)
		}
		t.Cleanup(jobs.WithMediaStorage(storage))

		reg := inbox.NewRegistry()
		if err := reg.Register(raceMediaDriver{
			channel: models.InboxChannelWhatsApp,
			downloadFn: func(context.Context, models.Inbox, string) (inbox.WhatsAppMedia, error) {
				return inbox.WhatsAppMedia{
					ID:       *att.ExternalMediaID,
					MimeType: "image/png",
					FileSize: int64(len(pngPayload)),
					Data:     pngPayload,
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		t.Cleanup(jobs.WithChannelDriverRegistry(reg))

		queued := queuetest.New(client)
		client.Attempt(jobs.DownloadWhatsAppMediaJob{
			TenantID:        fix.tenantID,
			TenantUUID:      fix.tenantUUID,
			AttachmentID:    att.ID,
			AttachmentUUID:  att.UUID,
			InboxID:         fix.inbox.ID,
			InboxUUID:       fix.inbox.UUID,
			ConversationID:  fix.conversation.ID,
			MessageID:       fix.triggerMessageID,
			ExternalMediaID: *att.ExternalMediaID,
		}).AssertSucceeded()

		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
		queued.AssertPushed(func(pushed queuetest.Job[jobs.ProcessAITurnJob]) bool {
			return pushed.Job.TriggerMessageID == newerInboundID
		})

		// Prior-turn attachment after an outbound reply must not re-enqueue.
		ext2 := "wa-old-turn-att"
		var att2 models.Attachment
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			out := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionOutbound,
				SenderType:     models.MessageSenderTypeAgent,
				SenderAgentID:  &fix.defaultAgent.ID,
				Body:           "Handled",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			if err := model.Create(txCtx, &out); err != nil {
				return err
			}
			att2 = models.Attachment{
				TenantID:         fix.tenantID,
				UUID:             str.UUID7(),
				ConversationID:   fix.conversation.ID,
				MessageID:        fix.triggerMessageID,
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      "",
				OriginalFilename: "old.png",
				MimeType:         "image/png",
				SizeBytes:        0,
				ExternalMediaID:  &ext2,
				Status:           models.AttachmentStatusPending,
			}
			return model.Create(txCtx, &att2)
		}); err != nil {
			t.Fatalf("seed prior turn attachment: %v", err)
		}

		client.Attempt(jobs.DownloadWhatsAppMediaJob{
			TenantID:        fix.tenantID,
			TenantUUID:      fix.tenantUUID,
			AttachmentID:    att2.ID,
			AttachmentUUID:  att2.UUID,
			InboxID:         fix.inbox.ID,
			InboxUUID:       fix.inbox.UUID,
			ConversationID:  fix.conversation.ID,
			MessageID:       fix.triggerMessageID,
			ExternalMediaID: ext2,
		}).AssertSucceeded()
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
	})

	t.Run("outer tx rollback suppresses re-enqueue", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		fix, att := seedDownloadAITurnFixture(t, ctx, "dl-ai-rollback", models.AIProfileMediaPolicyAnalyzeWithAI, true)

		storage, err := services.NewLocalMediaStorage(t.TempDir())
		if err != nil {
			t.Fatalf("NewLocalMediaStorage: %v", err)
		}
		t.Cleanup(jobs.WithMediaStorage(storage))

		reg := inbox.NewRegistry()
		if err := reg.Register(raceMediaDriver{
			channel: models.InboxChannelWhatsApp,
			downloadFn: func(context.Context, models.Inbox, string) (inbox.WhatsAppMedia, error) {
				return inbox.WhatsAppMedia{
					ID:       *att.ExternalMediaID,
					MimeType: "image/png",
					FileSize: int64(len(pngPayload)),
					Data:     pngPayload,
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		t.Cleanup(jobs.WithChannelDriverRegistry(reg))

		queued := queuetest.New(client)
		rbErr := db.Transaction(ctx, func(txCtx context.Context) error {
			if err := (jobs.DownloadWhatsAppMediaJob{
				TenantID:        fix.tenantID,
				TenantUUID:      fix.tenantUUID,
				AttachmentID:    att.ID,
				AttachmentUUID:  att.UUID,
				InboxID:         fix.inbox.ID,
				InboxUUID:       fix.inbox.UUID,
				ConversationID:  fix.conversation.ID,
				MessageID:       fix.triggerMessageID,
				ExternalMediaID: *att.ExternalMediaID,
			}).Handle(txCtx); err != nil {
				return err
			}
			return errors.New("abort outer tx")
		})
		if rbErr == nil {
			t.Fatal("expected rollback error")
		}
		queued.AssertNothingPushed()
	})

	t.Run("post-commit dispatch errors are returned directly on ready and failed transitions", func(t *testing.T) {
		for _, failDownload := range []bool{false, true} {
			t.Run(fmt.Sprintf("failDownload=%t", failDownload), func(t *testing.T) {
				sentinelErr := errors.New("redis dispatch error")
				driver := &selectiveFailQueueDriver{
					match: "ProcessAITurnJob",
					err:   sentinelErr,
				}
				errClient := newAIJobTestClient(t,
					laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
						opts.QueueConnections = map[string]queue.Connection{
							"failing-redis": {Driver: driver, Queue: "default"},
						}
					}),
					laraveltest.Queue("failing-redis"),
				)
				errCtx := errClient.Context()

				slug := fmt.Sprintf("dl-ai-err-%t", failDownload)
				errFix, errAtt := seedDownloadAITurnFixture(t, errCtx, slug, models.AIProfileMediaPolicyAnalyzeWithAI, true)

				errStorage, err := services.NewLocalMediaStorage(t.TempDir())
				if err != nil {
					t.Fatalf("NewLocalMediaStorage: %v", err)
				}
				t.Cleanup(jobs.WithMediaStorage(errStorage))

				errReg := inbox.NewRegistry()
				if err := errReg.Register(raceMediaDriver{
					channel: models.InboxChannelWhatsApp,
					downloadFn: func(context.Context, models.Inbox, string) (inbox.WhatsAppMedia, error) {
						if failDownload {
							return inbox.WhatsAppMedia{}, errors.New("cdn error")
						}
						return inbox.WhatsAppMedia{
							ID:       *errAtt.ExternalMediaID,
							MimeType: "image/png",
							FileSize: int64(len(pngPayload)),
							Data:     pngPayload,
						}, nil
					},
				}); err != nil {
					t.Fatalf("errReg.Register: %v", err)
				}
				t.Cleanup(jobs.WithChannelDriverRegistry(errReg))

				handleErr := (jobs.DownloadWhatsAppMediaJob{
					TenantID:        errFix.tenantID,
					TenantUUID:      errFix.tenantUUID,
					AttachmentID:    errAtt.ID,
					AttachmentUUID:  errAtt.UUID,
					InboxID:         errFix.inbox.ID,
					InboxUUID:       errFix.inbox.UUID,
					ConversationID:  errFix.conversation.ID,
					MessageID:       errFix.triggerMessageID,
					ExternalMediaID: *errAtt.ExternalMediaID,
				}).Handle(errCtx)

				if !errors.Is(handleErr, sentinelErr) {
					t.Fatalf("failDownload=%t: Handle error = %v, want %v", failDownload, handleErr, sentinelErr)
				}

				var reloaded models.Attachment
				if err := (services.TenantContext{}).WithTenantOnlyTx(errCtx, errFix.tenantID, func(txCtx context.Context) error {
					var qErr error
					reloaded, qErr = model.Query[models.Attachment]().WhereEq("id", errAtt.ID).First(txCtx)
					return qErr
				}); err != nil {
					t.Fatalf("reload attachment: %v", err)
				}
				wantStatus := models.AttachmentStatusReady
				if failDownload {
					wantStatus = models.AttachmentStatusFailed
				}
				if reloaded.Status != wantStatus {
					t.Fatalf("failDownload=%t: persisted status = %q, want %q", failDownload, reloaded.Status, wantStatus)
				}
			})
		}
	})

	t.Run("lost update race does not re-enqueue ProcessAITurnJob", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		fix, att := seedDownloadAITurnFixture(t, ctx, "dl-ai-lost-race", models.AIProfileMediaPolicyAnalyzeWithAI, true)

		storage, err := services.NewLocalMediaStorage(t.TempDir())
		if err != nil {
			t.Fatalf("NewLocalMediaStorage: %v", err)
		}
		t.Cleanup(jobs.WithMediaStorage(storage))

		reg := inbox.NewRegistry()
		if err := reg.Register(raceMediaDriver{
			channel: models.InboxChannelWhatsApp,
			downloadFn: func(ctx context.Context, _ models.Inbox, mediaID string) (inbox.WhatsAppMedia, error) {
				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					_, updateErr := db.Table("attachments").
						WhereEq("tenant_id", fix.tenantID).
						WhereEq("id", att.ID).
						WhereEq("status", models.AttachmentStatusPending).
						Update(txCtx, db.Values{
							"status":       models.AttachmentStatusReady,
							"storage_path": "tenants/winner/file.png",
							"updated_at":   time.Now().UTC(),
						})
					return updateErr
				}); err != nil {
					return inbox.WhatsAppMedia{}, err
				}
				return inbox.WhatsAppMedia{
					ID:       mediaID,
					MimeType: "image/png",
					FileSize: int64(len(pngPayload)),
					Data:     pngPayload,
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		t.Cleanup(jobs.WithChannelDriverRegistry(reg))

		queued := queuetest.New(client)
		client.Attempt(jobs.DownloadWhatsAppMediaJob{
			TenantID:        fix.tenantID,
			TenantUUID:      fix.tenantUUID,
			AttachmentID:    att.ID,
			AttachmentUUID:  att.UUID,
			InboxID:         fix.inbox.ID,
			InboxUUID:       fix.inbox.UUID,
			ConversationID:  fix.conversation.ID,
			MessageID:       fix.triggerMessageID,
			ExternalMediaID: *att.ExternalMediaID,
		}).AssertSucceeded()
		queued.AssertNothingPushed()
	})
}
