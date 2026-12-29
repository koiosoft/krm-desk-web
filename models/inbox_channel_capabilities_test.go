package models

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// UNIT007: canonical channel list, membership, webhook capability, and
// coherence between external-config metadata and safe projection behavior.

// TestSupportedInboxChannelsExactOrder pins the exact ordered supported-channel
// list and verifies a fresh, independently mutable copy is returned per call.
func TestSupportedInboxChannelsExactOrder(t *testing.T) {
	want := []string{
		InboxChannelEmail,
		InboxChannelLivechat,
		InboxChannelWhatsApp,
		InboxChannelMeta,
		InboxChannelMercadoLibre,
	}
	wantLiteral := []string{"email", "livechat", "whatsapp", "meta", "mercadolibre"}

	got := SupportedInboxChannels()
	if len(got) != len(want) {
		t.Fatalf("SupportedInboxChannels() length = %d, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("SupportedInboxChannels()[%d] = %q, want %q", i, got[i], want[i])
		}
		if want[i] != wantLiteral[i] {
			t.Errorf("channel constant %d = %q, want literal %q", i, want[i], wantLiteral[i])
		}
	}

	// Mutation of the returned slice must not leak into later calls.
	got[0] = "tampered"
	if again := SupportedInboxChannels(); again[0] != InboxChannelEmail {
		t.Fatalf("SupportedInboxChannels() is not a copy; second call returned %v", again)
	}
}

// TestIsSupportedInboxChannel covers every supported channel and a set of
// unsupported / malformed candidates that must be rejected.
func TestIsSupportedInboxChannel(t *testing.T) {
	for _, ch := range SupportedInboxChannels() {
		if !IsSupportedInboxChannel(ch) {
			t.Errorf("IsSupportedInboxChannel(%q) = false, want true", ch)
		}
	}

	unsupported := []string{
		"",
		"sms",
		"telegram",
		"signal",
		"slack",
		"instagram",
		"facebook",
		"EMAIL",
		"Whatsapp",
		"WHATSAPP",
		" whatsapp",
		"whatsapp ",
		"whats-app",
		"wa",
		"meta2",
		"mercadolivre",
		"live_chat",
		"email,livechat",
	}
	for _, ch := range unsupported {
		if IsSupportedInboxChannel(ch) {
			t.Errorf("IsSupportedInboxChannel(%q) = true, want false", ch)
		}
	}
}

// TestInboxChannelSupportsWebhookURL asserts webhook support is granted to
// WhatsApp only, across both supported and unsupported channel names.
func TestInboxChannelSupportsWebhookURL(t *testing.T) {
	for _, ch := range SupportedInboxChannels() {
		want := ch == InboxChannelWhatsApp
		if got := InboxChannelSupportsWebhookURL(ch); got != want {
			t.Errorf("InboxChannelSupportsWebhookURL(%q) = %v, want %v", ch, got, want)
		}
	}

	for _, ch := range []string{"", "sms", "telegram", "WHATSAPP", " whatsapp", "meta", "email"} {
		if InboxChannelSupportsWebhookURL(ch) {
			t.Errorf("InboxChannelSupportsWebhookURL(%q) = true, want false", ch)
		}
	}
}

// TestInboxChannelHasExternalConfigMatchesWebhookSupport asserts the canonical
// metadata stays coherent: exactly one channel carries external configuration
// and it is the same channel that supports a webhook URL (WhatsApp).
func TestInboxChannelHasExternalConfigMatchesWebhookSupport(t *testing.T) {
	var extConfig, webhook []string
	for _, ch := range SupportedInboxChannels() {
		if InboxChannelHasExternalConfig(ch) {
			extConfig = append(extConfig, ch)
		}
		if InboxChannelSupportsWebhookURL(ch) {
			webhook = append(webhook, ch)
		}
	}

	if len(extConfig) != 1 || extConfig[0] != InboxChannelWhatsApp {
		t.Errorf("channels with external config = %v, want exactly [%s]", extConfig, InboxChannelWhatsApp)
	}
	if len(webhook) != 1 || webhook[0] != InboxChannelWhatsApp {
		t.Errorf("channels with webhook support = %v, want exactly [%s]", webhook, InboxChannelWhatsApp)
	}
	for _, ch := range SupportedInboxChannels() {
		if InboxChannelHasExternalConfig(ch) != InboxChannelSupportsWebhookURL(ch) {
			t.Errorf("channel %q: hasExternalConfig and supportsWebhookURL disagree", ch)
		}
	}

	// Unsupported names never carry either capability.
	for _, ch := range []string{"", "sms", "WHATSAPP", "meta"} {
		if InboxChannelHasExternalConfig(ch) {
			t.Errorf("InboxChannelHasExternalConfig(%q) = true, want false", ch)
		}
	}
}

