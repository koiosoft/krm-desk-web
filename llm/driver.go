package llm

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
	DriverOpenAICompatible = models.AIProviderDriverOpenAICompatible
)

var supportedDrivers = []string{
	DriverOpenAICompatible,
}

// ErrUnknownDriver reports that a requested or configured AI provider driver is
// not among the supported drivers. It carries HTTP 422 so handlers can pass it
// directly to web.Fail.
var ErrUnknownDriver error = unknownDriverError{}

// ErrDriverIdentityMismatch reports that a resolved driver's Driver() identity
// does not match the requested driver name.
var ErrDriverIdentityMismatch error = driverIdentityMismatchError{}

type unknownDriverError struct{}

func (unknownDriverError) Error() string   { return "unsupported llm driver" }
func (unknownDriverError) StatusCode() int { return http.StatusUnprocessableEntity }
func (unknownDriverError) Permanent() bool { return true }

type driverIdentityMismatchError struct{}

func (driverIdentityMismatchError) Error() string   { return "llm driver identity mismatch" }
func (driverIdentityMismatchError) StatusCode() int { return http.StatusInternalServerError }
func (driverIdentityMismatchError) Permanent() bool { return true }

// LLMDriver defines the chat completion and embedding contracts implemented by
// each AI provider driver.
type LLMDriver interface {
	Driver() string
	ChatCompletion(ctx context.Context, req ChatRequest) (ChatResponse, error)
	Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, error)
}

// DriverFactory constructs an LLMDriver using an optional injectable *http.Client.
type DriverFactory func(client *http.Client) LLMDriver

// RegistryOption configures a Registry instance.
type RegistryOption func(*Registry)

// WithHTTPClient injects an *http.Client passed to driver factories when
// building drivers in the registry.
func WithHTTPClient(client *http.Client) RegistryOption {
	return func(r *Registry) {
		r.httpClient = client
	}
}

// Registry stores LLMDriver instances and factories keyed by ai_providers.driver.
type Registry struct {
	mu         sync.RWMutex
	httpClient *http.Client
	factories  map[string]DriverFactory
	drivers    map[string]LLMDriver
}

var defaultRegistry = NewRegistry()

// NewRegistry constructs a Registry pre-populated with the supported AI
// provider drivers (initially openai_compatible) using any injected options.
func NewRegistry(opts ...RegistryOption) *Registry {
	reg := &Registry{
		factories: make(map[string]DriverFactory, len(supportedDrivers)),
		drivers:   make(map[string]LLMDriver, len(supportedDrivers)),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(reg)
		}
	}

	reg.factories[DriverOpenAICompatible] = newDefaultOpenAICompatibleDriver
	reg.drivers[DriverOpenAICompatible] = newDefaultOpenAICompatibleDriver(reg.httpClient)

	return reg
}

