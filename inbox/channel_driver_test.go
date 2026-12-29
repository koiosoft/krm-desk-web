package inbox

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"sort"
	"sync"
	"testing"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

func TestDefaultRegistryRegistersExactRequiredChannels(t *testing.T) {
	want := []string{
		models.InboxChannelEmail,
		models.InboxChannelLivechat,
		models.InboxChannelMercadoLibre,
		models.InboxChannelMeta,
		models.InboxChannelWhatsApp,
	}
	sort.Strings(want)

	reg := NewRegistry()
	got := reg.Channels()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("NewRegistry().Channels() = %v, want %v", got, want)
	}

	supported := SupportedChannels()
	sort.Strings(supported)
	if !reflect.DeepEqual(supported, want) {
		t.Fatalf("SupportedChannels() = %v, want %v", supported, want)
	}

	for _, ch := range want {
		if !IsSupportedChannel(ch) {
			t.Fatalf("IsSupportedChannel(%q) = false, want true", ch)
		}
		if !reg.Has(ch) {
			t.Fatalf("reg.Has(%q) = false, want true", ch)
		}
		driver, err := Driver(ch)
		if err != nil {
			t.Fatalf("Driver(%q) returned unexpected error: %v", ch, err)
		}
		if driver.Channel() != ch {
			t.Fatalf("driver.Channel() = %q, want %q", driver.Channel(), ch)
		}
		if ch == ChannelWhatsApp {
			if _, ok := driver.(*WhatsAppDriver); !ok {
				t.Fatalf("Driver(%q) = %T, want *WhatsAppDriver", ch, driver)
			}
		}
	}
}

func TestStubDriversSupportOutboundContractWithoutExternalDeliveryClaims(t *testing.T) {
	ctx := context.Background()

	stubChannels := []string{
		ChannelEmail,
		ChannelLivechat,
		ChannelMeta,
		ChannelMercadoLibre,
	}

	for _, ch := range stubChannels {
		t.Run(ch, func(t *testing.T) {
			driver, err := Driver(ch)
			if err != nil {
				t.Fatalf("Driver(%q) error = %v", ch, err)
			}

			msg := OutboundMessage{
				Inbox: models.Inbox{
					ID:       10,
					TenantID: 1,
					Channel:  ch,
					Name:     "Support " + ch,
				},
				Conversation: models.Conversation{
					ID:       20,
					TenantID: 1,
					InboxID:  10,
				},
				Message: models.Message{
					ID:             30,
					TenantID:       1,
					ConversationID: 20,
					Direction:      models.MessageDirectionOutbound,
					SenderType:     models.MessageSenderTypeAgent,
					Body:           "Hello from agent",
					DeliveryStatus: models.MessageDeliveryStatusProcessing,
				},
			}

			res, err := driver.Send(ctx, msg)
			if err != nil {
				t.Fatalf("Send(%q) returned unexpected error: %v", ch, err)
			}
			if res.Channel != ch {
				t.Fatalf("res.Channel = %q, want %q", res.Channel, ch)
			}
			if !res.Stub {
				t.Fatalf("res.Stub = false, want true for stub driver %q", ch)
			}
			if res.ExternalMessageID != nil {
				t.Fatalf("res.ExternalMessageID = %v, want nil (no external delivery claim)", *res.ExternalMessageID)
			}
			if res.ChannelMetadata["stub"] != true {
				t.Fatalf("res.ChannelMetadata[stub] = %v, want true", res.ChannelMetadata["stub"])
			}
			if res.ChannelMetadata["external_delivery"] != false {
				t.Fatalf("res.ChannelMetadata[external_delivery] = %v, want false", res.ChannelMetadata["external_delivery"])
			}
			if res.ChannelMetadata["driver"] != ch {
				t.Fatalf("res.ChannelMetadata[driver] = %v, want %q", res.ChannelMetadata["driver"], ch)
			}

			// Mutating returned metadata must not affect subsequent calls.
			res.ChannelMetadata["mutated"] = true
			res2, err := driver.Send(ctx, msg)
			if err != nil {
				t.Fatalf("second Send(%q) returned unexpected error: %v", ch, err)
			}
			if _, exists := res2.ChannelMetadata["mutated"]; exists {
				t.Fatalf("stub driver leaked mutated metadata across calls")
			}
		})
	}
}

