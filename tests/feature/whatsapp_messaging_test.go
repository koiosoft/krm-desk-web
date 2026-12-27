package feature_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	_ "unsafe" // required for the go:linkname driver-resolution hook below

	laravel "go.laravel.com"
	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/redis"
	"go.laravel.com/str"
	"go.laravel.com/webtest"

	"app/bootstrap"
	appconfig "app/config"
	"app/conversation"
	"app/database/seeders"
	"app/inbox"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

// INT003 must point the WhatsApp driver at an offline httptest.Server. The
// production swap hook (jobs.WithChannelDriverRegistry) lives in
// jobs/export_test.go, which is only compiled into the jobs package's own test
// binary — not into this external feature test. This test therefore reaches
// the same unexported resolver variable via go:linkname. Test-only: the
// previous resolver is restored in t.Cleanup, so no production behavior leaks
// into other tests.
//
//go:linkname int003ResolveChannelDriver app/jobs.resolveChannelDriver
var int003ResolveChannelDriver func(string) (inbox.ChannelDriver, error)

// INT003: a signed inbound WhatsApp image webhook must travel through the
// isolated Redis queue and the real queue:work worker, download its media via
// offline httptest.Server metadata + download endpoints (including a
// same-origin redirect hop revalidated against the allowlist), and leave the
// attachment ready with a real file under t.TempDir(). Redelivery of the same
// wamid and a second message reusing the same external media id must not
// create duplicate attachments or duplicate downloads.
//
// Queue/cache use isolated Redis DBs (12/13) with test-unique namespaces;
// cleanup deletes only this test's keys and never FlushDBs.
func TestWhatsAppInboundMediaWebhookQueuesWorkerAndReadiesAttachment(t *testing.T) {
	// config.mediaTestModeEnabled() reads the PROCESS APP_ENV; "testing" is
	// what lets the media allowlist accept http://127.0.0.1:<port> httptest
	// destinations (TASK001). Set it before the app boots so the allowlist
	// entries validate at registration time too.
	t.Setenv("APP_ENV", "testing")

	appKey := crypt.GenerateKey(crypt.AES256CBC)
	nameSlug := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	cachePrefix := "int003_whmedia_" + nameSlug + "_"
	queueNS := "int003_whq_" + nameSlug
	queueKey := "queues:{" + queueNS + "}"

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379"
	}

	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY":                      appKey,
		"REDIS_URL":                    redisURL,
		"REDIS_DB":                     webhookSessionTestRedisDB,
		"REDIS_CACHE_DB":               webhookSessionTestCacheRedisDB,
		"CACHE_PREFIX":                 cachePrefix,
		"QUEUE_CONNECTION":             "redis",
		"REDIS_QUEUE_CONNECTION":       "default",
		"REDIS_QUEUE":                  queueNS,
		"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1",
		"MAX_ATTACHMENT_BYTES":         "1048576",
	}))
	ctx := client.Context()

	rdb := redis.Connection(ctx, "default")
	if err := rdb.Ping(t.Context()).Err(); err != nil {
		t.Skipf("redis unavailable at %s: %v", redisURL, err)
	}

	// Leave no residue: delete only keys under this test's unique namespaces.
	// Never FlushDB — Redis DB 0 (and every other DB) must stay untouched.
	t.Cleanup(func() {
		cctx := context.Background()
		if keys := rdb.Keys(cctx, cachePrefix+"*").Val(); len(keys) > 0 {
			rdb.Del(cctx, keys...)
		}
		if keys := rdb.Keys(cctx, queueKey+"*").Val(); len(keys) > 0 {
			rdb.Del(cctx, keys...)
		}
	})

	// Confine the private media disk to t.TempDir() (auto-removed by testing).
	mediaRoot := t.TempDir()
	localStore, err := services.NewLocalMediaStorage(mediaRoot)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	mediaCfg := appconfig.MediaFrom(ctx)
	mediaCfg.Disk = models.AttachmentStorageDiskLocal
	mediaCfg.LocalRootDir = mediaRoot
	mediaCfg.Storage = localStore

	pngBytes := webtest.FakeImage("attachment", "int003.png", 4, 4).Content
	pngSHA := sha256.Sum256(pngBytes)
	pngSHASum := hex.EncodeToString(pngSHA[:])

	const mediaID = "media-int003-1"
	const accessToken = "wa-access-token-wh-int003-media"

	var metaHits, redirectHits, finalHits atomic.Int32
	var metaBearer, firstDownloadBearer, finalBearer atomic.Bool

	// One offline server plays both the Graph API metadata endpoint and the
	// media CDN: metadata -> 302 same-origin hop -> final bytes. Every hop is
	// revalidated against the allowlist by mediaDownloadHTTPClient (TASK002),
	// and the bearer must survive the same-origin redirect.
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v21.0/" + mediaID:
			metaHits.Add(1)
			metaBearer.Store(r.Header.Get("Authorization") == "Bearer "+accessToken)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w,
				`{"messaging_product":"whatsapp","id":%q,"url":%q,"mime_type":"image/png","sha256":%q,"file_size":%d}`,
				mediaID, srv.URL+"/media/redirect/"+mediaID, pngSHASum, len(pngBytes))
		case "/media/redirect/" + mediaID:
			redirectHits.Add(1)
			firstDownloadBearer.Store(r.Header.Get("Authorization") == "Bearer "+accessToken)
			http.Redirect(w, r, srv.URL+"/media/final/"+mediaID, http.StatusFound)
		case "/media/final/" + mediaID:
			finalHits.Add(1)
			finalBearer.Store(r.Header.Get("Authorization") == "Bearer "+accessToken)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			t.Errorf("unexpected offline media request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(inbox.WithWhatsAppBaseURL(srv.URL))); err != nil {
		t.Fatalf("register offline whatsapp driver: %v", err)
	}
	prevResolver := int003ResolveChannelDriver
	int003ResolveChannelDriver = reg.Driver
	t.Cleanup(func() { int003ResolveChannelDriver = prevResolver })

	fix := seedWebhookWhatsAppInbox(t, ctx, "wh-int003-media", true, true, "vt-int003", "int003-media-secret")
	path := webhookURL(models.InboxChannelWhatsApp, fix.tenant.UUID, fix.inbox.UUID)

	payload := func(wamid string) []byte {
		return []byte(`{"object":"whatsapp_business_account","entry":[{"id":"900800700600","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"contacts":[{"profile":{"name":"INT003 Sender"},"wa_id":"15551230030"}],"messages":[{"from":"15551230030","id":"` + wamid + `","timestamp":"` + strconv.FormatInt(time.Now().Unix(), 10) + `","type":"image","image":{"id":"` + mediaID + `","mime_type":"image/png","sha256":"` + pngSHASum + `","caption":"int003 photo"}}]}}]}]}`)
	}
	post := func(wamid string) {
		t.Helper()
		body := payload(wamid)
		client.WithHeader("X-Hub-Signature-256", signHub256(body, fix.appSecret)).
			PostBody(path, "application/json", body).
			AssertStatus(http.StatusAccepted).
			AssertJSONPath("queued", 1)
	}
	drain := func() {
		t.Helper()
		// First pass runs ProcessIncomingMessageJob (which dispatches the
		// download job after COMMIT); second pass guarantees the download job
		// is drained even if the worker stopped before seeing it.
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		if n := rdb.LLen(t.Context(), queueKey).Val(); n != 0 {
			t.Fatalf("isolated queue %s length = %d after worker drain, want 0", queueKey, n)
		}
	}

	var (
		atts []models.Attachment
		msgs []models.Message
	)
	load := func() {
		t.Helper()
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenant.ID, func(txCtx context.Context) error {
			var qErr error
			atts, qErr = model.Query[models.Attachment]().OrderBy("id").Get(txCtx)
			if qErr != nil {
				return qErr
			}
			msgs, qErr = model.Query[models.Message]().OrderBy("id").Get(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("inspect tenant messages/attachments: %v", err)
		}
	}

	// 1. Signed inbound image webhook -> one job in the isolated Redis queue.
	post("wamid.int003-1")
	if n := rdb.LLen(t.Context(), queueKey).Val(); n != 1 {
		t.Fatalf("isolated Redis queue %s length = %d, want 1 (dispatch must reach Redis)", queueKey, n)
	}
	drain()

	// 2. The worker chain persisted the message and readied the attachment
	// with a real file on the private disk.
	load()
	if len(msgs) != 1 || len(atts) != 1 {
		t.Fatalf("after worker drain: msgs=%d atts=%d, want 1/1", len(msgs), len(atts))
	}
	att := atts[0]
	if att.Status != models.AttachmentStatusReady {
		t.Fatalf("attachment status = %q, want ready (last_error=%v)", att.Status, att.LastError)
	}
	if att.MimeType != "image/png" {
		t.Fatalf("attachment mime_type = %q, want image/png (detected, not declared)", att.MimeType)
	}
	if att.SizeBytes != int64(len(pngBytes)) {
		t.Fatalf("attachment size_bytes = %d, want %d", att.SizeBytes, len(pngBytes))
	}
	if att.StorageDisk != models.AttachmentStorageDiskLocal {
		t.Fatalf("attachment storage_disk = %q, want local", att.StorageDisk)
	}
	if att.ExternalMediaID == nil || *att.ExternalMediaID != mediaID {
		t.Fatalf("attachment external_media_id = %v, want %q", att.ExternalMediaID, mediaID)
	}
	if att.MessageID != msgs[0].ID {
		t.Fatalf("attachment message_id = %d, want %d", att.MessageID, msgs[0].ID)
	}
	wantPrefix := fmt.Sprintf("tenants/%d/conversations/%d/", fix.tenant.ID, att.ConversationID)
	if !strings.HasPrefix(att.StoragePath, wantPrefix) || !strings.HasSuffix(att.StoragePath, ".png") {
		t.Fatalf("unexpected storage_path %q (want prefix %q and .png suffix)", att.StoragePath, wantPrefix)
	}
	rc, openErr := localStore.Open(ctx, att.StoragePath)
	if openErr != nil {
		t.Fatalf("open stored private file %q: %v", att.StoragePath, openErr)
	}
	diskBytes, readErr := io.ReadAll(rc)
	_ = rc.Close()
	if readErr != nil || string(diskBytes) != string(pngBytes) {
		t.Fatalf("disk file mismatch (err=%v len=%d want=%d)", readErr, len(diskBytes), len(pngBytes))
	}
	if n := countFilesInDir(t, mediaRoot); n != 1 {
		t.Fatalf("media root file count = %d, want exactly 1", n)
	}
	if metaHits.Load() != 1 || redirectHits.Load() != 1 || finalHits.Load() != 1 {
		t.Fatalf("offline endpoint hits meta=%d redirect=%d final=%d, want 1/1/1",
			metaHits.Load(), redirectHits.Load(), finalHits.Load())
	}
	if !metaBearer.Load() || !firstDownloadBearer.Load() || !finalBearer.Load() {
		t.Fatalf("bearer token missing on initial GETs (meta=%v first=%v final=%v); same-origin redirect must keep Authorization",
			metaBearer.Load(), firstDownloadBearer.Load(), finalBearer.Load())
	}

	// 3. Redelivery of the same wamid: message dedup must not create a second
	// message/attachment or re-download the media.
	post("wamid.int003-1")
	drain()
	load()
	if len(msgs) != 1 || len(atts) != 1 {
		t.Fatalf("after wamid redelivery: msgs=%d atts=%d, want 1/1", len(msgs), len(atts))
	}
	if finalHits.Load() != 1 {
		t.Fatalf("media downloaded %d times after wamid redelivery, want 1", finalHits.Load())
	}

	// 4. A NEW message reusing the same external media id: the attachment
	// INSERT ... ON CONFLICT DO NOTHING must skip attachment creation and the
	// download dispatch (TASK011) — no duplicate download, no attachment_id=0.
	post("wamid.int003-2")
	drain()
	load()
	if len(msgs) != 2 {
		t.Fatalf("after second wamid: msgs=%d, want 2", len(msgs))
	}
	if len(atts) != 1 {
		t.Fatalf("after reused media id: atts=%d, want 1 (conflict must skip duplicate attachment)", len(atts))
	}
	if atts[0].ID != att.ID || atts[0].Status != models.AttachmentStatusReady {
		t.Fatalf("conflict path mutated the original attachment: id=%d status=%q, want id=%d ready", atts[0].ID, atts[0].Status, att.ID)
	}
	if atts[0].MessageID != msgs[0].ID {
		t.Fatalf("duplicate attachment row bound to message %d, want original message %d", atts[0].MessageID, msgs[0].ID)
	}
	if finalHits.Load() != 1 {
		t.Fatalf("media downloaded %d times after reused media id, want 1 (no duplicate download job)", finalHits.Load())
	}
	if n := countFilesInDir(t, mediaRoot); n != 1 {
		t.Fatalf("media root file count = %d after dedup paths, want exactly 1", n)
	}
}

