package feature_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
)

type tenantTxProbe struct {
	TenantSetting string   `json:"tenant_setting"`
	UserSetting   string   `json:"user_setting"`
	ContactNames  []string `json:"contact_names"`
}

func newTenantContextTxTestClient(t *testing.T, handlerCalled *bool) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		origWeb := options.Routes.Web
		options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
			if origWeb != nil {
				origWeb(route, cfg)
			}

			guarded := route.Middleware(middleware.TenantContextTx{})

			guarded.Get("/test-tenant-tx/probe", func(r *web.Request) *web.Response {
				if handlerCalled != nil {
					*handlerCalled = true
				}

				tenantSetting, err := db.SelectOne[string](r, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
				if err != nil {
					return web.Fail(err)
				}
				userSetting, err := db.SelectOne[string](r, "SELECT COALESCE(current_setting('app.current_user_id', true), '')")
				if err != nil {
					return web.Fail(err)
				}

				contacts, err := model.Query[models.Contact]().OrderBy("id").Get(r)
				if err != nil {
					return web.Fail(err)
				}

				names := make([]string, 0, len(contacts))
				for _, contact := range contacts {
					names = append(names, contact.Name)
				}

				return web.JSON(tenantTxProbe{
					TenantSetting: tenantSetting,
					UserSetting:   userSetting,
					ContactNames:  names,
				})
			})

			guarded.Post("/test-tenant-tx/fail", func(r *web.Request) *web.Response {
				tenantID, _ := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
				contact := models.Contact{
					TenantID: tenantID,
					UUID:     str.UUID7(),
					Name:     "Rolled Back Contact",
				}
				if err := model.Create(r, &contact); err != nil {
					t.Fatalf("unexpected insert error before simulated failure: %v", err)
				}

				return web.Fail(errors.New("simulated handler failure"))
			})
		}
	}))
}

func TestTenantContextTxSkipsUnauthenticatedRequests(t *testing.T) {
	called := false
	client := newTenantContextTxTestClient(t, &called)
	_ = seedTenantContextFixture(t, client.Context())

	res := client.Get("/test-tenant-tx/probe").AssertOK()
	if !called {
		t.Fatal("expected downstream handler to run for unauthenticated request")
	}

	var got tenantTxProbe
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
		t.Fatalf("unmarshal probe JSON: %v", err)
	}
	if got.TenantSetting != "" || got.UserSetting != "" {
		t.Fatalf("expected empty RLS settings for guest, got tenant=%q user=%q", got.TenantSetting, got.UserSetting)
	}
	if len(got.ContactNames) != 0 {
		t.Fatalf("expected 0 contacts for guest without RLS tenant context, got %v", got.ContactNames)
	}
}

func TestTenantContextTxRedirectsToLoginWhenActiveTenantMissingOrInvalid(t *testing.T) {
	cases := []struct {
		name    string
		session map[string]any
	}{
		{
			name:    "missing active_tenant_id",
			session: map[string]any{},
		},
		{
			name:    "zero active_tenant_id",
			session: map[string]any{middleware.ActiveTenantSessionKey: int64(0)},
		},
		{
			name:    "negative active_tenant_id",
			session: map[string]any{middleware.ActiveTenantSessionKey: int64(-3)},
		},
		{
			name:    "non-numeric active_tenant_id",
			session: map[string]any{middleware.ActiveTenantSessionKey: "not-a-tenant-id"},
		},
		{
			name:    "fractional active_tenant_id",
			session: map[string]any{middleware.ActiveTenantSessionKey: 1.5},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			client := newTenantContextTxTestClient(t, &called)
			fix := seedTenantContextFixture(t, client.Context())
			user := models.User{ID: fix.userAID, Name: "User A", Email: "user-a@example.test"}

			client.WithoutRedirects().
				ActingAs(&user).
				WithSession(tc.session).
				Get("/test-tenant-tx/probe").
				AssertRedirect("/login")

			if called {
				t.Fatal("expected middleware to abort before calling downstream handler")
			}

			tenantSetting, err := db.SelectOne[string](client.Context(), "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
			if err != nil {
				t.Fatalf("read app.current_tenant_id: %v", err)
			}
			if tenantSetting != "" {
				t.Fatalf("expected no tenant transaction opened, got app.current_tenant_id=%q", tenantSetting)
			}
		})
	}
}