func TestStubDriverValidationAndContextCancellation(t *testing.T) {
	driver, err := Driver(ChannelEmail)
	if err != nil {
		t.Fatalf("Driver(email) error = %v", err)
	}

	if _, err := driver.Send(nil, OutboundMessage{}); err == nil {
		t.Fatal("Send(nil, ...) = nil, want error")
	}

	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := driver.Send(cancelledCtx, OutboundMessage{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Send(cancelledCtx, ...) error = %v, want context.Canceled", err)
	}

	_, err = driver.Send(context.Background(), OutboundMessage{
		Inbox: models.Inbox{Channel: ChannelWhatsApp},
	})
	if err == nil {
		t.Fatal("Send with mismatched channel = nil, want error")
	}

	_, err = driver.Send(context.Background(), OutboundMessage{
		Inbox: models.Inbox{Channel: "telegram"},
	})
	if !errors.Is(err, ErrUnknownChannel) {
		t.Fatalf("Send with unknown inbox channel error = %v, want ErrUnknownChannel", err)
	}
}

func TestUnknownChannelsRejectedWith422Contract(t *testing.T) {
	unknowns := []string{
		"",
		"sms",
		"telegram",
		"slack",
		"EMAIL",
		" email ",
		"whatsapp_cloud",
	}

	for _, ch := range unknowns {
		t.Run("reject/"+ch, func(t *testing.T) {
			if IsSupportedChannel(ch) {
				t.Fatalf("IsSupportedChannel(%q) = true, want false", ch)
			}

			if _, err := Driver(ch); !errors.Is(err, ErrUnknownChannel) {
				t.Fatalf("Driver(%q) error = %v, want ErrUnknownChannel", ch, err)
			} else if status := web.StatusOf(err); status != http.StatusUnprocessableEntity {
				t.Fatalf("web.StatusOf(Driver(%q)) = %d, want %d", ch, status, http.StatusUnprocessableEntity)
			}

			if err := ValidateChannel(ch); !errors.Is(err, ErrUnknownChannel) {
				t.Fatalf("ValidateChannel(%q) error = %v, want ErrUnknownChannel", ch, err)
			} else if status := web.StatusOf(err); status != http.StatusUnprocessableEntity {
				t.Fatalf("web.StatusOf(ValidateChannel(%q)) = %d, want %d", ch, status, http.StatusUnprocessableEntity)
			}

			var perm interface{ Permanent() bool }
			if !errors.As(ErrUnknownChannel, &perm) || !perm.Permanent() {
				t.Fatal("ErrUnknownChannel must report Permanent() == true")
			}
		})
	}
}

type channelValidationInput struct {
	Channel string `json:"channel"`
}

func (f *channelValidationInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Channel, rule.Required, ChannelRule{}),
	)
}

func TestChannelRuleWithFrameworkValidation(t *testing.T) {
	ctx := context.Background()

	for _, ch := range SupportedChannels() {
		input := channelValidationInput{Channel: ch}
		failed, err := validation.Validate(ctx, &input)
		if err != nil {
			t.Fatalf("validation.Validate(%q) error = %v", ch, err)
		}
		if len(failed) != 0 {
			t.Fatalf("validation.Validate(%q) failed = %+v, want none", ch, failed)
		}
	}

	for _, ch := range []string{"", "telegram", "EMAIL"} {
		input := channelValidationInput{Channel: ch}
		failed, err := validation.Validate(ctx, &input)
		if err != nil {
			t.Fatalf("validation.Validate(%q) error = %v", ch, err)
		}
		if len(failed) == 0 {
			t.Fatalf("validation.Validate(%q) succeeded, want validation failure", ch)
		}
	}
}

type customStubDriver struct {
	channel string
}

func (d customStubDriver) Channel() string { return d.channel }
func (d customStubDriver) Send(_ context.Context, _ OutboundMessage) (SendResult, error) {
	return SendResult{Channel: d.channel, Stub: true}, nil
}

func TestRegistryRegisterValidationAndConcurrency(t *testing.T) {
	reg := NewRegistry()

	if err := reg.Register(nil); err == nil {
		t.Fatal("Register(nil) = nil, want error")
	}

	if err := reg.Register(customStubDriver{channel: "telegram"}); !errors.Is(err, ErrUnknownChannel) {
		t.Fatalf("Register(telegram) error = %v, want ErrUnknownChannel", err)
	}

	if err := reg.Register(customStubDriver{channel: ChannelEmail}); err != nil {
		t.Fatalf("Register(email) error = %v", err)
	}

	var nilReg *Registry
	if nilReg.Has(ChannelEmail) {
		t.Fatal("nilReg.Has(email) = true, want false")
	}
	if _, err := nilReg.Driver(ChannelEmail); !errors.Is(err, ErrUnknownChannel) {
		t.Fatalf("nilReg.Driver(email) error = %v, want ErrUnknownChannel", err)
	}
	if err := nilReg.Register(customStubDriver{channel: ChannelEmail}); err == nil {
		t.Fatal("nilReg.Register(...) = nil, want error")
	}

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				_ = reg.Register(customStubDriver{channel: ChannelLivechat})
				return
			}
			d, err := reg.Driver(ChannelLivechat)
			if err != nil {
				t.Errorf("concurrent Driver error: %v", err)
				return
			}
			if _, err := d.Send(context.Background(), OutboundMessage{}); err != nil {
				t.Errorf("concurrent Send error: %v", err)
			}
		}(i)
	}
	wg.Wait()
}

