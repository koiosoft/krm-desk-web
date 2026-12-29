package seeders

import (
	"context"
	"fmt"

	laravel "go.laravel.com"
	"go.laravel.com/db"

	"app/database/factories"
	"app/models"
)

var All = []laravel.Seeder{
	{Name: "database", Run: database, WithoutEvents: true},
	{Name: "koiosoft", Run: SeedKoiosoft, WithoutEvents: true},
	{Name: "koiosoft-ai", Run: SeedKoiosoftAI, WithoutEvents: true},
	{Name: "koiosoft-knowledge", Run: SeedKoiosoftKnowledge, WithoutEvents: true},
	{Name: "demo", Run: SeedDemo, WithoutEvents: true},
}

func database(ctx context.Context) error {
	// _, err := factories.User.CreateMany(ctx, 10)

	_, err := factories.User.Create(ctx, func(user *models.User) {
		user.Name = "Test User"
		user.Email = "test@example.com"
	})

	return err
}

// upsertTenantAdminAgent idempotently upserts the tenant admin's human agent
// row inside the active seeder transaction while suspending FORCE RLS on agents.
func upsertTenantAdminAgent(txCtx context.Context, seederName string, tenantID, userID int64, displayName string) error {
	if _, err := db.Exec(txCtx, "ALTER TABLE agents NO FORCE ROW LEVEL SECURITY"); err != nil {
		return fmt.Errorf("%s: relax agents force rls: %w", seederName, err)
	}

	if _, err := db.Exec(txCtx, `
		INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
		VALUES (?, gen_random_uuid(), ?, ?, ?, TRUE, NOW(), NOW())
		ON CONFLICT (tenant_id, user_id) WHERE user_id IS NOT NULL DO UPDATE
		SET kind = EXCLUDED.kind,
			display_name = EXCLUDED.display_name,
			is_active = EXCLUDED.is_active,
			updated_at = NOW()
	`, tenantID, models.AgentKindHuman, userID, displayName); err != nil {
		return fmt.Errorf("%s: upsert agent: %w", seederName, err)
	}

	if _, err := db.Exec(txCtx, "ALTER TABLE agents FORCE ROW LEVEL SECURITY"); err != nil {
		return fmt.Errorf("%s: restore agents force rls: %w", seederName, err)
	}

	return nil
}
