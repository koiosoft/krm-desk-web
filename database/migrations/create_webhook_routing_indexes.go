package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
)

func createWebhookRoutingIndexes(ctx context.Context) error {
	ddlStatements := []string{
		`CREATE TABLE webhook_tenants (
			tenant_id BIGINT PRIMARY KEY,
			tenant_uuid UUID NOT NULL,
			is_active BOOLEAN NOT NULL,
			CONSTRAINT webhook_tenants_tenant_uuid_unique UNIQUE (tenant_uuid),
			CONSTRAINT webhook_tenants_tenant_id_foreign FOREIGN KEY (tenant_id) REFERENCES tenants (id) ON DELETE CASCADE
		);`,
		`CREATE TABLE webhook_endpoints (
			inbox_id BIGINT PRIMARY KEY,
			tenant_id BIGINT NOT NULL,
			inbox_uuid UUID NOT NULL,
			channel TEXT NOT NULL,
			is_active BOOLEAN NOT NULL,
			deleted_at TIMESTAMPTZ NULL,
			CONSTRAINT webhook_endpoints_inbox_uuid_unique UNIQUE (inbox_uuid),
			CONSTRAINT webhook_endpoints_inbox_id_foreign FOREIGN KEY (inbox_id) REFERENCES inboxes (id) ON DELETE CASCADE,
			CONSTRAINT webhook_endpoints_tenant_id_foreign FOREIGN KEY (tenant_id) REFERENCES tenants (id) ON DELETE CASCADE
		);`,
		"CREATE INDEX webhook_endpoints_tenant_id_index ON webhook_endpoints (tenant_id);",
		`DO $$
		BEGIN
			IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'krm_app') THEN
				GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE webhook_tenants, webhook_endpoints TO krm_app;
			END IF;
		END
		$$;`,
		`CREATE OR REPLACE FUNCTION sync_webhook_tenant()
		RETURNS TRIGGER AS $$
		BEGIN
			INSERT INTO webhook_tenants (tenant_id, tenant_uuid, is_active)
			VALUES (NEW.id, NEW.uuid, NEW.is_active)
			ON CONFLICT (tenant_id) DO UPDATE
			SET tenant_uuid = EXCLUDED.tenant_uuid,
				is_active = EXCLUDED.is_active;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;`,
		`CREATE TRIGGER tenants_sync_webhook_tenant
		AFTER INSERT OR UPDATE ON tenants
		FOR EACH ROW
		EXECUTE FUNCTION sync_webhook_tenant();`,
		`CREATE OR REPLACE FUNCTION sync_webhook_endpoint()
		RETURNS TRIGGER AS $$
		BEGIN
			INSERT INTO webhook_endpoints (inbox_id, tenant_id, inbox_uuid, channel, is_active, deleted_at)
			VALUES (NEW.id, NEW.tenant_id, NEW.uuid, NEW.channel, NEW.is_active, NEW.deleted_at)
			ON CONFLICT (inbox_id) DO UPDATE
			SET tenant_id = EXCLUDED.tenant_id,
				inbox_uuid = EXCLUDED.inbox_uuid,
				channel = EXCLUDED.channel,
				is_active = EXCLUDED.is_active,
				deleted_at = EXCLUDED.deleted_at;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;`,
		`CREATE TRIGGER inboxes_sync_webhook_endpoint
		AFTER INSERT OR UPDATE ON inboxes
		FOR EACH ROW
		EXECUTE FUNCTION sync_webhook_endpoint();`,
	}

	for _, stmt := range ddlStatements {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("create webhook routing indexes (%s): %w", stmt, err)
		}
	}

	return db.Transaction(ctx, func(txCtx context.Context) error {
		// Suspend FORCE RLS inside this transaction so the table owner can backfill across all tenants.
		backfillStatements := []string{
			"ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY;",
			"ALTER TABLE inboxes NO FORCE ROW LEVEL SECURITY;",
			`INSERT INTO webhook_tenants (tenant_id, tenant_uuid, is_active)
			SELECT t.id, t.uuid, t.is_active
			FROM tenants t
			ON CONFLICT (tenant_id) DO UPDATE
			SET tenant_uuid = EXCLUDED.tenant_uuid,
				is_active = EXCLUDED.is_active;`,
			`INSERT INTO webhook_endpoints (inbox_id, tenant_id, inbox_uuid, channel, is_active, deleted_at)
			SELECT i.id, i.tenant_id, i.uuid, i.channel, i.is_active, i.deleted_at
			FROM inboxes i
			ON CONFLICT (inbox_id) DO UPDATE
			SET tenant_id = EXCLUDED.tenant_id,
				inbox_uuid = EXCLUDED.inbox_uuid,
				channel = EXCLUDED.channel,
				is_active = EXCLUDED.is_active,
				deleted_at = EXCLUDED.deleted_at;`,
			"ALTER TABLE inboxes FORCE ROW LEVEL SECURITY;",
			"ALTER TABLE tenants FORCE ROW LEVEL SECURITY;",
		}

		for _, stmt := range backfillStatements {
			if _, err := db.Exec(txCtx, stmt); err != nil {
				return fmt.Errorf("backfill webhook routing indexes (%s): %w", stmt, err)
			}
		}

		return nil
	})
}