// channelParityCase pins the one-to-one relationship between the model layer
// (channel constants, capability flags) and the driver layer (registry and
// driver type) for every supported channel.
type channelParityCase struct {
	driverChannel      string // inbox package constant
	modelChannel       string // models package constant
	wantWebhookURL     bool
	wantExternalConfig bool
	wantDriverType     reflect.Type
}

func channelParityCases() []channelParityCase {
	return []channelParityCase{
		{driverChannel: ChannelEmail, modelChannel: models.InboxChannelEmail, wantWebhookURL: false, wantExternalConfig: false, wantDriverType: reflect.TypeOf(stubDriver{})},
		{driverChannel: ChannelLivechat, modelChannel: models.InboxChannelLivechat, wantWebhookURL: false, wantExternalConfig: false, wantDriverType: reflect.TypeOf(stubDriver{})},
		{driverChannel: ChannelWhatsApp, modelChannel: models.InboxChannelWhatsApp, wantWebhookURL: true, wantExternalConfig: true, wantDriverType: reflect.TypeOf(&WhatsAppDriver{})},
		{driverChannel: ChannelMeta, modelChannel: models.InboxChannelMeta, wantWebhookURL: false, wantExternalConfig: false, wantDriverType: reflect.TypeOf(stubDriver{})},
		{driverChannel: ChannelMercadoLibre, modelChannel: models.InboxChannelMercadoLibre, wantWebhookURL: false, wantExternalConfig: false, wantDriverType: reflect.TypeOf(stubDriver{})},
	}
}

func TestChannelConstantsAndDriverSupportMatchModelsOneToOne(t *testing.T) {
	cases := channelParityCases()

	// Driver-layer constants must be exactly the model-layer constants, in
	// the same canonical order, with no missing or extra entries.
	var driverOrder []string
	for _, tc := range cases {
		driverOrder = append(driverOrder, tc.driverChannel)
	}
	if !reflect.DeepEqual(driverOrder, models.SupportedInboxChannels()) {
		t.Fatalf("driver channel order = %v, want models.SupportedInboxChannels() = %v", driverOrder, models.SupportedInboxChannels())
	}
	if !reflect.DeepEqual(SupportedChannels(), models.SupportedInboxChannels()) {
		t.Fatalf("inbox.SupportedChannels() = %v, want %v", SupportedChannels(), models.SupportedInboxChannels())
	}
	// Registry.Channels() is documented to return sorted names, so compare
	// against the sorted model list rather than canonical order.
	wantSorted := models.SupportedInboxChannels()
	sort.Strings(wantSorted)
	if got := NewRegistry().Channels(); !reflect.DeepEqual(got, wantSorted) {
		t.Fatalf("NewRegistry().Channels() = %v, want sorted %v", got, wantSorted)
	}

	for _, tc := range cases {
		t.Run(tc.driverChannel, func(t *testing.T) {
			if tc.driverChannel != tc.modelChannel {
				t.Fatalf("inbox channel constant %q != models constant %q", tc.driverChannel, tc.modelChannel)
			}

			// Model support and driver support must agree.
			if !models.IsSupportedInboxChannel(tc.modelChannel) {
				t.Fatalf("models.IsSupportedInboxChannel(%q) = false, want true", tc.modelChannel)
			}
			if !IsSupportedChannel(tc.driverChannel) {
				t.Fatalf("inbox.IsSupportedChannel(%q) = false, want true", tc.driverChannel)
			}
			if err := ValidateChannel(tc.driverChannel); err != nil {
				t.Fatalf("ValidateChannel(%q) error = %v, want nil", tc.driverChannel, err)
			}
			if !NewRegistry().Has(tc.driverChannel) {
				t.Fatalf("NewRegistry().Has(%q) = false, want true", tc.driverChannel)
			}

			driver, err := Driver(tc.driverChannel)
			if err != nil {
				t.Fatalf("Driver(%q) error = %v", tc.driverChannel, err)
			}
			if got := reflect.TypeOf(driver); got != tc.wantDriverType {
				t.Fatalf("Driver(%q) type = %T, want %v", tc.driverChannel, driver, tc.wantDriverType)
			}
			if driver.Channel() != tc.modelChannel {
				t.Fatalf("driver.Channel() = %q, want model channel %q", driver.Channel(), tc.modelChannel)
			}

			// Capability flags must match the pinned expectations per channel.
			if got := models.InboxChannelSupportsWebhookURL(tc.modelChannel); got != tc.wantWebhookURL {
				t.Fatalf("InboxChannelSupportsWebhookURL(%q) = %v, want %v", tc.modelChannel, got, tc.wantWebhookURL)
			}
			if got := models.InboxChannelHasExternalConfig(tc.modelChannel); got != tc.wantExternalConfig {
				t.Fatalf("InboxChannelHasExternalConfig(%q) = %v, want %v", tc.modelChannel, got, tc.wantExternalConfig)
			}

			// Only whatsapp is flagged for external config, and it is also the
			// only channel with a real (non-stub) driver.
			if (tc.wantDriverType == reflect.TypeOf(&WhatsAppDriver{})) != tc.wantExternalConfig {
				t.Fatalf("channel %q: real driver and external-config flag disagree", tc.driverChannel)
			}
		})
	}
}

