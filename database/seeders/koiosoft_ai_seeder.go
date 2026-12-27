package seeders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/models"
)

const (
	koiosoftTenantSlug    = "koiosoft"
	koiosoftAIAgentName   = "Sofía"
	koiosoftAIProfileName = "KOIOSOFT Sofía"

	defaultKoiosoftAISystemPrompt = "Eres Sofía, la asistente virtual de atención al cliente de KOIOSOFT. Responde de forma clara, amable y precisa. Si una solicitud requiere intervención humana, cambios de cuenta o información no verificable, indícalo y transfiere la conversación a un asesor."
	defaultKoiosoftAIJEVRules     = "Aprueba respuestas precisas, cordiales y alineadas a las políticas de KOIOSOFT. Solicita aclaración ante consultas ambiguas y transfiere a un agente humano ante reclamos, cambios de cuenta, pagos o temas fuera de alcance."
)

type koiosoftAIConfig struct {
	providerName      string
	providerBaseURL   string
	apiKey            string
	primaryModelSlug  string
	decisionModelSlug string
	extraHeaders      map[string]string
}

// SeedKoiosoftAI idempotently seeds the KOIOSOFT tenant's AI provider, primary
// and decision models, AI profile, Sofía agent configuration, and (when an
// active WhatsApp inbox exists) default AI agent inbox linking without making
// external HTTP calls.
func SeedKoiosoftAI(ctx context.Context) error {
	if ctx == nil {
		return errors.New("koiosoft ai seeder: context is required")
	}

	cfg, err := loadKoiosoftAIConfigFromEnv()
	if err != nil {
		return err
	}

	encryptedAPIKey, err := crypt.EncryptString(ctx, cfg.apiKey)
	if err != nil {
		return fmt.Errorf("koiosoft ai seeder: encrypt provider api key: %w", err)
	}

	extraHeadersJSON, err := json.Marshal(cfg.extraHeaders)
	if err != nil {
		return fmt.Errorf("koiosoft ai seeder: encode provider extra headers: %w", err)
	}

	guardrailsJSON, err := json.Marshal(map[string]any{
		"never_invent_policies": true,
	})
	if err != nil {
		return fmt.Errorf("koiosoft ai seeder: encode profile guardrails: %w", err)
	}

	now := date.Now(ctx).UTC()

	return db.Transaction(ctx, func(txCtx context.Context) error {
		tenant, err := lookupKoiosoftTenant(txCtx)
		if err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenant.ID, 10)); err != nil {
			return fmt.Errorf("koiosoft ai seeder: set tenant context: %w", err)
		}

		sofia, err := findOrCreateKoiosoftAIAgent(txCtx, tenant.ID, now)
		if err != nil {
			return err
		}

		providerID, err := upsertAIProvider(txCtx, tenant.ID, cfg, encryptedAPIKey, string(extraHeadersJSON), now)
		if err != nil {
			return err
		}

		primaryModelID, err := upsertAIModel(txCtx, tenant.ID, providerID, cfg.primaryModelSlug, now)
		if err != nil {
			return fmt.Errorf("koiosoft ai seeder: upsert primary ai model: %w", err)
		}

		decisionModelID, err := upsertAIModel(txCtx, tenant.ID, providerID, cfg.decisionModelSlug, now)
		if err != nil {
			return fmt.Errorf("koiosoft ai seeder: upsert decision ai model: %w", err)
		}

		profileID, err := upsertKoiosoftAIProfile(txCtx, tenant.ID, primaryModelID, decisionModelID, string(guardrailsJSON), now)
		if err != nil {
			return err
		}

		if err := upsertAgentAIConfig(txCtx, tenant.ID, sofia.ID, profileID, now); err != nil {
			return err
		}

		inbox, err := lookupActiveWhatsAppInbox(txCtx, tenant.ID)
		if err != nil {
			return err
		}
		if inbox == nil {
			slog.WarnContext(txCtx, "koiosoft ai seeder: no active whatsapp inbox found; skipping default_ai_agent_id linking",
				slog.Int64("tenant_id", tenant.ID),
				slog.String("tenant_slug", tenant.Slug),
				slog.Int64("agent_id", sofia.ID),
			)
			return nil
		}

		if _, err := db.Exec(txCtx, `
			UPDATE inboxes
			SET default_ai_agent_id = ?,
				updated_at = ?
			WHERE id = ?
			  AND tenant_id = ?
			  AND deleted_at IS NULL
		`, sofia.ID, now, inbox.ID, tenant.ID); err != nil {
			return fmt.Errorf("koiosoft ai seeder: anchor whatsapp inbox: %w", err)
		}

		return nil
	})
}

