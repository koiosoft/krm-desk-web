## Specification: TASK014
Replace duplicated supported-channel lists and capability literal checks in handlers/inboxes/index.go and handlers/inboxes/store.go with model-owned channel helpers.
Preserve existing /inboxes HTTP/Inertia contracts in handlers/inboxes/index.go and handlers/inboxes/store.go: expose webhook_url only for whatsapp, retain has_secret as a boolean, preserve deleted_at, and never expose encrypted configuration or secrets.
Preserve unsupported-channel validation behavior in handlers/inboxes/store.go while sourcing channel support from models/ rather than introducing a reverse dependency through inbox/.

Precedence: Requires TASK012 (canonical channel definitions in models/inbox.go) to be completed first.