func TestUnsupportedValuesRetainErrUnknownChannel(t *testing.T) {
	unsupported := []string{
		"sms",
		"telegram",
		"slack",
		"messenger",
		"instagram",
		"whatsapp_cloud",
		"EMAIL",
		"LiveChat",
		" email",
		"email ",
	}

	for _, ch := range unsupported {
		t.Run("unsupported/"+ch, func(t *testing.T) {
			if models.IsSupportedInboxChannel(ch) {
				t.Fatalf("models.IsSupportedInboxChannel(%q) = true, want false", ch)
			}
			if IsSupportedChannel(ch) {
				t.Fatalf("inbox.IsSupportedChannel(%q) = true, want false", ch)
			}
			if NewRegistry().Has(ch) {
				t.Fatalf("NewRegistry().Has(%q) = true, want false", ch)
			}

			// Capability flags must never leak for unsupported channels.
			if models.InboxChannelSupportsWebhookURL(ch) {
				t.Fatalf("InboxChannelSupportsWebhookURL(%q) = true, want false", ch)
			}
			if models.InboxChannelHasExternalConfig(ch) {
				t.Fatalf("InboxChannelHasExternalConfig(%q) = true, want false", ch)
			}

			// Every entry point must return ErrUnknownChannel.
			if _, err := Driver(ch); !errors.Is(err, ErrUnknownChannel) {
				t.Fatalf("Driver(%q) error = %v, want ErrUnknownChannel", ch, err)
			}
			if _, err := NewRegistry().Driver(ch); !errors.Is(err, ErrUnknownChannel) {
				t.Fatalf("Registry.Driver(%q) error = %v, want ErrUnknownChannel", ch, err)
			}
			if err := ValidateChannel(ch); !errors.Is(err, ErrUnknownChannel) {
				t.Fatalf("ValidateChannel(%q) error = %v, want ErrUnknownChannel", ch, err)
			}
			if err := NewRegistry().Register(customStubDriver{channel: ch}); !errors.Is(err, ErrUnknownChannel) {
				t.Fatalf("Register(%q) error = %v, want ErrUnknownChannel", ch, err)
			}

			// Drivers must reject sending into an unsupported inbox channel.
			emailDriver, err := Driver(ChannelEmail)
			if err != nil {
				t.Fatalf("Driver(email) error = %v", err)
			}
			_, err = emailDriver.Send(context.Background(), OutboundMessage{Inbox: models.Inbox{Channel: ch}})
			if !errors.Is(err, ErrUnknownChannel) {
				t.Fatalf("stubDriver.Send with unknown channel %q error = %v, want ErrUnknownChannel", ch, err)
			}
			if _, err := NewWhatsAppDriver().Send(context.Background(), OutboundMessage{Inbox: models.Inbox{Channel: ch}}); !errors.Is(err, ErrUnknownChannel) {
				t.Fatalf("WhatsAppDriver.Send with unknown channel %q error = %v, want ErrUnknownChannel", ch, err)
			}
		})
	}
}
