## Specification: TASK030
Add resources/js/pages/Inboxes/Index.tsx with tenant inbox listing, create and edit forms, channel selection, email-specific fields, toggle, rotate-secret, and soft-delete controls connected to the specified routes.
Display has_secret and the read-only webhook_url in resources/js/pages/Inboxes/Index.tsx without rendering encrypted_config or stored webhook_secret; show revealed_webhook_secret only when provided by one-time flash.
Make edit submissions in resources/js/pages/Inboxes/Index.tsx omit config when the user is not replacing it so existing encrypted configuration is preserved.
Use semantic CSS custom properties and shadcn/ui primitives in resources/js/pages/Inboxes/Index.tsx, with validation feedback for 422 responses and no hardcoded brand colors.