## Specification: TASK004
Add re-exports for InboxUpdatedEvent and AvailabilityUpdatedEvent to resources/js/types/index.ts, replacing their current absence from the barrel.
Replace the local InboxUpdatedEvent and AvailabilityUpdatedEvent declarations in resources/js/lib/realtime.ts with type imports from @/types, following the existing event import pattern and preserving realtime runtime behavior.