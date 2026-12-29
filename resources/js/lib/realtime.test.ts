/**
 * UIT003 — realtime contract pinning tests.
 *
 * These tests pin the CURRENT contract of resources/js/lib/realtime.ts against the
 * preserved backend broadcast contract in ws/broadcast.go (event names and
 * BroadcastAs() values) and ws/broadcaster.go / ws/broadcast.go channel templates:
 *
 *   private-tenant.{tenant_uuid}.inboxes
 *   private-tenant.{tenant_uuid}.conversation.{conversation_uuid}
 *
 * Events and payloads come from the Go structs' JSON tags, which are snake_case:
 * tenant_uuid, inbox_uuid, conversation_uuid, contact_uuid, message_uuid,
 * agent_uuid, agent_kind, attachment_uuid, external_message_id, delivery_status,
 * is_typing, is_active, previous_status, previous_agent_uuid, updated_fields,
 * messaging_window_expires_at, external_media_id, original_filename, mime_type,
 * size_bytes, last_active_at, sent_at, created_at, updated_at, assigned_at.
 *
 * The production module is never modified. The real Echo client is constructed in
 * jsdom (only the public VITE_REVERB_APP_KEY env var is stubbed, exactly as the app
 * bootstraps it), and events are dispatched through the real pusher-js dispatcher
 * so the assertions exercise real listener registration rather than a mock.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import * as realtime from '@/lib/realtime';

// ---------------------------------------------------------------------------
// Contract constants mirrored from ws/broadcast.go
// ---------------------------------------------------------------------------

const TENANT_UUID = '01950000-0000-7000-8000-000000000001';
const OTHER_TENANT_UUID = '01950000-0000-7000-8000-000000000002';
const CONVERSATION_UUID = '01950000-0000-7000-8000-000000000010';
const OTHER_CONVERSATION_UUID = '01950000-0000-7000-8000-000000000011';
const INBOX_UUID = '01950000-0000-7000-8000-000000000101';
const MESSAGE_UUID = '01950000-0000-7000-8000-000000000201';
const ATTACHMENT_UUID = '01950000-0000-7000-8000-000000000301';
const AGENT_UUID = '01950000-0000-7000-8000-000000000401';

/** `ws.Event*` constants from ws/broadcast.go. */
const BACKEND_EVENT_NAMES = [
    'inbox.updated',
    'conversation.created',
    'conversation.updated',
    'conversation.assigned',
    'message.received',
    'message.sent',
    'internal_note.created',
    'conversation.typing',
    'availability.updated',
    'attachment.updated',
] as const;

const TIMESTAMP = '2026-12-29T18:30:00Z';

/**
 * Narrow structural view over the real Echo channel as registered by pusher-js.
 * `subscription.callbacks._callbacks` is the pusher-js CallbackRegistry keyed by
 * `_<eventName>` (see node_modules/pusher-js CallbackRegistry.prefix); `emit` is the
 * pusher-js Dispatcher entry point used to deliver a server frame.
 */
interface Dispatcher {
    emit: (eventName: string, data?: unknown) => void;
}

interface WireSubscription {
    callbacks: { _callbacks: Record<string, Array<{ fn: (payload: unknown) => void }>> };
    emit: Dispatcher['emit'];
}

interface WireChannel {
    name: string;
    subscription: WireSubscription;
}

function connectorChannels(): Record<string, WireChannel> {
    const echo = realtime.getRealtimeClient();
    if (!echo) {
        throw new Error('realtime.test: expected a configured Echo client');
    }

    return (echo as unknown as { connector: { channels: Record<string, WireChannel> } }).connector.channels;
}

function wireChannel(wireName: string): WireChannel {
    const channel = connectorChannels()[wireName];
    if (!channel) {
        throw new Error(`realtime.test: missing wire channel ${wireName}`);
    }

    return channel;
}

/** Returns the raw event names registered on a wire channel (leading `_` stripped). */
function registeredEventNames(wireName: string): string[] {
    return Object.keys(wireChannel(wireName).subscription.callbacks._callbacks)
        .map((key) => (key.startsWith('_') ? key.slice(1) : key))
        .sort();
}

