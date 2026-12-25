package feature_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	appconfig "app/config"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
)

type spyMediaStorage struct {
	inner     services.MediaStorage
	openCount atomic.Int64
	closeCnt  atomic.Int64
}

func (s *spyMediaStorage) Save(ctx context.Context, path string, r io.Reader) error {
	return s.inner.Save(ctx, path, r)
}

func (s *spyMediaStorage) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	rc, err := s.inner.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	s.openCount.Add(1)
	return &spyReadCloser{ReadCloser: rc, closeCnt: &s.closeCnt}, nil
}

func (s *spyMediaStorage) Delete(ctx context.Context, path string) error {
	return s.inner.Delete(ctx, path)
}

type spyReadCloser struct {
	io.ReadCloser
	closeCnt *atomic.Int64
	closed   atomic.Bool
}

func (s *spyReadCloser) Close() error {
	if s.closed.CompareAndSwap(false, true) {
		s.closeCnt.Add(1)
	}
	return s.ReadCloser.Close()
}

type attachmentShowFixture struct {
	tenant1ID int64
	tenant2ID int64
	conv1ID   int64
	conv2ID   int64
	msg1ID    int64
	msg2ID    int64
}

func seedAttachmentShowFixture(t *testing.T, ctx context.Context) attachmentShowFixture {
	t.Helper()

	tenant1ID := insertConversationTestTenant(t, ctx, "att-show-1")
	tenant2ID := insertConversationTestTenant(t, ctx, "att-show-2")

	var fix attachmentShowFixture
	fix.tenant1ID = tenant1ID
	fix.tenant2ID = tenant2ID

	seedTenant := func(tenantID int64, suffix string) (int64, int64) {
		var convID, msgID int64
		err := services.TenantContext{}.WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
			inb := models.Inbox{
				TenantID:        tenantID,
				UUID:            str.UUID7(),
				Name:            "Inbox " + suffix,
				Channel:         models.InboxChannelWhatsApp,
				EncryptedConfig: "enc-" + suffix,
				WebhookSecret:   "sec-" + suffix,
			}
			if err := model.Create(txCtx, &inb); err != nil {
				return err
			}

			contact := models.Contact{
				TenantID: tenantID,
				UUID:     str.UUID7(),
				Name:     "Contact " + suffix,
			}
			if err := model.Create(txCtx, &contact); err != nil {
				return err
			}

			conv := models.Conversation{
				TenantID:  tenantID,
				UUID:      str.UUID7(),
				InboxID:   inb.ID,
				ContactID: contact.ID,
			}
			if err := model.Create(txCtx, &conv); err != nil {
				return err
			}
			convID = conv.ID

			msg := models.Message{
				TenantID:       tenantID,
				UUID:           str.UUID7(),
				ConversationID: conv.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "Media message " + suffix,
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			if err := model.Create(txCtx, &msg); err != nil {
				return err
			}
			msgID = msg.ID
			return nil
		})
		if err != nil {
			t.Fatalf("seed attachment show tenant %s: %v", suffix, err)
		}
		return convID, msgID
	}

	fix.conv1ID, fix.msg1ID = seedTenant(tenant1ID, "one")
	fix.conv2ID, fix.msg2ID = seedTenant(tenant2ID, "two")
	return fix
}

func createAttachmentRow(
	t *testing.T,
	ctx context.Context,
	tenantID, convID, msgID int64,
	storagePath, originalFilename, mimeType, status string,
	sizeBytes int64,
) models.Attachment {
	t.Helper()

	var att models.Attachment
	err := services.TenantContext{}.WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		att = models.Attachment{
			TenantID:         tenantID,
			UUID:             str.UUID7(),
			ConversationID:   convID,
			MessageID:        msgID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      storagePath,
			OriginalFilename: originalFilename,
			MimeType:         mimeType,
			SizeBytes:        sizeBytes,
			Status:           status,
		}
		return model.Create(txCtx, &att)
	})
	if err != nil {
		t.Fatalf("create attachment row: %v", err)
	}
	return att
}

func grantAttachmentShowRuntimePrivileges(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT SELECT ON users, tenants, tenant_users, attachments TO krm_app",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}
}

