package jobs

import (
	"net/http"
	"time"

	"app/inbox"
	"app/llm"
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

func WithLLMRegistry(reg *llm.Registry) func() {
	prev := overrideLLMRegistry
	overrideLLMRegistry = reg

	return func() {
		overrideLLMRegistry = prev
	}
}

func WithLLMHTTPClient(client *http.Client) func() {
	prev := overrideLLMClient
	overrideLLMClient = client

	return func() {
		overrideLLMClient = prev
	}
}

func WithKnowledgeRetriever(retriever services.KnowledgeRetriever) func() {
	prev := overrideKnowledgeRetr
	overrideKnowledgeRetr = retriever

	return func() {
		overrideKnowledgeRetr = prev
	}
}

// ResolveInboundEventTimeForTest exposes resolveInboundEventTime to the
// external jobs_test package so the inclusive [now-24h, now] clamp can be
// unit-tested directly with a frozen reference time.
func ResolveInboundEventTimeForTest(j ProcessIncomingMessageJob, fallback time.Time) time.Time {
	return resolveInboundEventTime(j, fallback)
}

// SanitizedQueueErrorForTest exposes sanitizedQueueError to jobs_test.
func SanitizedQueueErrorForTest(sanitized *string) error {
	return sanitizedQueueError(sanitized)
}

// SanitizedTurnErrorForTest exposes sanitizedTurnError to jobs_test.
func SanitizedTurnErrorForTest(existing *string, err error) *string {
	return sanitizedTurnError(existing, err)
}
