package inbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	appconfig "app/config"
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

// WhatsAppConfig holds the Meta WhatsApp Cloud API credentials and identifiers
// encrypted into models.Inbox.EncryptedConfig for whatsapp inboxes.
type WhatsAppConfig struct {
	PhoneNumberID string `json:"phone_number_id"`
	AccessToken   string `json:"access_token"`
	VerifyToken   string `json:"verify_token"`
	WABAID        string `json:"waba_id,omitempty"`
	APIVersion    string `json:"api_version,omitempty"`
	AppSecret     string `json:"app_secret,omitempty"`
}

// Rules validates required and optional WhatsApp configuration fields.
func (c *WhatsAppConfig) Rules() validation.Rules {
	return validation.For(c,
		rule.Field(&c.PhoneNumberID, rule.Required, rule.Max(255)),
		rule.Field(&c.AccessToken, rule.Required, rule.Max(4096)),
		rule.Field(&c.VerifyToken, rule.Required, rule.Max(512)),
		rule.Field(&c.WABAID, rule.Max(255)),
		rule.Field(&c.APIVersion, rule.Max(32), WhatsAppAPIVersionRule{}),
		rule.Field(&c.AppSecret, rule.Max(512)),
	)
}

// Normalize trims surrounding whitespace from all WhatsApp configuration fields.
func (c *WhatsAppConfig) Normalize() {
	if c == nil {
		return
	}

	c.PhoneNumberID = strings.TrimSpace(c.PhoneNumberID)
	c.AccessToken = strings.TrimSpace(c.AccessToken)
	c.VerifyToken = strings.TrimSpace(c.VerifyToken)
	c.WABAID = strings.TrimSpace(c.WABAID)
	c.APIVersion = strings.TrimSpace(c.APIVersion)
	c.AppSecret = strings.TrimSpace(c.AppSecret)
}

// PublicResponse returns a sanitized WhatsApp configuration summary containing
// only non-secret identifiers and boolean presence flags.
func (c WhatsAppConfig) PublicResponse() models.WhatsAppConfigResponse {
	return models.WhatsAppConfigResponse{
		PhoneNumberID:  strings.TrimSpace(c.PhoneNumberID),
		WABAID:         strings.TrimSpace(c.WABAID),
		APIVersion:     strings.TrimSpace(c.APIVersion),
		HasAccessToken: strings.TrimSpace(c.AccessToken) != "",
		HasVerifyToken: strings.TrimSpace(c.VerifyToken) != "",
		HasAppSecret:   strings.TrimSpace(c.AppSecret) != "",
	}
}

// WhatsAppConfigUpdate represents a partial update for WhatsApp configuration.
// Omitted or empty secret fields preserve previously encrypted secrets.
type WhatsAppConfigUpdate struct {
	PhoneNumberID validation.Sometimes[*string] `json:"phone_number_id"`
	AccessToken   validation.Sometimes[*string] `json:"access_token"`
	VerifyToken   validation.Sometimes[*string] `json:"verify_token"`
	WABAID        validation.Sometimes[*string] `json:"waba_id"`
	APIVersion    validation.Sometimes[*string] `json:"api_version"`
	AppSecret     validation.Sometimes[*string] `json:"app_secret"`
}

// Rules validates supplied WhatsApp configuration update fields. Secret fields
// are optional here because omitted or empty secrets preserve stored values.
func (u *WhatsAppConfigUpdate) Rules() validation.Rules {
	return validation.For(u,
		rule.Field(&u.PhoneNumberID, rule.Required, rule.Max(255)),
		rule.Field(&u.AccessToken, rule.Max(4096)),
		rule.Field(&u.VerifyToken, rule.Max(512)),
		rule.Field(&u.WABAID, rule.Max(255)),
		rule.Field(&u.APIVersion, rule.Max(32), WhatsAppAPIVersionRule{}),
		rule.Field(&u.AppSecret, rule.Max(512)),
	)
}

// Normalize trims surrounding whitespace from supplied WhatsApp update fields.
func (u *WhatsAppConfigUpdate) Normalize() {
	if u == nil {
		return
	}

	u.PhoneNumberID = trimOptionalField(u.PhoneNumberID)
	u.AccessToken = trimOptionalField(u.AccessToken)
	u.VerifyToken = trimOptionalField(u.VerifyToken)
	u.WABAID = trimOptionalField(u.WABAID)
	u.APIVersion = trimOptionalField(u.APIVersion)
	u.AppSecret = trimOptionalField(u.AppSecret)
}