// INT004: concurrent AND repeated inbound messages sharing one external media
// id must race the EXISTING partial unique index
// attachments_tenant_id_external_media_id_unique (TASK011 added no migration).
// Exactly one INSERT ... ON CONFLICT DO NOTHING RETURNING wins; only the winner
// builds a DownloadWhatsAppMediaJob, losers skip attachment creation and the
// download dispatch entirely, and every message transaction still COMMITs.
// The raw Redis queue payloads are inspected so a zero attachment_id can never
// slip through, and the real queue:work worker completes the single download.
//
// RefreshDatabase wraps a test in ONE shared transaction/connection, which
// cannot host racing transactions, so this test follows the
// pool_concurrency_test.go pattern: a throwaway migrated database plus an app
// boot without RefreshDatabase, giving each goroutine a real pooled connection.
// Queue/cache use isolated Redis DBs (12/13) with test-unique namespaces;
// cleanup deletes only this test's keys and never FlushDBs, and the throwaway
// database is dropped by createIsolatedPoolTestDatabase's cleanup.
func TestWhatsAppConcurrentMediaInsertsDeduplicateAgainstPartialUniqueIndex(t *testing.T) {
	// Process-level APP_ENV lets the media allowlist accept the loopback
	// httptest host (TASK001), same as INT003.
	t.Setenv("APP_ENV", "testing")

	adminURL := resolvePoolTestAdminURL(t)
	isolatedURL := createIsolatedPoolTestDatabase(t, adminURL)

	appKey := crypt.GenerateKey(crypt.AES256CBC)
	nameSlug := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	cachePrefix := "int004_whmedia_" + nameSlug + "_"
	queueNS := "int004_whq_" + nameSlug
	queueKey := "queues:{" + queueNS + "}"

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379"
	}

	// No RefreshDatabase: concurrent Handle goroutines must acquire real
	// connections from the pgx pool instead of sharing one test transaction.
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":                      "testing",
		"APP_DEBUG":                    "true",
		"APP_KEY":                      appKey,
		"BCRYPT_ROUNDS":                "4",
		"BROADCAST_CONNECTION":         "discard",
		"CACHE_STORE":                  "memory",
		"DATABASE_URL":                 isolatedURL,
		"DB_MAX_CONNECTIONS":           "8",
		"DB_READ_HOSTS":                "",
		"FEATURE_STORE":                "memory",
		"INERTIA_SSR":                  "false",
		"MAIL_MAILER":                  "log",
		"OTEL_SDK_DISABLED":            "true",
		"QUEUE_CONNECTION":             "redis",
		"REDIS_URL":                    redisURL,
		"REDIS_DB":                     webhookSessionTestRedisDB,
		"REDIS_CACHE_DB":               webhookSessionTestCacheRedisDB,
		"CACHE_PREFIX":                 cachePrefix,
		"REDIS_QUEUE_CONNECTION":       "default",
		"REDIS_QUEUE":                  queueNS,
		"SEARCH_ENGINE":                "database",
		"SESSION_DRIVER":               "memory",
		"SMS_SENDER":                   "log",
		"WORKFLOW_STORE":               "memory",
		"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1",
		"MAX_ATTACHMENT_BYTES":         "1048576",
	}))
	ctx := client.Context()

	allMigrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("collect migrations: %v", err)
	}
	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: allMigrations}).Migrate(ctx); err != nil {
		t.Fatalf("migrate isolated int004 database: %v", err)
	}

	rdb := redis.Connection(ctx, "default")
	if err := rdb.Ping(t.Context()).Err(); err != nil {
		t.Skipf("redis unavailable at %s: %v", redisURL, err)
	}

	// Leave no residue: delete only keys under this test's unique namespaces.
	// Never FlushDB — Redis DB 0 (and every other DB) must stay untouched.
	t.Cleanup(func() {
		cctx := context.Background()
		if keys := rdb.Keys(cctx, cachePrefix+"*").Val(); len(keys) > 0 {
			rdb.Del(cctx, keys...)
		}
		if keys := rdb.Keys(cctx, queueKey+"*").Val(); len(keys) > 0 {
			rdb.Del(cctx, keys...)
		}
	})

	// Confine the private media disk to t.TempDir() (auto-removed by testing).
	mediaRoot := t.TempDir()
	localStore, err := services.NewLocalMediaStorage(mediaRoot)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	mediaCfg := appconfig.MediaFrom(ctx)
	mediaCfg.Disk = models.AttachmentStorageDiskLocal
	mediaCfg.LocalRootDir = mediaRoot
	mediaCfg.Storage = localStore

	pngBytes := webtest.FakeImage("attachment", "int004.png", 4, 4).Content
	pngSHA := sha256.Sum256(pngBytes)
	pngSHASum := hex.EncodeToString(pngSHA[:])

	const mediaID = "media-int004-1"
	const accessToken = "wa-access-token-wh-int004-media"

	var metaHits, finalHits atomic.Int32
	var metaBearer, finalBearer atomic.Bool

	// Offline Graph API metadata endpoint + media CDN (direct 200, no redirect
	// needed here — INT003 already covers the redirect hop).
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v21.0/" + mediaID:
			metaHits.Add(1)
			metaBearer.Store(r.Header.Get("Authorization") == "Bearer "+accessToken)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w,
				`{"messaging_product":"whatsapp","id":%q,"url":%q,"mime_type":"image/png","sha256":%q,"file_size":%d}`,
				mediaID, srv.URL+"/media/final/"+mediaID, pngSHASum, len(pngBytes))
		case "/media/final/" + mediaID:
			finalHits.Add(1)
			finalBearer.Store(r.Header.Get("Authorization") == "Bearer "+accessToken)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			t.Errorf("unexpected offline media request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(inbox.WithWhatsAppBaseURL(srv.URL))); err != nil {
		t.Fatalf("register offline whatsapp driver: %v", err)
	}
	prevResolver := int003ResolveChannelDriver
	int003ResolveChannelDriver = reg.Driver
	t.Cleanup(func() { int003ResolveChannelDriver = prevResolver })

	fix := seedWebhookWhatsAppInbox(t, ctx, "wh-int004-media", true, true, "vt-int004", "int004-media-secret")

	// 0. The conflict target must be the EXISTING partial unique index —
	// TASK011 intentionally added no migration.
	indexDef, err := db.SelectOne[string](ctx, `
		SELECT indexdef FROM pg_indexes
		WHERE tablename = 'attachments' AND indexname = 'attachments_tenant_id_external_media_id_unique'
	`)
	if err != nil {
		t.Fatalf("read partial unique index definition: %v", err)
	}
	if !strings.Contains(indexDef, "UNIQUE") || !strings.Contains(indexDef, "external_media_id IS NOT NULL") {
		t.Fatalf("index definition %q is not the partial unique index on (tenant_id, external_media_id)", indexDef)
	}

	drain := func() {
		t.Helper()
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		if n := rdb.LLen(t.Context(), queueKey).Val(); n != 0 {
			t.Fatalf("isolated queue %s length = %d after worker drain, want 0", queueKey, n)
		}
	}

	type queuedDownload struct {
		AttachmentID    int64
		ExternalMediaID string
	}
	// downloadPayloads parses every raw payload in the queue's payloads hash
	// (the queue list itself holds only job IDs). Every inbound message also
	// queues a ws broadcast job, so the test counts DOWNLOAD payloads
	// specifically: a payload is a download job iff its data carries
	// attachment_id (neither ProcessIncomingMessageJob nor broadcast jobs have
	// that field), catching a zero attachment_id even though the worker would
	// later reject it.
	downloadPayloads := func() []queuedDownload {
		t.Helper()
		var out []queuedDownload
		for _, entry := range rdb.HGetAll(t.Context(), queueKey+":payloads").Val() {
			var p struct {
				Job  string          `json:"job"`
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal([]byte(entry), &p); err != nil {
				t.Fatalf("decode queue payload: %v (entry=%s)", err, entry)
			}
			var d struct {
				AttachmentID    *int64 `json:"attachment_id"`
				ExternalMediaID string `json:"external_media_id"`
			}
			if err := json.Unmarshal(p.Data, &d); err != nil {
				t.Fatalf("decode queue payload data for job %q: %v", p.Job, err)
			}
			if d.AttachmentID != nil {
				out = append(out, queuedDownload{AttachmentID: *d.AttachmentID, ExternalMediaID: d.ExternalMediaID})
			}
		}
		return out
	}
	// 1. Establish one contact + open conversation with a plain text message
	// so the concurrent media jobs below race ONLY on the attachment INSERT,
	// not on conversation/contact creation.
	setupPhone := "15551230040"
	setupWamid := "wamid.int004-setup"
	setupJob := jobs.ProcessIncomingMessageJob{
		TenantID:          fix.tenant.ID,
		TenantUUID:        fix.tenant.UUID,
		InboxID:           fix.inbox.ID,
		InboxUUID:         fix.inbox.UUID,
		ExternalMessageID: &setupWamid,
		Body:              "int004 setup",
		Contact:           services.ContactInput{Name: "INT004 Sender", Phone: &setupPhone},
	}
	if err := setupJob.Handle(ctx); err != nil {
		t.Fatalf("setup message Handle: %v", err)
	}
	if dls := downloadPayloads(); len(dls) != 0 {
		t.Fatalf("text setup dispatched %d download jobs, want 0: %+v", len(dls), dls)
	}
	drain() // absorb the setup message's ws broadcast job

	var (
		atts     []models.Attachment
		msgs     []models.Message
		convs    []models.Conversation
		contacts []models.Contact
	)
	load := func() {
		t.Helper()
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenant.ID, func(txCtx context.Context) error {
			var qErr error
			atts, qErr = model.Query[models.Attachment]().OrderBy("id").Get(txCtx)
			if qErr != nil {
				return qErr
			}
			msgs, qErr = model.Query[models.Message]().OrderBy("id").Get(txCtx)
			if qErr != nil {
				return qErr
			}
			convs, qErr = model.Query[models.Conversation]().OrderBy("id").Get(txCtx)
			if qErr != nil {
				return qErr
			}
			contacts, qErr = model.Query[models.Contact]().OrderBy("id").Get(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("inspect tenant state: %v", err)
		}
	}
	load()
	if len(convs) != 1 || len(contacts) != 1 || len(msgs) != 1 {
		t.Fatalf("after setup: convs=%d contacts=%d msgs=%d, want 1/1/1", len(convs), len(contacts), len(msgs))
	}
	conv, contact := convs[0], contacts[0]

	mediaJob := func(wamid string) jobs.ProcessIncomingMessageJob {
		id := wamid
		return jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenant.ID,
			TenantUUID:        fix.tenant.UUID,
			InboxID:           fix.inbox.ID,
			InboxUUID:         fix.inbox.UUID,
			ConversationID:    conv.ID,
			ConversationUUID:  conv.UUID,
			ContactID:         contact.ID,
			ContactUUID:       contact.UUID,
			ExternalMessageID: &id,
			Body:              "",
			ChannelMetadata: map[string]any{
				"whatsapp_media_id":        mediaID,
				"message_type":             "image",
				"whatsapp_media_mime_type": "image/png",
				"whatsapp_media_filename":  "int004.png",
				"timestamp":                strconv.FormatInt(time.Now().Unix(), 10),
			},
		}
	}

	// runConcurrent fires every Handle at once behind a start barrier so the
	// attachment INSERTs genuinely race inside Postgres. Errors are collected
	// per slot and asserted on the test goroutine.
	runConcurrent := func(batch []jobs.ProcessIncomingMessageJob) []error {
		t.Helper()
		errs := make([]error, len(batch))
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range batch {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				errs[i] = batch[i].Handle(ctx)
			}(i)
		}
		close(start)
		wg.Wait()
		return errs
	}

	// 2. Race: four NEW messages (distinct wamids) sharing one external media
	// id. Exactly one attachment INSERT may win the partial unique index.
	const raceCount = 4
	raceWamids := make([]string, raceCount)
	raceBatch := make([]jobs.ProcessIncomingMessageJob, raceCount)
	for i := range raceBatch {
		raceWamids[i] = fmt.Sprintf("wamid.int004-race-%d", i+1)
		raceBatch[i] = mediaJob(raceWamids[i])
	}
	for i, err := range runConcurrent(raceBatch) {
		if err != nil {
			t.Fatalf("concurrent media Handle %d (%s): %v (a conflict must not abort the message transaction)", i+1, raceWamids[i], err)
		}
	}

	// 3. Only the inserted attachment dispatches a download, and no zero
	// attachment identifier enters the queue.
	dls := downloadPayloads()
	if len(dls) != 1 {
		t.Fatalf("queued download payloads = %d, want 1", len(dls))
	}
	if dls[0].AttachmentID <= 0 {
		t.Fatalf("attachment_id = %d entered the queue, want the positive inserted attachment id", dls[0].AttachmentID)
	}
	if dls[0].ExternalMediaID != mediaID {
		t.Fatalf("queued external_media_id = %q, want %q", dls[0].ExternalMediaID, mediaID)
	}
	queuedAttID := dls[0].AttachmentID

	// 4. The real worker completes the single download and readies the
	// attachment; every racing message transaction committed.
	drain()
	load()
	if len(msgs) != 1+raceCount {
		t.Fatalf("after race drain: msgs=%d, want %d (every conflicting transaction must still commit)", len(msgs), 1+raceCount)
	}
	if len(convs) != 1 || len(contacts) != 1 {
		t.Fatalf("race created extra conversations/contacts: convs=%d contacts=%d, want 1/1", len(convs), len(contacts))
	}
	if len(atts) != 1 {
		t.Fatalf("after concurrent race: atts=%d, want 1 (partial unique index must admit a single row)", len(atts))
	}
	att := atts[0]
	if att.ID != queuedAttID {
		t.Fatalf("queued attachment_id = %d but persisted attachment id = %d", queuedAttID, att.ID)
	}
	if att.Status != models.AttachmentStatusReady {
		t.Fatalf("attachment status = %q, want ready (last_error=%v)", att.Status, att.LastError)
	}
	if att.ExternalMediaID == nil || *att.ExternalMediaID != mediaID {
		t.Fatalf("attachment external_media_id = %v, want %q", att.ExternalMediaID, mediaID)
	}
	if att.MimeType != "image/png" || att.SizeBytes != int64(len(pngBytes)) || att.StorageDisk != models.AttachmentStorageDiskLocal {
		t.Fatalf("attachment not readied correctly: mime=%q size=%d disk=%q", att.MimeType, att.SizeBytes, att.StorageDisk)
	}
	if att.ConversationID != conv.ID {
		t.Fatalf("attachment conversation_id = %d, want %d", att.ConversationID, conv.ID)
	}
	wantPrefix := fmt.Sprintf("tenants/%d/conversations/%d/", fix.tenant.ID, att.ConversationID)
	if !strings.HasPrefix(att.StoragePath, wantPrefix) || !strings.HasSuffix(att.StoragePath, ".png") {
		t.Fatalf("unexpected storage_path %q (want prefix %q and .png suffix)", att.StoragePath, wantPrefix)
	}
	// The attachment must belong to one of the racing messages (setup is msgs[0]).
	winner := false
	for _, m := range msgs[1:] {
		if m.ID == att.MessageID {
			winner = true
		}
	}
	if !winner {
		t.Fatalf("attachment message_id = %d does not belong to any racing message", att.MessageID)
	}
	// Every raced wamid committed exactly once.
	committed := map[string]int{}
	for _, m := range msgs {
		if m.ExternalMessageID != nil {
			committed[*m.ExternalMessageID]++
		}
	}
	for _, wamid := range append([]string{setupWamid}, raceWamids...) {
		if committed[wamid] != 1 {
			t.Fatalf("wamid %s committed %d times, want 1", wamid, committed[wamid])
		}
	}
	if metaHits.Load() != 1 || finalHits.Load() != 1 {
		t.Fatalf("offline endpoint hits meta=%d final=%d, want 1/1 (losers must not dispatch downloads)", metaHits.Load(), finalHits.Load())
	}
	if !metaBearer.Load() || !finalBearer.Load() {
		t.Fatalf("bearer token missing on download GETs (meta=%v final=%v)", metaBearer.Load(), finalBearer.Load())
	}
	rc, openErr := localStore.Open(ctx, att.StoragePath)
	if openErr != nil {
		t.Fatalf("open stored private file %q: %v", att.StoragePath, openErr)
	}
	diskBytes, readErr := io.ReadAll(rc)
	_ = rc.Close()
	if readErr != nil || string(diskBytes) != string(pngBytes) {
		t.Fatalf("disk file mismatch (err=%v len=%d want=%d)", readErr, len(diskBytes), len(pngBytes))
	}
	if n := countFilesInDir(t, mediaRoot); n != 1 {
		t.Fatalf("media root file count = %d, want exactly 1", n)
	}

	// 5. Repeated concurrent inserts against the now-populated index: every
	// transaction still commits its message, none dispatches a download, and
	// the original attachment is untouched.
	const repeatCount = 3
	repeatWamids := make([]string, repeatCount)
	repeatBatch := make([]jobs.ProcessIncomingMessageJob, repeatCount)
	for i := range repeatBatch {
		repeatWamids[i] = fmt.Sprintf("wamid.int004-repeat-%d", i+1)
		repeatBatch[i] = mediaJob(repeatWamids[i])
	}
	for i, err := range runConcurrent(repeatBatch) {
		if err != nil {
			t.Fatalf("repeated media Handle %d (%s): %v (conflict must not abort the message transaction)", i+1, repeatWamids[i], err)
		}
	}
	if dls := downloadPayloads(); len(dls) != 0 {
		t.Fatalf("after repeated conflicts: %d download jobs queued, want 0 (conflict must skip download dispatch): %+v", len(dls), dls)
	}
	drain()
	load()
	if len(msgs) != 1+raceCount+repeatCount {
		t.Fatalf("after repeated conflicts: msgs=%d, want %d", len(msgs), 1+raceCount+repeatCount)
	}
	if len(atts) != 1 {
		t.Fatalf("after repeated conflicts: atts=%d, want 1", len(atts))
	}
	if atts[0].ID != att.ID || atts[0].Status != models.AttachmentStatusReady || atts[0].MessageID != att.MessageID {
		t.Fatalf("repeated conflicts mutated the original attachment: id=%d status=%q message_id=%d, want id=%d ready message_id=%d",
			atts[0].ID, atts[0].Status, atts[0].MessageID, att.ID, att.MessageID)
	}
	committed = map[string]int{}
	for _, m := range msgs {
		if m.ExternalMessageID != nil {
			committed[*m.ExternalMessageID]++
		}
	}
	for _, wamid := range repeatWamids {
		if committed[wamid] != 1 {
			t.Fatalf("repeat wamid %s committed %d times, want 1", wamid, committed[wamid])
		}
	}
	if metaHits.Load() != 1 || finalHits.Load() != 1 {
		t.Fatalf("repeated conflicts re-downloaded media: meta=%d final=%d, want 1/1", metaHits.Load(), finalHits.Load())
	}
	if n := countFilesInDir(t, mediaRoot); n != 1 {
		t.Fatalf("media root file count = %d after repeated conflicts, want exactly 1", n)
	}
}