func loadKoiosoftAIConfigFromEnv() (koiosoftAIConfig, error) {
	providerName := strings.TrimSpace(os.Getenv("AI_PROVIDER_NAME"))
	if providerName == "" {
		return koiosoftAIConfig{}, errors.New("koiosoft ai seeder: AI_PROVIDER_NAME is required")
	}

	providerBaseURL := strings.TrimSpace(os.Getenv("AI_PROVIDER_BASE_URL"))
	if providerBaseURL == "" {
		return koiosoftAIConfig{}, errors.New("koiosoft ai seeder: AI_PROVIDER_BASE_URL is required")
	}
	parsedURL, err := url.Parse(providerBaseURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || strings.TrimSpace(parsedURL.Host) == "" {
		return koiosoftAIConfig{}, errors.New("koiosoft ai seeder: AI_PROVIDER_BASE_URL must be a valid http or https URL")
	}
	if parsedURL.User != nil {
		return koiosoftAIConfig{}, errors.New("koiosoft ai seeder: AI_PROVIDER_BASE_URL must not include credentials")
	}

	apiKey := strings.TrimSpace(os.Getenv("AI_PROVIDER_API_KEY"))
	if apiKey == "" {
		return koiosoftAIConfig{}, errors.New("koiosoft ai seeder: AI_PROVIDER_API_KEY is required")
	}
	if hasUnsafeControlChars(apiKey) {
		return koiosoftAIConfig{}, errors.New("koiosoft ai seeder: AI_PROVIDER_API_KEY contains invalid characters")
	}

	primaryModelSlug := strings.TrimSpace(os.Getenv("AI_PRIMARY_MODEL_SLUG"))
	if primaryModelSlug == "" {
		return koiosoftAIConfig{}, errors.New("koiosoft ai seeder: AI_PRIMARY_MODEL_SLUG is required")
	}

	decisionModelSlug := strings.TrimSpace(os.Getenv("AI_DECISION_MODEL_SLUG"))
	if decisionModelSlug == "" {
		return koiosoftAIConfig{}, errors.New("koiosoft ai seeder: AI_DECISION_MODEL_SLUG is required")
	}

	extraHeaders := map[string]string{}
	if referer := strings.TrimSpace(os.Getenv("AI_HTTP_REFERER")); referer != "" {
		if hasUnsafeControlChars(referer) {
			return koiosoftAIConfig{}, errors.New("koiosoft ai seeder: AI_HTTP_REFERER contains invalid characters")
		}
		extraHeaders["HTTP-Referer"] = referer
	}
	if appTitle := strings.TrimSpace(os.Getenv("AI_APP_TITLE")); appTitle != "" {
		if hasUnsafeControlChars(appTitle) {
			return koiosoftAIConfig{}, errors.New("koiosoft ai seeder: AI_APP_TITLE contains invalid characters")
		}
		extraHeaders["X-Title"] = appTitle
	}

	return koiosoftAIConfig{
		providerName:      providerName,
		providerBaseURL:   providerBaseURL,
		apiKey:            apiKey,
		primaryModelSlug:  primaryModelSlug,
		decisionModelSlug: decisionModelSlug,
		extraHeaders:      extraHeaders,
	}, nil
}

func hasUnsafeControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' || s[i] == '\n' || s[i] == 0 {
			return true
		}
	}
	return false
}

func lookupKoiosoftTenant(txCtx context.Context) (models.Tenant, error) {
	// tenants enforces FORCE ROW LEVEL SECURITY with only a user-membership SELECT policy,
	// so the migration owner temporarily suspends FORCE RLS to resolve the tenant by slug.
	if _, err := db.Exec(txCtx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		return models.Tenant{}, fmt.Errorf("koiosoft ai seeder: relax tenants force rls: %w", err)
	}

	tenant, lookupErr := db.SelectOne[models.Tenant](txCtx, `
		SELECT * FROM tenants WHERE slug = ?
	`, koiosoftTenantSlug)
	if lookupErr != nil {
		if db.IsNotFound(lookupErr) {
			return models.Tenant{}, errors.New("koiosoft ai seeder: tenant koiosoft not found; run koiosoft seeder first")
		}
		return models.Tenant{}, fmt.Errorf("koiosoft ai seeder: lookup koiosoft tenant: %w", lookupErr)
	}

	if _, restoreErr := db.Exec(txCtx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); restoreErr != nil {
		return models.Tenant{}, fmt.Errorf("koiosoft ai seeder: restore tenants force rls: %w", restoreErr)
	}

	return tenant, nil
}