// WhatsAppAPIVersionRule validates that a non-empty WhatsApp Graph API version
// does not contain path traversal, query/fragment, whitespace, or control chars.
type WhatsAppAPIVersionRule struct{}

func (WhatsAppAPIVersionRule) Validate(_ context.Context, field validation.Field) error {
	if !field.Present || field.Value == nil {
		return nil
	}

	raw := strings.TrimSpace(field.String())
	if raw == "" {
		return nil
	}

	if !isValidWhatsAppAPIVersion(raw) {
		return field.Fail("The :attribute must be a valid WhatsApp API version.")
	}

	return nil
}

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

// ValidateWhatsAppConfig normalizes cfg, defaults blank api_version to the
// configured WhatsApp API version, and validates required and optional fields.
func ValidateWhatsAppConfig(ctx context.Context, cfg WhatsAppConfig) (WhatsAppConfig, error) {
	if ctx == nil {
		return WhatsAppConfig{}, errors.New("inbox: context is required")
	}

	cfg.Normalize()
	if cfg.APIVersion == "" {
		cfg.APIVersion = defaultWhatsAppAPIVersion(ctx)
	}

	failed, err := validation.Validate(ctx, &cfg)
	if err != nil {
		return WhatsAppConfig{}, err
	}
	if len(failed) > 0 {
		return WhatsAppConfig{}, &web.InputError{Fields: failed}
	}

	return cfg, nil
}

// EncryptWhatsAppConfig validates and encrypts cfg with the application's
// current APP_KEY via go.laravel.com/crypt.
func EncryptWhatsAppConfig(ctx context.Context, cfg WhatsAppConfig) (string, error) {
	validated, err := ValidateWhatsAppConfig(ctx, cfg)
	if err != nil {
		return "", err
	}

	encrypted, err := crypt.Encrypt(ctx, validated)
	if err != nil {
		return "", fmt.Errorf("inbox: encrypt whatsapp config: %w", err)
	}

	return encrypted, nil
}

// DecryptWhatsAppConfig decrypts a WhatsApp encrypted_config payload using
// APP_KEY and any rotated keys in APP_PREVIOUS_KEYS via go.laravel.com/crypt.
func DecryptWhatsAppConfig(ctx context.Context, encrypted string) (WhatsAppConfig, error) {
	if ctx == nil {
		return WhatsAppConfig{}, errors.New("inbox: context is required")
	}

	cfg, err := crypt.Decrypt[WhatsAppConfig](ctx, encrypted)
	if err != nil {
		return WhatsAppConfig{}, fmt.Errorf("inbox: decrypt whatsapp config: %w", err)
	}

	cfg.Normalize()

	return cfg, nil
}

// MergeWhatsAppConfig merges partial update fields into existing WhatsApp
// configuration while preserving previously encrypted secrets when omitted or
// empty. phone_number_id is nonsecret: an explicitly empty or null value clears
// it (failing required validation) rather than silently preserving the old one.
func MergeWhatsAppConfig(ctx context.Context, existing WhatsAppConfig, update WhatsAppConfigUpdate) (WhatsAppConfig, error) {
	if ctx == nil {
		return WhatsAppConfig{}, errors.New("inbox: context is required")
	}

	update.Normalize()
	failed, err := validation.Validate(ctx, &update)
	if err != nil {
		return WhatsAppConfig{}, err
	}
	if len(failed) > 0 {
		return WhatsAppConfig{}, &web.InputError{Fields: failed}
	}

	existing.Normalize()
	merged := existing

	if update.PhoneNumberID.Present {
		if update.PhoneNumberID.Value == nil {
			merged.PhoneNumberID = ""
		} else {
			merged.PhoneNumberID = *update.PhoneNumberID.Value
		}
	}
	if val, ok := nonEmptyOptionalField(update.AccessToken); ok {
		merged.AccessToken = val
	}
	if val, ok := nonEmptyOptionalField(update.VerifyToken); ok {
		merged.VerifyToken = val
	}
	if val, ok := nonEmptyOptionalField(update.AppSecret); ok {
		merged.AppSecret = val
	}
	if update.WABAID.Present {
		if update.WABAID.Value == nil {
			merged.WABAID = ""
		} else {
			merged.WABAID = *update.WABAID.Value
		}
	}
	if update.APIVersion.Present {
		if update.APIVersion.Value == nil || *update.APIVersion.Value == "" {
			merged.APIVersion = defaultWhatsAppAPIVersion(ctx)
		} else {
			merged.APIVersion = *update.APIVersion.Value
		}
	}

	return ValidateWhatsAppConfig(ctx, merged)
}