// INT005: outbound WhatsApp delivery against an offline httptest.Server.
//
//   - TASK003: the magic-byte DETECTED MIME is the sole outbound media MIME
//     authority. Even when the persisted attachment declares a wrong mime_type,
//     the multipart upload `type` field and the file-part Content-Type must be
//     the content-derived MIME, and the follow-up message must use that type.
//   - TASK007: resolveWhatsAppRecipient's authoritative chain
//     (Contact.Phone -> Contact.ExternalID -> Conversation.Contact.{Phone,
//     ExternalID} -> Conversation.ExternalThreadID) must ignore persisted legacy
//     ChannelMetadata `to`/`wa_id` fallbacks, which were deleted.
//   - TASK006: client-supplied reserved metadata keys (whatsapp_*, wa_*, to,
//     wa_id) are stripped at BOTH creation boundaries (POST /conversations and
//     POST /conversations/{uuid}/messages) while ordinary metadata survives.
//   - wamid returned by the Cloud API is persisted on the message, and the
//     uploaded media id is persisted on the attachment.
//
// The queue is faked (queuetest) so the HTTP handlers persist + dispatch without
// running the job inline; the test then drives SendOutgoingMessageJob.Handle
// directly (as INT004 drove ProcessIncomingMessageJob.Handle) to exercise the
// real claim -> driver.Send -> persist path. No Redis is touched, so there is no
// queue/cache residue; media bytes live only in the httptest handler.
func TestWhatsAppOutboundSendWamidDetectedMimeRecipientAndReservedMetadata(t *testing.T) {
	// Process-level APP_ENV lets the media allowlist accept the loopback
	// httptest host (TASK001), same as INT003/INT004.
	t.Setenv("APP_ENV", "testing")

	const (
		phoneNumberID   = "100200300400"
		accessToken     = "wa-access-token-wh-int005"
		contactPhone    = "15551230050"
		contactExternal = "15551230051"
		textWamid       = "wamid.int005-text"
		mediaWamid      = "wamid.int005-media"
		mediaID         = "media-int005-1"
	)

	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY":                      appKey,
		"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1",
		"MAX_ATTACHMENT_BYTES":         "1048576",
	}))
	ctx := client.Context()
	// Fake the queue so outbound POSTs persist + capture the job without running
	// it inline; the test drives Handle explicitly after any needed tampering.
	queued := queuetest.New(client)

	// ---- Seed tenant, agent user, WhatsApp inbox, and a contact with phone. ----
	user := seedDashboardUser(t, client, "INT005 Agent", "int005-agent@example.test")
	tenant := seedDashboardTenant(t, ctx, "Tenant int005", "wh-int005", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "agent", "online", nil)

	var (
		inb     models.Inbox
		agent   models.Agent
		contact models.Contact
	)
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		inb = models.Inbox{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "WA int005",
			Channel:  models.InboxChannelWhatsApp,
		}
		if _, err := inbox.PrepareCreateWhatsApp(txCtx, &inb, inbox.WhatsAppConfig{
			PhoneNumberID: phoneNumberID,
			AccessToken:   accessToken,
			VerifyToken:   "vt-int005",
			WABAID:        "900800700600",
			APIVersion:    "v21.0",
			AppSecret:     "int005-secret",
		}); err != nil {
			return err
		}
		if err := model.Create(txCtx, &inb); err != nil {
			return err
		}
		agent = models.Agent{
			TenantID:    tenant.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindHuman,
			UserID:      &user.ID,
			DisplayName: user.Name,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}
		phone, ext := contactPhone, contactExternal
		contact = models.Contact{
			TenantID:   tenant.ID,
			UUID:       str.UUID7(),
			Name:       "INT005 Contact",
			Phone:      &phone,
			ExternalID: &ext,
		}
		return model.Create(txCtx, &contact)
	}); err != nil {
		t.Fatalf("seed int005 fixture: %v", err)
	}

	// ---- Offline Cloud API: capture media uploads and message sends. ----
	type capturedUpload struct {
		MessagingProduct string
		TypeField        string
		PartContentType  string
		Filename         string
		Data             []byte
	}
	type capturedMsg struct {
		To      string
		Type    string
		Body    string
		ImageID string
		Caption string
	}
	var (
		mu      sync.Mutex
		uploads []capturedUpload
		msgReqs []capturedMsg
	)
	pngBytes := webtest.FakeImage("attachment", "int005.png", 4, 4).Content

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+accessToken {
			t.Errorf("offline request %s %s Authorization = %q, want bearer token", r.Method, r.URL.Path, got)
		}
		switch r.URL.Path {
		case "/v21.0/" + phoneNumberID + "/media":
			if r.Method != http.MethodPost {
				t.Errorf("media upload method = %s, want POST", r.Method)
			}
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("parse media multipart: %v", err)
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			up := capturedUpload{
				MessagingProduct: r.FormValue("messaging_product"),
				TypeField:        r.FormValue("type"),
			}
			if files := r.MultipartForm.File["file"]; len(files) > 0 {
				up.PartContentType = files[0].Header.Get("Content-Type")
				up.Filename = files[0].Filename
				if f, err := files[0].Open(); err == nil {
					up.Data, _ = io.ReadAll(f)
					_ = f.Close()
				}
			}
			mu.Lock()
			uploads = append(uploads, up)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":%q}`, mediaID)
		case "/v21.0/" + phoneNumberID + "/messages":
			if r.Method != http.MethodPost {
				t.Errorf("message send method = %s, want POST", r.Method)
			}
			raw, _ := io.ReadAll(r.Body)
			var req struct {
				To   string `json:"to"`
				Type string `json:"type"`
				Text *struct {
					Body string `json:"body"`
				} `json:"text"`
				Image *struct {
					ID      string `json:"id"`
					Caption string `json:"caption"`
				} `json:"image"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				t.Errorf("decode message request: %v (body=%s)", err, raw)
			}
			cm := capturedMsg{To: req.To, Type: req.Type}
			if req.Text != nil {
				cm.Body = req.Text.Body
			}
			if req.Image != nil {
				cm.ImageID = req.Image.ID
				cm.Caption = req.Image.Caption
			}
			mu.Lock()
			msgReqs = append(msgReqs, cm)
			mu.Unlock()
			wamid := textWamid
			if req.Type != "text" {
				wamid = mediaWamid
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"messages":[{"id":%q}]}`, wamid)
		default:
			t.Errorf("unexpected offline request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	drv := inbox.NewWhatsAppDriver(inbox.WithWhatsAppBaseURL(srv.URL))
	reg := inbox.NewRegistry()
	if err := reg.Register(drv); err != nil {
		t.Fatalf("register offline whatsapp driver: %v", err)
	}
	prevResolver := int003ResolveChannelDriver
	int003ResolveChannelDriver = reg.Driver
	t.Cleanup(func() { int003ResolveChannelDriver = prevResolver })

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	// reservedClientMeta mixes reserved keys (must be stripped) with ordinary
	// keys (must survive). Uppercase/prefix variants exercise the case-folded
	// whatsapp_*/wa_* matching in stripReservedMetadata.
	reservedClientMeta := map[string]any{
		"to":                  "15550000001",
		"wa_id":               "15550000002",
		"whatsapp_message_id": "wamid.injected",
		"whatsapp_media_id":   "media.injected",
		"wa_custom":           "x",
		"WHATSAPP_UPPER":      "y",
		"Wa_Mixed":            "z",
		"composer":            "web",
		"ticket":              "T-1005",
	}
	assertNoReservedKeys := func(meta map[string]any, label string) {
		t.Helper()
		for key := range meta {
			lower := strings.ToLower(strings.TrimSpace(key))
			if lower == "to" || lower == "wa_id" ||
				strings.HasPrefix(lower, "whatsapp_") || strings.HasPrefix(lower, "wa_") {
				t.Fatalf("%s persisted reserved metadata key %q (value=%v)", label, key, meta[key])
			}
		}
	}

	// ---- TASK006 boundary 1: POST /conversations strips reserved metadata. ----
	storeRes := authed.PostJSON("/conversations", map[string]any{
		"inbox_uuid":       inb.UUID,
		"contact_uuid":     contact.UUID,
		"channel_metadata": reservedClientMeta,
	})
	storeRes.AssertStatus(http.StatusSeeOther)
	loc := storeRes.Header.Get("Location")
	convUUID := loc[strings.LastIndex(loc, "/")+1:]
	if convUUID == "" || convUUID == loc {
		t.Fatalf("could not extract conversation UUID from Location %q", loc)
	}

	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		var err error
		conv, err = model.Query[models.Conversation]().
			WhereEq("tenant_id", tenant.ID).
			WhereEq("uuid", convUUID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load created conversation: %v", err)
	}
	assertNoReservedKeys(conv.ChannelMetadata.V, "conversation")
	if conv.ChannelMetadata.V["composer"] != "web" || conv.ChannelMetadata.V["ticket"] != "T-1005" {
		t.Fatalf("conversation ordinary metadata not preserved: %#v", conv.ChannelMetadata.V)
	}

	// Open the 24h messaging window and inject LEGACY persisted `to`/`wa_id`
	// (simulating a pre-TASK006 row). These must NOT influence recipient choice.
	legacyTo, legacyWaID := "15559990001", "15559990002"
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		_, err := db.Table("conversations").
			WhereEq("tenant_id", tenant.ID).
			WhereEq("id", conv.ID).
			Update(txCtx, db.Values{
				"messaging_window_expires_at": time.Now().Add(24 * time.Hour),
				"channel_metadata": db.NewJSON(map[string]any{
					"to":       legacyTo,
					"wa_id":    legacyWaID,
					"composer": "web",
				}),
			})
		return err
	}); err != nil {
		t.Fatalf("open messaging window + inject legacy metadata: %v", err)
	}

	loadMsgs := func() []models.Message {
		t.Helper()
		var msgs []models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
			var err error
			msgs, err = model.Query[models.Message]().WhereEq("tenant_id", tenant.ID).OrderBy("id").Get(txCtx)
			return err
		}); err != nil {
			t.Fatalf("load messages: %v", err)
		}
		return msgs
	}
	loadAtts := func() []models.Attachment {
		t.Helper()
		var atts []models.Attachment
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
			var err error
			atts, err = model.Query[models.Attachment]().WhereEq("tenant_id", tenant.ID).OrderBy("id").Get(txCtx)
			return err
		}); err != nil {
			t.Fatalf("load attachments: %v", err)
		}
		return atts
	}

	// ---- TASK006 boundary 2 + text send: POST an outbound text message. ----
	textRes := authed.PostJSON("/conversations/"+convUUID+"/messages", map[string]any{
		"direction":        models.MessageDirectionOutbound,
		"body":             "Hello from INT005",
		"channel_metadata": reservedClientMeta,
	})
	textRes.AssertStatus(http.StatusCreated)
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)

	msgs := loadMsgs()
	if len(msgs) != 1 {
		t.Fatalf("after text POST: msgs=%d, want 1", len(msgs))
	}
	textMsg := msgs[0]
	assertNoReservedKeys(textMsg.ChannelMetadata.V, "text message")
	if textMsg.ChannelMetadata.V["composer"] != "web" || textMsg.ChannelMetadata.V["ticket"] != "T-1005" {
		t.Fatalf("text message ordinary metadata not preserved: %#v", textMsg.ChannelMetadata.V)
	}
	if textMsg.DeliveryStatus != models.MessageDeliveryStatusPending {
		t.Fatalf("text message delivery_status = %q, want pending before job", textMsg.DeliveryStatus)
	}

	// Drive the real send job -> offline driver -> httptest text endpoint.
	if err := (jobs.SendOutgoingMessageJob{
		TenantID:   tenant.ID,
		TenantUUID: tenant.UUID,
		MessageID:  textMsg.ID,
	}).Handle(ctx); err != nil {
		t.Fatalf("text SendOutgoingMessageJob.Handle: %v", err)
	}
	msgs = loadMsgs()
	textMsg = msgs[0]
	if textMsg.DeliveryStatus != models.MessageDeliveryStatusSent {
		t.Fatalf("text delivery_status = %q, want sent (last_error=%v)", textMsg.DeliveryStatus, textMsg.LastError)
	}
	if textMsg.ExternalMessageID == nil || *textMsg.ExternalMessageID != textWamid {
		t.Fatalf("text external_message_id = %v, want %q (wamid must persist)", textMsg.ExternalMessageID, textWamid)
	}
	if textMsg.LastError != nil {
		t.Fatalf("text last_error = %v, want nil", *textMsg.LastError)
	}
	if textMsg.ChannelMetadata.V["whatsapp_message_id"] != textWamid {
		t.Fatalf("text channel_metadata whatsapp_message_id = %v, want %q", textMsg.ChannelMetadata.V["whatsapp_message_id"], textWamid)
	}
	if textMsg.ChannelMetadata.V["composer"] != "web" {
		t.Fatalf("text send lost ordinary metadata composer: %#v", textMsg.ChannelMetadata.V)
	}
	mu.Lock()
	if len(msgReqs) != 1 {
		mu.Unlock()
		t.Fatalf("after text send: captured %d message requests, want 1", len(msgReqs))
	}
	gotText := msgReqs[0]
	mu.Unlock()
	if gotText.Type != "text" || gotText.Body != "Hello from INT005" {
		t.Fatalf("text request = type %q body %q, want text/Hello from INT005", gotText.Type, gotText.Body)
	}
	// TASK007: authoritative Contact.Phone wins; legacy to/wa_id must be ignored.
	if gotText.To != contactPhone {
		t.Fatalf("text recipient = %q, want authoritative contact phone %q (legacy to=%q wa_id=%q must not win)",
			gotText.To, contactPhone, legacyTo, legacyWaID)
	}
	if gotText.To == legacyTo || gotText.To == legacyWaID {
		t.Fatalf("text recipient used deleted legacy metadata fallback: %q", gotText.To)
	}

	// ---- TASK003 two-step media flow: upload PNG, then send by media id. ----
	upRes := authed.Upload("/conversations/"+convUUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
		"body":      {"int005 photo"},
	}, webtest.FakeImage("attachment", "int005.png", 4, 4))
	upRes.AssertStatus(http.StatusCreated)
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](2)

	msgs = loadMsgs()
	if len(msgs) != 2 {
		t.Fatalf("after media POST: msgs=%d, want 2", len(msgs))
	}
	mediaMsg := msgs[1]
	atts := loadAtts()
	if len(atts) != 1 {
		t.Fatalf("after media POST: atts=%d, want 1", len(atts))
	}
	att := atts[0]
	if att.MessageID != mediaMsg.ID {
		t.Fatalf("attachment message_id = %d, want %d", att.MessageID, mediaMsg.ID)
	}
	if att.MimeType != "image/png" || att.Status != models.AttachmentStatusReady {
		t.Fatalf("uploaded attachment mime=%q status=%q, want image/png ready", att.MimeType, att.Status)
	}

	// Tamper the DECLARED mime to a wrong value. TASK003 requires the detected
	// (magic-byte) MIME to remain the sole outbound authority regardless.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		_, err := db.Table("attachments").
			WhereEq("tenant_id", tenant.ID).
			WhereEq("id", att.ID).
			Update(txCtx, db.Values{"mime_type": "image/jpeg"})
		return err
	}); err != nil {
		t.Fatalf("tamper declared attachment mime: %v", err)
	}

	if err := (jobs.SendOutgoingMessageJob{
		TenantID:   tenant.ID,
		TenantUUID: tenant.UUID,
		MessageID:  mediaMsg.ID,
	}).Handle(ctx); err != nil {
		t.Fatalf("media SendOutgoingMessageJob.Handle: %v", err)
	}

	mu.Lock()
	gotUploads := append([]capturedUpload(nil), uploads...)
	gotMsgs := append([]capturedMsg(nil), msgReqs...)
	mu.Unlock()
	if len(gotUploads) != 1 {
		t.Fatalf("media uploads = %d, want exactly 1 (two-step flow)", len(gotUploads))
	}
	up := gotUploads[0]
	if up.MessagingProduct != "whatsapp" {
		t.Fatalf("upload messaging_product = %q, want whatsapp", up.MessagingProduct)
	}
	if up.TypeField != "image/png" {
		t.Fatalf("upload multipart type field = %q, want detected image/png (declared image/jpeg must not override)", up.TypeField)
	}
	if up.PartContentType != "image/png" {
		t.Fatalf("upload file-part Content-Type = %q, want detected image/png", up.PartContentType)
	}
	if string(up.Data) != string(pngBytes) {
		t.Fatalf("uploaded bytes mismatch: got %d bytes, want %d", len(up.Data), len(pngBytes))
	}
	if len(gotMsgs) != 2 {
		t.Fatalf("after media send: captured %d message requests, want 2", len(gotMsgs))
	}
	gotMedia := gotMsgs[1]
	if gotMedia.Type != "image" || gotMedia.ImageID != mediaID {
		t.Fatalf("media request = type %q image.id %q, want image/%s", gotMedia.Type, gotMedia.ImageID, mediaID)
	}
	if gotMedia.Caption != "int005 photo" {
		t.Fatalf("media caption = %q, want int005 photo", gotMedia.Caption)
	}
	if gotMedia.To != contactPhone {
		t.Fatalf("media recipient = %q, want %q", gotMedia.To, contactPhone)
	}

	msgs = loadMsgs()
	mediaMsg = msgs[1]
	if mediaMsg.DeliveryStatus != models.MessageDeliveryStatusSent {
		t.Fatalf("media delivery_status = %q, want sent (last_error=%v)", mediaMsg.DeliveryStatus, mediaMsg.LastError)
	}
	if mediaMsg.ExternalMessageID == nil || *mediaMsg.ExternalMessageID != mediaWamid {
		t.Fatalf("media external_message_id = %v, want %q", mediaMsg.ExternalMessageID, mediaWamid)
	}
	if mediaMsg.ChannelMetadata.V["whatsapp_media_id"] != mediaID || mediaMsg.ChannelMetadata.V["media_type"] != "image" {
		t.Fatalf("media channel_metadata = %#v, want whatsapp_media_id=%q media_type=image", mediaMsg.ChannelMetadata.V, mediaID)
	}
	atts = loadAtts()
	if atts[0].ExternalMediaID == nil || *atts[0].ExternalMediaID != mediaID {
		t.Fatalf("attachment external_media_id = %v, want %q (uploaded media id must persist)", atts[0].ExternalMediaID, mediaID)
	}

	// ---- TASK007 authoritative recipient chain (direct driver.Send). ----
	// Reload the inbox so EncryptedConfig is populated for decryptInboxConfig.
	var inbLoaded models.Inbox
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		var err error
		inbLoaded, err = model.Query[models.Inbox]().WhereEq("tenant_id", tenant.ID).WhereEq("id", inb.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload inbox for direct send: %v", err)
	}
	sp := func(s string) *string { return &s }
	legacyMeta := db.NewJSON(map[string]any{"to": legacyTo, "wa_id": legacyWaID})
	chain := []struct {
		name    string
		contact models.Contact
		conv    models.Conversation
		wantTo  string
		wantErr bool
	}{
		{
			name:    "contact phone wins over external id and legacy metadata",
			contact: models.Contact{Phone: sp(contactPhone), ExternalID: sp(contactExternal)},
			conv:    models.Conversation{ChannelMetadata: legacyMeta},
			wantTo:  contactPhone,
		},
		{
			name:    "contact external id when phone empty",
			contact: models.Contact{Phone: sp("  "), ExternalID: sp(contactExternal)},
			conv:    models.Conversation{ChannelMetadata: legacyMeta},
			wantTo:  contactExternal,
		},
		{
			name:    "conversation contact phone",
			contact: models.Contact{},
			conv:    models.Conversation{ChannelMetadata: legacyMeta, Contact: &models.Contact{Phone: sp("15551230052")}},
			wantTo:  "15551230052",
		},
		{
			name:    "conversation contact external id",
			contact: models.Contact{},
			conv:    models.Conversation{ChannelMetadata: legacyMeta, Contact: &models.Contact{ExternalID: sp("15551230053")}},
			wantTo:  "15551230053",
		},
		{
			name:    "conversation external thread id",
			contact: models.Contact{},
			conv:    models.Conversation{ChannelMetadata: legacyMeta, ExternalThreadID: sp("15551230054")},
			wantTo:  "15551230054",
		},
		{
			name:    "legacy metadata alone is not a recipient",
			contact: models.Contact{},
			conv:    models.Conversation{ChannelMetadata: legacyMeta},
			wantErr: true,
		},
	}
	for _, sc := range chain {
		t.Run(sc.name, func(t *testing.T) {
			mu.Lock()
			before := len(msgReqs)
			mu.Unlock()
			_, err := drv.Send(ctx, inbox.OutboundMessage{
				Inbox:        inbLoaded,
				Conversation: sc.conv,
				Message:      models.Message{Body: "int005 chain"},
				Contact:      sc.contact,
			})
			if sc.wantErr {
				if err == nil {
					t.Fatalf("expected recipient-required error, got nil (legacy metadata must not resolve a recipient)")
				}
				mu.Lock()
				after := len(msgReqs)
				mu.Unlock()
				if after != before {
					t.Fatalf("legacy-only recipient dispatched %d HTTP sends, want 0", after-before)
				}
				return
			}
			if err != nil {
				t.Fatalf("chain send: %v", err)
			}
			mu.Lock()
			got := msgReqs[before]
			mu.Unlock()
			if got.To != sc.wantTo {
				t.Fatalf("recipient = %q, want %q (authoritative chain, legacy to/wa_id ignored)", got.To, sc.wantTo)
			}
		})
	}
}

