package feature_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/database/seeders"
	"app/models"
	"app/tests"
)

const (
	testAIAppKey1 = "base64:J63qRTDLub5NuZvP+kb8YIorGS6qFYHKVo6u7179stY="
	testAIAppKey2 = "base64:2nLsGFGzyoae2ax3EF2Lyq/hH6QghBGLIq5uL+Gp8/w="
)

func TestSeedKoiosoftAIAbortsOnInvalidEnvWithoutMutatingDatabase(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{
			name: "missing provider name",
			env: map[string]string{
				"AI_PROVIDER_NAME":       "",
				"AI_PROVIDER_BASE_URL":   "https://ai.example.test/v1",
				"AI_PROVIDER_API_KEY":    "sk-secret-value-1",
				"AI_PRIMARY_MODEL_SLUG":  "vendor/primary-model",
				"AI_DECISION_MODEL_SLUG": "vendor/decision-model",
			},
		},
		{
			name: "missing base url",
			env: map[string]string{
				"AI_PROVIDER_NAME":       "Gateway",
				"AI_PROVIDER_BASE_URL":   "   ",
				"AI_PROVIDER_API_KEY":    "sk-secret-value-2",
				"AI_PRIMARY_MODEL_SLUG":  "vendor/primary-model",
				"AI_DECISION_MODEL_SLUG": "vendor/decision-model",
			},
		},
		{
			name: "invalid base url scheme",
			env: map[string]string{
				"AI_PROVIDER_NAME":       "Gateway",
				"AI_PROVIDER_BASE_URL":   "ftp://ai.example.test/v1",
				"AI_PROVIDER_API_KEY":    "sk-secret-value-3",
				"AI_PRIMARY_MODEL_SLUG":  "vendor/primary-model",
				"AI_DECISION_MODEL_SLUG": "vendor/decision-model",
			},
		},
		{
			name: "base url with embedded credentials",
			env: map[string]string{
				"AI_PROVIDER_NAME":       "Gateway",
				"AI_PROVIDER_BASE_URL":   "https://user:secretpass@ai.example.test/v1",
				"AI_PROVIDER_API_KEY":    "sk-secret-value-4",
				"AI_PRIMARY_MODEL_SLUG":  "vendor/primary-model",
				"AI_DECISION_MODEL_SLUG": "vendor/decision-model",
			},
		},
		{
			name: "missing api key",
			env: map[string]string{
				"AI_PROVIDER_NAME":       "Gateway",
				"AI_PROVIDER_BASE_URL":   "https://ai.example.test/v1",
				"AI_PROVIDER_API_KEY":    "",
				"AI_PRIMARY_MODEL_SLUG":  "vendor/primary-model",
				"AI_DECISION_MODEL_SLUG": "vendor/decision-model",
			},
		},
		{
			name: "api key with newline",
			env: map[string]string{
				"AI_PROVIDER_NAME":       "Gateway",
				"AI_PROVIDER_BASE_URL":   "https://ai.example.test/v1",
				"AI_PROVIDER_API_KEY":    "sk-secret-newline\ninjected",
				"AI_PRIMARY_MODEL_SLUG":  "vendor/primary-model",
				"AI_DECISION_MODEL_SLUG": "vendor/decision-model",
			},
		},
		{
			name: "missing primary model slug",
			env: map[string]string{
				"AI_PROVIDER_NAME":       "Gateway",
				"AI_PROVIDER_BASE_URL":   "https://ai.example.test/v1",
				"AI_PROVIDER_API_KEY":    "sk-secret-value-5",
				"AI_PRIMARY_MODEL_SLUG":  "",
				"AI_DECISION_MODEL_SLUG": "vendor/decision-model",
			},
		},
		{
			name: "missing decision model slug",
			env: map[string]string{
				"AI_PROVIDER_NAME":       "Gateway",
				"AI_PROVIDER_BASE_URL":   "https://ai.example.test/v1",
				"AI_PROVIDER_API_KEY":    "sk-secret-value-6",
				"AI_PRIMARY_MODEL_SLUG":  "vendor/primary-model",
				"AI_DECISION_MODEL_SLUG": "",
			},
		},
		{
			name: "referer with unsafe newline",
			env: map[string]string{
				"AI_PROVIDER_NAME":       "Gateway",
				"AI_PROVIDER_BASE_URL":   "https://ai.example.test/v1",
				"AI_PROVIDER_API_KEY":    "sk-secret-value-7",
				"AI_PRIMARY_MODEL_SLUG":  "vendor/primary-model",
				"AI_DECISION_MODEL_SLUG": "vendor/decision-model",
				"AI_HTTP_REFERER":        "https://krm.example.test\r\nX-Evil: 1",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := tests.New(t, laraveltest.Env(map[string]string{
				"APP_KEY": testAIAppKey1,
			}))
			ctx := client.Context()

			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			err := seeders.SeedKoiosoftAI(ctx)
			if err == nil {
				t.Fatalf("expected error for case %q, got nil", tc.name)
			}
			for _, secret := range []string{"sk-secret", "secretpass"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaked credential %q: %v", secret, err)
				}
			}

			client.AssertDatabaseCount("ai_providers", 0)
			client.AssertDatabaseCount("ai_models", 0)
			client.AssertDatabaseCount("ai_profiles", 0)
			client.AssertDatabaseCount("agent_ai_configs", 0)
		})
	}
}