// TestSafeWhatsAppConfigCoheresWithCapabilities verifies the safe projection
// only engages for channels flagged as having external configuration, and
// that non-external channels never expose a config or a decrypt attempt.
func TestSafeWhatsAppConfigCoheresWithCapabilities(t *testing.T) {
	ctx := context.Background()

	for _, ch := range SupportedInboxChannels() {
		inbox := Inbox{Channel: ch, EncryptedConfig: "not-a-valid-ciphertext"}

		// The external-config channel hands the payload to crypt.Decrypt, which
		// requires the application's context and panics with a plain
		// context.Background(); recover it so the capability gate can be
		// asserted without an application container.
		var cfg *WhatsAppConfigResponse
		var err error
		engagedDecrypter := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					engagedDecrypter = true
				}
			}()
			cfg, err = inbox.SafeWhatsAppConfig(ctx)
		}()

		if !InboxChannelHasExternalConfig(ch) {
			if cfg != nil || err != nil || engagedDecrypter {
				t.Errorf("channel %q: SafeWhatsAppConfig = (%v, %v), decrypter engaged = %v; want (nil, nil, false)", ch, cfg, err, engagedDecrypter)
			}
			continue
		}

		// External-config channel with a payload must actually engage the
		// decrypter (here: panic for lack of app context) and never emit a
		// projection.
		if !engagedDecrypter && err == nil {
			t.Errorf("channel %q: SafeWhatsAppConfig with ciphertext neither decrypted nor errored (cfg=%v)", ch, cfg)
		}
		if cfg != nil {
			t.Errorf("channel %q: SafeWhatsAppConfig returned config %v without a successful decrypt", ch, cfg)
		}
	}

	// External-config channel with an empty encrypted payload yields an
	// all-clear projection; every other channel yields nil.
	for _, ch := range SupportedInboxChannels() {
		inbox := Inbox{Channel: ch}
		cfg, err := inbox.SafeWhatsAppConfig(ctx)
		if err != nil {
			t.Fatalf("channel %q: SafeWhatsAppConfig(empty) error = %v", ch, err)
		}
		if InboxChannelHasExternalConfig(ch) {
			if cfg == nil {
				t.Errorf("channel %q: SafeWhatsAppConfig(empty) = nil, want empty projection", ch)
			} else if *cfg != (WhatsAppConfigResponse{}) {
				t.Errorf("channel %q: SafeWhatsAppConfig(empty) = %+v, want zero value", ch, *cfg)
			}
		} else if cfg != nil {
			t.Errorf("channel %q: SafeWhatsAppConfig(empty) = %+v, want nil", ch, cfg)
		}
	}
}