// ResolveWhatsAppConfigUpdate returns the ciphertext to store on a WhatsApp
// inbox update. When update is omitted, existingEncrypted is returned verbatim;
// otherwise previously encrypted secrets are decrypted (supporting APP_KEY and
// APP_PREVIOUS_KEYS), merged while preserving omitted/empty secrets, and
// re-encrypted under the current APP_KEY.
func ResolveWhatsAppConfigUpdate(ctx context.Context, existingEncrypted string, update validation.Sometimes[WhatsAppConfigUpdate]) (string, error) {
	if ctx == nil {
		return "", errors.New("inbox: context is required")
	}
	if !update.Present {
		return existingEncrypted, nil
	}

	var existing WhatsAppConfig
	if strings.TrimSpace(existingEncrypted) != "" {
		var err error
		existing, err = DecryptWhatsAppConfig(ctx, existingEncrypted)
		if err != nil {
			return "", err
		}
	}

	merged, err := MergeWhatsAppConfig(ctx, existing, update.Value)
	if err != nil {
		return "", err
	}

	return EncryptWhatsAppConfig(ctx, merged)
}

// ResolveWhatsAppConfigMapUpdate merges a ConfigUpdate map into existing
// encrypted WhatsApp configuration, preserving omitted or empty secrets.
func ResolveWhatsAppConfigMapUpdate(ctx context.Context, existingEncrypted string, update ConfigUpdate) (string, error) {
	if ctx == nil {
		return "", errors.New("inbox: context is required")
	}
	if !update.Present {
		return existingEncrypted, nil
	}

	waUpdate, err := WhatsAppConfigUpdateFromConfig(update.Value)
	if err != nil {
		return "", err
	}

	return ResolveWhatsAppConfigUpdate(ctx, existingEncrypted, validation.Sometimes[WhatsAppConfigUpdate]{
		Value:   waUpdate,
		Present: true,
	})
}

// ApplyWhatsAppConfigUpdate updates target.EncryptedConfig in memory when update
// is supplied, preserving target.EncryptedConfig when omitted and preserving
// previously encrypted secrets when omitted or empty.
func ApplyWhatsAppConfigUpdate(ctx context.Context, target *models.Inbox, update validation.Sometimes[WhatsAppConfigUpdate]) (bool, error) {
	if ctx == nil {
		return false, errors.New("inbox: context is required")
	}
	if target == nil {
		return false, errors.New("inbox: model is required")
	}
	if !update.Present {
		return false, nil
	}

	encrypted, err := ResolveWhatsAppConfigUpdate(ctx, target.EncryptedConfig, update)
	if err != nil {
		return false, err
	}

	target.EncryptedConfig = encrypted

	return true, nil
}

// UpdateWhatsAppConfig persists an updated encrypted_config on target when
// update is supplied, preserving omitted or empty secrets.
func UpdateWhatsAppConfig(ctx context.Context, target *models.Inbox, update validation.Sometimes[WhatsAppConfigUpdate]) error {
	if ctx == nil {
		return errors.New("inbox: context is required")
	}
	if target == nil {
		return errors.New("inbox: model is required")
	}
	if !update.Present {
		return nil
	}

	encrypted, err := ResolveWhatsAppConfigUpdate(ctx, target.EncryptedConfig, update)
	if err != nil {
		return err
	}

	return model.Update(ctx, target, db.Values{"encrypted_config": encrypted})
}