// INT006: out-of-order WhatsApp delivery/read/failed status callbacks must be
// applied monotonically and only to the correct tenant/inbox OUTBOUND message.
//
// Covers TASK013 in jobs/process_whatsapp_status.go:
//  1. The message lookup is constrained to direction=outbound AND to the
//     available inbox identity (inbox_id subquery when InboxID>0, inbox UUID
//     check otherwise), so an INBOUND message sharing an external identifier is
//     never updated, and a same-external-id message in another inbox/tenant is
//     never touched.
//  2. shouldApplyWhatsAppStatus rejects a repeated "failed" when the message is
//     already delivery_status=failed (the new first guard), in addition to the
//     existing wa_status=failed and rank>=delivered protections.
//  3. Existing out-of-order rules hold: sent<delivered<read is monotonic, a
//     lower rank never overwrites a higher one, and nothing overwrites failed.
//
// Like INT005, the queue is faked (queuetest) and ProcessWhatsAppStatusJob.Handle
// is driven explicitly so callbacks can be sequenced deterministically and state
// tampered between steps. RefreshDatabase wraps everything in ONE shared
// transaction, so AfterCommit broadcasts never fire during the test and no
// Redis/queue residue is produced.
func TestWhatsAppStatusOutOfOrderFailedRepeatAndInboundExternalIDCollision(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()
	// Fake the queue so nothing runs inline and no Redis is touched (INT005).
	_ = queuetest.New(client)

	const (
		extOrder = "wamid.int006-order" // outbound mA1 + inbound mIn + tenant-B mB1
		extFail  = "wamid.int006-fail"  // outbound mA2 only
		extRoute = "wamid.int006-route" // outbound mA3 (inbox1) + mA4 (inbox2)
	)

	// ---- Fixtures: tenant A with TWO WhatsApp inboxes, tenant B with one. ----
	tenantA := seedDashboardTenant(t, ctx, "Tenant int006 A", "wh-int006-a", "#111111", "#222222", nil, true)
	fixB := seedWebhookWhatsAppInbox(t, ctx, "wh-int006-b", true, true, "vt-int006-b", "int006-b-secret")
	tenantB := fixB.tenant
	inbB := fixB.inbox

	mkInbox := func(tenantID int64, name, verifyToken, appSecret string) models.Inbox {
		t.Helper()
		var inb models.Inbox
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
			inb = models.Inbox{
				TenantID: tenantID,
				UUID:     str.UUID7(),
				Name:     name,
				Channel:  models.InboxChannelWhatsApp,
			}
			if _, err := inbox.PrepareCreateWhatsApp(txCtx, &inb, inbox.WhatsAppConfig{
				PhoneNumberID: "100200300400",
				AccessToken:   "wa-access-token-" + name,
				VerifyToken:   verifyToken,
				WABAID:        "900800700600",
				APIVersion:    "v21.0",
				AppSecret:     appSecret,
			}); err != nil {
				return err
			}
			return model.Create(txCtx, &inb)
		}); err != nil {
			t.Fatalf("seed inbox %s: %v", name, err)
		}
		return inb
	}
	inbA1 := mkInbox(tenantA.ID, "WA int006 A1", "vt-int006-a1", "int006-a1-secret")
	inbA2 := mkInbox(tenantA.ID, "WA int006 A2", "vt-int006-a2", "int006-a2-secret")

	mkContact := func(tenantID int64, name, phone string) models.Contact {
		t.Helper()
		var c models.Contact
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
			c = models.Contact{TenantID: tenantID, UUID: str.UUID7(), Name: name, Phone: &phone}
			return model.Create(txCtx, &c)
		}); err != nil {
			t.Fatalf("seed contact %s: %v", name, err)
		}
		return c
	}
	mkConv := func(tenantID, inboxID, contactID int64) models.Conversation {
		t.Helper()
		var conv models.Conversation
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
			conv = models.Conversation{TenantID: tenantID, UUID: str.UUID7(), InboxID: inboxID, ContactID: contactID}
			return model.Create(txCtx, &conv)
		}); err != nil {
			t.Fatalf("seed conversation (tenant %d inbox %d): %v", tenantID, inboxID, err)
		}
		return conv
	}
	mkMsg := func(tenantID, convID int64, direction, extID, delivery string, meta map[string]any) models.Message {
		t.Helper()
		senderType := models.MessageSenderTypeSystem
		if direction == models.MessageDirectionInbound {
			senderType = models.MessageSenderTypeContact
		}
		var m models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
			m = models.Message{
				TenantID:          tenantID,
				UUID:              str.UUID7(),
				ConversationID:    convID,
				Direction:         direction,
				SenderType:        senderType,
				Body:              "int006 body",
				DeliveryStatus:    delivery,
				ExternalMessageID: &extID,
			}
			if meta != nil {
				m.ChannelMetadata = db.NewJSON(meta)
			}
			return model.Create(txCtx, &m)
		}); err != nil {
			t.Fatalf("seed message (tenant %d conv %d ext %s): %v", tenantID, convID, extID, err)
		}
		return m
	}

	convA1 := mkConv(tenantA.ID, inbA1.ID, mkContact(tenantA.ID, "INT006 A1", "15551230061").ID)
	convA2 := mkConv(tenantA.ID, inbA2.ID, mkContact(tenantA.ID, "INT006 A2", "15551230062").ID)
	convB1 := mkConv(tenantB.ID, inbB.ID, mkContact(tenantB.ID, "INT006 B1", "15551230063").ID)
	// A second conversation in inbox A1 hosts the inbound message that shares
	// extOrder (the per-conversation unique index forbids same-conversation reuse).
	convA1b := mkConv(tenantA.ID, inbA1.ID, mkContact(tenantA.ID, "INT006 A1b", "15551230064").ID)

	// Creation order matters: the "wrong" row that an UNCONSTRAINED lookup would
	// pick via OrderByDesc(id) is created LAST (highest id) in each collision.
	mA1 := mkMsg(tenantA.ID, convA1.ID, models.MessageDirectionOutbound, extOrder, models.MessageDeliveryStatusPending, nil)
	mIn := mkMsg(tenantA.ID, convA1b.ID, models.MessageDirectionInbound, extOrder, models.MessageDeliveryStatusSent,
		map[string]any{"whatsapp_status": "delivered"}) // inbound shares extOrder, higher id than mA1
	mA2 := mkMsg(tenantA.ID, convA2.ID, models.MessageDirectionOutbound, extFail, models.MessageDeliveryStatusPending, nil)
	mA3 := mkMsg(tenantA.ID, convA1.ID, models.MessageDirectionOutbound, extRoute, models.MessageDeliveryStatusPending, nil)
	mA4 := mkMsg(tenantA.ID, convA2.ID, models.MessageDirectionOutbound, extRoute, models.MessageDeliveryStatusPending, nil) // higher id than mA3
	mB1 := mkMsg(tenantB.ID, convB1.ID, models.MessageDirectionOutbound, extOrder, models.MessageDeliveryStatusPending, nil)

	// ---- Helpers: drive Handle, snapshot state, assert only the target moved. ----
	deliver := func(j jobs.ProcessWhatsAppStatusJob) {
		t.Helper()
		if err := j.Handle(ctx); err != nil {
			t.Fatalf("ProcessWhatsAppStatusJob.Handle(status=%q ext=%q inbox_id=%d): %v", j.Status, j.ExternalMessageID, j.InboxID, err)
		}
	}
	jobFor := func(tenant dashboardSeedTenant, inb models.Inbox, extID, status string) jobs.ProcessWhatsAppStatusJob {
		return jobs.ProcessWhatsAppStatusJob{
			TenantID:          tenant.ID,
			TenantUUID:        tenant.UUID,
			InboxID:           inb.ID,
			InboxUUID:         inb.UUID,
			ExternalMessageID: extID,
			Status:            status,
		}
	}
	stateOf := func(m models.Message) string {
		meta, _ := json.Marshal(m.ChannelMetadata.V)
		lastErr := ""
		if m.LastError != nil {
			lastErr = *m.LastError
		}
		return fmt.Sprintf("delivery=%s|wa=%v|err=%q|updated=%s|meta=%s",
			m.DeliveryStatus, m.ChannelMetadata.V["whatsapp_status"], lastErr,
			m.UpdatedAt.UTC().Format(time.RFC3339Nano), meta)
	}
	loadAll := func() map[int64]models.Message {
		t.Helper()
		out := map[int64]models.Message{}
		for _, tid := range []int64{tenantA.ID, tenantB.ID} {
			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tid, func(txCtx context.Context) error {
				msgs, err := model.Query[models.Message]().WhereEq("tenant_id", tid).Get(txCtx)
				if err != nil {
					return err
				}
				for _, m := range msgs {
					out[m.ID] = m
				}
				return nil
			}); err != nil {
				t.Fatalf("load messages for tenant %d: %v", tid, err)
			}
		}
		return out
	}
	snapshot := func() map[int64]string {
		out := map[int64]string{}
		for id, m := range loadAll() {
			out[id] = stateOf(m)
		}
		return out
	}
	// assertOnlyChanged verifies every message EXCEPT changedID is byte-identical
	// (delivery, wa_status, last_error, updated_at, metadata). changedID=0 means
	// nothing may change.
	assertOnlyChanged := func(before map[int64]string, changedID int64) {
		t.Helper()
		after := snapshot()
		for id, s := range before {
			if id == changedID {
				continue
			}
			if after[id] != s {
				t.Fatalf("message %d changed unexpectedly\n before: %s\n after:  %s", id, s, after[id])
			}
		}
	}
	get := func(id int64) models.Message { return loadAll()[id] }
	waStatus := func(m models.Message) string {
		s, _ := m.ChannelMetadata.V["whatsapp_status"].(string)
		return s
	}

	// ---- Phase 1: out-of-order read/delivered/sent/failed on mA1 (inbox A1). ----
	// The inbound mIn shares extOrder and has a HIGHER id; an unconstrained lookup
	// would pick it and bail on direction, leaving mA1 untouched. mA1 advancing to
	// read proves the direction+inbox constrained lookup selected the outbound row.
	before := snapshot()
	deliver(jobFor(tenantA, inbA1, extOrder, "read"))
	assertOnlyChanged(before, mA1.ID)
	if m := get(mA1.ID); m.DeliveryStatus != models.MessageDeliveryStatusSent || waStatus(m) != "read" {
		t.Fatalf("after out-of-order read: delivery=%q wa=%q, want sent/read", m.DeliveryStatus, waStatus(m))
	}
	if m := get(mIn.ID); m.DeliveryStatus != models.MessageDeliveryStatusSent || waStatus(m) != "delivered" {
		t.Fatalf("inbound message sharing external id was modified: delivery=%q wa=%q", m.DeliveryStatus, waStatus(m))
	}

	// Lower ranks after read are no-ops (existing monotonic rule).
	for _, status := range []string{"delivered", "sent"} {
		before = snapshot()
		deliver(jobFor(tenantA, inbA1, extOrder, status))
		assertOnlyChanged(before, 0)
	}
	// failed after read is blocked (rank(read)>=delivered), even repeated.
	failErr := "re-engagement window expired"
	for i := 0; i < 2; i++ {
		before = snapshot()
		j := jobFor(tenantA, inbA1, extOrder, "failed")
		j.ErrorCode = 131047
		j.ErrorMessage = &failErr
		deliver(j)
		assertOnlyChanged(before, 0)
	}
	if m := get(mA1.ID); m.LastError != nil || m.DeliveryStatus != models.MessageDeliveryStatusSent {
		t.Fatalf("failed-after-read leaked: delivery=%q last_error=%v", m.DeliveryStatus, m.LastError)
	}

	// ---- Phase 2: failed application + REPEATED failed on mA2 (inbox A2). ----
	before = snapshot()
	deliver(jobFor(tenantA, inbA2, extFail, "sent"))
	assertOnlyChanged(before, mA2.ID)
	if m := get(mA2.ID); m.DeliveryStatus != models.MessageDeliveryStatusSent || waStatus(m) != "sent" {
		t.Fatalf("after sent: delivery=%q wa=%q, want sent/sent", m.DeliveryStatus, waStatus(m))
	}

	before = snapshot()
	firstFail := jobFor(tenantA, inbA2, extFail, "failed")
	firstFail.ErrorCode = 131047
	firstErrMsg := "Message failed to send"
	firstFail.ErrorMessage = &firstErrMsg
	deliver(firstFail)
	assertOnlyChanged(before, mA2.ID)
	failedState := get(mA2.ID)
	if failedState.DeliveryStatus != models.MessageDeliveryStatusFailed || waStatus(failedState) != "failed" {
		t.Fatalf("after failed: delivery=%q wa=%q, want failed/failed", failedState.DeliveryStatus, waStatus(failedState))
	}
	if failedState.LastError == nil || !strings.Contains(*failedState.LastError, "131047") {
		t.Fatalf("failed last_error = %v, want sanitized error containing code 131047", failedState.LastError)
	}
	if code := failedState.ChannelMetadata.V["whatsapp_error_code"]; fmt.Sprintf("%v", code) != "131047" {
		t.Fatalf("whatsapp_error_code = %v, want 131047", code)
	}

	// TASK013 item 2: a REPEATED failed (different payload) must NOT reapply the
	// already-failed state — last_error, error code and updated_at stay put.
	for i := 0; i < 2; i++ {
		before = snapshot()
		repeat := jobFor(tenantA, inbA2, extFail, "failed")
		repeat.ErrorCode = 999
		repeatErrMsg := fmt.Sprintf("second failure attempt %d", i+1)
		repeat.ErrorMessage = &repeatErrMsg
		deliver(repeat)
		assertOnlyChanged(before, 0)
	}
	if m := get(mA2.ID); stateOf(m) != stateOf(failedState) {
		t.Fatalf("repeated failed mutated state\n want: %s\n got:  %s", stateOf(failedState), stateOf(m))
	}

	// Nothing overwrites failed afterwards (existing rule).
	for _, status := range []string{"sent", "delivered", "read"} {
		before = snapshot()
		deliver(jobFor(tenantA, inbA2, extFail, status))
		assertOnlyChanged(before, 0)
	}

	// Isolate the NEW delivery-status guard: force an inconsistent legacy state
	// (delivery_status=failed but wa_status NOT "failed"). A repeated failed must
	// still be rejected by the delivery_status guard alone.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantA.ID, func(txCtx context.Context) error {
		_, err := db.Table("messages").
			WhereEq("tenant_id", tenantA.ID).
			WhereEq("id", mA2.ID).
			Update(txCtx, db.Values{"channel_metadata": db.NewJSON(map[string]any{"whatsapp_status": "sent"})})
		return err
	}); err != nil {
		t.Fatalf("tamper mA2 to delivery=failed/wa=sent: %v", err)
	}
	before = snapshot()
	deliver(jobFor(tenantA, inbA2, extFail, "failed"))
	assertOnlyChanged(before, 0) // delivery_status=failed guard fires even though wa_status=sent

	// ---- Phase 3: inbox identity routing on extRoute (mA3 inbox1, mA4 inbox2). ----
	// mA4 has the higher id; an inbox-unconstrained lookup would pick it. The
	// InboxID-constrained job must select mA3 in inbox1 instead.
	before = snapshot()
	deliver(jobFor(tenantA, inbA1, extRoute, "delivered"))
	assertOnlyChanged(before, mA3.ID)
	if m := get(mA3.ID); m.DeliveryStatus != models.MessageDeliveryStatusSent || waStatus(m) != "delivered" {
		t.Fatalf("inbox1 delivered: delivery=%q wa=%q, want sent/delivered", m.DeliveryStatus, waStatus(m))
	}
	if m := get(mA4.ID); m.DeliveryStatus != models.MessageDeliveryStatusPending {
		t.Fatalf("inbox2 message changed by inbox1 callback: delivery=%q", m.DeliveryStatus)
	}

	// InboxUUID-only job (InboxID=0) resolves the highest-id outbound (mA4) and is
	// filtered by the inbox UUID check; it must update mA4, not mA3.
	before = snapshot()
	uuidOnly := jobFor(tenantA, inbA2, extRoute, "sent")
	uuidOnly.InboxID = 0
	deliver(uuidOnly)
	assertOnlyChanged(before, mA4.ID)
	if m := get(mA4.ID); m.DeliveryStatus != models.MessageDeliveryStatusSent || waStatus(m) != "sent" {
		t.Fatalf("uuid-only sent: delivery=%q wa=%q, want sent/sent", m.DeliveryStatus, waStatus(m))
	}

	// Mismatched inbox UUID (with and without InboxID) is a no-op on both rows.
	for _, j := range []jobs.ProcessWhatsAppStatusJob{
		jobFor(tenantA, inbA1, extRoute, "read"), // InboxID=inbox1 but UUID=inbox2 below
		jobFor(tenantA, inbA2, extRoute, "read"),
	} {
		// Swap the UUID so it never matches the resolved inbox.
		if j.InboxID == inbA1.ID {
			j.InboxUUID = inbA2.UUID
		} else {
			j.InboxUUID = inbA1.UUID
		}
		before = snapshot()
		deliver(j)
		assertOnlyChanged(before, 0)
	}

	// ---- Phase 4: cross-tenant isolation (mB1 shares extOrder with mA1). ----
	before = snapshot()
	deliver(jobFor(tenantB, inbB, extOrder, "delivered"))
	assertOnlyChanged(before, mB1.ID)
	if m := get(mB1.ID); m.DeliveryStatus != models.MessageDeliveryStatusSent || waStatus(m) != "delivered" {
		t.Fatalf("tenant B delivered: delivery=%q wa=%q, want sent/delivered", m.DeliveryStatus, waStatus(m))
	}
	// A tenant A callback must never reach tenant B's row (mA1 already read -> no-op).
	before = snapshot()
	deliver(jobFor(tenantA, inbA1, extOrder, "failed"))
	assertOnlyChanged(before, 0)

	// ---- Phase 5: an external id matching nothing is a silent no-op. ----
	before = snapshot()
	deliver(jobFor(tenantA, inbA1, "wamid.int006-nonexistent", "read"))
	assertOnlyChanged(before, 0)
}

