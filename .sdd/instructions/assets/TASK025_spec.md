## Specification: TASK025
Add GET and POST /inboxes, PUT and DELETE /inboxes/{uuid}, POST /inboxes/{uuid}/toggle, and POST /inboxes/{uuid}/rotate-secret in routes/web.go.
Add GET and POST /conversations, GET /conversations/{uuid}, POST /conversations/{uuid}/messages, POST /conversations/{uuid}/status, POST /conversations/{uuid}/typing, and the local/testing-only POST /conversations/{uuid}/simulate-inbound in routes/web.go.
Add POST /presence/heartbeat and POST /presence/disconnect in routes/web.go; protect every messaging and presence route with auth and TenantContextTx, and retain CSRF protection on mutations.
Keep typing and presence routes wired to JSON handlers in routes/web.go rather than Inertia responses, and register no real external webhook integrations.