func TestTenantContextTxOpensTenantScopedTransactionForAuthenticatedUser(t *testing.T) {
	called := false
	client := newTenantContextTxTestClient(t, &called)
	fix := seedTenantContextFixture(t, client.Context())
	userB := models.User{ID: fix.userBID, Name: "User B", Email: "user-b@example.test"}

	res := client.ActingAs(&userB).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenantBID}).
		Get("/test-tenant-tx/probe").
		AssertOK()

	if !called {
		t.Fatal("expected downstream handler to run")
	}

	var got tenantTxProbe
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
		t.Fatalf("unmarshal probe JSON: %v", err)
	}
	if got.TenantSetting != strconv.FormatInt(fix.tenantBID, 10) {
		t.Fatalf("expected app.current_tenant_id=%d, got %q", fix.tenantBID, got.TenantSetting)
	}
	if got.UserSetting != strconv.FormatInt(fix.userBID, 10) {
		t.Fatalf("expected app.current_user_id=%d, got %q", fix.userBID, got.UserSetting)
	}
	if len(got.ContactNames) != 1 || got.ContactNames[0] != "Contact B" {
		t.Fatalf("expected only Contact B via RLS, got %v", got.ContactNames)
	}
}

func TestTenantContextTxRollsBackOnDownstreamServerError(t *testing.T) {
	client := newTenantContextTxTestClient(t, nil)
	if _, err := db.Exec(client.Context(), "GRANT USAGE, SELECT ON SEQUENCE contacts_id_seq TO krm_app"); err != nil {
		t.Fatalf("grant sequence privileges to krm_app: %v", err)
	}
	fix := seedTenantContextFixture(t, client.Context())
	userA := models.User{ID: fix.userAID, Name: "User A", Email: "user-a@example.test"}

	client.ActingAs(&userA).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenantAID}).
		Post("/test-tenant-tx/fail", nil).
		AssertStatus(http.StatusInternalServerError)

	// Verify inside a fresh tenant transaction that the failed handler's write rolled back.
	var contacts []models.Contact
	err := services.TenantContext{}.WithTenantTx(client.Context(), fix.tenantAID, fix.userAID, func(txCtx context.Context) error {
		var qErr error
		contacts, qErr = model.Query[models.Contact]().Get(txCtx)
		return qErr
	})
	if err != nil {
		t.Fatalf("query contacts after rollback: %v", err)
	}
	if len(contacts) != 1 || contacts[0].Name != "Contact A" {
		t.Fatalf("expected only Contact A after rollback, got %+v", contacts)
	}
}

func TestTenantContextTxRedirectsWithoutSessionWhenAuthenticated(t *testing.T) {
	req := web.NewRequest(httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	user := models.User{ID: 42, Name: "Agent", Email: "agent@example.test"}
	req = req.WithContext(auth.WithUser(req.Context(), &user))

	called := false
	res := (middleware.TenantContextTx{}).Handle(req, func(*web.Request) *web.Response {
		called = true
		return web.Text("ok")
	})

	if called {
		t.Fatal("expected middleware not to invoke next when session is missing")
	}
	if res.Status != http.StatusFound || res.Header.Get("Location") != "/login" {
		t.Fatalf("expected 302 redirect to /login, got status=%d location=%q", res.Status, res.Header.Get("Location"))
	}
}

func TestTenantContextTxAfterCommitRunsOnlyWhenRequestCommits(t *testing.T) {
	var events []string
	var callbackInTx bool

	client := tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		origWeb := options.Routes.Web
		options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
			if origWeb != nil {
				origWeb(route, cfg)
			}

			guarded := route.Middleware(middleware.TenantContextTx{})
			guarded.Post("/test-tenant-tx/after-commit-ok", func(r *web.Request) *web.Response {
				if err := services.AfterCommit(r, func(commitCtx context.Context) error {
					callbackInTx = db.InTransaction(commitCtx)
					events = append(events, "after-commit-ok")
					return nil
				}); err != nil {
					return web.Fail(err)
				}

				events = append(events, "handler-ok")
				return web.Text("ok")
			})

			guarded.Post("/test-tenant-tx/after-commit-fail", func(r *web.Request) *web.Response {
				if err := services.AfterCommit(r, func(context.Context) error {
					events = append(events, "after-commit-fail")
					return nil
				}); err != nil {
					return web.Fail(err)
				}

				events = append(events, "handler-fail")
				return web.Fail(errors.New("handler error"))
			})
		}
	}))

	fix := seedTenantContextFixture(t, client.Context())
	userA := models.User{ID: fix.userAID, Name: "User A", Email: "user-a@example.test"}

	client.ActingAs(&userA).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenantAID}).
		Post("/test-tenant-tx/after-commit-ok", nil).
		AssertOK()

	if callbackInTx {
		t.Fatal("expected handler AfterCommit callback context to run outside transaction")
	}
	if len(events) != 2 || events[0] != "handler-ok" || events[1] != "after-commit-ok" {
		t.Fatalf("expected [handler-ok after-commit-ok], got %v", events)
	}

	events = nil
	client.ActingAs(&userA).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenantAID}).
		Post("/test-tenant-tx/after-commit-fail", nil).
		AssertStatus(http.StatusInternalServerError)

	if len(events) != 1 || events[0] != "handler-fail" {
		t.Fatalf("expected only [handler-fail] after rollback, got %v", events)
	}
}
