package inbox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"

	"go.laravel.com/validation"

	"app/models"
)

const (
	ChannelEmail        = models.InboxChannelEmail
	ChannelLivechat     = models.InboxChannelLivechat
	ChannelWhatsApp     = models.InboxChannelWhatsApp
	ChannelMeta         = models.InboxChannelMeta
	ChannelMercadoLibre = models.InboxChannelMercadoLibre
)

var requiredChannels = []string{
	ChannelEmail,
	ChannelLivechat,
	ChannelWhatsApp,
	ChannelMeta,
	ChannelMercadoLibre,
}

// ErrUnknownChannel reports that a requested or configured inbox channel is
// not among the supported channels. It carries HTTP 422 so handlers can pass
// it directly to web.Fail.
var ErrUnknownChannel error = unknownChannelError{}

type unknownChannelError struct{}

func (unknownChannelError) Error() string   { return "unsupported inbox channel" }
func (unknownChannelError) StatusCode() int { return http.StatusUnprocessableEntity }
func (unknownChannelError) Permanent() bool { return true }

// OutboundAttachment carries a persisted or in-memory attachment associated
// with an outbound message for delivery by a ChannelDriver.
type OutboundAttachment struct {
	UUID             string
	OriginalFilename string
	MimeType         string
	SizeBytes        int64
	StorageDisk      string
	StoragePath      string
	Status           string
	Data             []byte
}

// OutboundMessage carries the tenant-scoped records passed from an outgoing
// delivery job to a ChannelDriver.
type OutboundMessage struct {
	Inbox        models.Inbox
	Conversation models.Conversation
	Message      models.Message
	Contact      models.Contact
	Attachments  []OutboundAttachment
}

// SendResult describes the outcome of handing an outbound message to a driver.
type SendResult struct {
	Channel           string         `json:"channel"`
	ExternalMessageID *string        `json:"external_message_id,omitempty"`
	ChannelMetadata   map[string]any `json:"channel_metadata,omitempty"`
	Stub              bool           `json:"stub"`
}

// ChannelDriver defines the outbound delivery contract implemented by each
// inbox channel adapter.
type ChannelDriver interface {
	Channel() string
	Send(ctx context.Context, msg OutboundMessage) (SendResult, error)
}

// Registry stores ChannelDriver implementations keyed by channel name.
type Registry struct {
	mu      sync.RWMutex
	drivers map[string]ChannelDriver
}

var defaultRegistry = NewRegistry()

// NewRegistry constructs a Registry pre-populated with the real WhatsApp
// Cloud API driver and safe stub drivers for the remaining required channels.
func NewRegistry() *Registry {
	drivers := make(map[string]ChannelDriver, len(requiredChannels))
	for _, channel := range requiredChannels {
		if channel == ChannelWhatsApp {
			drivers[channel] = NewWhatsAppDriver()
			continue
		}
		drivers[channel] = stubDriver{channel: channel}
	}

	return &Registry{drivers: drivers}
}

// Register installs or replaces a driver for one of the supported channels.
func (r *Registry) Register(driver ChannelDriver) error {
	if r == nil {
		return errors.New("inbox: registry is nil")
	}
	if driver == nil {
		return errors.New("inbox: driver is required")
	}

	channel := driver.Channel()
	if !IsSupportedChannel(channel) {
		return unknownChannelErr(channel)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.drivers == nil {
		r.drivers = make(map[string]ChannelDriver, len(requiredChannels))
	}
	r.drivers[channel] = driver

	return nil
}

// Driver returns the registered ChannelDriver for channel or ErrUnknownChannel.
func (r *Registry) Driver(channel string) (ChannelDriver, error) {
	if r == nil {
		return nil, unknownChannelErr(channel)
	}

	r.mu.RLock()
	driver, ok := r.drivers[channel]
	r.mu.RUnlock()

	if !ok {
		return nil, unknownChannelErr(channel)
	}

	return driver, nil
}

// Has reports whether a driver is registered for channel.
func (r *Registry) Has(channel string) bool {
	if r == nil {
		return false
	}

	r.mu.RLock()
	_, ok := r.drivers[channel]
	r.mu.RUnlock()

	return ok
}

// Channels returns the registered channel names in sorted order.
func (r *Registry) Channels() []string {
	if r == nil {
		return nil
	}

	r.mu.RLock()
	channels := make([]string, 0, len(r.drivers))
	for channel := range r.drivers {
		channels = append(channels, channel)
	}
	r.mu.RUnlock()

	sort.Strings(channels)

	return channels
}

// Driver looks up the default driver for channel, returning ErrUnknownChannel
// if channel is not supported.
func Driver(channel string) (ChannelDriver, error) {
	return defaultRegistry.Driver(channel)
}

// IsSupportedChannel reports whether channel is one of the required inbox channels.
func IsSupportedChannel(channel string) bool {
	switch channel {
	case ChannelEmail, ChannelLivechat, ChannelWhatsApp, ChannelMeta, ChannelMercadoLibre:
		return true
	default:
		return false
	}
}

// SupportedChannels returns a copy of the required channel constants.
func SupportedChannels() []string {
	channels := make([]string, len(requiredChannels))
	copy(channels, requiredChannels)

	return channels
}

// ValidateChannel rejects unknown channel names with an HTTP 422 error.
func ValidateChannel(channel string) error {
	if !IsSupportedChannel(channel) {
		return unknownChannelErr(channel)
	}

	return nil
}

// ChannelRule validates a request input field against the supported inbox channels.
type ChannelRule struct{}

func (ChannelRule) Validate(_ context.Context, field validation.Field) error {
	if err := ValidateChannel(field.String()); err != nil {
		return field.Fail("The :attribute must be one of: email, livechat, whatsapp, meta, mercadolibre.")
	}

	return nil
}

// stubDriver implements ChannelDriver without external network calls,
// webhook consumers, polling loops, or external delivery claims.
type stubDriver struct {
	channel string
}

func (d stubDriver) Channel() string {
	return d.channel
}

func (d stubDriver) Send(ctx context.Context, msg OutboundMessage) (SendResult, error) {
	if ctx == nil {
		return SendResult{}, errors.New("inbox: context is required")
	}
	if err := ctx.Err(); err != nil {
		return SendResult{}, err
	}
	if msg.Inbox.Channel != "" && msg.Inbox.Channel != d.channel {
		if !IsSupportedChannel(msg.Inbox.Channel) {
			return SendResult{}, unknownChannelErr(msg.Inbox.Channel)
		}

		return SendResult{}, fmt.Errorf("inbox: driver %q cannot send for channel %q", d.channel, msg.Inbox.Channel)
	}

	return SendResult{
		Channel:           d.channel,
		ExternalMessageID: nil,
		ChannelMetadata: map[string]any{
			"driver":            d.channel,
			"stub":              true,
			"external_delivery": false,
		},
		Stub: true,
	}, nil
}

func unknownChannelErr(channel string) error {
	return fmt.Errorf("inbox: unknown channel %q: %w", channel, ErrUnknownChannel)
}