func findOrCreateKoiosoftAIAgent(txCtx context.Context, tenantID int64, now time.Time) (models.Agent, error) {
	agent, err := model.Query[models.Agent]().
		WhereEq("tenant_id", tenantID).
		WhereEq("kind", models.AgentKindAI).
		WhereEq("display_name", koiosoftAIAgentName).
		OrderBy("id").
		First(txCtx)
	if err == nil {
		if !agent.IsActive {
			if err := model.Update(txCtx, &agent, db.Values{
				"is_active":  true,
				"updated_at": now,
			}); err != nil {
				return models.Agent{}, fmt.Errorf("koiosoft ai seeder: activate ai agent: %w", err)
			}
		}
		return agent, nil
	}

	if !db.IsNotFound(err) {
		return models.Agent{}, fmt.Errorf("koiosoft ai seeder: look up ai agent: %w", err)
	}

	agent = models.Agent{
		TenantID:    tenantID,
		UUID:        str.UUID7(),
		Kind:        models.AgentKindAI,
		DisplayName: koiosoftAIAgentName,
		IsActive:    true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := model.Create(txCtx, &agent); err != nil {
		return models.Agent{}, fmt.Errorf("koiosoft ai seeder: create ai agent: %w", err)
	}

	return agent, nil
}

func lookupActiveWhatsAppInbox(txCtx context.Context, tenantID int64) (*models.Inbox, error) {
	inbox, err := model.Query[models.Inbox]().
		WhereEq("tenant_id", tenantID).
		WhereEq("channel", models.InboxChannelWhatsApp).
		WhereNull("deleted_at").
		WhereEq("is_active", true).
		OrderBy("id").
		First(txCtx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("koiosoft ai seeder: look up whatsapp inbox: %w", err)
	}

	return &inbox, nil
}

func upsertAIProvider(txCtx context.Context, tenantID int64, cfg koiosoftAIConfig, encryptedAPIKey, extraHeadersJSON string, now time.Time) (int64, error) {
	providerID, err := db.SelectOne[int64](txCtx, `
		INSERT INTO ai_providers (
			tenant_id, uuid, name, driver, base_url, encrypted_api_key, extra_headers, is_active, created_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?::jsonb, TRUE, ?, ?)
		ON CONFLICT (tenant_id, name) DO UPDATE
		SET driver = EXCLUDED.driver,
			base_url = EXCLUDED.base_url,
			encrypted_api_key = EXCLUDED.encrypted_api_key,
			extra_headers = EXCLUDED.extra_headers,
			is_active = EXCLUDED.is_active,
			updated_at = EXCLUDED.updated_at
		RETURNING id
	`, tenantID, str.UUID7(), cfg.providerName, models.AIProviderDriverOpenAICompatible, cfg.providerBaseURL, encryptedAPIKey, extraHeadersJSON, now, now)
	if err != nil {
		return 0, fmt.Errorf("koiosoft ai seeder: upsert ai provider: %w", err)
	}

	return providerID, nil
}

func upsertAIModel(txCtx context.Context, tenantID, providerID int64, modelSlug string, now time.Time) (int64, error) {
	return db.SelectOne[int64](txCtx, `
		INSERT INTO ai_models (
			tenant_id, uuid, ai_provider_id, name, model_slug, supports_vision, credit_tier, is_active, created_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?, FALSE, ?, TRUE, ?, ?)
		ON CONFLICT (tenant_id, ai_provider_id, model_slug) DO UPDATE
		SET name = EXCLUDED.name,
			is_active = EXCLUDED.is_active,
			updated_at = EXCLUDED.updated_at
		RETURNING id
	`, tenantID, str.UUID7(), providerID, modelSlug, modelSlug, models.AIModelCreditTier1x, now, now)
}

func upsertKoiosoftAIProfile(txCtx context.Context, tenantID, primaryModelID, decisionModelID int64, guardrailsJSON string, now time.Time) (int64, error) {
	profileID, err := db.SelectOne[int64](txCtx, `
		INSERT INTO ai_profiles (
			tenant_id, uuid, name, system_prompt, guardrails, jev_enabled, jev_rules,
			jev_fallback_action, media_policy, coalesce_window_ms, history_limit,
			primary_model_id, decision_model_id, is_active, created_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?::jsonb, TRUE, ?, ?, ?, ?, ?, ?, ?, TRUE, ?, ?)
		ON CONFLICT (tenant_id, name) DO UPDATE
		SET system_prompt = COALESCE(NULLIF(ai_profiles.system_prompt, ''), EXCLUDED.system_prompt),
			primary_model_id = EXCLUDED.primary_model_id,
			decision_model_id = EXCLUDED.decision_model_id,
			is_active = EXCLUDED.is_active,
			updated_at = EXCLUDED.updated_at
		RETURNING id
	`,
		tenantID,
		str.UUID7(),
		koiosoftAIProfileName,
		defaultKoiosoftAISystemPrompt,
		guardrailsJSON,
		defaultKoiosoftAIJEVRules,
		models.AIProfileJEVFallbackActionHandoffHuman,
		models.AIProfileMediaPolicyHandoffHuman,
		models.AIProfileDefaultCoalesceWindowMS,
		models.AIProfileDefaultHistoryLimit,
		primaryModelID,
		decisionModelID,
		now,
		now,
	)
	if err != nil {
		return 0, fmt.Errorf("koiosoft ai seeder: upsert ai profile: %w", err)
	}

	return profileID, nil
}

func upsertAgentAIConfig(txCtx context.Context, tenantID, agentID, profileID int64, now time.Time) error {
	if _, err := db.Exec(txCtx, `
		INSERT INTO agent_ai_configs (
			tenant_id, uuid, agent_id, ai_profile_id, overrides, created_at, updated_at
		)
		VALUES (?, ?, ?, ?, '{}'::jsonb, ?, ?)
		ON CONFLICT (tenant_id, agent_id) DO UPDATE
		SET ai_profile_id = EXCLUDED.ai_profile_id,
			updated_at = EXCLUDED.updated_at
	`, tenantID, str.UUID7(), agentID, profileID, now, now); err != nil {
		return fmt.Errorf("koiosoft ai seeder: upsert agent ai config: %w", err)
	}

	return nil
}
