## Specification: TASK022
Extend resources/js/pages/Inboxes/Index.tsx with dedicated WhatsApp configuration fields and the exact webhook URL /webhooks/whatsapp/{tenant_uuid}/{inbox_uuid}.
Use secret-presence flags in resources/js/pages/Inboxes/Index.tsx and leave existing secrets unrevealed; submit blank or omitted secrets on edit without clearing stored values.
Keep the change to a minimal Inertia frontend slice in resources/js/pages/Inboxes/Index.tsx; do not add the deferred white-label, RBAC, or other channel features.