/**
 * Emits a server frame on a wire channel. Echo registers listeners through
 * `channel.listen('.event.name')`, which pushes the leading dot off so the
 * broadcaster emits the bare `event.name` (ws/broadcast.go BroadcastAs()).
 */
function emitOnChannel(wireName: string, eventName: string, payload: unknown): void {
    wireChannel(wireName).subscription.emit(eventName, payload);
}

const INBOX_WIRE = `private-tenant.${TENANT_UUID}.inboxes`;
const CONVERSATION_WIRE = `private-tenant.${TENANT_UUID}.conversation.${CONVERSATION_UUID}`;

beforeEach(() => {
    // Only the public browser-safe Reverb key is needed to construct the client;
    // no socket is opened because jsdom never performs a real websocket handshake.
    vi.stubEnv('VITE_REVERB_APP_KEY', 'uit003-test-key');
});

afterEach(() => {
    realtime.disconnectRealtime();
    vi.unstubAllEnvs();
});

// ---------------------------------------------------------------------------
// Channel templates and event names
// ---------------------------------------------------------------------------

describe('realtime backend contract: channels and event names (UIT003)', () => {
    it('exposes the backend BroadcastAs() event names exactly once each', () => {
        expect(Object.values(realtime.REALTIME_EVENTS).sort()).toEqual(
            BACKEND_EVENT_NAMES.map((name) => `.${name}`).sort(),
        );
        expect(new Set(Object.values(realtime.REALTIME_EVENTS)).size).toBe(BACKEND_EVENT_NAMES.length);
    });

    it('builds the preserved private channel templates for tenant inboxes and conversations', () => {
        expect(realtime.tenantInboxChannelName(TENANT_UUID)).toBe(`tenant.${TENANT_UUID}.inboxes`);
        expect(realtime.conversationChannelName(TENANT_UUID, CONVERSATION_UUID)).toBe(
            `tenant.${TENANT_UUID}.conversation.${CONVERSATION_UUID}`,
        );

        // Echo prepends `private-` for `.private(...)`; the wire names must match ws/broadcast.go.
        expect(`private-${realtime.tenantInboxChannelName(TENANT_UUID)}`).toBe(INBOX_WIRE);
        expect(`private-${realtime.conversationChannelName(TENANT_UUID, CONVERSATION_UUID)}`).toBe(CONVERSATION_WIRE);
    });

    it('strips repeated private prefixes so Echo never double-prefixes the wire channel', () => {
        const bare = `tenant.${TENANT_UUID}.inboxes`;
        expect(realtime.stripPrivateChannelPrefix(bare)).toBe(bare);
        expect(realtime.stripPrivateChannelPrefix(`private-${bare}`)).toBe(bare);
        expect(realtime.stripPrivateChannelPrefix(`private-private-${bare}`)).toBe(bare);
        expect(realtime.stripPrivateChannelPrefix(`  ${bare}  `)).toBe(bare);
        // Only a leading `private-` prefix is stripped; the rest is preserved verbatim.
        expect(realtime.stripPrivateChannelPrefix(`private-runner.${bare}`)).toBe(`runner.${bare}`);
    });

    it('extracts the tenant uuid from both preserved channel templates', () => {
        expect(realtime.extractTenantUuidFromChannel(INBOX_WIRE)).toBe(TENANT_UUID);
        expect(realtime.extractTenantUuidFromChannel(CONVERSATION_WIRE)).toBe(TENANT_UUID);
        expect(realtime.extractTenantUuidFromChannel(`private-tenant.${TENANT_UUID}.unknown`)).toBeNull();
    });

    it('rejects channel segments that would escape the preserved channel template', () => {
        expect(() => realtime.tenantInboxChannelName('')).toThrow(/invalid tenant_uuid/);
        expect(() => realtime.tenantInboxChannelName('tenant.with.dots')).toThrow(/invalid tenant_uuid/);
        expect(() => realtime.tenantInboxChannelName(' tenant')).toThrow(/invalid tenant_uuid/);
        expect(() => realtime.conversationChannelName(TENANT_UUID, 'conv.with.dots')).toThrow(
            /invalid conversation_uuid/,
        );
    });
});

