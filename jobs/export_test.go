package jobs

import (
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