func TestSeedKoiosoftAIFailsWhenTenantMissing(t *testing.T) {
	t.Run("missing koiosoft tenant", func(t *testing.T) {
		client := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx := client.Context()
		setValidKoiosoftAIEnv(t, "sk-test-missing-tenant")

		err := seeders.SeedKoiosoftAI(ctx)
		if err == nil {
			t.Fatalf("expected error when koiosoft tenant is missing")
		}
		if !strings.Contains(err.Error(), "tenant koiosoft not found") {
			t.Fatalf("expected missing tenant error, got %v", err)
		}

		assertForceRLSEnabledOnTables(t, ctx, []string{"tenants"})
	})

	t.Run("tenant lookup sql error propagates without 25P02 masking", func(t *testing.T) {
		client := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx := client.Context()
		setValidKoiosoftAIEnv(t, "sk-test-lookup-sql-error")

		if _, err := db.Exec(ctx, "ALTER TABLE tenants RENAME COLUMN slug TO slug_broken"); err != nil {
			t.Fatalf("rename tenants.slug to induce SQL error: %v", err)
		}

		err := seeders.SeedKoiosoftAI(ctx)
		if err == nil {
			t.Fatalf("expected error when tenant lookup query fails")
		}
		if !strings.Contains(err.Error(), "koiosoft ai seeder: lookup koiosoft tenant:") {
			t.Fatalf("expected lookup error prefix, got %v", err)
		}
		if !strings.Contains(err.Error(), "SQLSTATE 42703") || !strings.Contains(err.Error(), "slug") {
			t.Fatalf("expected wrapped SQLSTATE 42703 undefined-column cause, got %v", err)
		}
		if strings.Contains(err.Error(), "25P02") || strings.Contains(err.Error(), "restore tenants force rls") {
			t.Fatalf("expected underlying SQL error instead of 25P02 restore masking, got %v", err)
		}

		assertForceRLSEnabledOnTables(t, ctx, []string{"tenants"})
	})
}

