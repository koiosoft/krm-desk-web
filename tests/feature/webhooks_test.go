package feature_test

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"go.laravel.com/crypt"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"

	"app/models"
	"app/tests"
)

// INT001: webhook requests (GET verification and signed POST delivery) must not
// write session state into Redis when SESSION_DRIVER=redis. Sessions and the
// queue are pointed at isolated Redis DBs with a test-unique cache prefix and
// queue namespace; cleanup deletes only this test's keys and never FlushDBs.
const (
	webhookSessionTestRedisDB      = "12"
	webhookSessionTestCacheRedisDB = "13"
)

func TestWebhookRequestsCreateNoRedisSessions(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	nameSlug := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	cachePrefix := "int001_whsess_" + nameSlug + "_"
	queueNS := "int001_whq_" + nameSlug
	queueKey := "queues:{" + queueNS + "}"

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379"
	}

	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY":                appKey,
		"SESSION_DRIVER":         "redis",
		"SESSION_CONNECTION":     "",
		"REDIS_URL":              redisURL,
		"REDIS_DB":               webhookSessionTestRedisDB,
		"REDIS_CACHE_DB":         webhookSessionTestCacheRedisDB,
		"CACHE_PREFIX":           cachePrefix,
		"QUEUE_CONNECTION":       "redis",
		"REDIS_QUEUE_CONNECTION": "default",
		"REDIS_QUEUE":            queueNS,
	}))
	ctx := client.Context()

	rdb := redis.Connection(ctx, "default")
	if err := rdb.Ping(t.Context()).Err(); err != nil {
		t.Skipf("redis unavailable at %s: %v", redisURL, err)
	}

	// Snapshot the namespaced session keys (and the session index sets) that
	// exist before any webhook request runs.
	snapshotKeys := func(pattern string) map[string]bool {
		set := map[string]bool{}
		for _, key := range rdb.Keys(t.Context(), pattern).Val() {
			set[key] = true
		}
		return set
	}
	sessionKeysBefore := snapshotKeys(cachePrefix + "*")
	indexKeysBefore := snapshotKeys("user_sessions:*")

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
		for key := range snapshotKeysWith(cctx, rdb, "user_sessions:*") {
			if !indexKeysBefore[key] {
				rdb.Del(cctx, key)
			}
		}
	})

	fix := seedWebhookWhatsAppInbox(t, ctx, "wh-int001-sess", true, true, "vt-int001", "int001-app-secret")
	path := webhookURL(models.InboxChannelWhatsApp, fix.tenant.UUID, fix.inbox.UUID)

	// Valid GET verification: 200 with the exact hub.challenge echoed back.
	res := client.Get(path+"?hub.mode=subscribe&hub.verify_token=vt-int001&hub.challenge=int001-challenge").
		AssertOK().
		AssertHeader("Content-Type", "text/plain; charset=utf-8")
	if res.Body != "int001-challenge" {
		t.Fatalf("GET challenge body = %q, want %q", res.Body, "int001-challenge")
	}

	// Valid signed POST: 202 with one job dispatched to the isolated Redis queue.
	supported := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"900800700600","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"contacts":[{"profile":{"name":"INT001 Sender"},"wa_id":"15551230001"}],"messages":[{"from":"15551230001","id":"wamid.int001-1","timestamp":"1700000000","type":"text","text":{"body":"session check"}}]}}]}]}`)
	client.WithHeader("X-Hub-Signature-256", signHub256(supported, fix.appSecret)).
		PostBody(path, "application/json", supported).
		AssertStatus(http.StatusAccepted).
		AssertJSONPath("queued", 1)
	if n := rdb.LLen(t.Context(), queueKey).Val(); n != 1 {
		t.Fatalf("isolated Redis queue %s length = %d, want 1 (dispatch must reach Redis)", queueKey, n)
	}

	// Signed POST whose change does not match the inbox identity: discarded
	// before dispatch, so 200 with queued=0 and nothing new in the queue.
	mismatched := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"900800700600","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"999999999"},"messages":[{"from":"15551230002","id":"wamid.int001-2","timestamp":"1700000001","type":"text","text":{"body":"wrong inbox"}}]}}]}]}`)
	client.WithHeader("X-Hub-Signature-256", signHub256(mismatched, fix.appSecret)).
		PostBody(path, "application/json", mismatched).
		AssertOK().
		AssertJSONPath("queued", 0)

	// Validly signed empty payload: 200 with queued=0.
	empty := []byte("")
	client.WithHeader("X-Hub-Signature-256", signHub256(empty, fix.appSecret)).
		PostBody(path, "application/json", empty).
		AssertOK().
		AssertJSONPath("queued", 0)
	if n := rdb.LLen(t.Context(), queueKey).Val(); n != 1 {
		t.Fatalf("isolated Redis queue %s length = %d after zero-queued POSTs, want 1", queueKey, n)
	}

	// The core INT001 assertion: zero new Redis session keys after exercising
	// the webhook endpoint.
	for key := range snapshotKeys(cachePrefix + "*") {
		if !sessionKeysBefore[key] {
			t.Errorf("webhook requests created Redis session key %q; webhook endpoint must not write session state", key)
		}
	}
	for key := range snapshotKeys("user_sessions:*") {
		if !indexKeysBefore[key] {
			t.Errorf("webhook requests created Redis session index key %q; webhook endpoint must not write session state", key)
		}
	}
}

