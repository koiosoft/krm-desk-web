## Specification: TASK031
Add resources/js/lib/realtime.ts to connect using browser-safe VITE_REVERB_* values and subscribe to the tenant inbox and selected conversation private channels without double-prefixing private-.
Handle conversation, message, delivery-status, typing, and availability updates in resources/js/lib/realtime.ts through canonical UUID-based payloads.
Make resources/js/lib/realtime.ts safe for SSR and tenant switching, cleaning up foreign-tenant subscriptions while allowing the tenant inbox subscription to remain mounted during thread navigation.