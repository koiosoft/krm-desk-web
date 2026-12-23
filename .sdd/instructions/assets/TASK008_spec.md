## Specification: TASK008
Add inbox/config.go using go.laravel.com/crypt directly for encrypted_config and webhook_secret, with APP_KEY for current encryption and APP_PREVIOUS_KEYS for established-library key rotation.
Generate webhook secrets through inbox/config.go, persist only their encrypted form, and expose plaintext only to the create or rotate operation's one-time revealed_webhook_secret flash.
Make configuration updates in inbox/config.go distinguish omitted config from supplied config so an omitted value preserves the existing encrypted_config.