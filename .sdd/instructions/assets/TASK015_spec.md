## Specification: TASK015
Replace duplicated channel support and capability checks in handlers/inboxes/update.go with model-owned helpers, preserving existing update and safe configuration behavior.
Keep webhook_url restricted to whatsapp in handlers/inboxes/update.go and retain the existing has_secret boolean, soft-delete deleted_at contract, and unsupported-channel behavior without exposing secrets.
Keep handlers/inboxes/update.go dependent on models/ for canonical metadata without introducing import cycles or changing the /inboxes HTTP/Inertia contract.

Precedence: Requires TASK012 (canonical channel definitions in models/inbox.go) to be completed first.
