## Specification: TASK019
Add OpenCount int with json:"open_count" and no omitempty to ConversationInboxProp in handlers/conversations/index.go, changing inbox projections from no count field to an always-present integer defaulting to zero.
Implement loadInboxOpenCounts in handlers/conversations/index.go using one conversations query grouped by inbox_id, filtered by tenant_id, status="open", and the already loaded active inbox IDs under the existing RLS transaction.

Use `Select("inbox_id").SelectRaw("COUNT(*) AS count").GroupBy("inbox_id")` — not `Select("inbox_id", db.Raw(...))`. `db.Raw` returns `db.Expr` (db/query.go:175) while `Select` takes `...string` (db/query.go:230), so the latter does not compile; `SelectRaw` is at db/query.go:251, `GroupBy` at :1129, `WhereIn` at :657.
Map grouped counts onto the existing active inbox projections in handlers/conversations/index.go; preserve loadInboxes filtering on deleted_at IS NULL and skip the count query when no inbox IDs exist.