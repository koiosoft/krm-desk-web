## Specification: TASK002
Verify — and leave unchanged — that `auth.Session[models.User]` hydrates the persisted `locale`. **Verified against go.laravel.com v0.4.0: it already does.**

Hydration path (verified, no `Select` narrowing anywhere on it):

1. `bootstrap/app.go:35` — `m.Web.Append(auth.Session[models.User]{})`. The repo registers no custom `ModelUsers` provider, so the default applies.
2. `auth/guard.go:388` — `guard.load` reads the session user id and calls `g.users.Find(ctx, id)`.
3. `auth/users.go:73` — `ModelUsers.Find` → `model.Find[U](ctx, id)`.
4. `model/write.go:27` → `Builder.Find` → `Builder.one` (`model/query.go:658`) → `db.Query.First[T]`.
5. `db/read.go:223-224` — `if len(q.columns) == 0 { sb.WriteByte('*') }` → the emitted SQL is `select *`.

Consequence: adding `Locale *string` with `db:"locale"` to `models.User` (TASK001) is sufficient; **no guard or session change is required**. `models.User` carries no `db:` tags today, which is fine — the scan maps by column name.

Do not invent a column list, do not add a `ModelUsers` override, and do not add a per-request locale query. The end-to-end pinning test is INT002 in `handlers/locale/update_test.go`; it stands as a regression guard, not as a blocker.
