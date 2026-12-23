package feature_test

import (
	"context"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/services"
	"app/tests"
)

func seedContactResolverFixture(t *testing.T, ctx context.Context) tenantFixture {
	t.Helper()

	fix := seedTenantContextFixture(t, ctx)

	// Allow krm_app to allocate contacts.id from the sequence in the ephemeral test database.
	if _, err := db.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatalf("reset role: %v", err)
	}
	if _, err := db.Exec(ctx, "GRANT USAGE, SELECT ON SEQUENCE contacts_id_seq TO krm_app"); err != nil {
		t.Fatalf("grant contacts_id_seq to krm_app: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}

	return fix
}

func TestContactResolverCreatesAndResolvesByNormalizedEmailAndPhone(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedContactResolverFixture(t, ctx)

	var tc services.TenantContext
	var resolver services.ContactResolver

	var created models.Contact
	err := tc.WithTenantTx(ctx, fix.tenantAID, fix.userAID, func(txCtx context.Context) error {
		var err error
		created, err = resolver.ResolveOrCreate(txCtx, fix.tenantAID, services.ContactInput{
			Name:  "Alice",
			Email: new("  Alice@Example.COM "),
			Phone: new("  +15550101  "),
		})
		return err
	})
	if err != nil {
		t.Fatalf("first ResolveOrCreate failed: %v", err)
	}

	if created.ID <= 0 || created.UUID == "" {
		t.Fatalf("expected persisted ID and UUID, got %+v", created)
	}
	if created.Email == nil || *created.Email != "alice@example.com" {
		t.Fatalf("expected normalized email alice@example.com, got %v", created.Email)
	}
	if created.Phone == nil || *created.Phone != "+15550101" {
		t.Fatalf("expected normalized phone +15550101, got %v", created.Phone)
	}

	// Second lookup by normalized email only should return the existing row without inserting.
	err = tc.WithTenantTx(ctx, fix.tenantAID, fix.userAID, func(txCtx context.Context) error {
		resolvedByEmail, err := resolver.ResolveOrCreate(txCtx, fix.tenantAID, services.ContactInput{
			Name:  "Alice Duplicate",
			Email: new("ALICE@example.com"),
		})
		if err != nil {
			return err
		}
		if resolvedByEmail.ID != created.ID || resolvedByEmail.UUID != created.UUID {
			t.Fatalf("expected existing contact %d (%s), got %+v", created.ID, created.UUID, resolvedByEmail)
		}

		// Lookup by normalized phone only should also return the existing row without inserting.
		resolvedByPhone, err := resolver.ResolveOrCreate(txCtx, fix.tenantAID, services.ContactInput{
			Name:  "Alice Phone",
			Phone: new(" +15550101 "),
		})
		if err != nil {
			return err
		}
		if resolvedByPhone.ID != created.ID || resolvedByPhone.UUID != created.UUID {
			t.Fatalf("expected existing contact %d (%s), got %+v", created.ID, created.UUID, resolvedByPhone)
		}

		contacts, err := model.Query[models.Contact]().Get(txCtx)
		if err != nil {
			return err
		}
		// Seed fixture creates 1 contact ("Contact A") + 1 created here = 2.
		if len(contacts) != 2 {
			t.Fatalf("expected 2 contacts in tenant A, got %d", len(contacts))
		}

		return nil
	})
	if err != nil {
		t.Fatalf("idempotent lookup failed: %v", err)
	}
}

func TestContactResolverTreatsEmptyEmailAndPhoneAsNil(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedContactResolverFixture(t, ctx)

	var tc services.TenantContext
	var resolver services.ContactResolver

	err := tc.WithTenantTx(ctx, fix.tenantAID, fix.userAID, func(txCtx context.Context) error {
		first, err := resolver.ResolveOrCreate(txCtx, fix.tenantAID, services.ContactInput{
			Name:  "No Identifiers 1",
			Email: new("   "),
			Phone: new(""),
		})
		if err != nil {
			return err
		}
		if first.Email != nil || first.Phone != nil {
			t.Fatalf("expected nil email and phone, got email=%v phone=%v", first.Email, first.Phone)
		}

		second, err := resolver.ResolveOrCreate(txCtx, fix.tenantAID, services.ContactInput{
			Name:  "No Identifiers 2",
			Email: new(""),
			Phone: new("  \t "),
		})
		if err != nil {
			return err
		}
		if second.Email != nil || second.Phone != nil {
			t.Fatalf("expected nil email and phone, got email=%v phone=%v", second.Email, second.Phone)
		}
		if second.ID == first.ID || second.UUID == first.UUID {
			t.Fatalf("expected distinct contacts when email and phone normalize to nil")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("empty identifier test failed: %v", err)
	}
}

func TestContactResolverEnforcesTenantRLSAndGuards(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedContactResolverFixture(t, ctx)

	var tc services.TenantContext
	var resolver services.ContactResolver

	if _, err := resolver.ResolveOrCreate(ctx, 0, services.ContactInput{Name: "Bad"}); err == nil {
		t.Fatal("expected error for non-positive tenantID")
	}
	if _, err := resolver.ResolveOrCreate(db.Outside(ctx), fix.tenantAID, services.ContactInput{Name: "Outside Tx"}); err == nil {
		t.Fatal("expected error when called outside a transaction")
	}

	// Active transaction with app.current_tenant_id unset or empty must fail before lookups/inserts.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		_, err := resolver.ResolveOrCreate(txCtx, fix.tenantAID, services.ContactInput{
			Name:  "Unset Tenant",
			Email: new("unset@example.com"),
		})
		if err == nil {
			t.Fatal("expected error when app.current_tenant_id is unset")
		}
		if !strings.Contains(err.Error(), "app.current_tenant_id") {
			t.Fatalf("expected error mentioning app.current_tenant_id, got %v", err)
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
			return err
		}
		_, err = resolver.ResolveOrCreate(txCtx, fix.tenantAID, services.ContactInput{
			Name:  "Empty Tenant",
			Email: new("empty@example.com"),
		})
		if err == nil {
			t.Fatal("expected error when app.current_tenant_id is empty")
		}
		if !strings.Contains(err.Error(), "app.current_tenant_id") {
			t.Fatalf("expected error mentioning app.current_tenant_id, got %v", err)
		}

		return nil
	}); err != nil {
		t.Fatalf("unset/empty tenant transaction setup failed: %v", err)
	}

	// Same email across two tenants creates separate tenant-isolated contacts.
	var contactA, contactB models.Contact
	if err := tc.WithTenantTx(ctx, fix.tenantAID, fix.userAID, func(txCtx context.Context) error {
		var err error
		contactA, err = resolver.ResolveOrCreate(txCtx, fix.tenantAID, services.ContactInput{
			Name:  "Shared Email A",
			Email: new("shared@example.com"),
		})
		return err
	}); err != nil {
		t.Fatalf("tenant A ResolveOrCreate failed: %v", err)
	}

	if err := tc.WithTenantTx(ctx, fix.tenantBID, fix.userBID, func(txCtx context.Context) error {
		var err error
		contactB, err = resolver.ResolveOrCreate(txCtx, fix.tenantBID, services.ContactInput{
			Name:  "Shared Email B",
			Email: new("shared@example.com"),
		})
		if err != nil {
			return err
		}

		// Attempting to create a contact for tenant A while scoped to tenant B must fail RLS.
		if _, err := resolver.ResolveOrCreate(txCtx, fix.tenantAID, services.ContactInput{
			Name:  "Cross Tenant",
			Email: new("cross@example.com"),
		}); err == nil {
			t.Fatal("expected RLS error for cross-tenant insert")
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant B ResolveOrCreate failed: %v", err)
	}

	if contactA.ID == contactB.ID || contactA.TenantID == contactB.TenantID {
		t.Fatalf("expected distinct contacts per tenant, got A=%+v B=%+v", contactA, contactB)
	}
}
