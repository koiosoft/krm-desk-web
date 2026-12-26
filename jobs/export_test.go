package jobs

import (
	"time"

	"app/inbox"
	"app/services"
)

func WithChannelDriverRegistry(reg *inbox.Registry) func() {
	prev := resolveChannelDriver
	if reg == nil {
		resolveChannelDriver = inbox.Driver
	} else {
		resolveChannelDriver = reg.Driver
	}

	return func() {
		resolveChannelDriver = prev
	}
}

func WithMediaStorage(storage services.MediaStorage) func() {
	prev := overrideMediaStorage
	overrideMediaStorage = storage

	return func() {
		overrideMediaStorage = prev
	}
}

// ResolveInboundEventTimeForTest exposes resolveInboundEventTime to the
// external jobs_test package so the inclusive [now-24h, now] clamp can be
// unit-tested directly with a frozen reference time.
func ResolveInboundEventTimeForTest(j ProcessIncomingMessageJob, fallback time.Time) time.Time {
	return resolveInboundEventTime(j, fallback)
}