// PrepareCreateWhatsApp validates cfg, generates a webhook secret, and populates
// target.EncryptedConfig and target.WebhookSecret with their encrypted forms
// without writing to the database.
func PrepareCreateWhatsApp(ctx context.Context, target *models.Inbox, cfg WhatsAppConfig) (string, error) {
	if ctx == nil {
		return "", errors.New("inbox: context is required")
	}
	if target == nil {
		return "", errors.New("inbox: model is required")
	}
	if target.Channel == "" {
		target.Channel = ChannelWhatsApp
	} else if target.Channel != ChannelWhatsApp {
		return "", fmt.Errorf("inbox: expected whatsapp channel, got %q", target.Channel)
	}

	encCfg, err := EncryptWhatsAppConfig(ctx, cfg)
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

// CreateWhatsApp validates cfg, generates a webhook secret, encrypts both with
// APP_KEY, persists target, and flashes the plaintext webhook secret once when
// ctx is a *web.Request with an active session.
func CreateWhatsApp(ctx context.Context, target *models.Inbox, cfg WhatsAppConfig) (string, error) {
	plaintext, err := PrepareCreateWhatsApp(ctx, target, cfg)
	if err != nil {
		return "", err
	}

	if err := model.Create(ctx, target); err != nil {
		return "", err
	}

	maybeFlashWebhookSecret(ctx, plaintext)

	return plaintext, nil
}

// WhatsAppConfigFromConfig extracts a WhatsAppConfig from a generic Config map,
// rejecting non-string field values with a 422 *web.InputError.
func WhatsAppConfigFromConfig(cfg Config) (WhatsAppConfig, error) {
	if cfg == nil {
		return WhatsAppConfig{}, nil
	}

	var errs validation.Errors
	readStr := func(key string) string {
		val, exists := cfg[key]
		if !exists || val == nil {
			return ""
		}
		s, ok := val.(string)
		if !ok {
			errs.Add(key, fmt.Sprintf("The %s field must be a string.", key))
			return ""
		}
		return strings.TrimSpace(s)
	}

	out := WhatsAppConfig{
		PhoneNumberID: readStr("phone_number_id"),
		AccessToken:   readStr("access_token"),
		VerifyToken:   readStr("verify_token"),
		WABAID:        readStr("waba_id"),
		APIVersion:    readStr("api_version"),
		AppSecret:     readStr("app_secret"),
	}
	if len(errs) > 0 {
		return WhatsAppConfig{}, &web.InputError{Fields: errs}
	}

	return out, nil
}

// WhatsAppConfigUpdateFromConfig converts a generic Config map into a
// WhatsAppConfigUpdate preserving omitted vs present keys.
func WhatsAppConfigUpdateFromConfig(cfg Config) (WhatsAppConfigUpdate, error) {
	if cfg == nil {
		return WhatsAppConfigUpdate{}, nil
	}

	var errs validation.Errors
	readOpt := func(key string) validation.Sometimes[*string] {
		val, exists := cfg[key]
		if !exists {
			return validation.Sometimes[*string]{Present: false}
		}
		if val == nil {
			return validation.Sometimes[*string]{Present: true, Value: nil}
		}
		s, ok := val.(string)
		if !ok {
			errs.Add(key, fmt.Sprintf("The %s field must be a string.", key))
			return validation.Sometimes[*string]{Present: true}
		}
		trimmed := strings.TrimSpace(s)
		return validation.Sometimes[*string]{Present: true, Value: &trimmed}
	}

	out := WhatsAppConfigUpdate{
		PhoneNumberID: readOpt("phone_number_id"),
		AccessToken:   readOpt("access_token"),
		VerifyToken:   readOpt("verify_token"),
		WABAID:        readOpt("waba_id"),
		APIVersion:    readOpt("api_version"),
		AppSecret:     readOpt("app_secret"),
	}
	if len(errs) > 0 {
		return WhatsAppConfigUpdate{}, &web.InputError{Fields: errs}
	}

	return out, nil
}

func trimOptionalField(field validation.Sometimes[*string]) validation.Sometimes[*string] {
	if !field.Present || field.Value == nil {
		return field
	}

	trimmed := strings.TrimSpace(*field.Value)
	return validation.Sometimes[*string]{
		Present: true,
		Value:   &trimmed,
	}
}

func nonEmptyOptionalField(field validation.Sometimes[*string]) (string, bool) {
	if !field.Present || field.Value == nil {
		return "", false
	}

	trimmed := strings.TrimSpace(*field.Value)
	if trimmed == "" {
		return "", false
	}

	return trimmed, true
}

func isValidWhatsAppAPIVersion(raw string) bool {
	if raw == "" || strings.Contains(raw, "..") || strings.ContainsAny(raw, "/\\?# \t\r\n") {
		return false
	}
	for _, r := range raw {
		if r < 0x21 || r == 0x7f {
			return false
		}
	}

	return true
}

func defaultWhatsAppAPIVersion(ctx context.Context) string {
	if mediaCfg := lookupMediaConfig(ctx); mediaCfg != nil {
		if version := strings.TrimSpace(mediaCfg.WhatsAppAPIVersion); version != "" {
			return version
		}
	}

	return appconfig.DefaultWhatsAppAPIVersion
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