// Register installs or replaces a concrete LLMDriver for one of the supported
// driver names.
func (r *Registry) Register(driver LLMDriver) error {
	if r == nil {
		return errors.New("llm: registry is nil")
	}
	if driver == nil {
		return errors.New("llm: driver is required")
	}

	name := driver.Driver()
	if !IsSupportedDriver(name) {
		return unknownDriverErr(name)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.drivers == nil {
		r.drivers = make(map[string]LLMDriver, len(supportedDrivers))
	}
	if r.factories != nil {
		delete(r.factories, name)
	}
	r.drivers[name] = driver

	return nil
}

// RegisterFactory installs or replaces a DriverFactory for a supported driver
// name and initializes its default driver instance with the registry's client.
func (r *Registry) RegisterFactory(name string, factory DriverFactory) error {
	if r == nil {
		return errors.New("llm: registry is nil")
	}
	if factory == nil {
		return errors.New("llm: driver factory is required")
	}
	if !IsSupportedDriver(name) {
		return unknownDriverErr(name)
	}

	driver := factory(r.httpClient)
	if driver == nil {
		return errors.New("llm: driver factory returned nil driver")
	}
	if driver.Driver() != name {
		return fmt.Errorf("llm: factory driver %q does not match registered name %q", driver.Driver(), name)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.factories == nil {
		r.factories = make(map[string]DriverFactory, len(supportedDrivers))
	}
	if r.drivers == nil {
		r.drivers = make(map[string]LLMDriver, len(supportedDrivers))
	}
	r.factories[name] = factory
	r.drivers[name] = driver

	return nil
}

// Driver returns the registered LLMDriver for driverName or ErrUnknownDriver.
func (r *Registry) Driver(driverName string) (LLMDriver, error) {
	if r == nil {
		return nil, unknownDriverErr(driverName)
	}

	r.mu.RLock()
	driver, ok := r.drivers[driverName]
	r.mu.RUnlock()

	if !ok || driver == nil {
		return nil, unknownDriverErr(driverName)
	}

	return driver, nil
}

// DriverWithClient resolves an LLMDriver for driverName using the provided
// *http.Client via its registered factory, or falls back to the registered
// concrete driver when no factory is present.
func (r *Registry) DriverWithClient(driverName string, client *http.Client) (LLMDriver, error) {
	if r == nil {
		return nil, unknownDriverErr(driverName)
	}

	r.mu.RLock()
	factory := r.factories[driverName]
	driver := r.drivers[driverName]
	r.mu.RUnlock()

	if factory != nil {
		built := factory(client)
		if built == nil {
			return nil, errors.New("llm: driver factory returned nil driver")
		}
		if built.Driver() != driverName {
			return nil, driverIdentityMismatchErr(driverName, built.Driver())
		}
		return built, nil
	}
	if driver != nil {
		if driver.Driver() != driverName {
			return nil, driverIdentityMismatchErr(driverName, driver.Driver())
		}
		return driver, nil
	}

	return nil, unknownDriverErr(driverName)
}

// Has reports whether a driver is registered for driverName.
func (r *Registry) Has(driverName string) bool {
	if r == nil {
		return false
	}

	r.mu.RLock()
	_, ok := r.drivers[driverName]
	r.mu.RUnlock()

	return ok
}

// Drivers returns the registered driver names in sorted order.
func (r *Registry) Drivers() []string {
	if r == nil {
		return nil
	}

	r.mu.RLock()
	names := make([]string, 0, len(r.drivers))
	for name := range r.drivers {
		names = append(names, name)
	}
	r.mu.RUnlock()

	sort.Strings(names)

	return names
}

// Driver looks up the default driver for driverName, returning ErrUnknownDriver
// if driverName is not supported.
func Driver(driverName string) (LLMDriver, error) {
	return defaultRegistry.Driver(driverName)
}

// DriverWithClient resolves the default driver factory for driverName with an
// injected *http.Client, returning ErrUnknownDriver if unsupported.
func DriverWithClient(driverName string, client *http.Client) (LLMDriver, error) {
	return defaultRegistry.DriverWithClient(driverName, client)
}

// IsSupportedDriver reports whether driverName is one of the supported AI
// provider drivers.
func IsSupportedDriver(driverName string) bool {
	return models.IsValidAIProviderDriver(driverName)
}

// SupportedDrivers returns a copy of the supported AI provider driver names.
func SupportedDrivers() []string {
	names := make([]string, len(supportedDrivers))
	copy(names, supportedDrivers)

	return names
}

// ValidateDriver rejects unknown driver names with an HTTP 422 error.
func ValidateDriver(driverName string) error {
	if !IsSupportedDriver(driverName) {
		return unknownDriverErr(driverName)
	}

	return nil
}

// DriverRule validates a request input field against the supported AI provider drivers.
type DriverRule struct{}

func (DriverRule) Validate(_ context.Context, field validation.Field) error {
	if err := ValidateDriver(field.String()); err != nil {
		return field.Fail("The :attribute must be one of: openai_compatible.")
	}

	return nil
}

func newDefaultOpenAICompatibleDriver(client *http.Client) LLMDriver {
	return NewOpenAICompatibleDriver(client)
}

func unknownDriverErr(driverName string) error {
	return fmt.Errorf("llm: unknown driver %q: %w", driverName, ErrUnknownDriver)
}

func driverIdentityMismatchErr(requested, actual string) error {
	return fmt.Errorf("llm: resolved driver %q does not match requested driver %q: %w", actual, requested, ErrDriverIdentityMismatch)
}
