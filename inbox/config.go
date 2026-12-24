package inbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/models"
)

// RevealedWebhookSecretFlashKey is the one-time Inertia flash key used to
// expose a newly created or rotated webhook secret plaintext.
const RevealedWebhookSecretFlashKey = "revealed_webhook_secret"

const webhookSecretBytes = 32

// Config holds the plaintext channel configuration map encrypted into
// models.Inbox.EncryptedConfig.
type Config map[string]any

// ConfigUpdate distinguishes an omitted configuration field from a supplied
// one during partial updates. When Present is false, existing
// encrypted_config is preserved.
type ConfigUpdate = validation.Sometimes[Config]

// OmittedConfig returns a ConfigUpdate representing an omitted configuration.
func OmittedConfig() ConfigUpdate {
	return ConfigUpdate{Present: false}
}

// SuppliedConfig returns a ConfigUpdate representing an explicitly supplied
// configuration payload.
func SuppliedConfig(cfg Config) ConfigUpdate {
	return ConfigUpdate{Value: cfg, Present: true}
}

// Create generates a webhook secret, encrypts cfg and the secret with APP_KEY,
// persists only the encrypted forms on target, and flashes the plaintext secret
// to the one-time revealed_webhook_secret flash when ctx is a *web.Request
// with an active session.
func Create(ctx context.Context, target *models.Inbox, cfg Config) (string, error) {
	plaintext, err := PrepareCreate(ctx, target, cfg)
	if err != nil {
		return "", err
	}

	if err := model.Create(ctx, target); err != nil {
		return "", err
	}

	maybeFlashWebhookSecret(ctx, plaintext)

	return plaintext, nil
}

// UpdateConfig persists an updated encrypted_config on target when update was
// supplied, leaving target.EncryptedConfig untouched when update was omitted.
func UpdateConfig(ctx context.Context, target *models.Inbox, update ConfigUpdate) error {
	if ctx == nil {
		return errors.New("inbox: context is required")
	}
	if target == nil {
		return errors.New("inbox: model is required")
	}
	if !update.Present {
		return nil
	}

	encrypted, err := EncryptConfig(ctx, update.Value)
	if err != nil {
		return err
	}

	return model.Update(ctx, target, db.Values{"encrypted_config": encrypted})
}

// RotateWebhookSecret generates a new webhook secret, persists only its
// encrypted form on target, and flashes the new plaintext secret to the
// one-time revealed_webhook_secret flash when ctx is a *web.Request with an
// active session.
func RotateWebhookSecret(ctx context.Context, target *models.Inbox) (string, error) {
	if ctx == nil {
		return "", errors.New("inbox: context is required")
	}
	if target == nil {
		return "", errors.New("inbox: model is required")
	}

	plaintext, encrypted, err := newEncryptedWebhookSecret(ctx)
	if err != nil {
		return "", err
	}

	if err := model.Update(ctx, target, db.Values{"webhook_secret": encrypted}); err != nil {
		return "", err
	}

	maybeFlashWebhookSecret(ctx, plaintext)

	return plaintext, nil
}

// ReencryptSecrets decrypts target.EncryptedConfig and target.WebhookSecret
// using APP_KEY or APP_PREVIOUS_KEYS and persists both re-encrypted with the
// current APP_KEY.
func ReencryptSecrets(ctx context.Context, target *models.Inbox) error {
	encCfg, encSecret, err := reencryptValues(ctx, target)
	if err != nil {
		return err
	}

	return model.Update(ctx, target, db.Values{
		"encrypted_config": encCfg,
		"webhook_secret":   encSecret,
	})
}

// FlashRevealedWebhookSecret stores plaintext in the one-time Inertia flash
// payload under RevealedWebhookSecretFlashKey.
func FlashRevealedWebhookSecret(r *web.Request, plaintext string) error {
	if r == nil {
		return errors.New("inbox: request is required")
	}
	if plaintext == "" {
		return errors.New("inbox: webhook secret must not be empty")
	}
	if !r.HasSession() {
		return errors.New("inbox: session is required to flash revealed webhook secret")
	}

	inertia.Flash(r, RevealedWebhookSecretFlashKey, plaintext)

	return nil
}

// PrepareCreate generates a webhook secret and populates target.EncryptedConfig
// and target.WebhookSecret with their encrypted forms without writing to the
// database.
func PrepareCreate(ctx context.Context, target *models.Inbox, cfg Config) (string, error) {
	if ctx == nil {
		return "", errors.New("inbox: context is required")
	}
	if target == nil {
		return "", errors.New("inbox: model is required")
	}

	encCfg, err := EncryptConfig(ctx, cfg)
	if err != nil {
		return "", err
	}

	plaintext, encSecret, err := newEncryptedWebhookSecret(ctx)
	if err != nil {
		return "", err
	}

	target.EncryptedConfig = encCfg
	target.WebhookSecret = encSecret

	return plaintext, nil
}

// ApplyConfigUpdate updates target.EncryptedConfig in memory only when update
// was supplied (update.Present == true), preserving target.EncryptedConfig when
// omitted. It reports whether target.EncryptedConfig was updated.
func ApplyConfigUpdate(ctx context.Context, target *models.Inbox, update ConfigUpdate) (bool, error) {
	if ctx == nil {
		return false, errors.New("inbox: context is required")
	}
	if target == nil {
		return false, errors.New("inbox: model is required")
	}
	if !update.Present {
		return false, nil
	}

	encrypted, err := EncryptConfig(ctx, update.Value)
	if err != nil {
		return false, err
	}

	target.EncryptedConfig = encrypted

	return true, nil
}