func snapshotKeysWith(ctx context.Context, rdb redis.Client, pattern string) map[string]bool {
	set := map[string]bool{}
	for _, key := range rdb.Keys(ctx, pattern).Val() {
		set[key] = true
	}
	return set
}

// INT002: correctly signed payloads that mix inboxes (phone_number_id) and
// accounts (entry WABA id) must queue ONLY the items matching the resolved
// inbox identity, and a dispatch failure must surface as HTTP 500 — never a
// 202 that silently swallowed the error. Sessions/queue use isolated Redis DBs
// with test-unique namespaces; cleanup deletes only this test's keys.
func TestWebhookMixedInboxAndAccountPayloadsQueueOnlyMatchingItems(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	nameSlug := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	cachePrefix := "int002_whfilter_" + nameSlug + "_"
	queueNS := "int002_whq_" + nameSlug
	queueKey := "queues:{" + queueNS + "}"

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379"
	}

	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY":                appKey,
		"SESSION_DRIVER":         "redis",
		"SESSION_CONNECTION":     "",
		"REDIS_URL":              redisURL,
		"REDIS_DB":               webhookSessionTestRedisDB,
		"REDIS_CACHE_DB":         webhookSessionTestCacheRedisDB,
		"CACHE_PREFIX":           cachePrefix,
		"QUEUE_CONNECTION":       "redis",
		"REDIS_QUEUE_CONNECTION": "default",
		"REDIS_QUEUE":            queueNS,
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

	// Configured identity: WABAID 900800700600, PhoneNumberID 100200300400.
	fix := seedWebhookWhatsAppInbox(t, ctx, "wh-int002-filter", true, true, "vt-int002-filter", "int002-filter-secret")
	path := webhookURL(models.InboxChannelWhatsApp, fix.tenant.UUID, fix.inbox.UUID)

	// Mixed payload:
	//   entry 1 (matching WABA): one matching change (1 message + 1 status)
	//     and one change for a different phone_number_id (must be discarded);
	//   entry 2 (different numeric WABA = different account): discarded even
	//     though its change carries the matching phone_number_id;
	//   entry 3 (non-numeric legacy entry id): passes the entry guard, but its
	//     change targets a different phone_number_id and must be discarded;
	//   entry 4 (legacy placeholder "waba-1"): passes the entry guard and its
	//     matching change must still queue (legacy IDs must not break).
	mixed := []byte(`{"object":"whatsapp_business_account","entry":[` +
		`{"id":"900800700600","changes":[` +
		`{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"contacts":[{"profile":{"name":"INT002 Match"},"wa_id":"15551230010"}],"messages":[{"from":"15551230010","id":"wamid.int002-match-1","timestamp":"1700000000","type":"text","text":{"body":"matching inbox"}}],"statuses":[{"id":"wamid.int002-out-1","status":"delivered","timestamp":"1700000001","recipient_id":"15551230010"}]}},` +
		`{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"999888777666"},"messages":[{"from":"15551230011","id":"wamid.int002-wrongphone","timestamp":"1700000002","type":"text","text":{"body":"other inbox"}}],"statuses":[{"id":"wamid.int002-wrongstatus","status":"delivered","timestamp":"1700000003","recipient_id":"15551230011"}]}}` +
		`]},` +
		`{"id":"911111111111","changes":[` +
		`{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"messages":[{"from":"15551230012","id":"wamid.int002-wrongaccount","timestamp":"1700000004","type":"text","text":{"body":"other account"}}]}}` +
		`]},` +
		`{"id":"waba-legacy","changes":[` +
		`{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"999888777666"},"messages":[{"from":"15551230013","id":"wamid.int002-wronglegacy","timestamp":"1700000005","type":"text","text":{"body":"legacy entry, wrong phone"}}]}}` +
		`]},` +
		`{"id":"waba-1","changes":[` +
		`{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"messages":[{"from":"15551230014","id":"wamid.int002-legacy-1","timestamp":"1700000006","type":"text","text":{"body":"legacy placeholder still queues"}}]}}` +
		`]}` +
		`]}`)
	client.WithHeader("X-Hub-Signature-256", signHub256(mixed, fix.appSecret)).
		PostBody(path, "application/json", mixed).
		AssertStatus(http.StatusAccepted).
		AssertJSONPath("status", "accepted").
		AssertJSONPath("queued", 3)
	if n := rdb.LLen(t.Context(), queueKey).Val(); n != 3 {
		t.Fatalf("isolated Redis queue %s length = %d, want 3 (only matching items may be dispatched)", queueKey, n)
	}

	// Fully mismatched payload (wrong account + wrong phone number): valid
	// signature alone must not queue anything — 200 with queued=0.
	mismatched := []byte(`{"object":"whatsapp_business_account","entry":[` +
		`{"id":"911111111111","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"messages":[{"from":"15551230015","id":"wamid.int002-nope-1","timestamp":"1700000007","type":"text","text":{"body":"wrong account"}}]}}]},` +
		`{"id":"900800700600","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"999888777666"},"messages":[{"from":"15551230016","id":"wamid.int002-nope-2","timestamp":"1700000008","type":"text","text":{"body":"wrong phone"}}]}}]}` +
		`]}`)
	client.WithHeader("X-Hub-Signature-256", signHub256(mismatched, fix.appSecret)).
		PostBody(path, "application/json", mismatched).
		AssertOK().
		AssertJSONPath("status", "ok").
		AssertJSONPath("queued", 0)
	if n := rdb.LLen(t.Context(), queueKey).Val(); n != 3 {
		t.Fatalf("isolated Redis queue %s length = %d after mismatched POST, want 3", queueKey, n)
	}

	// Inspect the actual queued payloads: exactly the 3 matching items, all
	// bound to the resolved inbox/tenant, none of the discarded identifiers.
	payloads := rdb.HGetAll(t.Context(), queueKey+":payloads").Val()
	if len(payloads) != 3 {
		t.Fatalf("queue payload count = %d, want 3", len(payloads))
	}
	discarded := []string{
		"wamid.int002-wrongphone",
		"wamid.int002-wrongstatus",
		"wamid.int002-wrongaccount",
		"wamid.int002-wronglegacy",
		"wamid.int002-nope-1",
		"wamid.int002-nope-2",
	}
	matching := map[string]bool{
		"wamid.int002-match-1":  false,
		"wamid.int002-out-1":    false,
		"wamid.int002-legacy-1": false,
	}
	for id, payload := range payloads {
		if !strings.Contains(payload, fix.inbox.UUID) || !strings.Contains(payload, fix.tenant.UUID) {
			t.Errorf("queued job %s is not bound to the resolved inbox/tenant identity: %s", id, payload)
		}
		for _, bad := range discarded {
			if strings.Contains(payload, bad) {
				t.Errorf("queued job %s contains discarded item %q; mismatched inbox/account items must never reach the queue", id, bad)
			}
		}
		for want := range matching {
			if strings.Contains(payload, want) {
				matching[want] = true
			}
		}
	}
	for want, seen := range matching {
		if !seen {
			t.Errorf("matching item %q was not queued", want)
		}
	}
}

