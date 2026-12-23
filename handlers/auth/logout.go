package auth

import (
	"net/http"

	laravelauth "go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/models"
	"app/services"
)

// Logout handles POST /logout by removing the session from the user's Redis
// session index, invalidating the session, and redirecting to /login.
func Logout(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	if user := models.CurrentUser(r); user != nil && user.ID > 0 && r.HasSession() {
		if sessionID := r.Session().ID(); sessionID != "" {
			if err := (services.SessionIndex{}).RevokeOne(r, user.ID, sessionID); err != nil {
				return web.Fail(err)
			}
		}
	}

	if err := laravelauth.Logout(r); err != nil {
		return web.Fail(err)
	}

	inertia.ClearHistory(r)

	return web.Redirect("/login")
}