// INT007: an expired WhatsApp 24-hour messaging window must block outbound
// delivery — SendOutgoingMessageJob fails the claimed message with the
// sanitized window-expired last_error and never invokes the channel driver —
// while internal_note creation on the same conversation remains allowed and
// is immediately sent without queueing a send job. The queue is faked with
// queuetest so Handle is driven explicitly after tampering
// messaging_window_expires_at, and time is frozen with TravelTo so the
// inclusive expiry boundary (expires_at == now is already expired) and the
// nil-window case are deterministic. A reopened window at the end proves the
// block is window-driven, not a fixture artifact.
func TestWhatsAppExpiredWindowBlocksOutboundButAllowsInternalNote(t *testing.T) {
	t.Setenv("APP_ENV", "testing")

	const (
		phoneNumberID    = "100200300700"
		accessToken      = "wa-access-token-wh-int007"
		contactPhone     = "15551230070"
		okWamid          = "wamid.int007-ok"
		windowExpiredMsg = "WhatsApp 24-hour messaging window has expired"
	)

	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()
	// Fake the queue so outbound POSTs persist + capture the job without
	// running it inline; the test drives Handle after window tampering.
	queued := queuetest.New(client)

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	client.TravelTo(now)
	expiredAt := now.Add(-time.Hour)

	// ---- Seed tenant, agent user, WhatsApp inbox, and a contact with phone. ----
	user := seedDashboardUser(t, client, "INT007 Agent", "int007-agent@example.test")
	tenant := seedDashboardTenant(t, ctx, "Tenant int007", "wh-int007", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "agent", "online", nil)

	var (
		inb     models.Inbox
		contact models.Contact
	)
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		inb = models.Inbox{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "WA int007",
			Channel:  models.InboxChannelWhatsApp,
		}
		if _, err := inbox.PrepareCreateWhatsApp(txCtx, &inb, inbox.WhatsAppConfig{
			PhoneNumberID: phoneNumberID,
			AccessToken:   accessToken,
			VerifyToken:   "vt-int007",
			WABAID:        "900800700700",
			APIVersion:    "v21.0",
			AppSecret:     "int007-secret",
		}); err != nil {
			return err
		}
		if err := model.Create(txCtx, &inb); err != nil {
			return err
		}
		agent := models.Agent{
			TenantID:    tenant.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindHuman,
			UserID:      &user.ID,
			DisplayName: user.Name,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}
		phone := contactPhone
		contact = models.Contact{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "INT007 Contact",
			Phone:    &phone,
		}
		return model.Create(txCtx, &contact)
	}); err != nil {
		t.Fatalf("seed int007 fixture: %v", err)
	}

	// ---- Offline Cloud API: any send that escapes the window gate is a bug. ----
	type sentReq struct{ To, Body string }
	var (
		mu       sync.Mutex
		sentReqs []sentReq
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v21.0/"+phoneNumberID+"/messages" {
			t.Errorf("unexpected offline request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+accessToken {
			t.Errorf("offline send Authorization = %q, want bearer token", got)
		}
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			To   string `json:"to"`
			Type string `json:"type"`
			Text *struct {
				Body string `json:"body"`
			} `json:"text"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Errorf("decode message request: %v (body=%s)", err, raw)
		}
		body := ""
		if req.Text != nil {
			body = req.Text.Body
		}
		mu.Lock()
		sentReqs = append(sentReqs, sentReq{To: req.To, Body: body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"messages":[{"id":%q}]}`, okWamid)
	}))
	t.Cleanup(srv.Close)
	sendCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(sentReqs)
	}

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(inbox.WithWhatsAppBaseURL(srv.URL))); err != nil {
		t.Fatalf("register offline whatsapp driver: %v", err)
	}
	prevResolver := int003ResolveChannelDriver
	int003ResolveChannelDriver = reg.Driver
	t.Cleanup(func() { int003ResolveChannelDriver = prevResolver })

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	// ---- Create the conversation through the real store endpoint. ----
	storeRes := authed.PostJSON("/conversations", map[string]any{
		"inbox_uuid":   inb.UUID,
		"contact_uuid": contact.UUID,
	})
	storeRes.AssertStatus(http.StatusSeeOther)
	loc := storeRes.Header.Get("Location")
	convUUID := loc[strings.LastIndex(loc, "/")+1:]
	if convUUID == "" || convUUID == loc {
		t.Fatalf("could not extract conversation UUID from Location %q", loc)
	}
	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		var err error
		conv, err = model.Query[models.Conversation]().
			WhereEq("tenant_id", tenant.ID).
			WhereEq("uuid", convUUID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load created conversation: %v", err)
	}

	setWindow := func(expiresAt *time.Time) {
		t.Helper()
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
			_, err := db.Table("conversations").
				WhereEq("tenant_id", tenant.ID).
				WhereEq("id", conv.ID).
				Update(txCtx, db.Values{"messaging_window_expires_at": expiresAt})
			return err
		}); err != nil {
			t.Fatalf("set messaging_window_expires_at=%v: %v", expiresAt, err)
		}
	}
	getMsg := func(id int64) models.Message {
		t.Helper()
		var m models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
			var err error
			m, err = model.Query[models.Message]().
				WhereEq("tenant_id", tenant.ID).
				WhereEq("id", id).
				First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("load message %d: %v", id, err)
		}
		return m
	}
	postMsg := func(direction, body, wantDeliveryStatus string) models.Message {
		t.Helper()
		res := authed.PostJSON("/conversations/"+convUUID+"/messages", map[string]any{
			"direction": direction,
			"body":      body,
		})
		res.AssertStatus(http.StatusCreated)
		res.AssertJSONPath("direction", direction)
		res.AssertJSONPath("delivery_status", wantDeliveryStatus)
		var msgs []models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
			var err error
			msgs, err = model.Query[models.Message]().WhereEq("tenant_id", tenant.ID).OrderBy("id").Get(txCtx)
			return err
		}); err != nil {
			t.Fatalf("load messages: %v", err)
		}
		return msgs[len(msgs)-1]
	}
	driveSend := func(msgID int64) error {
		t.Helper()
		return (jobs.SendOutgoingMessageJob{
			TenantID:   tenant.ID,
			TenantUUID: tenant.UUID,
			MessageID:  msgID,
		}).Handle(ctx)
	}
	assertBlocked := func(msgID int64, label string) {
		t.Helper()
		err := driveSend(msgID)
		if err == nil {
			t.Fatalf("%s: SendOutgoingMessageJob.Handle succeeded, want window-expired failure", label)
		}
		if !strings.Contains(err.Error(), windowExpiredMsg) {
			t.Fatalf("%s: Handle error = %q, want it to contain %q", label, err.Error(), windowExpiredMsg)
		}
		m := getMsg(msgID)
		if m.DeliveryStatus != models.MessageDeliveryStatusFailed {
			t.Fatalf("%s: delivery_status = %q, want failed", label, m.DeliveryStatus)
		}
		if m.LastError == nil || *m.LastError != windowExpiredMsg {
			t.Fatalf("%s: last_error = %v, want %q", label, m.LastError, windowExpiredMsg)
		}
		if m.ExternalMessageID != nil {
			t.Fatalf("%s: external_message_id = %v, want nil (nothing was sent)", label, *m.ExternalMessageID)
		}
		if m.Attempts != 1 {
			t.Fatalf("%s: attempts = %d, want 1 (claimed exactly once)", label, m.Attempts)
		}
		if n := sendCount(); n != 0 {
			t.Fatalf("%s: channel driver made %d HTTP sends, want 0 (window gate must precede delivery)", label, n)
		}
	}

	// ---- Phase 1: expired window blocks outbound delivery. ----
	setWindow(&expiredAt)
	blocked := postMsg(models.MessageDirectionOutbound, "int007 blocked reply", models.MessageDeliveryStatusPending)
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	assertBlocked(blocked.ID, "expired window")

	// ---- Phase 2: internal_note remains allowed while the window is expired. ----
	note := postMsg(models.MessageDirectionInternalNote, "int007 private note", models.MessageDeliveryStatusSent)
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1) // no send job for notes
	if note.Direction != models.MessageDirectionInternalNote {
		t.Fatalf("note direction = %q, want internal_note", note.Direction)
	}
	if note.LastError != nil {
		t.Fatalf("note last_error = %v, want nil", *note.LastError)
	}
	if note.ExternalMessageID != nil {
		t.Fatalf("note external_message_id = %v, want nil (notes never reach the channel)", *note.ExternalMessageID)
	}
	if note.SenderAgentID == nil {
		t.Fatalf("note sender_agent_id is nil, want the acting agent")
	}
	if n := sendCount(); n != 0 {
		t.Fatalf("internal note triggered %d HTTP sends, want 0", n)
	}
	// The note must not reopen or otherwise touch the expired window.
	var convAfterNote models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		var err error
		convAfterNote, err = model.Query[models.Conversation]().
			WhereEq("tenant_id", tenant.ID).
			WhereEq("id", conv.ID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload conversation after note: %v", err)
	}
	if convAfterNote.MessagingWindowExpiresAt == nil || !convAfterNote.MessagingWindowExpiresAt.Equal(expiredAt) {
		t.Fatalf("note changed messaging_window_expires_at to %v, want it left at %v", convAfterNote.MessagingWindowExpiresAt, expiredAt)
	}

	// ---- Phase 3: the expiry boundary is inclusive (expires_at == now). ----
	setWindow(&now)
	boundary := postMsg(models.MessageDirectionOutbound, "int007 boundary reply", models.MessageDeliveryStatusPending)
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](2)
	assertBlocked(boundary.ID, "expiry boundary")

	// ---- Phase 4: a nil window (never opened) is also expired. ----
	setWindow(nil)
	nilWindow := postMsg(models.MessageDirectionOutbound, "int007 nil-window reply", models.MessageDeliveryStatusPending)
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](3)
	assertBlocked(nilWindow.ID, "nil window")

	// ---- Phase 5: control — a reopened window lets the same path send. ----
	openUntil := now.Add(24 * time.Hour)
	setWindow(&openUntil)
	allowed := postMsg(models.MessageDirectionOutbound, "int007 allowed reply", models.MessageDeliveryStatusPending)
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](4)
	if err := driveSend(allowed.ID); err != nil {
		t.Fatalf("reopened-window SendOutgoingMessageJob.Handle: %v", err)
	}
	m := getMsg(allowed.ID)
	if m.DeliveryStatus != models.MessageDeliveryStatusSent {
		t.Fatalf("reopened-window delivery_status = %q, want sent (last_error=%v)", m.DeliveryStatus, m.LastError)
	}
	if m.LastError != nil {
		t.Fatalf("reopened-window last_error = %v, want nil", *m.LastError)
	}
	if m.ExternalMessageID == nil || *m.ExternalMessageID != okWamid {
		t.Fatalf("reopened-window external_message_id = %v, want %q", m.ExternalMessageID, okWamid)
	}
	mu.Lock()
	gotReqs := append([]sentReq(nil), sentReqs...)
	mu.Unlock()
	if len(gotReqs) != 1 {
		t.Fatalf("total HTTP sends = %d, want exactly 1 (only the reopened-window reply)", len(gotReqs))
	}
	if gotReqs[0].To != contactPhone || gotReqs[0].Body != "int007 allowed reply" {
		t.Fatalf("sent request = to %q body %q, want to %q body %q", gotReqs[0].To, gotReqs[0].Body, contactPhone, "int007 allowed reply")
	}
}