// ---------------------------------------------------------------------------
// Tenant inbox channel subscription
// ---------------------------------------------------------------------------

describe('realtime tenant inbox subscription contract (UIT003)', () => {
    it('subscribes to private-tenant.{tenant}.inboxes and registers the inbox event names', () => {
        const unsubscribe = realtime.subscribeTenantInboxes(TENANT_UUID, {
            onInboxUpdated: () => {},
            onConversationCreated: () => {},
            onConversationUpdated: () => {},
            onConversationAssigned: () => {},
            onMessageReceived: () => {},
            onMessageSent: () => {},
            onAvailabilityUpdated: () => {},
            onSubscribed: () => {},
            onError: () => {},
        });

        expect(Object.keys(connectorChannels())).toEqual([INBOX_WIRE]);
        expect(registeredEventNames(INBOX_WIRE)).toEqual(
            [
                'availability.updated',
                'conversation.assigned',
                'conversation.created',
                'conversation.updated',
                'inbox.updated',
                'message.received',
                'message.sent',
                'pusher:subscription_error',
                'pusher:subscription_succeeded',
            ].sort(),
        );

        unsubscribe();
        expect(Object.keys(connectorChannels())).toEqual([]);
    });

    it('handles snake_case inbox.updated payloads scoped to the tenant', () => {
        const onInboxUpdated = vi.fn();
        const unsubscribe = realtime.subscribeTenantInboxes(TENANT_UUID, { onInboxUpdated });

        const payload = {
            tenant_uuid: TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            name: 'WhatsApp Main',
            channel: 'whatsapp',
            category: 'general',
            is_active: true,
            action: 'updated',
            updated_at: TIMESTAMP,
        };

        emitOnChannel(INBOX_WIRE, 'inbox.updated', payload);

        expect(onInboxUpdated).toHaveBeenCalledTimes(1);
        expect(onInboxUpdated).toHaveBeenCalledWith(payload);

        unsubscribe();
    });

    it('handles snake_case availability.updated payloads on the tenant inbox channel', () => {
        const onAvailabilityUpdated = vi.fn();
        const unsubscribe = realtime.subscribeTenantInboxes(TENANT_UUID, { onAvailabilityUpdated });

        const payload = {
            tenant_uuid: TENANT_UUID,
            agent_uuid: AGENT_UUID,
            agent_kind: 'human',
            availability: 'online',
            last_active_at: TIMESTAMP,
            updated_at: TIMESTAMP,
        };

        emitOnChannel(INBOX_WIRE, 'availability.updated', payload);

        expect(onAvailabilityUpdated).toHaveBeenCalledTimes(1);
        expect(onAvailabilityUpdated).toHaveBeenCalledWith(payload);

        unsubscribe();
    });

    it('handles snake_case conversation and message payloads on the tenant inbox feed', () => {
        const onConversationCreated = vi.fn();
        const onConversationUpdated = vi.fn();
        const onConversationAssigned = vi.fn();
        const onMessageReceived = vi.fn();

        const unsubscribe = realtime.subscribeTenantInboxes(TENANT_UUID, {
            onConversationCreated,
            onConversationUpdated,
            onConversationAssigned,
            onMessageReceived,
        });

        const created = {
            tenant_uuid: TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            conversation_uuid: CONVERSATION_UUID,
            contact_uuid: '01950000-0000-7000-8000-000000000501',
            channel: 'livechat',
            status: 'open',
            interaction_type: 'direct_message',
            messaging_window_expires_at: null,
            subject: null,
            agent_uuid: AGENT_UUID,
            agent_kind: 'human',
            created_at: TIMESTAMP,
        };
        const updated = {
            tenant_uuid: TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            conversation_uuid: CONVERSATION_UUID,
            status: 'resolved',
            previous_status: 'open',
            updated_fields: ['status'],
            updated_at: TIMESTAMP,
        };
        const assigned = {
            tenant_uuid: TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            conversation_uuid: CONVERSATION_UUID,
            agent_uuid: AGENT_UUID,
            agent_kind: 'human',
            previous_agent_uuid: AGENT_UUID,
            previous_agent_kind: 'ai',
            assigned_at: TIMESTAMP,
        };
        const received = {
            tenant_uuid: TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            conversation_uuid: CONVERSATION_UUID,
            contact_uuid: '01950000-0000-7000-8000-000000000501',
            message_uuid: MESSAGE_UUID,
            channel: 'livechat',
            direction: 'inbound',
            sender_type: 'contact',
            body: 'Hello',
            external_message_id: 'ext-1',
            created_at: TIMESTAMP,
        };

        emitOnChannel(INBOX_WIRE, 'conversation.created', created);
        emitOnChannel(INBOX_WIRE, 'conversation.updated', updated);
        emitOnChannel(INBOX_WIRE, 'conversation.assigned', assigned);
        emitOnChannel(INBOX_WIRE, 'message.received', received);

        expect(onConversationCreated).toHaveBeenCalledWith(created);
        expect(onConversationUpdated).toHaveBeenCalledWith(updated);
        expect(onConversationAssigned).toHaveBeenCalledWith(assigned);
        expect(onMessageReceived).toHaveBeenCalledWith(received);

        unsubscribe();
    });

    it('feeds delivery_status from the snake_case message.sent payload', () => {
        const onMessageSent = vi.fn();
        const onDeliveryStatusUpdated = vi.fn();

        const unsubscribe = realtime.subscribeTenantInboxes(TENANT_UUID, {
            onMessageSent,
            onDeliveryStatusUpdated,
        });

        const sent = {
            tenant_uuid: TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            conversation_uuid: CONVERSATION_UUID,
            message_uuid: MESSAGE_UUID,
            channel: 'livechat',
            direction: 'outbound',
            sender_type: 'agent',
            agent_uuid: AGENT_UUID,
            agent_kind: 'human',
            delivery_status: 'sent',
            body: 'On its way',
            created_at: TIMESTAMP,
        };

        emitOnChannel(INBOX_WIRE, 'message.sent', sent);

        expect(onMessageSent).toHaveBeenCalledWith(sent);
        expect(onDeliveryStatusUpdated).toHaveBeenCalledWith(sent);

        unsubscribe();
    });

    it('ignores snake_case payloads scoped to a different tenant', () => {
        const onInboxUpdated = vi.fn();
        const onMessageReceived = vi.fn();

        const unsubscribe = realtime.subscribeTenantInboxes(TENANT_UUID, {
            onInboxUpdated,
            onMessageReceived,
        });

        emitOnChannel(INBOX_WIRE, 'inbox.updated', {
            tenant_uuid: OTHER_TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            updated_at: TIMESTAMP,
        });
        emitOnChannel(INBOX_WIRE, 'message.received', {
            tenant_uuid: OTHER_TENANT_UUID,
            conversation_uuid: CONVERSATION_UUID,
            message_uuid: MESSAGE_UUID,
            created_at: TIMESTAMP,
        });

        expect(onInboxUpdated).not.toHaveBeenCalled();
        expect(onMessageReceived).not.toHaveBeenCalled();

        unsubscribe();
    });

    it('ignores camelCase payload keys, pinning the snake_case backend contract', () => {
        const onInboxUpdated = vi.fn();
        const onMessageReceived = vi.fn();

        const unsubscribe = realtime.subscribeTenantInboxes(TENANT_UUID, {
            onInboxUpdated,
            onMessageReceived,
        });

        emitOnChannel(INBOX_WIRE, 'inbox.updated', {
            tenantUuid: TENANT_UUID,
            inboxUuid: INBOX_UUID,
            updatedAt: TIMESTAMP,
        });
        emitOnChannel(INBOX_WIRE, 'message.received', {
            tenantUuid: TENANT_UUID,
            conversationUuid: CONVERSATION_UUID,
            messageUuid: MESSAGE_UUID,
            createdAt: TIMESTAMP,
        });

        expect(onInboxUpdated).not.toHaveBeenCalled();
        expect(onMessageReceived).not.toHaveBeenCalled();

        unsubscribe();
    });
});