// ResolveConfigUpdate returns the ciphertext to store on an inbox update. When
// update is omitted (Present is false), existingEncrypted is returned
// unchanged; otherwise the supplied configuration is encrypted with APP_KEY.
func ResolveConfigUpdate(ctx context.Context, existingEncrypted string, update ConfigUpdate) (string, error) {
	if ctx == nil {
		return "", errors.New("inbox: context is required")
	}
	if !update.Present {
		return existingEncrypted, nil
	}

	return EncryptConfig(ctx, update.Value)
}

// PrepareRotateWebhookSecret generates a new webhook secret and updates
// target.WebhookSecret in memory with its encrypted form without writing to
// the database.
func PrepareRotateWebhookSecret(ctx context.Context, target *models.Inbox) (string, error) {
	if ctx == nil {
		return "", errors.New("inbox: context is required")
	}
	if target == nil {
		return "", errors.New("inbox: model is required")
	}

	plaintext, encrypted, err := newEncryptedWebhookSecret(ctx)
	if err != nil {
		return "", err
	}

	target.WebhookSecret = encrypted

	return plaintext, nil
}

// PrepareReencryptSecrets decrypts target.EncryptedConfig and
// target.WebhookSecret using APP_KEY or APP_PREVIOUS_KEYS and stores both
// re-encrypted under the current APP_KEY on target without writing to the
// database.
func PrepareReencryptSecrets(ctx context.Context, target *models.Inbox) error {
	encCfg, encSecret, err := reencryptValues(ctx, target)
	if err != nil {
		return err
	}

	target.EncryptedConfig = encCfg
	target.WebhookSecret = encSecret

	return nil
}

// EncryptConfig encrypts cfg with the application's current APP_KEY via
// go.laravel.com/crypt. A nil map is normalized to an empty JSON object.
func EncryptConfig(ctx context.Context, cfg Config) (string, error) {
	if ctx == nil {
		return "", errors.New("inbox: context is required")
	}
	if cfg == nil {
		cfg = Config{}
	}

	encrypted, err := crypt.Encrypt(ctx, cfg)
	if err != nil {
		return "", fmt.Errorf("inbox: encrypt config: %w", err)
	}

	return encrypted, nil
}

// DecryptConfig decrypts an encrypted_config payload using APP_KEY and any
// rotated keys in APP_PREVIOUS_KEYS via go.laravel.com/crypt.
func DecryptConfig(ctx context.Context, encrypted string) (Config, error) {
	if ctx == nil {
		return nil, errors.New("inbox: context is required")
	}

	cfg, err := crypt.Decrypt[Config](ctx, encrypted)
	if err != nil {
		return nil, fmt.Errorf("inbox: decrypt config: %w", err)
	}
	if cfg == nil {
		cfg = Config{}
	}

	return cfg, nil
}

// GenerateWebhookSecret generates a new cryptographically random plaintext
// webhook secret.
func GenerateWebhookSecret() (string, error) {
	buf := make([]byte, webhookSecretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("inbox: generate webhook secret: %w", err)
	}

	return hex.EncodeToString(buf), nil
}

// EncryptWebhookSecret encrypts a plaintext webhook secret with the
// application's current APP_KEY via go.laravel.com/crypt.
func EncryptWebhookSecret(ctx context.Context, plaintext string) (string, error) {
	if ctx == nil {
		return "", errors.New("inbox: context is required")
	}
	if plaintext == "" {
		return "", errors.New("inbox: webhook secret must not be empty")
	}

	encrypted, err := crypt.EncryptString(ctx, plaintext)
	if err != nil {
		return "", fmt.Errorf("inbox: encrypt webhook secret: %w", err)
	}

	return encrypted, nil
}

// DecryptWebhookSecret decrypts an encrypted webhook_secret payload using
// APP_KEY and any rotated keys in APP_PREVIOUS_KEYS via go.laravel.com/crypt.
func DecryptWebhookSecret(ctx context.Context, encrypted string) (string, error) {
	if ctx == nil {
		return "", errors.New("inbox: context is required")
	}

	plaintext, err := crypt.DecryptString(ctx, encrypted)
	if err != nil {
		return "", fmt.Errorf("inbox: decrypt webhook secret: %w", err)
	}

	return plaintext, nil
}

func newEncryptedWebhookSecret(ctx context.Context) (string, string, error) {
	plaintext, err := GenerateWebhookSecret()
	if err != nil {
		return "", "", err
	}

	encrypted, err := EncryptWebhookSecret(ctx, plaintext)
	if err != nil {
		return "", "", err
	}

	return plaintext, encrypted, nil
}

func reencryptValues(ctx context.Context, target *models.Inbox) (string, string, error) {
	if ctx == nil {
		return "", "", errors.New("inbox: context is required")
	}
	if target == nil {
		return "", "", errors.New("inbox: model is required")
	}

	cfg, err := DecryptConfig(ctx, target.EncryptedConfig)
	if err != nil {
		return "", "", err
	}

	secret, err := DecryptWebhookSecret(ctx, target.WebhookSecret)
	if err != nil {
		return "", "", err
	}

	encCfg, err := EncryptConfig(ctx, cfg)
	if err != nil {
		return "", "", err
	}

	encSecret, err := EncryptWebhookSecret(ctx, secret)
	if err != nil {
		return "", "", err
	}

	return encCfg, encSecret, nil
}

func maybeFlashWebhookSecret(ctx context.Context, plaintext string) {
	r, ok := ctx.(*web.Request)
	if !ok || r == nil || !r.HasSession() {
		return
	}

	inertia.Flash(r, RevealedWebhookSecretFlashKey, plaintext)
}