// TestWithSafeWhatsAppConfigDropsConfigForNonExternalChannels asserts the
// projection helper clears any stale WhatsAppConfig on channels without
// external configuration and never touches secret fields.
func TestWithSafeWhatsAppConfigDropsConfigForNonExternalChannels(t *testing.T) {
	ctx := context.Background()

	for _, ch := range SupportedInboxChannels() {
		stale := &WhatsAppConfigResponse{PhoneNumberID: "stale", HasAccessToken: true}
		inbox := Inbox{
			Channel:        ch,
			UUID:           "uuid-1",
			Name:           "Inbox",
			WhatsAppConfig: stale,
		}

		out, err := inbox.WithSafeWhatsAppConfig(ctx)
		if err != nil {
			t.Fatalf("channel %q: WithSafeWhatsAppConfig error = %v", ch, err)
		}

		if !InboxChannelHasExternalConfig(ch) && out.WhatsAppConfig != nil {
			t.Errorf("channel %q: WithSafeWhatsAppConfig retained stale config %+v, want nil", ch, out.WhatsAppConfig)
		}
		if InboxChannelHasExternalConfig(ch) {
			// Empty encrypted payload -> fresh empty projection, not the stale one.
			if out.WhatsAppConfig == nil || out.WhatsAppConfig.PhoneNumberID != "" || out.WhatsAppConfig.HasAccessToken {
				t.Errorf("channel %q: WithSafeWhatsAppConfig = %+v, want fresh empty projection", ch, out.WhatsAppConfig)
			}
		}
	}
}

// TestInboxMarshalJSONCoheresWithCapabilities verifies the serialized form only
// carries a whatsapp_config key for channels with external configuration, and
// that secrets / internal fields are never serialized for any channel.
func TestInboxMarshalJSONCoheresWithCapabilities(t *testing.T) {
	for _, ch := range SupportedInboxChannels() {
		// A stale projection is deliberately set on every channel: for
		// non-external channels MarshalJSON must drop it, for the
		// external-config channel it must be emitted (trimmed, flags only).
		inbox := Inbox{
			ID:              42,
			TenantID:        7,
			UUID:            "uuid-1",
			Name:            "Inbox",
			Channel:         ch,
			Category:        InboxCategoryGeneral,
			EncryptedConfig: "ciphertext-secret",
			WebhookSecret:   "webhook-secret",
			MediaIngestion:  InboxMediaIngestionStore,
			WhatsAppConfig: &WhatsAppConfigResponse{
				PhoneNumberID:  " phone-123 ",
				WABAID:         "waba-1",
				APIVersion:     "v21.0",
				HasAccessToken: true,
				HasVerifyToken: false,
				HasAppSecret:   true,
			},
		}

		raw, err := json.Marshal(inbox)
		if err != nil {
			t.Fatalf("channel %q: MarshalJSON error = %v", ch, err)
		}

		var decoded map[string]json.RawMessage
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("channel %q: decode error = %v", ch, err)
		}
		if string(decoded["channel"]) != `"`+ch+`"` {
			t.Errorf("channel %q: serialized channel = %s", ch, decoded["channel"])
		}

		cfgRaw, hasCfg := decoded["whatsapp_config"]
		if hasCfg != InboxChannelHasExternalConfig(ch) {
			t.Errorf("channel %q: whatsapp_config present = %v, want %v", ch, hasCfg, InboxChannelHasExternalConfig(ch))
		}
		if hasCfg {
			var cfg map[string]any
			if err := json.Unmarshal(cfgRaw, &cfg); err != nil {
				t.Fatalf("channel %q: whatsapp_config decode error = %v", ch, err)
			}
			wantCfg := map[string]any{
				"phone_number_id":  "phone-123",
				"waba_id":          "waba-1",
				"api_version":      "v21.0",
				"has_access_token": true,
				"has_verify_token": false,
				"has_app_secret":   true,
			}
			if len(cfg) != len(wantCfg) {
				t.Errorf("channel %q: whatsapp_config keys = %v, want exactly %v", ch, cfg, wantCfg)
			}
			for k, want := range wantCfg {
				if got, ok := cfg[k]; !ok || got != want {
					t.Errorf("channel %q: whatsapp_config[%q] = %v (present=%v), want %v", ch, k, got, ok, want)
				}
			}
		}

		text := string(raw)
		for _, forbidden := range []string{"ciphertext-secret", "webhook-secret", "encrypted_config", "webhook_secret", "tenant_id", `"id"`} {
			if strings.Contains(text, forbidden) {
				t.Errorf("channel %q: serialized payload leaks %q: %s", ch, forbidden, text)
			}
		}
	}
}
