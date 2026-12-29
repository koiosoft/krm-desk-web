package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
)

func addAIModelsTimeoutMSCheck(ctx context.Context) error {
	stmt := `DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1
			FROM pg_constraint
			WHERE conname = 'ai_models_timeout_ms_positive_check'
			  AND conrelid = 'ai_models'::regclass
			  AND contype = 'c'
		) THEN
			ALTER TABLE ai_models
				ADD CONSTRAINT ai_models_timeout_ms_positive_check
				CHECK (timeout_ms IS NULL OR timeout_ms > 0);
		END IF;
	END
	$$;`

	if _, err := db.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("add ai_models timeout_ms check constraint: %w", err)
	}

	return nil
}
