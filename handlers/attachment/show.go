package attachment

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"strings"
	"sync"

	laravelauth "go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	appconfig "app/config"
	"app/middleware"
	"app/models"
	"app/services"
)

// Show handles GET /attachments/{uuid} inside an authenticated, tenant-scoped
// RLS transaction, streaming private attachment bytes through MediaStorage.
func Show(r *web.Request) *web.Response {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	user := models.CurrentUser(r)
	if user == nil || user.ID <= 0 || !r.HasSession() {
		return web.Redirect("/login")
	}

	activeTenantID, ok := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
	if !ok || activeTenantID <= 0 {
		return web.Redirect("/login")
	}

	attachmentUUID := r.PathValue("uuid")
	if !routing.UUID(attachmentUUID) {
		return web.Abort(http.StatusNotFound)
	}

	var (
		att          models.Attachment
		unauthorized bool
		notFound     bool
	)

	err := runInTenantTx(r, activeTenantID, user.ID, func(txCtx context.Context) error {
		allowed, authErr := hasActiveMembership(txCtx, activeTenantID, user.ID)
		if authErr != nil {
			return authErr
		}
		if !allowed {
			unauthorized = true
			return nil
		}

		found, findErr := model.Query[models.Attachment]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("uuid", attachmentUUID).
			First(txCtx)
		if findErr != nil {
			if db.IsNotFound(findErr) {
				notFound = true
				return nil
			}
			return findErr
		}

		att = found
		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	if unauthorized {
		return invalidateAndRedirect(r, user.ID)
	}
	if notFound {
		return web.Abort(http.StatusNotFound)
	}

	if att.Status != models.AttachmentStatusReady || strings.TrimSpace(att.StoragePath) == "" {
		return web.Abort(http.StatusNotFound)
	}

	storage, err := resolveMediaStorage(r, att.StorageDisk)
	if err != nil {
		return web.Fail(err)
	}

	reader, err := storage.Open(r, att.StoragePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
			return web.Abort(http.StatusNotFound)
		}
		return web.Fail(err)
	}

	var closeOnce sync.Once
	closeReader := func() {
		closeOnce.Do(func() {
			_ = reader.Close()
		})
	}
	// Guarantee closure on HEAD requests or client disconnects where the stream callback may not run.
	r.AfterResponse(closeReader)

	return web.Stream(func(w io.Writer) error {
		defer closeReader()
		_, copyErr := io.Copy(w, reader)
		return copyErr
	}).
		WithHeader("Content-Type", safeContentType(att.MimeType)).
		WithHeader("Content-Disposition", services.AttachmentContentDisposition(att.OriginalFilename)).
		WithHeader("X-Content-Type-Options", "nosniff").
		WithHeader("Cache-Control", "private, no-store")
}

func runInTenantTx(r *web.Request, tenantID, userID int64, fn func(txCtx context.Context) error) error {
	if db.InTransaction(r) {
		return fn(r)
	}

	return (services.TenantContext{}).WithTenantTx(r, tenantID, userID, fn)
}

func hasActiveMembership(ctx context.Context, tenantID, userID int64) (bool, error) {
	_, err := model.Query[models.Tenant]().
		WhereEq("id", tenantID).
		WhereEq("is_active", true).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	_, err = model.Query[models.TenantUser]().
		WhereEq("tenant_id", tenantID).
		WhereEq("user_id", userID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	return true, nil
}

func resolveMediaStorage(ctx context.Context, storageDisk string) (services.MediaStorage, error) {
	disk := strings.ToLower(strings.TrimSpace(storageDisk))
	mediaCfg := lookupMediaConfig(ctx)
	if mediaCfg != nil {
		configuredDisk := strings.ToLower(strings.TrimSpace(mediaCfg.Disk))
		if disk == "" || disk == configuredDisk {
			if mediaCfg.Storage != nil {
				return mediaCfg.Storage, nil
			}
			return mediaCfg.NewMediaStorage()
		}
		return services.NewMediaStorage(disk, mediaCfg.LocalRootDir)
	}

	return services.NewMediaStorage(disk, "")
}

func lookupMediaConfig(ctx context.Context) (cfg *appconfig.Media) {
	defer func() {
		if recover() != nil {
			cfg = nil
		}
	}()

	return appconfig.MediaFrom(ctx)
}

func safeContentType(rawMIME string) string {
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(rawMIME))
	if err != nil {
		return "application/octet-stream"
	}

	base := strings.ToLower(strings.TrimSpace(mediaType))
	switch base {
	case "", "text/html", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml":
		return "application/octet-stream"
	default:
		return base
	}
}

func invalidateAndRedirect(r *web.Request, userID int64) *web.Response {
	if config.From(r).Session.Driver == "redis" && r.HasSession() {
		if sessionID := r.Session().ID(); sessionID != "" {
			if err := (services.SessionIndex{}).RevokeOne(r, userID, sessionID); err != nil {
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
