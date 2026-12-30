package bootstrap

import (
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/commands"
	appconfig "app/config"
	"app/database/migrations"
	"app/database/schema"
	"app/database/seeders"
	"app/jobs"
	"app/listeners"
	"app/models"
	"app/resources"
	"app/routes"
	"app/services"
)

func Options() laravel.Options {
	return laravel.Options{
		Routes: laravel.Routes{
			Web:      routes.Web,
			API:      routes.API,
			Bare:     routes.Webhooks,
			Channels: routes.Channels,
			Health:   "/up",
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			m.Web.Append(auth.Session[models.User]{})

			m.Web.Append(inertia.Middleware{
				Share:     share,
				ErrorPage: "Error",
			})
		},
		Views: resources.Views,

		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Seeders:    seeders.All,

		Commands:  commands.All,
		Schedule:  commands.Schedule,
		Listeners: listeners.All,
		Jobs:      jobs.All,

		Register: func(app *laravel.Registrar) error {
			if err := appconfig.RegisterMedia(app); err != nil {
				return err
			}
			return appconfig.RegisterAutomation(app)
		},
		Services: laravel.BuildServices(services.New),
	}
}

type sharedUser struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func share(r *web.Request) (inertia.Props, error) {
	var authUser any
	if user := models.CurrentUser(r); user != nil {
		authUser = sharedUser{
			Name:  user.Name,
			Email: user.Email,
		}
	}

	return inertia.Props{
		"name":      config.From(r).App.Name,
		"auth.user": authUser,
		"status":    r.Session().Get("status"),
	}, nil
}