// ---------------------------------------------------------------------------
// Conversation channel subscription
// ---------------------------------------------------------------------------

describe('realtime conversation subscription contract (UIT003)', () => {
    it('subscribes to private-tenant.{tenant}.conversation.{conversation} and registers its event names', () => {
        const unsubscribe = realtime.subscribeConversation(TENANT_UUID, CONVERSATION_UUID, {
            onConversationCreated: () => {},
            onConversationUpdated: () => {},
            onConversationAssigned: () => {},
            onMessageReceived: () => {},
            onMessageSent: () => {},
            onInternalNoteCreated: () => {},
            onAttachmentUpdated: () => {},
            onTyping: () => {},
            onSubscribed: () => {},
            onError: () => {},
        });

        expect(Object.keys(connectorChannels())).toEqual([CONVERSATION_WIRE]);
        expect(registeredEventNames(CONVERSATION_WIRE)).toEqual(
            [
                'attachment.updated',
                'conversation.assigned',
                'conversation.created',
                'conversation.typing',
                'conversation.updated',
                'internal_note.created',
                'message.received',
                'message.sent',
                'pusher:subscription_error',
                'pusher:subscription_succeeded',
            ].sort(),
        );

        unsubscribe();
        expect(Object.keys(connectorChannels())).toEqual([]);
    });

    it('handles snake_case conversation.typing payloads including the is_typing boolean', () => {
        const onTyping = vi.fn();
        const unsubscribe = realtime.subscribeConversation(TENANT_UUID, CONVERSATION_UUID, { onTyping });

        const payload = {
            tenant_uuid: TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            conversation_uuid: CONVERSATION_UUID,
            agent_uuid: AGENT_UUID,
            agent_kind: 'ai',
            is_typing: true,
            sent_at: TIMESTAMP,
        };

        emitOnChannel(CONVERSATION_WIRE, 'conversation.typing', payload);

        expect(onTyping).toHaveBeenCalledTimes(1);
        expect(onTyping).toHaveBeenCalledWith(payload);

        // is_typing must be a JSON boolean, not a stringified flag.
        emitOnChannel(CONVERSATION_WIRE, 'conversation.typing', { ...payload, is_typing: 'true' });
        expect(onTyping).toHaveBeenCalledTimes(1);

        unsubscribe();
    });

    it('handles snake_case internal_note.created payloads', () => {
        const onInternalNoteCreated = vi.fn();
        const unsubscribe = realtime.subscribeConversation(TENANT_UUID, CONVERSATION_UUID, {
            onInternalNoteCreated,
        });

        const payload = {
            tenant_uuid: TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            conversation_uuid: CONVERSATION_UUID,
            message_uuid: MESSAGE_UUID,
            direction: 'internal_note',
            sender_type: 'agent',
            agent_uuid: AGENT_UUID,
            agent_kind: 'human',
            body: 'internal context',
            created_at: TIMESTAMP,
        };

        emitOnChannel(CONVERSATION_WIRE, 'internal_note.created', payload);

        expect(onInternalNoteCreated).toHaveBeenCalledTimes(1);
        expect(onInternalNoteCreated).toHaveBeenCalledWith(payload);

        unsubscribe();
    });

    it('handles snake_case attachment.updated payloads with validated status values', () => {
        const onAttachmentUpdated = vi.fn();
        const unsubscribe = realtime.subscribeConversation(TENANT_UUID, CONVERSATION_UUID, {
            onAttachmentUpdated,
        });

        const payload = {
            tenant_uuid: TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            conversation_uuid: CONVERSATION_UUID,
            message_uuid: MESSAGE_UUID,
            attachment_uuid: ATTACHMENT_UUID,
            original_filename: 'invoice.pdf',
            mime_type: 'application/pdf',
            size_bytes: 2048,
            external_media_id: 'media-1',
            status: 'ready',
            updated_at: TIMESTAMP,
        };

        emitOnChannel(CONVERSATION_WIRE, 'attachment.updated', payload);

        expect(onAttachmentUpdated).toHaveBeenCalledTimes(1);
        expect(onAttachmentUpdated).toHaveBeenCalledWith(payload);

        // Statuses outside ATTACHMENT_STATUSES are rejected by the guard.
        emitOnChannel(CONVERSATION_WIRE, 'attachment.updated', { ...payload, status: 'done' });
        expect(onAttachmentUpdated).toHaveBeenCalledTimes(1);

        unsubscribe();
    });

    it('ignores conversation payloads addressed to a different conversation', () => {
        const onMessageReceived = vi.fn();
        const unsubscribe = realtime.subscribeConversation(TENANT_UUID, CONVERSATION_UUID, {
            onMessageReceived,
        });

        emitOnChannel(CONVERSATION_WIRE, 'message.received', {
            tenant_uuid: TENANT_UUID,
            inbox_uuid: INBOX_UUID,
            conversation_uuid: OTHER_CONVERSATION_UUID,
            message_uuid: MESSAGE_UUID,
            body: 'wrong thread',
            created_at: TIMESTAMP,
        });

        expect(onMessageReceived).not.toHaveBeenCalled();

        unsubscribe();
    });
});