// INT002 (dispatch failure): when the Redis queue is unreachable, dispatch
// errors must propagate to the HTTP response as 500 — the old AfterCommit
// callback swallowed them and wrongly returned 202. Uses an in-process
// miniredis so the failure is deterministic and leaves no residue.
func TestWebhookDispatchFailureReturnsHTTP500(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	nameSlug := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	queueNS := "int002_whfail_" + nameSlug
	queueKey := "queues:{" + queueNS + "}"

	mr := miniredis.RunT(t)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY":                appKey,
		"REDIS_URL":              "redis://" + mr.Addr(),
		"REDIS_DB":               webhookSessionTestRedisDB,
		"QUEUE_CONNECTION":       "redis",
		"REDIS_QUEUE_CONNECTION": "default",
		"REDIS_QUEUE":            queueNS,
	}))
	ctx := client.Context()

	fix := seedWebhookWhatsAppInbox(t, ctx, "wh-int002-fail", true, true, "vt-int002-fail", "int002-fail-secret")
	path := webhookURL(models.InboxChannelWhatsApp, fix.tenant.UUID, fix.inbox.UUID)

	body := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"900800700600","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"contacts":[{"profile":{"name":"INT002 Fail"},"wa_id":"15551230020"}],"messages":[{"from":"15551230020","id":"wamid.int002-fail-1","timestamp":"1700000000","type":"text","text":{"body":"dispatch failure check"}}]}}]}]}`)
	sig := signHub256(body, fix.appSecret)

	// Sanity: while Redis is up the same request dispatches successfully, so
	// the 500 below is attributable to the dispatch failure, not wiring.
	client.WithHeader("X-Hub-Signature-256", sig).
		PostBody(path, "application/json", body).
		AssertStatus(http.StatusAccepted).
		AssertJSONPath("queued", 1)
	rdb := redis.Connection(ctx, "default")
	if n := rdb.LLen(t.Context(), queueKey).Val(); n != 1 {
		t.Fatalf("isolated Redis queue %s length = %d, want 1 before inducing failure", queueKey, n)
	}

	// Kill the queue backend: dispatch must fail and the handler must return
	// 500, never 202 with a swallowed error.
	mr.Close()
	client.WithHeader("X-Hub-Signature-256", sig).
		PostBody(path, "application/json", body).
		AssertStatus(http.StatusInternalServerError)
}