// INT008: KOIOSOFT and DEMO tenants (the two seeded tenants, sharing one admin
// user) must stay isolated across the whole WhatsApp messaging surface while the
// runtime role krm_app has rolbypassrls = false — i.e. isolation must come from
// the explicit tenant predicates (TASK004/005/009/011/013/015), not from a role
// that bypasses row-level security. Covered: webhook dispatch (queued work) and
// payload identity filtering, inbound messages/contacts/conversations, events and
// broadcasts, attachments + tenant-scoped external media identifiers, delivery
// status callbacks, and the conversation-list / conversation-detail joins under
// krm_app (including poisoned cross-tenant foreign keys).
func TestWhatsAppKoiosoftAndDemoTenantsIsolateMessagingEndToEnd(t *testing.T) {
	// Process-level APP_ENV lets the media allowlist accept the loopback httptest
	// host (TASK001), same as INT003/INT004.
	t.Setenv("APP_ENV", "testing")

	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY":                      appKey,
		"BROADCAST_CONNECTION":         "discard",
		"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1",
		"MAX_ATTACHMENT_BYTES":         "1048576",
	}))
	ctx := client.Context()

	// Fake the queue so nothing runs inline and no Redis is touched (INT005/6/7);
	// capture events and broadcasts so tenant scoping can be asserted (INT004).
	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	// Confine the private media disk to t.TempDir() (auto-removed by testing).
	mediaRoot := t.TempDir()
	localStore, err := services.NewLocalMediaStorage(mediaRoot)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	mediaCfg := appconfig.MediaFrom(ctx)
	mediaCfg.Disk = models.AttachmentStorageDiskLocal
	mediaCfg.LocalRootDir = mediaRoot
	mediaCfg.Storage = localStore

	pngBytes := webtest.FakeImage("attachment", "int008.png", 4, 4).Content
	pngSHA := sha256.Sum256(pngBytes)
	pngSHASum := hex.EncodeToString(pngSHA[:])

	// Both tenants reuse the SAME external media identifier; the tenant-scoped
	// partial unique index (TASK011) must admit one attachment per tenant.
	const sharedMediaID = "media-int008-shared"
	var metaHits, finalHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v21.0/" + sharedMediaID:
			metaHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w,
				`{"messaging_product":"whatsapp","id":%q,"url":%q,"mime_type":"image/png","sha256":%q,"file_size":%d}`,
				sharedMediaID, srv.URL+"/media/final/"+sharedMediaID, pngSHASum, len(pngBytes))
		case "/media/final/" + sharedMediaID:
			finalHits.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			t.Errorf("unexpected offline media request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(inbox.WithWhatsAppBaseURL(srv.URL))); err != nil {
		t.Fatalf("register offline whatsapp driver: %v", err)
	}
	prevResolver := int003ResolveChannelDriver
	int003ResolveChannelDriver = reg.Driver
	t.Cleanup(func() { int003ResolveChannelDriver = prevResolver })

	// ---- Seed KOIOSOFT and DEMO via the production seeders. ----
	const adminEmail = "admin@koiosoft.test"
	t.Setenv("KRM_ADMIN_EMAIL", adminEmail)
	t.Setenv("KRM_ADMIN_PASSWORD", "valid-password-123")
	t.Setenv("KRM_ADMIN_NAME", "KOIOSOFT Admin")
	if err := seeders.SeedKoiosoft(ctx); err != nil {
		t.Fatalf("SeedKoiosoft: %v", err)
	}
	if err := seeders.SeedDemo(ctx); err != nil {
		t.Fatalf("SeedDemo: %v", err)
	}
	koiosoft, err := db.SelectOne[models.Tenant](ctx, "SELECT * FROM tenants WHERE slug = ?", "koiosoft")
	if err != nil {
		t.Fatalf("load koiosoft tenant: %v", err)
	}
	demo, err := db.SelectOne[models.Tenant](ctx, "SELECT * FROM tenants WHERE slug = ?", "demo")
	if err != nil {
		t.Fatalf("load demo tenant: %v", err)
	}
	adminUser, err := db.SelectOne[models.User](ctx, "SELECT * FROM users WHERE email = ?", adminEmail)
	if err != nil {
		t.Fatalf("load seeded admin user: %v", err)
	}
	demoAgent, err := db.SelectOne[models.Agent](ctx, "SELECT * FROM agents WHERE tenant_id = ?", demo.ID)
	if err != nil {
		t.Fatalf("load demo agent: %v", err)
	}

	// One WhatsApp inbox per tenant with distinct phone_number_id + app secret.
	mkInbox := func(tenantID int64, name, phoneID, verifyToken, appSecret string) models.Inbox {
		t.Helper()
		var inb models.Inbox
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
			inb = models.Inbox{TenantID: tenantID, UUID: str.UUID7(), Name: name, Channel: models.InboxChannelWhatsApp}
			if _, err := inbox.PrepareCreateWhatsApp(txCtx, &inb, inbox.WhatsAppConfig{
				PhoneNumberID: phoneID,
				AccessToken:   "wa-access-token-" + name,
				VerifyToken:   verifyToken,
				WABAID:        "900800700600",
				APIVersion:    "v21.0",
				AppSecret:     appSecret,
			}); err != nil {
				return err
			}
			return model.Create(txCtx, &inb)
		}); err != nil {
			t.Fatalf("seed inbox %s: %v", name, err)
		}
		return inb
	}
	kInbox := mkInbox(koiosoft.ID, "WA int008 K", "100200300801", "vt-int008-k", "int008-k-secret")
	dInbox := mkInbox(demo.ID, "WA int008 D", "100200300802", "vt-int008-d", "int008-d-secret")

	senderPhone := "15551230080"
	textPayload := func(phoneID, wamid string) []byte {
		return []byte(`{"object":"whatsapp_business_account","entry":[{"id":"900800700600","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"` + phoneID + `"},"contacts":[{"profile":{"name":"INT008 Sender"},"wa_id":"` + senderPhone + `"}],"messages":[{"from":"` + senderPhone + `","id":"` + wamid + `","timestamp":"1700000000","type":"text","text":{"body":"int008 text"}}]}}]}]}`)
	}
	imagePayload := func(phoneID, wamid string) []byte {
		return []byte(`{"object":"whatsapp_business_account","entry":[{"id":"900800700600","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"` + phoneID + `"},"contacts":[{"profile":{"name":"INT008 Sender"},"wa_id":"` + senderPhone + `"}],"messages":[{"from":"` + senderPhone + `","id":"` + wamid + `","timestamp":"1700000000","type":"image","image":{"id":"` + sharedMediaID + `","mime_type":"image/png","sha256":"` + pngSHASum + `","caption":"int008 photo"}}]}}]}]}`)
	}
	postAccepted := func(tenant models.Tenant, inb models.Inbox, body []byte, secret string) {
		t.Helper()
		client.WithHeader("X-Hub-Signature-256", signHub256(body, secret)).
			PostBody(webhookURL(models.InboxChannelWhatsApp, tenant.UUID, inb.UUID), "application/json", body).
			AssertStatus(http.StatusAccepted).
			AssertJSONPath("queued", 1)
	}

	const (
		sharedTextWamid = "wamid.int008-shared-text"
		imageWamidK     = "wamid.int008-img-k"
		imageWamidD     = "wamid.int008-img-d"
	)

	// ---- 1. Queued-work isolation: each webhook dispatch carries its own tenant. ----
	postAccepted(koiosoft, kInbox, textPayload("100200300801", sharedTextWamid), "int008-k-secret")
	postAccepted(demo, dInbox, textPayload("100200300802", sharedTextWamid), "int008-d-secret")
	postAccepted(koiosoft, kInbox, imagePayload("100200300801", imageWamidK), "int008-k-secret")
	postAccepted(demo, dInbox, imagePayload("100200300802", imageWamidD), "int008-d-secret")
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](4)
	queued.AssertPushed(func(job queuetest.Job[jobs.ProcessIncomingMessageJob]) bool {
		return job.Job.TenantID == koiosoft.ID && job.Job.TenantUUID == koiosoft.UUID &&
			job.Job.InboxID == kInbox.ID && job.Job.InboxUUID == kInbox.UUID &&
			job.Job.ExternalMessageID != nil && *job.Job.ExternalMessageID == sharedTextWamid
	})
	queued.AssertPushed(func(job queuetest.Job[jobs.ProcessIncomingMessageJob]) bool {
		return job.Job.TenantID == demo.ID && job.Job.TenantUUID == demo.UUID &&
			job.Job.InboxID == dInbox.ID && job.Job.InboxUUID == dInbox.UUID &&
			job.Job.ExternalMessageID != nil && *job.Job.ExternalMessageID == sharedTextWamid
	})

	// A body validly signed for KOIOSOFT must NOT dispatch through DEMO's webhook.
	client.WithHeader("X-Hub-Signature-256", signHub256(textPayload("100200300802", "wamid.int008-cross"), "int008-k-secret")).
		PostBody(webhookURL(models.InboxChannelWhatsApp, demo.UUID, dInbox.UUID), "application/json", textPayload("100200300802", "wamid.int008-cross")).
		AssertStatus(http.StatusForbidden)
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](4)

	// TASK004: validly signed for DEMO but the change targets KOIOSOFT's phone id
	// -> discarded before dispatch (200, queued=0).
	client.WithHeader("X-Hub-Signature-256", signHub256(textPayload("100200300801", "wamid.int008-mismatch"), "int008-d-secret")).
		PostBody(webhookURL(models.InboxChannelWhatsApp, demo.UUID, dInbox.UUID), "application/json", textPayload("100200300801", "wamid.int008-mismatch")).
		AssertOK().
		AssertJSONPath("queued", 0)
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](4)

	// ---- 2. Drive the inbound jobs; messages/contacts/conversations stay per-tenant. ----
	driveIncoming := func(tenant models.Tenant, inb models.Inbox, wamid, body string, meta map[string]any) {
		t.Helper()
		j := jobs.ProcessIncomingMessageJob{
			TenantID:          tenant.ID,
			TenantUUID:        tenant.UUID,
			InboxID:           inb.ID,
			InboxUUID:         inb.UUID,
			ExternalMessageID: &wamid,
			Body:              body,
			Contact:           services.ContactInput{Name: "INT008 Sender", Phone: &senderPhone},
			ChannelMetadata:   meta,
		}
		if err := j.Handle(ctx); err != nil {
			t.Fatalf("ProcessIncomingMessageJob.Handle(tenant=%d wamid=%s): %v", tenant.ID, wamid, err)
		}
	}
	imageMeta := map[string]any{
		"whatsapp_media_id":        sharedMediaID,
		"message_type":             "image",
		"whatsapp_media_mime_type": "image/png",
		"whatsapp_media_filename":  "int008.png",
	}
	driveIncoming(koiosoft, kInbox, sharedTextWamid, "int008 K text", nil)
	driveIncoming(demo, dInbox, sharedTextWamid, "int008 D text", nil)
	driveIncoming(koiosoft, kInbox, imageWamidK, "", imageMeta)
	driveIncoming(demo, dInbox, imageWamidD, "", imageMeta)

	type tenantState struct {
		msgs     []models.Message
		atts     []models.Attachment
		convs    []models.Conversation
		contacts []models.Contact
	}
	load := func(tenantID int64) tenantState {
		t.Helper()
		var s tenantState
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
			var qErr error
			s.msgs, qErr = model.Query[models.Message]().WhereEq("tenant_id", tenantID).OrderBy("id").Get(txCtx)
			if qErr != nil {
				return qErr
			}
			s.atts, qErr = model.Query[models.Attachment]().WhereEq("tenant_id", tenantID).OrderBy("id").Get(txCtx)
			if qErr != nil {
				return qErr
			}
			s.convs, qErr = model.Query[models.Conversation]().WhereEq("tenant_id", tenantID).OrderBy("id").Get(txCtx)
			if qErr != nil {
				return qErr
			}
			s.contacts, qErr = model.Query[models.Contact]().WhereEq("tenant_id", tenantID).OrderBy("id").Get(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("load tenant %d state: %v", tenantID, err)
		}
		return s
	}
	kState, dState := load(koiosoft.ID), load(demo.ID)
	for _, tc := range []struct {
		tenant models.Tenant
		s      tenantState
	}{
		{koiosoft, kState},
		{demo, dState},
	} {
		if len(tc.s.msgs) != 2 || len(tc.s.convs) != 1 || len(tc.s.contacts) != 1 || len(tc.s.atts) != 1 {
			t.Fatalf("tenant %d: msgs=%d convs=%d contacts=%d atts=%d, want 2/1/1/1",
				tc.tenant.ID, len(tc.s.msgs), len(tc.s.convs), len(tc.s.contacts), len(tc.s.atts))
		}
		for _, m := range tc.s.msgs {
			if m.TenantID != tc.tenant.ID {
				t.Fatalf("tenant %d sees message %d owned by tenant %d", tc.tenant.ID, m.ID, m.TenantID)
			}
		}
		att := tc.s.atts[0]
		if att.TenantID != tc.tenant.ID || att.ExternalMediaID == nil || *att.ExternalMediaID != sharedMediaID {
			t.Fatalf("tenant %d attachment not tenant-scoped with shared media id: %+v", tc.tenant.ID, att)
		}
		if att.Status != models.AttachmentStatusPending {
			t.Fatalf("tenant %d attachment status = %q, want pending before download", tc.tenant.ID, att.Status)
		}
	}
	// The shared sender phone resolves to a DISTINCT contact per tenant.
	if kState.contacts[0].ID == dState.contacts[0].ID {
		t.Fatalf("shared phone collapsed into one cross-tenant contact %d", kState.contacts[0].ID)
	}
	// The shared external media id produced one attachment per tenant (TASK011).
	if kState.atts[0].ID == dState.atts[0].ID {
		t.Fatalf("shared external media id collapsed into one cross-tenant attachment")
	}

	// ---- 3. Events + broadcasts are tenant-scoped. ----
	dispatched.AssertDispatchedTimes[conversation.MessageReceived](4)
	dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool { return ev.TenantUUID == koiosoft.UUID })
	dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool { return ev.TenantUUID == demo.UUID })
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](4)
	broadcasts.AssertBroadcasted(func(ev ws.MessageReceived, b broadcasttest.Broadcast) bool {
		return ev.TenantUUID == koiosoft.UUID && b.Name == ws.EventMessageReceived && len(b.Channels) == 2 &&
			b.Channels[0] == broadcast.Private("tenant."+koiosoft.UUID+".inboxes") &&
			b.Channels[1] == broadcast.Private("tenant."+koiosoft.UUID+".conversation."+ev.ConversationUUID)
	})
	broadcasts.AssertBroadcasted(func(ev ws.MessageReceived, b broadcasttest.Broadcast) bool {
		return ev.TenantUUID == demo.UUID && b.Name == ws.EventMessageReceived && len(b.Channels) == 2 &&
			b.Channels[0] == broadcast.Private("tenant."+demo.UUID+".inboxes") &&
			b.Channels[1] == broadcast.Private("tenant."+demo.UUID+".conversation."+ev.ConversationUUID)
	})

	// ---- 4. Drive the downloads; the shared media id readies one file per tenant. ----
	driveDownload := func(tenant models.Tenant, inb models.Inbox, s tenantState) {
		t.Helper()
		att := s.atts[0]
		var msg models.Message
		for _, m := range s.msgs {
			if m.ID == att.MessageID {
				msg = m
			}
		}
		j := jobs.DownloadWhatsAppMediaJob{
			TenantID:        tenant.ID,
			TenantUUID:      tenant.UUID,
			AttachmentID:    att.ID,
			AttachmentUUID:  att.UUID,
			InboxID:         inb.ID,
			InboxUUID:       inb.UUID,
			ConversationID:  att.ConversationID,
			MessageID:       msg.ID,
			ExternalMediaID: *att.ExternalMediaID,
		}
		if err := j.Handle(ctx); err != nil {
			t.Fatalf("DownloadWhatsAppMediaJob.Handle(tenant=%d): %v", tenant.ID, err)
		}
	}
	driveDownload(koiosoft, kInbox, kState)
	driveDownload(demo, dInbox, dState)
	kState, dState = load(koiosoft.ID), load(demo.ID)
	for _, tc := range []struct {
		tenant models.Tenant
		s      tenantState
	}{
		{koiosoft, kState},
		{demo, dState},
	} {
		att := tc.s.atts[0]
		if att.Status != models.AttachmentStatusReady {
			t.Fatalf("tenant %d attachment status = %q, want ready (last_error=%v)", tc.tenant.ID, att.Status, att.LastError)
		}
		wantPrefix := fmt.Sprintf("tenants/%d/conversations/%d/", tc.tenant.ID, att.ConversationID)
		if !strings.HasPrefix(att.StoragePath, wantPrefix) {
			t.Fatalf("tenant %d storage_path %q missing tenant prefix %q", tc.tenant.ID, att.StoragePath, wantPrefix)
		}
	}
	if metaHits.Load() != 2 || finalHits.Load() != 2 {
		t.Fatalf("offline media hits meta=%d final=%d, want 2/2 (one download per tenant)", metaHits.Load(), finalHits.Load())
	}
	if n := countFilesInDir(t, mediaRoot); n != 2 {
		t.Fatalf("media root file count = %d, want 2 (one per tenant)", n)
	}

	// Reusing the shared media id again in KOIOSOFT must not create a second
	// attachment or re-download, and must not touch DEMO's attachment.
	driveIncoming(koiosoft, kInbox, "wamid.int008-img-k-dup", "", imageMeta)
	kState = load(koiosoft.ID)
	if len(kState.atts) != 1 || len(kState.msgs) != 3 {
		t.Fatalf("after media-id reuse: atts=%d msgs=%d, want 1/3", len(kState.atts), len(kState.msgs))
	}
	if metaHits.Load() != 2 || finalHits.Load() != 2 {
		t.Fatalf("media-id reuse re-downloaded: meta=%d final=%d, want 2/2", metaHits.Load(), finalHits.Load())
	}

	// ---- 5. Status callbacks: same external id in both tenants stays isolated. ----
	mkOutbound := func(tenantID, convID int64, extID string) models.Message {
		t.Helper()
		var m models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
			m = models.Message{
				TenantID:          tenantID,
				UUID:              str.UUID7(),
				ConversationID:    convID,
				Direction:         models.MessageDirectionOutbound,
				SenderType:        models.MessageSenderTypeSystem,
				Body:              "int008 outbound",
				DeliveryStatus:    models.MessageDeliveryStatusPending,
				ExternalMessageID: &extID,
			}
			return model.Create(txCtx, &m)
		}); err != nil {
			t.Fatalf("seed outbound (tenant %d): %v", tenantID, err)
		}
		return m
	}
	const sharedOutWamid = "wamid.int008-shared-out"
	kOut := mkOutbound(koiosoft.ID, kState.convs[0].ID, sharedOutWamid)
	dOut := mkOutbound(demo.ID, dState.convs[0].ID, sharedOutWamid)
	deliver := func(j jobs.ProcessWhatsAppStatusJob) {
		t.Helper()
		if err := j.Handle(ctx); err != nil {
			t.Fatalf("ProcessWhatsAppStatusJob.Handle(tenant=%d status=%s): %v", j.TenantID, j.Status, err)
		}
	}
	msgByID := func(s tenantState, id int64) models.Message {
		for _, m := range s.msgs {
			if m.ID == id {
				return m
			}
		}
		t.Fatalf("message %d not found in tenant state", id)
		return models.Message{}
	}
	waStatus := func(m models.Message) string {
		s, _ := m.ChannelMetadata.V["whatsapp_status"].(string)
		return s
	}
	deliver(jobs.ProcessWhatsAppStatusJob{
		TenantID: koiosoft.ID, TenantUUID: koiosoft.UUID, InboxID: kInbox.ID, InboxUUID: kInbox.UUID,
		ExternalMessageID: sharedOutWamid, Status: "delivered",
	})
	kState, dState = load(koiosoft.ID), load(demo.ID)
	if m := msgByID(kState, kOut.ID); m.DeliveryStatus != models.MessageDeliveryStatusSent || waStatus(m) != "delivered" {
		t.Fatalf("koiosoft outbound after delivered: delivery=%q wa=%q, want sent/delivered", m.DeliveryStatus, waStatus(m))
	}
	if m := msgByID(dState, dOut.ID); m.DeliveryStatus != models.MessageDeliveryStatusPending {
		t.Fatalf("demo outbound changed by koiosoft callback: delivery=%q, want pending", m.DeliveryStatus)
	}
	deliver(jobs.ProcessWhatsAppStatusJob{
		TenantID: demo.ID, TenantUUID: demo.UUID, InboxID: dInbox.ID, InboxUUID: dInbox.UUID,
		ExternalMessageID: sharedOutWamid, Status: "read",
	})
	kState, dState = load(koiosoft.ID), load(demo.ID)
	if m := msgByID(dState, dOut.ID); m.DeliveryStatus != models.MessageDeliveryStatusSent || waStatus(m) != "read" {
		t.Fatalf("demo outbound after read: delivery=%q wa=%q, want sent/read", m.DeliveryStatus, waStatus(m))
	}
	if m := msgByID(kState, kOut.ID); waStatus(m) != "delivered" {
		t.Fatalf("koiosoft outbound changed by demo callback: wa=%q, want delivered", waStatus(m))
	}

	// ---- 6. Enforce composite tenant FK rejection on cross-tenant join keys, then read the lists under krm_app. ----
	// Composite tenant FKs (migration 000160) reject cross-tenant assigned_agent_id,
	// inbox_id, and sender_agent_id at the DB layer with SQLSTATE 23503.
	if err := db.Transaction(ctx, func(spCtx context.Context) error {
		_, err := db.Exec(spCtx, "UPDATE conversations SET assigned_agent_id = ? WHERE tenant_id = ? AND id = ?",
			demoAgent.ID, koiosoft.ID, kState.convs[0].ID)
		return err
	}); err == nil || !strings.Contains(err.Error(), "SQLSTATE 23503") || !strings.Contains(err.Error(), "conversations_tenant_assigned_agent_foreign") {
		t.Fatalf("expected SQLSTATE 23503 on conversations_tenant_assigned_agent_foreign, got: %v", err)
	}

	foreignConv := models.Conversation{
		TenantID:  koiosoft.ID,
		UUID:      str.UUID7(),
		InboxID:   dInbox.ID,
		ContactID: kState.contacts[0].ID,
		Status:    models.ConversationStatusOpen,
	}
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, koiosoft.ID, func(txCtx context.Context) error {
		return model.Create(txCtx, &foreignConv)
	}); err == nil || !strings.Contains(err.Error(), "SQLSTATE 23503") || !strings.Contains(err.Error(), "conversations_tenant_inbox_foreign") {
		t.Fatalf("expected SQLSTATE 23503 on conversations_tenant_inbox_foreign, got: %v", err)
	}

	poisonedSenderMsg := models.Message{
		TenantID:       koiosoft.ID,
		UUID:           str.UUID7(),
		ConversationID: kState.convs[0].ID,
		Direction:      models.MessageDirectionOutbound,
		SenderType:     models.MessageSenderTypeAgent,
		SenderAgentID:  &demoAgent.ID,
		Body:           "int008 poisoned sender",
		DeliveryStatus: models.MessageDeliveryStatusSent,
	}
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, koiosoft.ID, func(txCtx context.Context) error {
		return model.Create(txCtx, &poisonedSenderMsg)
	}); err == nil || !strings.Contains(err.Error(), "SQLSTATE 23503") || !strings.Contains(err.Error(), "messages_tenant_sender_agent_foreign") {
		t.Fatalf("expected SQLSTATE 23503 on messages_tenant_sender_agent_foreign, got: %v", err)
	}

	// Reload so the final krm_app counts reflect persisted rows only.
	kState, dState = load(koiosoft.ID), load(demo.ID)

	// Switch the shared test connection to the unprivileged runtime role.
	grantConversationRuntimePrivileges(t, ctx)
	if _, err := db.Exec(ctx, "GRANT SELECT ON attachments TO krm_app"); err != nil {
		t.Fatalf("grant attachments select: %v", err)
	}
	currentRole, err := db.SelectOne[string](ctx, "SELECT current_user")
	if err != nil {
		t.Fatalf("read current_user: %v", err)
	}
	if currentRole != "krm_app" {
		t.Fatalf("expected active role krm_app, got %q", currentRole)
	}
	bypassRLS, err := db.SelectOne[bool](ctx, "SELECT rolbypassrls FROM pg_roles WHERE rolname = 'krm_app'")
	if err != nil {
		t.Fatalf("read krm_app rolbypassrls: %v", err)
	}
	if bypassRLS {
		t.Fatalf("krm_app has rolbypassrls = true; isolation must hold with rolbypassrls = false")
	}

	authed := func(tenantID int64) *laraveltest.Client {
		return client.WithHeader("X-Inertia", "true").
			WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
			ActingAs(&adminUser).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenantID})
	}
	listUUIDs := func(body string) []string {
		t.Helper()
		var payload conversationsInertiaPayload
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			t.Fatalf("unmarshal inertia payload: %v", err)
		}
		page, ok := payload.Props["conversations"].(map[string]any)
		if !ok {
			t.Fatalf("expected conversations paginator, got %T", payload.Props["conversations"])
		}
		items, _ := page["data"].([]any)
		out := make([]string, 0, len(items))
		for _, it := range items {
			out = append(out, it.(map[string]any)["uuid"].(string))
		}
		return out
	}

	// KOIOSOFT list: only its own conversations, unassigned assigned_agent is null,
	// and no DEMO inbox/contact leakage.
	kRes := authed(koiosoft.ID).Get("/conversations").AssertOK().AssertJSONPath("component", "Conversations/Index")
	kUUIDs := listUUIDs(kRes.Body)
	if len(kUUIDs) != 1 || kUUIDs[0] != kState.convs[0].UUID {
		t.Fatalf("koiosoft list = %v, want only [%s]", kUUIDs, kState.convs[0].UUID)
	}
	if strings.Contains(kRes.Body, dInbox.Name) || strings.Contains(kRes.Body, foreignConv.UUID) {
		t.Fatalf("koiosoft list leaked DEMO inbox/foreign conversation: %s", kRes.Body)
	}
	var kPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(kRes.Body), &kPayload); err != nil {
		t.Fatalf("unmarshal koiosoft payload: %v", err)
	}
	kItem := kPayload.Props["conversations"].(map[string]any)["data"].([]any)[0].(map[string]any)
	if kItem["assigned_agent"] != nil {
		t.Fatalf("unassigned assigned_agent must be null, got %#v", kItem["assigned_agent"])
	}
	if kItem["inbox"].(map[string]any)["uuid"] != kInbox.UUID {
		t.Fatalf("koiosoft conversation inbox join leaked: %#v", kItem["inbox"])
	}

	// DEMO list: only its own conversation.
	dRes := authed(demo.ID).Get("/conversations").AssertOK()
	dUUIDs := listUUIDs(dRes.Body)
	if len(dUUIDs) != 1 || dUUIDs[0] != dState.convs[0].UUID {
		t.Fatalf("demo list = %v, want only [%s]", dUUIDs, dState.convs[0].UUID)
	}
	if strings.Contains(dRes.Body, kInbox.Name) {
		t.Fatalf("demo list leaked KOIOSOFT inbox: %s", dRes.Body)
	}

	// KOIOSOFT detail: attachment present and no DEMO agent/message leakage.
	kShow := authed(koiosoft.ID).Get("/conversations/" + kState.convs[0].UUID).AssertOK()
	var showPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(kShow.Body), &showPayload); err != nil {
		t.Fatalf("unmarshal show payload: %v", err)
	}
	selected, ok := showPayload.Props["selected_conversation"].(map[string]any)
	if !ok {
		t.Fatalf("expected selected_conversation object, got %T", showPayload.Props["selected_conversation"])
	}
	msgs, _ := selected["messages"].([]any)
	if len(msgs) != len(kState.msgs) {
		t.Fatalf("detail message count = %d, want %d", len(msgs), len(kState.msgs))
	}
	var sawAttachment bool
	for _, raw := range msgs {
		m := raw.(map[string]any)
		if atts, _ := m["attachments"].([]any); len(atts) > 0 {
			sawAttachment = true
			if atts[0].(map[string]any)["external_media_id"] != sharedMediaID {
				t.Fatalf("detail attachment external_media_id = %v, want %s", atts[0].(map[string]any)["external_media_id"], sharedMediaID)
			}
		}
	}
	if !sawAttachment {
		t.Fatalf("detail missing attachment")
	}

	// ---- 7. Direct tenant-scoped reads under krm_app (rolbypassrls=false). ----
	for _, tc := range []struct {
		tenant models.Tenant
		msgs   int
		atts   int
	}{
		{koiosoft, len(kState.msgs), 1},
		{demo, len(dState.msgs), 1},
	} {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tc.tenant.ID, func(txCtx context.Context) error {
			msgs, err := model.Query[models.Message]().Get(txCtx)
			if err != nil {
				return err
			}
			if len(msgs) != tc.msgs {
				t.Fatalf("krm_app tenant %d messages = %d, want %d", tc.tenant.ID, len(msgs), tc.msgs)
			}
			for _, m := range msgs {
				if m.TenantID != tc.tenant.ID {
					t.Fatalf("krm_app tenant %d sees cross-tenant message %d", tc.tenant.ID, m.ID)
				}
			}
			atts, err := model.Query[models.Attachment]().Get(txCtx)
			if err != nil {
				return err
			}
			if len(atts) != tc.atts {
				t.Fatalf("krm_app tenant %d attachments = %d, want %d", tc.tenant.ID, len(atts), tc.atts)
			}
			return nil
		}); err != nil {
			t.Fatalf("krm_app tenant %d read: %v", tc.tenant.ID, err)
		}
	}
}

