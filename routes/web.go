package routes

import (
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/attachment"
	authhandlers "app/handlers/auth"
	"app/handlers/conversations"
	"app/handlers/dashboard"
	"app/handlers/inboxes"
	"app/handlers/locale"
	"app/handlers/presence"
	"app/handlers/tenant_switch"
	"app/handlers/welcome"
	"app/middleware"
)

func Web(route *routing.Router, cfg *config.Config) {
	route.Get("/", welcome.Show)

	route.Middleware(auth.RedirectIfAuthenticated{}).Group(func(route *routing.Router) {
		route.Get("/login", authhandlers.Login).Name("login")
		route.Post("/login", authhandlers.Login)
	})

	route.Middleware(auth.Authenticate{}).Group(func(route *routing.Router) {
		route.Post("/logout", authhandlers.Logout).Name("logout")
		route.Post("/tenant/switch", tenant_switch.Switch).Name("tenant.switch")
		route.Post("/locale", locale.Update).Name("locale.update")
		if cfg.App.Env == config.Local || cfg.App.Env == config.Testing {
			route.Post("/conversations/{uuid}/simulate-inbound", conversations.SimulateInbound).Name("conversations.simulate_inbound").Where("uuid", routing.UUID)
		}
	})

	route.Middleware(auth.Authenticate{}, middleware.TenantContextTx{}).Group(func(route *routing.Router) {
		route.Get("/dashboard", dashboard.Show).Name("dashboard")
		route.Get("/attachments/{uuid}", attachment.Show).Name("attachments.show").Where("uuid", routing.UUID)
		route.Get("/conversations", conversations.Index).Name("conversations.index")
		route.Post("/conversations", conversations.Store).Name("conversations.store")
		route.Get("/conversations/{uuid}", conversations.Show).Name("conversations.show").Where("uuid", routing.UUID)
		route.Post("/conversations/{uuid}/messages", conversations.StoreMessage).Name("conversations.messages.store").Where("uuid", routing.UUID)
		route.Post("/conversations/{uuid}/status", conversations.UpdateStatus).Name("conversations.status").Where("uuid", routing.UUID)
		route.Post("/conversations/{uuid}/typing", conversations.Typing).Name("conversations.typing").Where("uuid", routing.UUID)
		route.Post("/conversations/{uuid}/take-control", conversations.TakeControl).Name("conversations.take_control").Where("uuid", routing.UUID)
		route.Post("/conversations/{uuid}/return-to-ai", conversations.ReturnToAI).Name("conversations.return_to_ai").Where("uuid", routing.UUID)
		route.Post("/conversations/{uuid}/assign", conversations.Assign).Name("conversations.assign").Where("uuid", routing.UUID)
		route.Post("/conversations/{uuid}/read", conversations.MarkRead).Name("conversations.read").Where("uuid", routing.UUID)
		route.Get("/inboxes", inboxes.Index).Name("inboxes.index")
		route.Post("/inboxes", inboxes.Store).Name("inboxes.store")
		route.Put("/inboxes/{uuid}", inboxes.Update).Name("inboxes.update").Where("uuid", routing.UUID)
		route.Post("/inboxes/{uuid}/toggle", inboxes.Toggle).Name("inboxes.toggle").Where("uuid", routing.UUID)
		route.Delete("/inboxes/{uuid}", inboxes.Destroy).Name("inboxes.destroy").Where("uuid", routing.UUID)
		route.Post("/inboxes/{uuid}/rotate-secret", inboxes.RotateSecret).Name("inboxes.rotate_secret").Where("uuid", routing.UUID)
		route.Post("/presence/heartbeat", presence.Heartbeat).Name("presence.heartbeat")
		route.Post("/presence/disconnect", presence.Disconnect).Name("presence.disconnect")
		route.Post("/presence/availability", presence.Availability).Name("presence.availability")
	})

	route.Fallback(func(*web.Request) *web.Response {
		return web.Abort(http.StatusNotFound)
	})
}
