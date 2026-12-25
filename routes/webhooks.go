package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/webhook"
)

// Webhooks registers public, stateless webhook routes at the root router
// without the /api prefix, web middleware, sessions, CSRF, auth, or
// TenantContextTx.
func Webhooks(route *routing.Router, _ *config.Config) {
	route.Prefix("/webhooks").JSON().Group(func(route *routing.Router) {
		route.Get("/{channel}/{tenant_uuid}/{inbox_uuid}", webhook.Verify)
		route.Post("/{channel}/{tenant_uuid}/{inbox_uuid}", webhook.Receive).
			Limits(web.Limits{Body: webhook.MaxBodyBytes, Fields: web.NoLimit})
	})
}