func TestAttachmentShowRouteRequiresAuthAndActiveMembership(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	validUUID := str.UUID7()
	client.WithoutRedirects().Get("/attachments/" + validUUID).AssertRedirect("/login")

	user := seedDashboardUser(t, client, "Attachment Auth User", "att-auth@example.test")
	client.WithoutRedirects().ActingAs(&user).Get("/attachments/" + validUUID).AssertRedirect("/login")

	otherUser := seedDashboardUser(t, client, "Attachment Other User", "att-other@example.test")
	inactiveTenant := seedDashboardTenant(t, ctx, "Inactive Att", "inactive-att-t", "#111111", "#222222", nil, false)
	otherTenant := seedDashboardTenant(t, ctx, "Other Att", "other-att-t", "#333333", "#444444", nil, true)
	seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "agent", "online", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "agent", "online", nil)

	for _, forbiddenTenantID := range []int64{inactiveTenant.ID, otherTenant.ID} {
		client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID}).
			Get("/attachments/" + validUUID).
			AssertRedirect("/login")
	}
}

func TestAttachmentShowStreamsPrivateContentWithHeadersAndEnforcesRLSIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	localStore, err := services.NewLocalMediaStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	spyStore := &spyMediaStorage{inner: localStore}
	mediaCfg := appconfig.MediaFrom(ctx)
	mediaCfg.Storage = spyStore

	fix := seedAttachmentShowFixture(t, ctx)
	user1 := seedDashboardUser(t, client, "Tenant One Agent", "att-t1@example.test")
	user2 := seedDashboardUser(t, client, "Tenant Two Agent", "att-t2@example.test")
	seedDashboardMembership(t, ctx, fix.tenant1ID, user1.ID, "agent", "online", nil)
	seedDashboardMembership(t, ctx, fix.tenant2ID, user2.ID, "agent", "online", nil)
	// Give user1 membership in tenant 2 too, to verify active-tenant scoping blocks tenant 1 attachment when active in tenant 2.
	seedDashboardMembership(t, ctx, fix.tenant2ID, user1.ID, "agent", "online", nil)

	pdfBytes := []byte("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n")
	t1Path := "tenants/1/conversations/1/report.pdf"
	if err := localStore.Save(ctx, t1Path, bytes.NewReader(pdfBytes)); err != nil {
		t.Fatalf("save tenant1 attachment: %v", err)
	}
	t1Att := createAttachmentRow(
		t,
		ctx,
		fix.tenant1ID,
		fix.conv1ID,
		fix.msg1ID,
		t1Path,
		"../../etc/passwd\r\nSet-Cookie: evil=1",
		"application/pdf",
		models.AttachmentStatusReady,
		int64(len(pdfBytes)),
	)

	// Attachment belonging to tenant 2 must return 404 when accessed from tenant 1.
	t2Bytes := []byte("secret-tenant-two-payload")
	t2Path := "tenants/2/conversations/2/secret.txt"
	if err := localStore.Save(ctx, t2Path, bytes.NewReader(t2Bytes)); err != nil {
		t.Fatalf("save tenant2 attachment: %v", err)
	}
	t2Att := createAttachmentRow(
		t,
		ctx,
		fix.tenant2ID,
		fix.conv2ID,
		fix.msg2ID,
		t2Path,
		"secret.txt",
		"text/plain",
		models.AttachmentStatusReady,
		int64(len(t2Bytes)),
	)

	// Pending attachment and missing-file attachment must return 404.
	pendingAtt := createAttachmentRow(
		t,
		ctx,
		fix.tenant1ID,
		fix.conv1ID,
		fix.msg1ID,
		"",
		"pending.png",
		"image/png",
		models.AttachmentStatusPending,
		0,
	)
	missingFileAtt := createAttachmentRow(
		t,
		ctx,
		fix.tenant1ID,
		fix.conv1ID,
		fix.msg1ID,
		"tenants/1/conversations/1/does-not-exist.png",
		"missing.png",
		"image/png",
		models.AttachmentStatusReady,
		100,
	)

	// Defense-in-depth: an attachment whose DB MIME is HTML must be neutralized to application/octet-stream.
	htmlDisguisedPath := "tenants/1/conversations/1/disguised.bin"
	if err := localStore.Save(ctx, htmlDisguisedPath, strings.NewReader("<script>alert(1)</script>")); err != nil {
		t.Fatalf("save disguised attachment: %v", err)
	}
	htmlDisguisedAtt := createAttachmentRow(
		t,
		ctx,
		fix.tenant1ID,
		fix.conv1ID,
		fix.msg1ID,
		htmlDisguisedPath,
		`bad"name;param=1.html`,
		"text/html",
		models.AttachmentStatusReady,
		25,
	)

	// Verify named route URL generation.
	routeURL := client.Route("attachments.show", t1Att.UUID)
	if !strings.HasSuffix(routeURL, "/attachments/"+t1Att.UUID) {
		t.Fatalf("unexpected named route URL %q", routeURL)
	}

	grantAttachmentShowRuntimePrivileges(t, ctx)

	authedT1 := client.ActingAs(&user1).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant1ID})

	// Happy path: streams exact private content and required security headers.
	res := authedT1.Get("/attachments/" + t1Att.UUID).AssertOK()
	if res.Body != string(pdfBytes) {
		t.Fatalf("unexpected streamed body: got %q, want %q", res.Body, string(pdfBytes))
	}
	if got := res.Header.Get("Content-Type"); got != "application/pdf" {
		t.Fatalf("Content-Type = %q, want application/pdf", got)
	}
	if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := res.Header.Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q, want private, no-store", got)
	}
	wantDisposition := services.AttachmentContentDisposition("../../etc/passwd\r\nSet-Cookie: evil=1")
	if got := res.Header.Get("Content-Disposition"); got != wantDisposition {
		t.Fatalf("Content-Disposition = %q, want %q", got, wantDisposition)
	}
	if strings.ContainsAny(res.Header.Get("Content-Disposition"), "\r\n\x00") ||
		strings.Contains(res.Header.Get("Content-Disposition"), "..") ||
		strings.Contains(res.Header.Get("Content-Disposition"), "Set-Cookie") {
		t.Fatalf("unsafe Content-Disposition header: %q", res.Header.Get("Content-Disposition"))
	}

	// HEAD request succeeds with identical headers, empty body, and closes reader cleanly.
	headRes := authedT1.Head("/attachments/" + t1Att.UUID).AssertOK()
	if headRes.Body != "" {
		t.Fatalf("expected empty HEAD body, got %q", headRes.Body)
	}
	if got := headRes.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("HEAD X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := headRes.Header.Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("HEAD Cache-Control = %q, want private, no-store", got)
	}
	if spyStore.openCount.Load() != 2 || spyStore.closeCnt.Load() != 2 {
		t.Fatalf("expected 2 opens and 2 closes across GET+HEAD, got open=%d close=%d", spyStore.openCount.Load(), spyStore.closeCnt.Load())
	}

	// Active HTML MIME is downgraded to application/octet-stream with sanitized filename.
	disguisedRes := authedT1.Get("/attachments/" + htmlDisguisedAtt.UUID).AssertOK()
	if got := disguisedRes.Header.Get("Content-Type"); got != "application/octet-stream" {
		t.Fatalf("disguised Content-Type = %q, want application/octet-stream", got)
	}
	if got := disguisedRes.Header.Get("Content-Disposition"); got != services.AttachmentContentDisposition(`bad"name;param=1.html`) {
		t.Fatalf("disguised Content-Disposition = %q", got)
	}

	// Cross-tenant isolation (tenant 2 attachment requested by tenant 1 user -> 404).
	authedT1.Get("/attachments/" + t2Att.UUID).AssertStatus(http.StatusNotFound)

	// Multi-tenant user active in tenant 2 cannot read tenant 1's attachment -> 404.
	client.ActingAs(&user1).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant2ID}).
		Get("/attachments/" + t1Att.UUID).
		AssertStatus(http.StatusNotFound)

	// Nonexistent UUID, invalid UUID, pending attachment, and missing file -> 404.
	authedT1.Get("/attachments/" + str.UUID7()).AssertStatus(http.StatusNotFound)
	authedT1.Get("/attachments/not-a-uuid").AssertStatus(http.StatusNotFound)
	authedT1.Get("/attachments/" + pendingAtt.UUID).AssertStatus(http.StatusNotFound)
	authedT1.Get("/attachments/" + missingFileAtt.UUID).AssertStatus(http.StatusNotFound)
}