// INT009: POST /conversations must derive interaction_type from the inbox
// channel (TASK008) — email -> email, livechat -> livechat, anything else ->
// direct_message — on BOTH the persisted row and the ConversationCreated
// event/broadcast, ignoring any client-supplied interaction_type. Once a
// conversation exists, POST /conversations/{uuid}/messages must refuse to
// create or enqueue anything through an inbox that was deactivated or
// soft-deleted after the conversation was created (TASK009): the tenant-scoped
// inbox lookup 404s, the transaction rolls back (no message row, no
// last_message_at bump, no MessageSent event), and no SendOutgoingMessageJob is
// dispatched because dispatch is AfterCommit-only. Foreign-tenant inbox and
// conversation UUIDs stay invisible to the active tenant.
func TestConversationChannelMappingAndInactiveDeletedInboxMessageRejection(t *testing.T) {
	t.Setenv("APP_ENV", "testing")

	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	// Fake the queue (INT005-INT008) so outbound POSTs persist + capture the job
	// without running it inline; "no job dispatched" is then directly assertable.
	// Capture events/broadcasts to prove the derived type reaches the public
	// payloads and that rejected attempts emit nothing.
	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	// ---- Seed tenant, agent user, three channel inboxes, and a contact. ----
	user := seedDashboardUser(t, client, "INT009 Agent", "int009-agent@example.test")
	tenant := seedDashboardTenant(t, ctx, "Tenant int009", "wh-int009", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "agent", "online", nil)
	otherTenant := seedDashboardTenant(t, ctx, "Tenant int009 other", "wh-int009-other", "#333333", "#444444", nil, true)

	var (
		emailInbox    models.Inbox
		livechatInbox models.Inbox
		waInbox       models.Inbox
		contact       models.Contact
	)
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		agent := models.Agent{
			TenantID:    tenant.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindHuman,
			UserID:      &user.ID,
			DisplayName: user.Name,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}
		mkInbox := func(name, channel string) (models.Inbox, error) {
			inb := models.Inbox{TenantID: tenant.ID, UUID: str.UUID7(), Name: name, Channel: channel}
			if _, err := inbox.Create(txCtx, &inb, inbox.Config{"token": "secret-int009-" + channel}); err != nil {
				return models.Inbox{}, err
			}
			return inb, nil
		}
		var err error
		if emailInbox, err = mkInbox("Email int009", models.InboxChannelEmail); err != nil {
			return err
		}
		if livechatInbox, err = mkInbox("Livechat int009", models.InboxChannelLivechat); err != nil {
			return err
		}
		if waInbox, err = mkInbox("WA int009", models.InboxChannelWhatsApp); err != nil {
			return err
		}
		phone := "15551230090"
		contact = models.Contact{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "INT009 Contact",
			Phone:    &phone,
		}
		return model.Create(txCtx, &contact)
	}); err != nil {
		t.Fatalf("seed int009 fixture: %v", err)
	}

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	loadConv := func(uuid string) models.Conversation {
		t.Helper()
		var conv models.Conversation
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
			var err error
			conv, err = model.Query[models.Conversation]().
				WhereEq("tenant_id", tenant.ID).
				WhereEq("uuid", uuid).
				First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("load conversation %s: %v", uuid, err)
		}
		return conv
	}
	loadMsgs := func() []models.Message {
		t.Helper()
		var msgs []models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
			var err error
			msgs, err = model.Query[models.Message]().WhereEq("tenant_id", tenant.ID).OrderBy("id").Get(txCtx)
			return err
		}); err != nil {
			t.Fatalf("load messages: %v", err)
		}
		return msgs
	}
	setInboxState := func(inb models.Inbox, active bool, deletedAt *time.Time) {
		t.Helper()
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
			_, err := db.Table("inboxes").
				WhereEq("tenant_id", tenant.ID).
				WhereEq("id", inb.ID).
				Update(txCtx, db.Values{"is_active": active, "deleted_at": deletedAt})
			return err
		}); err != nil {
			t.Fatalf("set inbox %d state (active=%v deleted=%v): %v", inb.ID, active, deletedAt, err)
		}
	}
	// createConv drives the real store endpoint. The client-supplied
	// interaction_type is deliberately wrong: TASK008 derives the type from the
	// inbox channel and must ignore request input.
	createConv := func(inb models.Inbox) string {
		t.Helper()
		res := authed.PostJSON("/conversations", map[string]any{
			"inbox_uuid":       inb.UUID,
			"contact_uuid":     contact.UUID,
			"interaction_type": models.ConversationInteractionTypePostComment,
		})
		res.AssertStatus(http.StatusSeeOther)
		loc := res.Header.Get("Location")
		uuid := loc[strings.LastIndex(loc, "/")+1:]
		if uuid == "" || uuid == loc {
			t.Fatalf("could not extract conversation UUID from Location %q", loc)
		}
		return uuid
	}

	// ---- 1. Channel -> interaction mapping on the row, event, and broadcast. ----
	convByChannel := map[string]string{}
	for _, tc := range []struct {
		inb  models.Inbox
		want string
	}{
		{emailInbox, models.ConversationInteractionTypeEmail},
		{livechatInbox, models.ConversationInteractionTypeLivechat},
		{waInbox, models.ConversationInteractionTypeDirectMessage},
	} {
		convUUID := createConv(tc.inb)
		convByChannel[tc.inb.Channel] = convUUID
		conv := loadConv(convUUID)
		if conv.InteractionType != tc.want {
			t.Fatalf("channel %s: persisted interaction_type = %q, want %q (request input must be ignored)",
				tc.inb.Channel, conv.InteractionType, tc.want)
		}
		if conv.TenantID != tenant.ID || conv.InboxID != tc.inb.ID || conv.Status != models.ConversationStatusOpen {
			t.Fatalf("channel %s: conversation not tenant-scoped/open: %+v", tc.inb.Channel, conv)
		}
		dispatched.AssertDispatched(func(ev conversation.ConversationCreated) bool {
			return ev.ConversationUUID == convUUID && ev.TenantUUID == tenant.UUID &&
				ev.InboxUUID == tc.inb.UUID && ev.Channel == tc.inb.Channel &&
				ev.InteractionType == tc.want
		})
		broadcasts.AssertBroadcasted(func(ev ws.ConversationCreated, b broadcasttest.Broadcast) bool {
			return ev.ConversationUUID == convUUID && ev.TenantUUID == tenant.UUID &&
				ev.InteractionType == tc.want &&
				b.Name == ws.EventConversationCreated && len(b.Channels) == 2 &&
				b.Channels[0] == broadcast.Private("tenant."+tenant.UUID+".inboxes") &&
				b.Channels[1] == broadcast.Private("tenant."+tenant.UUID+".conversation."+convUUID)
		})
	}
	dispatched.AssertDispatchedTimes[conversation.ConversationCreated](3)
	broadcasts.AssertBroadcastedTimes[ws.ConversationCreated](3)

	waConvUUID := convByChannel[models.InboxChannelWhatsApp]
	emailConvUUID := convByChannel[models.InboxChannelEmail]

	// ---- 2. Control: an active inbox admits outbound + internal note. ----
	outRes := authed.PostJSON("/conversations/"+waConvUUID+"/messages", map[string]any{
		"direction": models.MessageDirectionOutbound,
		"body":      "int009 control reply",
	})
	outRes.AssertStatus(http.StatusCreated)
	outRes.AssertJSONPath("delivery_status", models.MessageDeliveryStatusPending)
	controlMsgs := loadMsgs()
	if len(controlMsgs) != 1 {
		t.Fatalf("after control outbound: messages = %d, want 1", len(controlMsgs))
	}
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	queued.AssertPushed(func(job queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
		return job.Job.TenantID == tenant.ID && job.Job.TenantUUID == tenant.UUID &&
			job.Job.MessageID == controlMsgs[0].ID
	})
	dispatched.AssertDispatchedTimes[conversation.MessageSent](0) // outbound only enqueues; the job is not driven

	noteRes := authed.PostJSON("/conversations/"+waConvUUID+"/messages", map[string]any{
		"direction": models.MessageDirectionInternalNote,
		"body":      "int009 control note",
	})
	noteRes.AssertStatus(http.StatusCreated)
	noteRes.AssertJSONPath("delivery_status", models.MessageDeliveryStatusSent)
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1) // notes never enqueue a send job
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	if msgs := loadMsgs(); len(msgs) != 2 {
		t.Fatalf("after control note: messages = %d, want 2", len(msgs))
	}
	waLastMessageAt := loadConv(waConvUUID).LastMessageAt
	if waLastMessageAt == nil {
		t.Fatalf("control outbound did not set last_message_at")
	}

	// ---- 3. Deactivated inbox: message creation 404s and rolls back. ----
	setInboxState(waInbox, false, nil)
	for _, direction := range []string{models.MessageDirectionOutbound, models.MessageDirectionInternalNote} {
		authed.PostJSON("/conversations/"+waConvUUID+"/messages", map[string]any{
			"direction": direction,
			"body":      "int009 must not persist through inactive inbox",
		}).AssertStatus(http.StatusNotFound)
	}
	// The store boundary rejects new conversations through the inactive inbox too.
	authed.PostJSON("/conversations", map[string]any{
		"inbox_uuid":   waInbox.UUID,
		"contact_uuid": contact.UUID,
	}).AssertStatus(http.StatusUnprocessableEntity).AssertInvalid("inbox_uuid")
	if msgs := loadMsgs(); len(msgs) != 2 {
		t.Fatalf("inactive inbox committed %d messages, want still 2 (rollback)", len(msgs))
	}
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	dispatched.AssertDispatchedTimes[conversation.ConversationCreated](3)
	if got := loadConv(waConvUUID).LastMessageAt; got == nil || !got.Equal(*waLastMessageAt) {
		t.Fatalf("inactive inbox attempt touched last_message_at: %v, want %v", got, waLastMessageAt)
	}

	// ---- 4. Soft-deleted inbox: same rejection on a different conversation. ----
	setInboxState(waInbox, true, nil) // restore WhatsApp
	deletedAt := now
	setInboxState(emailInbox, true, &deletedAt)
	for _, direction := range []string{models.MessageDirectionOutbound, models.MessageDirectionInternalNote} {
		authed.PostJSON("/conversations/"+emailConvUUID+"/messages", map[string]any{
			"direction": direction,
			"body":      "int009 must not persist through deleted inbox",
		}).AssertStatus(http.StatusNotFound)
	}
	authed.PostJSON("/conversations", map[string]any{
		"inbox_uuid":   emailInbox.UUID,
		"contact_uuid": contact.UUID,
	}).AssertStatus(http.StatusUnprocessableEntity).AssertInvalid("inbox_uuid")
	if msgs := loadMsgs(); len(msgs) != 2 {
		t.Fatalf("deleted inbox committed %d messages, want still 2 (rollback)", len(msgs))
	}
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	dispatched.AssertDispatchedTimes[conversation.ConversationCreated](3)
	if got := loadConv(emailConvUUID).LastMessageAt; got != nil {
		t.Fatalf("deleted inbox attempt set last_message_at = %v, want nil", got)
	}

	// ---- 5. Recovery control: restoring the inbox re-admits messages. ----
	setInboxState(emailInbox, true, nil)
	restoreRes := authed.PostJSON("/conversations/"+emailConvUUID+"/messages", map[string]any{
		"direction": models.MessageDirectionInternalNote,
		"body":      "int009 note after restore",
	})
	restoreRes.AssertStatus(http.StatusCreated)
	if msgs := loadMsgs(); len(msgs) != 3 {
		t.Fatalf("after restore: messages = %d, want 3", len(msgs))
	}
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	dispatched.AssertDispatchedTimes[conversation.MessageSent](2)

	// ---- 6. Tenant scoping: foreign inbox/conversation UUIDs are invisible. ----
	var otherInbox models.Inbox
	var otherConv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, otherTenant.ID, func(txCtx context.Context) error {
		otherInbox = models.Inbox{
			TenantID: otherTenant.ID,
			UUID:     str.UUID7(),
			Name:     "WA int009 other",
			Channel:  models.InboxChannelWhatsApp,
		}
		if _, err := inbox.Create(txCtx, &otherInbox, inbox.Config{"token": "secret-int009-other"}); err != nil {
			return err
		}
		otherContact := models.Contact{TenantID: otherTenant.ID, UUID: str.UUID7(), Name: "INT009 Other Contact"}
		if err := model.Create(txCtx, &otherContact); err != nil {
			return err
		}
		otherConv = models.Conversation{
			TenantID:  otherTenant.ID,
			UUID:      str.UUID7(),
			InboxID:   otherInbox.ID,
			ContactID: otherContact.ID,
			Status:    models.ConversationStatusOpen,
		}
		return model.Create(txCtx, &otherConv)
	}); err != nil {
		t.Fatalf("seed other-tenant fixture: %v", err)
	}
	authed.PostJSON("/conversations", map[string]any{
		"inbox_uuid":   otherInbox.UUID,
		"contact_uuid": contact.UUID,
	}).AssertStatus(http.StatusUnprocessableEntity).AssertInvalid("inbox_uuid")
	authed.PostJSON("/conversations/"+otherConv.UUID+"/messages", map[string]any{
		"direction": models.MessageDirectionOutbound,
		"body":      "int009 cross-tenant attempt",
	}).AssertStatus(http.StatusNotFound)
	if msgs := loadMsgs(); len(msgs) != 3 {
		t.Fatalf("cross-tenant attempt changed message count to %d, want 3", len(msgs))
	}
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	dispatched.AssertDispatchedTimes[conversation.ConversationCreated](3)
}

