## Specification: TASK032
Add resources/js/lib/presence.ts to call POST /presence/heartbeat with the connected socket_id using JSON fetch and CSRF, refreshing frequently enough to remain within the 90-second socket expiration.
Call POST /presence/disconnect from resources/js/lib/presence.ts when the socket or tenant lifecycle disconnects, using a CSRF-compatible request without Inertia navigation.
Keep resources/js/lib/presence.ts SSR-safe and stop heartbeat timers and listeners when the connection is replaced, disconnected, or unmounted.