func TestSeedKoiosoftAISucceedsWithWarningWhenNoActiveWhatsAppInboxExists(t *testing.T) {
	t.Run("zero inboxes completes upserts idempotently and links once active inbox is added", func(t *testing.T) {
		client := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx := client.Context()
		tenantID := seedKoiosoftTenantForAITest(t, ctx)
		setValidKoiosoftAIEnv(t, "sk-test-zero-inboxes")

		var logBuf bytes.Buffer
		prevDefault := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
		defer slog.SetDefault(prevDefault)

		if err := seeders.SeedKoiosoftAI(ctx); err != nil {
			t.Fatalf("first SeedKoiosoftAI with zero inboxes failed: %v", err)
		}
		if err := seeders.SeedKoiosoftAI(ctx); err != nil {
			t.Fatalf("second SeedKoiosoftAI with zero inboxes failed: %v", err)
		}

		client.AssertDatabaseCount("ai_providers", 1)
		client.AssertDatabaseCount("ai_models", 2)
		client.AssertDatabaseCount("ai_profiles", 1)
		client.AssertDatabaseCount("agent_ai_configs", 1)
		client.AssertDatabaseCount("agents", 2)

		logOutput := logBuf.String()
		if !strings.Contains(logOutput, `"level":"WARN"`) || !strings.Contains(logOutput, "no active whatsapp inbox") {
			t.Fatalf("expected slog.Warn about missing active whatsapp inbox, got: %s", logOutput)
		}
		if strings.Contains(logOutput, "sk-test-zero-inboxes") {
			t.Fatalf("log output leaked provider API key: %s", logOutput)
		}

		// Creating an active WhatsApp inbox later and re-running repeatedly links default_ai_agent_id idempotently without warning or duplicates.
		waInboxID := insertTestWhatsAppInbox(t, ctx, tenantID, "KOIOSOFT WhatsApp", true)
		logBuf.Reset()

		if err := seeders.SeedKoiosoftAI(ctx); err != nil {
			t.Fatalf("third SeedKoiosoftAI after adding active inbox failed: %v", err)
		}
		if err := seeders.SeedKoiosoftAI(ctx); err != nil {
			t.Fatalf("fourth SeedKoiosoftAI with one active inbox failed: %v", err)
		}
		if logBuf.Len() != 0 {
			t.Fatalf("expected no warning when active whatsapp inbox exists, got: %s", logBuf.String())
		}

		client.AssertDatabaseCount("ai_providers", 1)
		client.AssertDatabaseCount("ai_models", 2)
		client.AssertDatabaseCount("ai_profiles", 1)
		client.AssertDatabaseCount("agent_ai_configs", 1)
		client.AssertDatabaseCount("agents", 2)
		client.AssertDatabaseCount("inboxes", 1)
		assertForceRLSEnabledOnTables(t, ctx, []string{"tenants"})

		sofia, err := db.SelectOne[models.Agent](ctx, "SELECT * FROM agents WHERE tenant_id = ? AND kind = ? AND display_name = ?", tenantID, models.AgentKindAI, "Sofía")
		if err != nil {
			t.Fatalf("query Sofía agent: %v", err)
		}
		inbox, err := db.SelectOne[models.Inbox](ctx, "SELECT * FROM inboxes WHERE id = ?", waInboxID)
		if err != nil {
			t.Fatalf("query active whatsapp inbox: %v", err)
		}
		if inbox.DefaultAIAgentID == nil || *inbox.DefaultAIAgentID != sofia.ID {
			t.Fatalf("expected inbox.default_ai_agent_id=%d, got %v", sofia.ID, inbox.DefaultAIAgentID)
		}
	})

	t.Run("only non-eligible inboxes skips linking with warning and completes upserts", func(t *testing.T) {
		client := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx := client.Context()

		tenantID := seedKoiosoftTenantForAITest(t, ctx)

		// Soft-deleted and inactive WhatsApp inboxes and active non-WhatsApp inbox must not be linked.
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
				return err
			}
			if _, err := db.Exec(txCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, category, encrypted_config, webhook_secret, deleted_at, is_active, created_at, updated_at)
				VALUES
					(?, gen_random_uuid(), 'Deleted WA', 'whatsapp', 'general', 'cfg', 'sec', NOW(), TRUE, NOW(), NOW()),
					(?, gen_random_uuid(), 'Inactive WA', 'whatsapp', 'general', 'cfg', 'sec', NULL, FALSE, NOW(), NOW()),
					(?, gen_random_uuid(), 'Active Email', 'email', 'general', 'cfg', 'sec', NULL, TRUE, NOW(), NOW())
			`, tenantID, tenantID, tenantID); err != nil {
				return err
			}
			return nil
		}); err != nil {
			t.Fatalf("seed non-eligible inboxes: %v", err)
		}

		setValidKoiosoftAIEnv(t, "sk-test-missing-inbox")

		var logBuf bytes.Buffer
		prevDefault := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
		defer slog.SetDefault(prevDefault)

		if err := seeders.SeedKoiosoftAI(ctx); err != nil {
			t.Fatalf("expected SeedKoiosoftAI to succeed without active whatsapp inbox, got %v", err)
		}

		client.AssertDatabaseCount("ai_providers", 1)
		client.AssertDatabaseCount("ai_models", 2)
		client.AssertDatabaseCount("ai_profiles", 1)
		client.AssertDatabaseCount("agent_ai_configs", 1)
		client.AssertDatabaseCount("agents", 2)

		logOutput := logBuf.String()
		if !strings.Contains(logOutput, `"level":"WARN"`) || !strings.Contains(logOutput, "no active whatsapp inbox") {
			t.Fatalf("expected slog.Warn about missing active whatsapp inbox, got: %s", logOutput)
		}

		linkedCount, err := db.SelectOne[int64](ctx, "SELECT COUNT(*) FROM inboxes WHERE tenant_id = ? AND default_ai_agent_id IS NOT NULL", tenantID)
		if err != nil {
			t.Fatalf("count linked inboxes: %v", err)
		}
		if linkedCount != 0 {
			t.Fatalf("expected 0 non-eligible inboxes to be linked, got %d", linkedCount)
		}
	})
}

func TestSeedKoiosoftAIIdempotentWithExistingSofiaAndUpdatesAndRotatesKey(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": testAIAppKey1,
	}))
	frozenTime := time.Date(2026, time.December, 26, 18, 0, 0, 0, time.UTC)
	client.TravelTo(frozenTime)

	ctx := client.Context()
	tenantID := seedKoiosoftTenantForAITest(t, ctx)
	sofiaID, sofiaUUID := insertTestAIAgent(t, ctx, tenantID, "Sofía", true)
	waInboxID := insertTestWhatsAppInbox(t, ctx, tenantID, "KOIOSOFT WhatsApp", true)

	// Add a second tenant with its own WhatsApp inbox to verify tenant scoping.
	otherTenantID := insertAIModelTestTenant(t, ctx, "other-tenant")
	otherWAInboxID := insertTestWhatsAppInbox(t, ctx, otherTenantID, "Other WhatsApp", true)

	setValidKoiosoftAIEnv(t, "sk-initial-key-123")
	t.Setenv("AI_HTTP_REFERER", "https://desk.koiosoft.test")
	t.Setenv("AI_APP_TITLE", "KRM Desk")

	if err := seeders.SeedKoiosoftAI(ctx); err != nil {
		t.Fatalf("first SeedKoiosoftAI failed: %v", err)
	}

	client.AssertDatabaseCount("ai_providers", 1)
	client.AssertDatabaseCount("ai_models", 2)
	client.AssertDatabaseCount("ai_profiles", 1)
	client.AssertDatabaseCount("agent_ai_configs", 1)

	// Verify existing Sofía agent was reused rather than duplicated (1 human admin + 1 Sofía AI).
	client.AssertDatabaseCount("agents", 2)

	provider, err := db.SelectOne[models.AIProvider](ctx, "SELECT * FROM ai_providers WHERE tenant_id = ? AND name = ?", tenantID, "Gateway Provider")
	if err != nil {
		t.Fatalf("query seeded provider: %v", err)
	}
	if provider.Driver != models.AIProviderDriverOpenAICompatible ||
		provider.BaseURL != "https://ai.example.test/v1" ||
		!provider.IsActive ||
		!provider.HasAPIKey() {
		t.Fatalf("unexpected seeded provider: %+v", provider)
	}
	if !provider.CreatedAt.Equal(frozenTime) || !provider.UpdatedAt.Equal(frozenTime) {
		t.Fatalf("expected provider timestamps %v, got created=%v updated=%v", frozenTime, provider.CreatedAt, provider.UpdatedAt)
	}

	decryptedKey, err := crypt.DecryptString(ctx, *provider.EncryptedAPIKey)
	if err != nil {
		t.Fatalf("decrypt provider api key: %v", err)
	}
	if decryptedKey != "sk-initial-key-123" {
		t.Fatalf("expected decrypted key %q, got %q", "sk-initial-key-123", decryptedKey)
	}

	if provider.ExtraHeaders.V["HTTP-Referer"] != "https://desk.koiosoft.test" ||
		provider.ExtraHeaders.V["X-Title"] != "KRM Desk" {
		t.Fatalf("unexpected provider extra_headers: %+v", provider.ExtraHeaders.V)
	}

	primaryModel, err := db.SelectOne[models.AIModel](ctx, "SELECT * FROM ai_models WHERE tenant_id = ? AND ai_provider_id = ? AND model_slug = ?", tenantID, provider.ID, "vendor/primary-v1")
	if err != nil {
		t.Fatalf("query primary model: %v", err)
	}
	decisionModel, err := db.SelectOne[models.AIModel](ctx, "SELECT * FROM ai_models WHERE tenant_id = ? AND ai_provider_id = ? AND model_slug = ?", tenantID, provider.ID, "vendor/decision-v1")
	if err != nil {
		t.Fatalf("query decision model: %v", err)
	}

	profile, err := db.SelectOne[models.AIProfile](ctx, "SELECT * FROM ai_profiles WHERE tenant_id = ? AND name = ?", tenantID, "KOIOSOFT Sofía")
	if err != nil {
		t.Fatalf("query ai_profile: %v", err)
	}
	if profile.PrimaryModelID != primaryModel.ID ||
		profile.DecisionModelID == nil || *profile.DecisionModelID != decisionModel.ID ||
		!profile.JEVEnabled || !profile.IsActive {
		t.Fatalf("unexpected ai_profile: %+v", profile)
	}

	agentCfg, err := db.SelectOne[models.AgentAIConfig](ctx, "SELECT * FROM agent_ai_configs WHERE tenant_id = ? AND agent_id = ?", tenantID, sofiaID)
	if err != nil {
		t.Fatalf("query agent_ai_config: %v", err)
	}
	if agentCfg.AIProfileID != profile.ID {
		t.Fatalf("expected agent_ai_config.ai_profile_id=%d, got %d", profile.ID, agentCfg.AIProfileID)
	}

	inboxAfter, err := db.SelectOne[models.Inbox](ctx, "SELECT * FROM inboxes WHERE id = ?", waInboxID)
	if err != nil {
		t.Fatalf("query wa inbox: %v", err)
	}
	if inboxAfter.DefaultAIAgentID == nil || *inboxAfter.DefaultAIAgentID != sofiaID {
		t.Fatalf("expected inbox.default_ai_agent_id=%d, got %v", sofiaID, inboxAfter.DefaultAIAgentID)
	}

	otherInboxAfter, err := db.SelectOne[models.Inbox](ctx, "SELECT * FROM inboxes WHERE id = ?", otherWAInboxID)
	if err != nil {
		t.Fatalf("query other tenant inbox: %v", err)
	}
	if otherInboxAfter.DefaultAIAgentID != nil {
		t.Fatalf("expected other tenant inbox default_ai_agent_id to remain nil, got %v", *otherInboxAfter.DefaultAIAgentID)
	}

	// Re-run after advancing clock, updating key and primary model slug, and clearing optional headers.
	laterTime := frozenTime.Add(15 * time.Minute)
	client.TravelTo(laterTime)
	t.Setenv("AI_PROVIDER_API_KEY", "sk-rotated-key-456")
	t.Setenv("AI_PRIMARY_MODEL_SLUG", "vendor/primary-v2")
	t.Setenv("AI_HTTP_REFERER", "")
	t.Setenv("AI_APP_TITLE", "")

	if err := seeders.SeedKoiosoftAI(ctx); err != nil {
		t.Fatalf("second SeedKoiosoftAI failed: %v", err)
	}

	client.AssertDatabaseCount("ai_providers", 1)
	client.AssertDatabaseCount("ai_models", 3)
	client.AssertDatabaseCount("ai_profiles", 1)
	client.AssertDatabaseCount("agent_ai_configs", 1)
	client.AssertDatabaseCount("agents", 2)

	providerAfter, err := db.SelectOne[models.AIProvider](ctx, "SELECT * FROM ai_providers WHERE id = ?", provider.ID)
	if err != nil {
		t.Fatalf("re-query provider: %v", err)
	}
	if providerAfter.UUID != provider.UUID {
		t.Fatalf("expected provider UUID to remain %q, got %q", provider.UUID, providerAfter.UUID)
	}
	if !providerAfter.CreatedAt.Equal(frozenTime) || !providerAfter.UpdatedAt.Equal(laterTime) {
		t.Fatalf("expected created_at=%v updated_at=%v, got created_at=%v updated_at=%v", frozenTime, laterTime, providerAfter.CreatedAt, providerAfter.UpdatedAt)
	}
	decryptedAfter, err := crypt.DecryptString(ctx, *providerAfter.EncryptedAPIKey)
	if err != nil || decryptedAfter != "sk-rotated-key-456" {
		t.Fatalf("expected updated decrypted key %q, got (%q, %v)", "sk-rotated-key-456", decryptedAfter, err)
	}
	rawHeaders, err := json.Marshal(providerAfter.ExtraHeaders.V)
	if err != nil || string(rawHeaders) != "{}" {
		t.Fatalf("expected empty extra_headers {}, got %s (%v)", rawHeaders, err)
	}

	newPrimaryModel, err := db.SelectOne[models.AIModel](ctx, "SELECT * FROM ai_models WHERE tenant_id = ? AND ai_provider_id = ? AND model_slug = ?", tenantID, provider.ID, "vendor/primary-v2")
	if err != nil {
		t.Fatalf("query new primary model: %v", err)
	}
	profileAfter, err := db.SelectOne[models.AIProfile](ctx, "SELECT * FROM ai_profiles WHERE id = ?", profile.ID)
	if err != nil {
		t.Fatalf("re-query ai_profile: %v", err)
	}
	if profileAfter.UUID != profile.UUID || profileAfter.PrimaryModelID != newPrimaryModel.ID {
		t.Fatalf("expected profile UUID %q and primary_model_id %d, got uuid=%q primary_model_id=%d", profile.UUID, newPrimaryModel.ID, profileAfter.UUID, profileAfter.PrimaryModelID)
	}

	sofiaAfter, err := db.SelectOne[models.Agent](ctx, "SELECT * FROM agents WHERE id = ?", sofiaID)
	if err != nil || sofiaAfter.UUID != sofiaUUID {
		t.Fatalf("expected Sofía UUID %q preserved, got %+v (%v)", sofiaUUID, sofiaAfter, err)
	}

	assertForceRLSEnabledOnTables(t, ctx, []string{
		"tenants", "agents", "inboxes", "ai_providers", "ai_models", "ai_profiles", "agent_ai_configs",
	})
}

func TestSeedKoiosoftAICreatesSofiaWhenMissingAndSupportsSamePrimaryAndDecisionSlug(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": testAIAppKey1,
	}))
	ctx := client.Context()

	tenantID := seedKoiosoftTenantForAITest(t, ctx)
	waInboxID := insertTestWhatsAppInbox(t, ctx, tenantID, "KOIOSOFT WhatsApp", true)

	t.Setenv("AI_PROVIDER_NAME", "Gateway Provider")
	t.Setenv("AI_PROVIDER_BASE_URL", "https://ai.example.test/v1")
	t.Setenv("AI_PROVIDER_API_KEY", "sk-shared-model-key")
	t.Setenv("AI_PRIMARY_MODEL_SLUG", "vendor/shared-model")
	t.Setenv("AI_DECISION_MODEL_SLUG", "vendor/shared-model")
	t.Setenv("AI_HTTP_REFERER", "")
	t.Setenv("AI_APP_TITLE", "")

	if err := seeders.SeedKoiosoftAI(ctx); err != nil {
		t.Fatalf("first SeedKoiosoftAI failed: %v", err)
	}
	if err := seeders.SeedKoiosoftAI(ctx); err != nil {
		t.Fatalf("second SeedKoiosoftAI failed: %v", err)
	}

	client.AssertDatabaseCount("ai_providers", 1)
	client.AssertDatabaseCount("ai_models", 1)
	client.AssertDatabaseCount("ai_profiles", 1)
	client.AssertDatabaseCount("agent_ai_configs", 1)
	client.AssertDatabaseCount("agents", 2)

	sofia, err := db.SelectOne[models.Agent](ctx, "SELECT * FROM agents WHERE tenant_id = ? AND kind = ? AND display_name = ?", tenantID, models.AgentKindAI, "Sofía")
	if err != nil {
		t.Fatalf("query created Sofía agent: %v", err)
	}
	if sofia.UserID != nil || !sofia.IsActive || sofia.UUID == "" {
		t.Fatalf("unexpected created Sofía agent: %+v", sofia)
	}

	inbox, err := db.SelectOne[models.Inbox](ctx, "SELECT * FROM inboxes WHERE id = ?", waInboxID)
	if err != nil {
		t.Fatalf("query wa inbox: %v", err)
	}
	if inbox.DefaultAIAgentID == nil || *inbox.DefaultAIAgentID != sofia.ID {
		t.Fatalf("expected inbox.default_ai_agent_id=%d, got %v", sofia.ID, inbox.DefaultAIAgentID)
	}
}

func TestSeedKoiosoftAISupportsAppPreviousKeysRotation(t *testing.T) {
	var ciphertextWithKey1 string

	t.Run("seed with key1 and decrypt with APP_PREVIOUS_KEYS", func(t *testing.T) {
		client1 := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx1 := client1.Context()
		tenantID1 := seedKoiosoftTenantForAITest(t, ctx1)
		insertTestWhatsAppInbox(t, ctx1, tenantID1, "KOIOSOFT WhatsApp", true)
		setValidKoiosoftAIEnv(t, "sk-rotate-key-secret")

		if err := seeders.SeedKoiosoftAI(ctx1); err != nil {
			t.Fatalf("initial SeedKoiosoftAI with key1 failed: %v", err)
		}

		providerWithKey1, err := db.SelectOne[models.AIProvider](ctx1, "SELECT * FROM ai_providers WHERE tenant_id = ?", tenantID1)
		if err != nil {
			t.Fatalf("query provider after key1 seed: %v", err)
		}
		ciphertextWithKey1 = *providerWithKey1.EncryptedAPIKey

		// Verify key1 ciphertext decrypts under rotated config (APP_KEY=key2, APP_PREVIOUS_KEYS=key1).
		rotatedOnlyClient := laraveltest.New(t, laravel.Options{}, laraveltest.Env(map[string]string{
			"APP_ENV":           "testing",
			"APP_KEY":           testAIAppKey2,
			"APP_PREVIOUS_KEYS": testAIAppKey1,
			"APP_CIPHER":        "AES-256-CBC",
			"DATABASE_URL":      "",
		}))
		decryptedViaPrevious, err := crypt.DecryptString(rotatedOnlyClient.Context(), ciphertextWithKey1)
		if err != nil || decryptedViaPrevious != "sk-rotate-key-secret" {
			t.Fatalf("expected APP_PREVIOUS_KEYS context to decrypt key1 ciphertext, got (%q, %v)", decryptedViaPrevious, err)
		}
	})

	t.Run("seed with rotated APP_KEY and APP_PREVIOUS_KEYS", func(t *testing.T) {
		client2 := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY":           testAIAppKey2,
			"APP_PREVIOUS_KEYS": testAIAppKey1,
		}))
		ctx2 := client2.Context()
		tenantID2 := seedKoiosoftTenantForAITest(t, ctx2)
		insertTestWhatsAppInbox(t, ctx2, tenantID2, "KOIOSOFT WhatsApp", true)
		setValidKoiosoftAIEnv(t, "sk-rotate-key-secret")

		if err := seeders.SeedKoiosoftAI(ctx2); err != nil {
			t.Fatalf("seed with rotated APP_KEY failed: %v", err)
		}

		providerWithKey2, err := db.SelectOne[models.AIProvider](ctx2, "SELECT * FROM ai_providers WHERE tenant_id = ?", tenantID2)
		if err != nil {
			t.Fatalf("query provider after key2 seed: %v", err)
		}

		key2OnlyClient := laraveltest.New(t, laravel.Options{}, laraveltest.Env(map[string]string{
			"APP_ENV":      "testing",
			"APP_KEY":      testAIAppKey2,
			"APP_CIPHER":   "AES-256-CBC",
			"DATABASE_URL": "",
		}))
		decryptedWithKey2Only, err := crypt.DecryptString(key2OnlyClient.Context(), *providerWithKey2.EncryptedAPIKey)
		if err != nil || decryptedWithKey2Only != "sk-rotate-key-secret" {
			t.Fatalf("expected seeded key to decrypt under new APP_KEY alone, got (%q, %v)", decryptedWithKey2Only, err)
		}
	})
}

func TestSeedKoiosoftAIRejectsUnprivilegedRuntimeRoleAndIsRegistered(t *testing.T) {
	registered := false
	for _, s := range seeders.All {
		if s.Name == "koiosoft-ai" {
			registered = true
			break
		}
	}
	if !registered {
		t.Fatalf("expected koiosoft-ai seeder to be registered in seeders.All")
	}

	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": testAIAppKey1,
	}))
	ctx := client.Context()

	tenantID := seedKoiosoftTenantForAITest(t, ctx)
	insertTestWhatsAppInbox(t, ctx, tenantID, "KOIOSOFT WhatsApp", true)
	setValidKoiosoftAIEnv(t, "sk-unprivileged-test")

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			t.Fatalf("set local role krm_app: %v", err)
		}

		if err := seeders.SeedKoiosoftAI(txCtx); err == nil {
			t.Fatalf("expected SeedKoiosoftAI to fail under unprivileged krm_app role")
		}

		return nil
	}); err != nil {
		t.Fatalf("transaction failed: %v", err)
	}
}

func setValidKoiosoftAIEnv(t *testing.T, apiKey string) {
	t.Helper()

	t.Setenv("AI_PROVIDER_NAME", "Gateway Provider")
	t.Setenv("AI_PROVIDER_BASE_URL", "https://ai.example.test/v1")
	t.Setenv("AI_PROVIDER_API_KEY", apiKey)
	t.Setenv("AI_PRIMARY_MODEL_SLUG", "vendor/primary-v1")
	t.Setenv("AI_DECISION_MODEL_SLUG", "vendor/decision-v1")
	t.Setenv("AI_HTTP_REFERER", "")
	t.Setenv("AI_APP_TITLE", "")
}

func seedKoiosoftTenantForAITest(t *testing.T, ctx context.Context) int64 {
	t.Helper()

	t.Setenv("KRM_ADMIN_EMAIL", "admin@koiosoft.test")
	t.Setenv("KRM_ADMIN_PASSWORD", "valid-password-123")
	t.Setenv("KRM_ADMIN_NAME", "KOIOSOFT Admin")

	if err := seeders.SeedKoiosoft(ctx); err != nil {
		t.Fatalf("seed koiosoft tenant: %v", err)
	}

	tenant, err := db.SelectOne[models.Tenant](ctx, "SELECT * FROM tenants WHERE slug = ?", "koiosoft")
	if err != nil {
		t.Fatalf("query koiosoft tenant: %v", err)
	}

	return tenant.ID
}

func insertTestAIAgent(t *testing.T, ctx context.Context, tenantID int64, displayName string, isActive bool) (int64, string) {
	t.Helper()

	var row struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
			return err
		}
		var err error
		row, err = db.SelectOne[struct {
			ID   int64  `db:"id"`
			UUID string `db:"uuid"`
		}](txCtx, `
			INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'ai', NULL, ?, ?, NOW(), NOW())
			RETURNING id, uuid
		`, tenantID, displayName, isActive)
		return err
	}); err != nil {
		t.Fatalf("insert test AI agent: %v", err)
	}

	return row.ID, row.UUID
}

func insertTestWhatsAppInbox(t *testing.T, ctx context.Context, tenantID int64, name string, isActive bool) int64 {
	t.Helper()

	var inboxID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
			return err
		}
		var err error
		inboxID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, category, encrypted_config, webhook_secret, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'whatsapp', 'general', 'enc-cfg', 'enc-sec', ?, NOW(), NOW())
			RETURNING id
		`, tenantID, name, isActive)
		return err
	}); err != nil {
		t.Fatalf("insert test whatsapp inbox: %v", err)
	}

	return inboxID
}

func assertForceRLSEnabledOnTables(t *testing.T, ctx context.Context, tables []string) {
	t.Helper()

	for _, table := range tables {
		rlsFlags, err := db.SelectOne[struct {
			RelRowSecurity      bool `db:"relrowsecurity"`
			RelForceRowSecurity bool `db:"relforcerowsecurity"`
		}](ctx, `
			SELECT relrowsecurity, relforcerowsecurity
			FROM pg_class
			WHERE oid = ?::regclass
		`, fmt.Sprintf("public.%s", table))
		if err != nil {
			t.Fatalf("query pg_class for %s: %v", table, err)
		}
		if !rlsFlags.RelRowSecurity || !rlsFlags.RelForceRowSecurity {
			t.Fatalf("expected RLS enabled and forced on %s, got %+v", table, rlsFlags)
		}
	}
}
