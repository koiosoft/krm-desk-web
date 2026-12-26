package webhook

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/database/migrations"
	"app/database/schema"
	"app/jobs"
	"app/services"
)

// errDispatchPush is the sentinel a scripted queue driver returns when a push
// is configured to fail, so assertions can tie a 500 response to the injected
// dispatch failure rather than an unrelated server error.
var errDispatchPush = errors.New("unit webhook dispatch push failed")

// dispatchPushDriver is an offline queue.Driver fake: it records every Push
// instead of storing jobs anywhere, and can start failing from a configured
// 1-based push index (failFrom). failFrom == 0 never fails. It lets tests
// observe exactly how many dispatches were attempted and how many succeeded
// before a failure aborted the request.
type dispatchPushDriver struct {
	mu       sync.Mutex
	failFrom int
	attempts int
	stored   [][]byte
}

func (d *dispatchPushDriver) Push(_ context.Context, _ string, payload []byte, _ time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.attempts++
	if d.failFrom > 0 && d.attempts >= d.failFrom {
		return errDispatchPush
	}
	d.stored = append(d.stored, append([]byte(nil), payload...))
	return nil
}

func (d *dispatchPushDriver) Reserve(context.Context, []string) (queue.Reserved, error) {
	return nil, nil
}

func (d *dispatchPushDriver) Clear(context.Context, string) (int64, error) {
	return 0, nil
}

func (d *dispatchPushDriver) counts() (attempts, stored int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.attempts, len(d.stored)
}

// newWebhookDispatchUnitClient mirrors newWebhookUnitClient but routes every
// dispatch to a custom connection backed by driver, so push failures surface
// through queue.Dispatch instead of being recorded by a queuetest fake.
func newWebhookDispatchUnitClient(t *testing.T, appKey string, driver queue.Driver) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, laravel.Options{
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Prefix("/webhooks").JSON().Group(func(route *routing.Router) {
					route.Get("/{channel}/{tenant_uuid}/{inbox_uuid}", Verify)
					route.Post("/{channel}/{tenant_uuid}/{inbox_uuid}", Receive).
						Limits(web.Limits{Body: MaxBodyBytes, Fields: web.NoLimit})
				})
			},
		},
		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Jobs:       jobs.All,
		Services:   laravel.BuildServices(services.New),
		QueueConnections: map[string]queue.Connection{
			"unit-dispatch": {Driver: driver, Queue: "default"},
		},
	},
		laraveltest.Env(map[string]string{
			"APP_ENV":              "testing",
			"APP_DEBUG":            "true",
			"APP_KEY":              appKey,
			"BCRYPT_ROUNDS":        "4",
			"BROADCAST_CONNECTION": "discard",
			"CACHE_STORE":          "memory",
			"FEATURE_STORE":        "memory",
			"INERTIA_SSR":          "false",
			"MAIL_MAILER":          "log",
			"OTEL_SDK_DISABLED":    "true",
			"QUEUE_CONNECTION":     "unit-dispatch",
			"SEARCH_ENGINE":        "database",
			"SESSION_DRIVER":       "memory",
			"SMS_SENDER":           "log",
			"WORKFLOW_STORE":       "memory",
		}),
		laraveltest.RefreshDatabase,
	)
}

// threeJobWebhookPayload normalizes to exactly two ProcessIncomingMessageJob
// jobs (wamid.first, wamid.second) followed by one ProcessWhatsAppStatusJob
// (wamid.status) for the inbox seeded by seedUnitWebhookInbox, which configures
// PhoneNumberID 100200300400 and WABAID 900800700600. Receive dispatches all
// incoming jobs before any status job, so push #3 is the status job.
func threeJobWebhookPayload() []byte {
	return []byte(`{"object":"whatsapp_business_account","entry":[{"id":"900800700600","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400","display_phone_number":"15550001111"},"messages":[{"from":"15551234567","id":"wamid.first","timestamp":"1700000000","type":"text","text":{"body":"first"}},{"from":"15551234567","id":"wamid.second","timestamp":"1700000001","type":"text","text":{"body":"second"}}],"statuses":[{"id":"wamid.status","status":"delivered","timestamp":"1700000002","recipient_id":"15551234567"}]}}]}]}`)
}

// TestReceiveHandlerDispatchSuccessAndZeroEligibleJobs covers the happy paths
// with the standard queuetest fake: every eligible job is dispatched and the
// 202 response reports the real queued count, while a signed payload with no
// eligible jobs returns 200 with queued=0 and dispatches nothing.
func TestReceiveHandlerDispatchSuccessAndZeroEligibleJobs(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newWebhookUnitClient(t, appKey)
	ctx := client.Context()

	configured := seedUnitWebhookInbox(t, ctx, "unit-dispatch-ok", "vt-dispatch-ok", "unit-dispatch-secret", true)
	path := unitWebhookPath(configured.tenantUUID, configured.inboxUUID)
	queued := queuetest.New(client)

	body := threeJobWebhookPayload()
	client.WithHeader("X-Hub-Signature-256", signRawHub256(body, configured.appSecret)).
		PostBody(path, "application/json", body).
		AssertStatus(http.StatusAccepted).
		AssertJSONPath("status", "accepted").
		AssertJSONPath("queued", 3)
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](2)
	queued.AssertPushedTimes[jobs.ProcessWhatsAppStatusJob](1)

	// Signed but ineligible payload: no jobs normalize, so nothing dispatches
	// and the response is 200 with queued=0, not 202.
	noOpBody := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"900800700600","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"messages":[{"from":"15551234567","id":"wamid.reaction","type":"reaction"}],"statuses":[{"id":"wamid.deleted","status":"deleted"}]}}]}]}`)
	client.WithHeader("X-Hub-Signature-256", signRawHub256(noOpBody, configured.appSecret)).
		PostBody(path, "application/json", noOpBody).
		AssertOK().
		AssertJSONPath("status", "ok").
		AssertJSONPath("queued", 0)
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](2)
	queued.AssertPushedTimes[jobs.ProcessWhatsAppStatusJob](1)
}