// INT010: conversation list and message response contracts must never expose
// internal error text, stack traces, identifiers, or credentials through
// last_error, and pagination gap responses must contain an explicit null page.
//
// Message surfaces exercised through the real HTTP handlers:
//   - POST /conversations/{uuid}/messages (buildCreatedMessageProp): a freshly
//     created message serializes last_error = null, never a raw internal string.
//   - GET /conversations/{uuid} (loadSelectedConversation): a persisted raw
//     internal error carrying credentials, a stack trace, and internal numeric
//     IDs is replaced by the fixed client-safe wording; a whitespace-only raw
//     error becomes null; an untouched message stays null.
//
// Pagination surface: GET /conversations?page=N over 16 pages of conversations
// so the link window contains "..." gaps. Every link entry must carry an
// explicit "page" key (frontend contract: number | null, non-optional): null
// for gaps and disabled prev/next, numeric for real pages. List items must not
// carry last_error at all, and no raw internal string may appear in any body.
func TestConversationResponsesSanitizeLastErrorAndPaginationGapsExposeNullPage(t *testing.T) {
	t.Setenv("APP_ENV", "testing")

	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	// Fake the queue (INT005-INT009) so the outbound POST persists + captures
	// the job without running it inline; capture events/broadcasts so nothing
	// leaks into real channels.
	queued := queuetest.New(client)
	eventtest.New(client)
	broadcasttest.New(client)

	now := time.Date(2026, 12, 25, 13, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	// ---- Seed tenant, agent user, WhatsApp inbox (with a secret config token
	// that must never leak), and a contact. ----
	user := seedDashboardUser(t, client, "INT010 Agent", "int010-agent@example.test")
	tenant := seedDashboardTenant(t, ctx, "Tenant int010", "wh-int010", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "agent", "online", nil)

	const inboxToken = "secret-int010-whatsapp"
	// A raw internal error deliberately packed with credentials, a stack
	// trace, internal numeric identifiers, and the inbox config token.
	const rawInternalError = `pq: password authentication failed for user "krm_internal" password=sup3r-secret-int010 host=10.0.0.7
goroutine 42 [running]:
app/jobs.(*SendWorker).fail(0xc0001a2000)
	/app/jobs/send_worker.go:187 +0x1f4
message_id=98765 tenant_id=42 inbox_token=secret-int010-whatsapp`
	const safeDeliveryMsg = "Message delivery failed. Please try again."
	forbidden := []string{
		"sup3r-secret-int010",
		"krm_internal",
		"10.0.0.7",
		"goroutine",
		"send_worker.go",
		"message_id=98765",
		"0xc0001a2000",
		inboxToken,
	}
	assertNoInternalStrings := func(body, surface string) {
		t.Helper()
		for _, s := range forbidden {
			if strings.Contains(body, s) {
				t.Fatalf("%s response leaked internal string %q", surface, s)
			}
		}
	}

	var (
		waInbox models.Inbox
		contact models.Contact
	)
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		agent := models.Agent{
			TenantID:    tenant.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindHuman,
			UserID:      &user.ID,
			DisplayName: user.Name,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}
		waInbox = models.Inbox{TenantID: tenant.ID, UUID: str.UUID7(), Name: "WA int010", Channel: models.InboxChannelWhatsApp}
		if _, err := inbox.Create(txCtx, &waInbox, inbox.Config{"token": inboxToken}); err != nil {
			return err
		}
		phone := "15551230100"
		contact = models.Contact{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "INT010 Contact",
			Phone:    &phone,
		}
		return model.Create(txCtx, &contact)
	}); err != nil {
		t.Fatalf("seed int010 fixture: %v", err)
	}

	authed := client.WithoutRedirects().
		WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	// ---- 1. Created-message surface: last_error is explicit null. ----
	createRes := authed.PostJSON("/conversations", map[string]any{
		"inbox_uuid":   waInbox.UUID,
		"contact_uuid": contact.UUID,
	})
	createRes.AssertStatus(http.StatusSeeOther)
	loc := createRes.Header.Get("Location")
	convUUID := loc[strings.LastIndex(loc, "/")+1:]
	if convUUID == "" || convUUID == loc {
		t.Fatalf("could not extract conversation UUID from Location %q", loc)
	}

	outRes := authed.PostJSON("/conversations/"+convUUID+"/messages", map[string]any{
		"direction": models.MessageDirectionOutbound,
		"body":      "int010 outbound",
	})
	outRes.AssertStatus(http.StatusCreated)
	var created map[string]any
	if err := json.Unmarshal([]byte(outRes.Body), &created); err != nil {
		t.Fatalf("unmarshal created message response: %v", err)
	}
	if lastError, has := created["last_error"]; !has || lastError != nil {
		t.Fatalf("created message last_error = %#v (present=%v), want explicit null", lastError, has)
	}
	assertNoInternalStrings(outRes.Body, "created message")
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)

	for _, body := range []string{"int010 whitespace note", "int010 clean note"} {
		authed.PostJSON("/conversations/"+convUUID+"/messages", map[string]any{
			"direction": models.MessageDirectionInternalNote,
			"body":      body,
		}).AssertStatus(http.StatusCreated)
	}

	var msgs []models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		var err error
		msgs, err = model.Query[models.Message]().WhereEq("tenant_id", tenant.ID).OrderBy("id").Get(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load messages: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("messages = %d, want 3", len(msgs))
	}

	// Persist raw internal errors directly: msg[0] gets the packed internal
	// string, msg[1] a whitespace-only error, msg[2] stays untouched (NULL).
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		if _, err := db.Table("messages").
			WhereEq("tenant_id", tenant.ID).
			WhereEq("id", msgs[0].ID).
			Update(txCtx, db.Values{
				"last_error":      rawInternalError,
				"delivery_status": models.MessageDeliveryStatusFailed,
				"attempts":        3,
			}); err != nil {
			return err
		}
		_, err := db.Table("messages").
			WhereEq("tenant_id", tenant.ID).
			WhereEq("id", msgs[1].ID).
			Update(txCtx, db.Values{"last_error": " \t\n "})
		return err
	}); err != nil {
		t.Fatalf("persist raw last_error fixtures: %v", err)
	}

	// ---- 2. Conversation-detail surface: sanitized last_error only. ----
	detailRes := authed.Get("/conversations/" + convUUID).AssertOK()
	var detailPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(detailRes.Body), &detailPayload); err != nil {
		t.Fatalf("unmarshal detail payload: %v", err)
	}
	if detailPayload.Component != "Conversations/Index" {
		t.Fatalf("component = %q, want Conversations/Index", detailPayload.Component)
	}
	selected, ok := detailPayload.Props["selected_conversation"].(map[string]any)
	if !ok || selected["uuid"] != convUUID {
		t.Fatalf("selected_conversation missing or wrong: %#v", detailPayload.Props["selected_conversation"])
	}
	detailMsgs, ok := selected["messages"].([]any)
	if !ok || len(detailMsgs) != 3 {
		t.Fatalf("detail messages = %#v, want 3 entries", selected["messages"])
	}
	for i, entry := range detailMsgs {
		m, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("detail message %d not an object: %#v", i, entry)
		}
		if m["uuid"] != msgs[i].UUID {
			t.Fatalf("detail message %d uuid = %v, want %s", i, m["uuid"], msgs[i].UUID)
		}
		lastError, has := m["last_error"]
		if !has {
			t.Fatalf("detail message %d missing explicit last_error key", i)
		}
		switch i {
		case 0:
			if lastError != safeDeliveryMsg {
				t.Fatalf("detail message 0 last_error = %#v, want the fixed client-safe message %q", lastError, safeDeliveryMsg)
			}
			// Prove the sanitized row is the updated one, not a stale fixture.
			if m["delivery_status"] != models.MessageDeliveryStatusFailed || m["attempts"] != float64(3) {
				t.Fatalf("detail message 0 delivery_status/attempts = %v/%v, want failed/3", m["delivery_status"], m["attempts"])
			}
		default:
			if lastError != nil {
				t.Fatalf("detail message %d last_error = %#v, want null (whitespace-only/untouched raw error)", i, lastError)
			}
		}
	}
	if got := strings.Count(detailRes.Body, safeDeliveryMsg); got != 1 {
		t.Fatalf("safe delivery message appears %d times in detail body, want exactly 1", got)
	}
	assertNoInternalStrings(detailRes.Body, "conversation detail")

	// ---- 3. Pagination gaps: explicit null page on every non-numeric link. ----
	// 375 filler conversations + the one created above = 376 rows = 16 pages
	// at 25/page. With the default window (3 on each side): page 1 shows
	// {1..10, gap, 15, 16}; page 9 shows {1, 2, gap, 6..12, gap, 15, 16};
	// page 16 shows {1, 2, gap, 7..16} with a disabled next link.
	const (
		fillerCount = 375
		totalConvs  = fillerCount + 1
		totalPages  = 16
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		for i := 0; i < fillerCount; i++ {
			ts := now.Add(time.Duration(i) * time.Minute)
			c := models.Conversation{
				TenantID:      tenant.ID,
				UUID:          fmt.Sprintf("00000000-0000-4000-8000-%012d", 310000+i),
				InboxID:       waInbox.ID,
				ContactID:     contact.ID,
				Status:        models.ConversationStatusOpen,
				LastMessageAt: &ts,
			}
			if err := model.Create(txCtx, &c); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed paged conversations: %v", err)
	}

	assertPaginationLinks := func(body string, currentPage, wantGaps int) {
		t.Helper()
		var payload conversationsInertiaPayload
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			t.Fatalf("unmarshal page %d payload: %v", currentPage, err)
		}
		convs, ok := payload.Props["conversations"].(map[string]any)
		if !ok {
			t.Fatalf("page %d: conversations prop missing: %#v", currentPage, payload.Props)
		}
		if convs["total"] != float64(totalConvs) || convs["last_page"] != float64(totalPages) || convs["current_page"] != float64(currentPage) {
			t.Fatalf("page %d: unexpected totals: total=%v last_page=%v current_page=%v", currentPage, convs["total"], convs["last_page"], convs["current_page"])
		}
		links, ok := convs["links"].([]any)
		if !ok || len(links) == 0 {
			t.Fatalf("page %d: links missing: %#v", currentPage, convs["links"])
		}
		gaps := 0
		for idx, entry := range links {
			item, ok := entry.(map[string]any)
			if !ok {
				t.Fatalf("page %d link %d not an object: %#v", currentPage, idx, entry)
			}
			pageVal, hasPage := item["page"]
			if !hasPage {
				t.Fatalf("page %d link %d (%v) missing explicit page key; contract requires number | null", currentPage, idx, item["label"])
			}
			label, _ := item["label"].(string)
			switch {
			case label == "...":
				gaps++
				if item["url"] != nil || pageVal != nil {
					t.Fatalf("page %d gap link = %#v, want url=null and page=null", currentPage, item)
				}
				if item["active"] != false {
					t.Fatalf("page %d gap link active = %#v, want false", currentPage, item["active"])
				}
			case label == "&laquo; Previous":
				if currentPage == 1 {
					if item["url"] != nil || pageVal != nil {
						t.Fatalf("page 1 disabled previous link = %#v, want url=null and page=null", item)
					}
				} else if pageVal != float64(currentPage-1) || item["url"] == nil {
					t.Fatalf("page %d previous link = %#v, want page=%d with url", currentPage, item, currentPage-1)
				}
			case label == "Next &raquo;":
				if currentPage == totalPages {
					if item["url"] != nil || pageVal != nil {
						t.Fatalf("page %d disabled next link = %#v, want url=null and page=null", currentPage, item)
					}
				} else if pageVal != float64(currentPage+1) || item["url"] == nil {
					t.Fatalf("page %d next link = %#v, want page=%d with url", currentPage, item, currentPage+1)
				}
			default:
				n, err := strconv.Atoi(label)
				if err != nil {
					t.Fatalf("page %d link %d has non-numeric label %q", currentPage, idx, label)
				}
				if pageVal != float64(n) {
					t.Fatalf("page %d numeric link %q page = %#v, want %d", currentPage, label, pageVal, n)
				}
				if item["url"] == nil {
					t.Fatalf("page %d numeric link %q missing url", currentPage, label)
				}
				if item["active"] != (n == currentPage) {
					t.Fatalf("page %d link %q active = %#v, want %v", currentPage, label, item["active"], n == currentPage)
				}
			}
		}
		if gaps != wantGaps {
			t.Fatalf("page %d: gap links = %d, want %d", currentPage, gaps, wantGaps)
		}
		// List items never carry last_error, and no internal string may leak
		// anywhere into the list body.
		data, ok := convs["data"].([]any)
		if !ok {
			t.Fatalf("page %d: data missing: %#v", currentPage, convs["data"])
		}
		for _, entry := range data {
			item, ok := entry.(map[string]any)
			if !ok {
				t.Fatalf("page %d list item not an object: %#v", currentPage, entry)
			}
			if _, has := item["last_error"]; has {
				t.Fatalf("page %d list item %v exposes a last_error key", currentPage, item["uuid"])
			}
		}
		assertNoInternalStrings(body, fmt.Sprintf("conversation list page %d", currentPage))
	}

	page1 := authed.Get("/conversations?page=1").AssertOK()
	assertPaginationLinks(page1.Body, 1, 1)
	page9 := authed.Get("/conversations?page=9").AssertOK()
	assertPaginationLinks(page9.Body, 9, 2)
	page16 := authed.Get("/conversations?page=16").AssertOK()
	assertPaginationLinks(page16.Body, 16, 1)

	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
}