// ---------------------------------------------------------------------------
// Shared subscription lifecycle and rerouting
// ---------------------------------------------------------------------------

describe('realtime subscription lifecycle contract (UIT003)', () => {
    it('shares the underlying Reverb channel until the last tenant inbox holder unsubscribes', () => {
        const first = realtime.subscribeTenantInboxes(TENANT_UUID, { onInboxUpdated: () => {} });
        const second = realtime.subscribeTenantInboxes(TENANT_UUID, { onInboxUpdated: () => {} });

        expect(Object.keys(connectorChannels())).toEqual([INBOX_WIRE]);

        first();
        expect(Object.keys(connectorChannels())).toEqual([INBOX_WIRE]);

        second();
        expect(Object.keys(connectorChannels())).toEqual([]);
    });

    it('keeps the active tenant inbox subscription mounted across conversation navigation', () => {
        const unsubscribeInbox = realtime.subscribeTenantInboxes(TENANT_UUID, { onInboxUpdated: () => {} });
        const unsubscribeConversation = realtime.subscribeConversation(TENANT_UUID, CONVERSATION_UUID, {
            onMessageReceived: () => {},
        });

        expect(Object.keys(connectorChannels()).sort()).toEqual([CONVERSATION_WIRE, INBOX_WIRE].sort());

        unsubscribeConversation();
        expect(Object.keys(connectorChannels())).toEqual([INBOX_WIRE]);

        unsubscribeInbox();
        expect(Object.keys(connectorChannels())).toEqual([]);
    });

    it('drops foreign-tenant channels when the active tenant changes', () => {
        const unsubscribeForeignInbox = realtime.subscribeTenantInboxes(OTHER_TENANT_UUID, {
            onInboxUpdated: () => {},
        });
        const unsubscribeForeignConversation = realtime.subscribeConversation(
            OTHER_TENANT_UUID,
            OTHER_CONVERSATION_UUID,
            { onMessageReceived: () => {} },
        );

        expect(Object.keys(connectorChannels()).sort()).toEqual(
            [
                `private-tenant.${OTHER_TENANT_UUID}.conversation.${OTHER_CONVERSATION_UUID}`,
                `private-tenant.${OTHER_TENANT_UUID}.inboxes`,
            ].sort(),
        );

        const unsubscribeActive = realtime.subscribeTenantInboxes(TENANT_UUID, { onInboxUpdated: () => {} });

        // Only the active tenant's inbox channel remains subscribed.
        expect(Object.keys(connectorChannels())).toEqual([INBOX_WIRE]);

        unsubscribeForeignInbox();
        unsubscribeForeignConversation();
        unsubscribeActive();
    });

    it('retains the tenant inbox subscription without registering listeners', () => {
        const release = realtime.retainTenantInboxSubscription(TENANT_UUID);

        expect(Object.keys(connectorChannels())).toEqual([INBOX_WIRE]);
        expect(registeredEventNames(INBOX_WIRE)).toEqual([]);

        release();
        expect(Object.keys(connectorChannels())).toEqual([]);
    });
});