// TestReceiveHandlerDispatchFailuresReturn500 drives Receive against a queue
// driver fake that fails from a chosen push index. Any dispatch failure must
// surface as HTTP 500 (never a 202 with a partial queued count), and the driver
// observations prove queuedCount only ever counts successful pushes: dispatch
// stops at the first failure, leaving earlier successful pushes in place.
func TestReceiveHandlerDispatchFailuresReturn500(t *testing.T) {
	cases := []struct {
		name         string
		failFrom     int // 1-based push index that fails; 0 never fails
		wantStatus   int
		wantQueued   int // expected "queued" JSON value on success responses
		wantAttempts int // Push calls the handler must have made
		wantStored   int // pushes that succeeded before any failure
	}{
		{
			name:         "all_dispatches_succeed",
			failFrom:     0,
			wantStatus:   http.StatusAccepted,
			wantQueued:   3,
			wantAttempts: 3,
			wantStored:   3,
		},
		{
			name:         "first_dispatch_fails",
			failFrom:     1,
			wantStatus:   http.StatusInternalServerError,
			wantAttempts: 1,
			wantStored:   0,
		},
		{
			name:         "partial_dispatch_then_failure",
			failFrom:     2,
			wantStatus:   http.StatusInternalServerError,
			wantAttempts: 2,
			wantStored:   1,
		},
		{
			name:         "status_dispatch_fails_after_incoming_succeed",
			failFrom:     3,
			wantStatus:   http.StatusInternalServerError,
			wantAttempts: 3,
			wantStored:   2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			appKey := crypt.GenerateKey(crypt.AES256CBC)
			driver := &dispatchPushDriver{failFrom: tc.failFrom}
			client := newWebhookDispatchUnitClient(t, appKey, driver)
			ctx := client.Context()

			configured := seedUnitWebhookInbox(t, ctx, "unit-dispatch-"+tc.name, "vt-"+tc.name, "secret-"+tc.name, true)
			path := unitWebhookPath(configured.tenantUUID, configured.inboxUUID)

			body := threeJobWebhookPayload()
			res := client.WithHeader("X-Hub-Signature-256", signRawHub256(body, configured.appSecret)).
				PostBody(path, "application/json", body).
				AssertStatus(tc.wantStatus)

			if tc.wantStatus == http.StatusAccepted {
				res.AssertJSONPath("status", "accepted").
					AssertJSONPath("queued", tc.wantQueued)
			} else {
				// Debug mode renders the underlying error message; the 500 must
				// be the injected dispatch failure, not an unrelated fault.
				if !strings.Contains(res.Body, errDispatchPush.Error()) {
					t.Fatalf("500 body = %q, want it to contain dispatch error %q", res.Body, errDispatchPush.Error())
				}
			}

			attempts, stored := driver.counts()
			if attempts != tc.wantAttempts || stored != tc.wantStored {
				t.Fatalf("driver push attempts/stored = %d/%d, want %d/%d", attempts, stored, tc.wantAttempts, tc.wantStored)
			}
		})
	}

	// Zero eligible jobs must not touch the queue at all, even when the queue
	// is armed to fail on its very first push.
	t.Run("zero_eligible_jobs_never_dispatch", func(t *testing.T) {
		appKey := crypt.GenerateKey(crypt.AES256CBC)
		driver := &dispatchPushDriver{failFrom: 1}
		client := newWebhookDispatchUnitClient(t, appKey, driver)
		ctx := client.Context()

		configured := seedUnitWebhookInbox(t, ctx, "unit-dispatch-noop", "vt-noop", "secret-noop", true)
		path := unitWebhookPath(configured.tenantUUID, configured.inboxUUID)

		noOpBody := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"900800700600","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"messages":[{"from":"15551234567","id":"wamid.reaction","type":"reaction"}],"statuses":[{"id":"wamid.deleted","status":"deleted"}]}}]}]}`)
		client.WithHeader("X-Hub-Signature-256", signRawHub256(noOpBody, configured.appSecret)).
			PostBody(path, "application/json", noOpBody).
			AssertOK().
			AssertJSONPath("status", "ok").
			AssertJSONPath("queued", 0)

		if attempts, stored := driver.counts(); attempts != 0 || stored != 0 {
			t.Fatalf("driver push attempts/stored = %d/%d, want 0/0", attempts, stored)
		}
	})
}
