import { describe, expect, it } from 'vitest';

import {
    CHANNEL_COLOR_CLASSES,
    CHANNEL_ICONS,
    CHANNEL_LABELS,
    DELIVERY_STATUS_LABELS,
    STATUS_LABELS,
    TYPING_EXPIRY_MS,
    WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS,
    buildAttachmentUrl,
    buildConversationHref,
    buildFilterQueryParams,
    buildPageHref,
    compareIsoTimestampsAsc,
    conversationLiveReducer,
    extractSimulateErrorMessage,
    formatAttachmentBytes,
    formatUtcTimestamp,
    getAvailabilityDotClass,
    getConnectionDotClass,
    getStatusBadgeVariant,
    getWhatsAppWindowState,
    initialConversationLiveState,
    isInboxSelectableForCreation,
    isWhatsAppWindowExpired,
    resolveAgentSummary,
    sortConversationsByRecency,
    upsertAttachmentOnMessage,
    upsertThreadMessage,
    type ConversationLiveAction,
    type ConversationLiveState,
} from '@/lib/conversation-utils';
import type {
    Agent,
    Attachment,
    AttachmentUpdatedEvent,
    Conversation,
    ConversationDetail,
    ConversationInbox,
    Inbox,
    Message,
} from '@/types';

function makeInbox(overrides: Partial<ConversationInbox> = {}): ConversationInbox {
    return {
        uuid: 'inbox-1',
        name: 'Support Email',
        channel: 'email',
        category: 'support',
        is_active: true,
        deleted_at: null,
        ...overrides,
    };
}

function makeAgent(overrides: Partial<Agent> = {}): Agent {
    return {
        uuid: 'agent-1',
        kind: 'human',
        display_name: 'Alice',
        is_active: true,
        ...overrides,
    };
}

function makeAttachment(overrides: Partial<Attachment> = {}): Attachment {
    return {
        uuid: 'att-1',
        original_filename: 'file.pdf',
        mime_type: 'application/pdf',
        size_bytes: 1024,
        external_media_id: null,
        status: 'ready',
        created_at: '2026-12-31T10:00:00.000Z',
        updated_at: '2026-12-31T10:00:00.000Z',
        ...overrides,
    };
}

function makeMessage(overrides: Partial<Message> = {}): Message {
    return {
        uuid: 'msg-1',
        direction: 'inbound',
        sender_type: 'contact',
        sender_agent: null,
        body: 'Hello',
        delivery_status: 'sent',
        external_message_id: null,
        channel_metadata: {},
        attempts: 0,
        last_error: null,
        created_at: '2026-12-31T10:00:00.000Z',
        updated_at: '2026-12-31T10:00:00.000Z',
        ...overrides,
    };
}

function makeConversation(overrides: Partial<Conversation> = {}): Conversation {
    return {
        uuid: 'conv-1',
        inbox: makeInbox(),
        contact: {
            uuid: 'cust-1',
            name: 'Customer One',
            email: 'c1@example.com',
            phone: null,
            external_id: null,
        },
        channel_metadata: {},
        assigned_agent: null,
        status: 'open',
        interaction_type: 'email',
        subject: 'Help',
        external_thread_id: null,
        messaging_window_expires_at: null,
        last_message_at: '2026-12-31T10:00:00.000Z',
        created_at: '2026-12-31T09:00:00.000Z',
        updated_at: '2026-12-31T10:00:00.000Z',
        ...overrides,
    };
}

function makeConversationDetail(overrides: Partial<ConversationDetail> = {}): ConversationDetail {
    return {
        ...makeConversation(),
        messages: [makeMessage()],
        ...overrides,
    };
}

function makeAttachmentEvent(overrides: Partial<AttachmentUpdatedEvent> = {}): AttachmentUpdatedEvent {
    return {
        tenant_uuid: 'tenant-1',
        inbox_uuid: 'inbox-1',
        conversation_uuid: 'conv-1',
        message_uuid: 'msg-1',
        attachment_uuid: 'att-1',
        original_filename: 'updated.pdf',
        mime_type: 'application/pdf',
        size_bytes: 2048,
        external_media_id: 'media-123',
        status: 'ready',
        updated_at: '2026-12-31T10:05:00.000Z',
        ...overrides,
    };
}

describe('conversation-utils helpers (UNIT001)', () => {
    it('exports expected literal maps, icons, and typing expiry constant', () => {
        expect(CHANNEL_LABELS).toEqual({
            email: 'Email',
            livechat: 'Live Chat',
            whatsapp: 'WhatsApp',
            meta: 'Meta',
            mercadolibre: 'Mercado Libre',
        });
        expect(Object.keys(CHANNEL_ICONS)).toEqual(['email', 'livechat', 'whatsapp', 'meta', 'mercadolibre']);
        expect(CHANNEL_COLOR_CLASSES).toEqual({
            whatsapp: 'text-channel-whatsapp',
            meta: 'text-channel-instagram',
            mercadolibre: 'text-channel-mercadolibre',
            livechat: 'text-channel-livechat',
            email: 'text-channel-email',
        });
        expect(STATUS_LABELS).toEqual({
            open: 'Open',
            resolved: 'Resolved',
            abandoned: 'Abandoned',
        });
        expect(DELIVERY_STATUS_LABELS).toEqual({
            pending: 'Queued',
            processing: 'Sending',
            sent: 'Sent',
            failed: 'Failed',
        });
        expect(TYPING_EXPIRY_MS).toBe(4_500);
    });

    it('returns expected status badge variants and dot classes', () => {
        expect(getStatusBadgeVariant('open')).toBe('default');
        expect(getStatusBadgeVariant('resolved')).toBe('secondary');
        expect(getStatusBadgeVariant('abandoned')).toBe('outline');

        expect(getConnectionDotClass('connected')).toBe('bg-primary');
        expect(getConnectionDotClass('connecting')).toBe('bg-accent');
        expect(getConnectionDotClass('reconnecting')).toBe('bg-accent');
        expect(getConnectionDotClass('disconnected')).toBe('bg-muted-foreground');

        expect(getAvailabilityDotClass('online')).toBe('bg-primary');
        expect(getAvailabilityDotClass('ONLINE')).toBe('bg-primary');
        expect(getAvailabilityDotClass('away')).toBe('bg-accent');
        expect(getAvailabilityDotClass('busy')).toBe('bg-accent');
        expect(getAvailabilityDotClass('offline')).toBe('bg-muted-foreground');
    });

    it('orders ISO timestamps ascending with lexical fallback for equal/invalid timestamps', () => {
        expect(compareIsoTimestampsAsc('2026-12-31T10:00:00.000Z', '2026-12-31T11:00:00.000Z')).toBeLessThan(0);
        expect(compareIsoTimestampsAsc('2026-12-31T12:00:00.000Z', '2026-12-31T11:00:00.000Z')).toBeGreaterThan(0);
        expect(compareIsoTimestampsAsc('2026-12-31T10:00:00.000Z', '2026-12-31T10:00:00.000Z')).toBe(0);
        expect(compareIsoTimestampsAsc('invalid-a', 'invalid-b')).toBe('invalid-a'.localeCompare('invalid-b'));
        expect(compareIsoTimestampsAsc('invalid', '2026-12-31T10:00:00.000Z')).toBeLessThan(0);
        expect(compareIsoTimestampsAsc('2026-12-31T10:00:00.000Z', 'invalid')).toBeGreaterThan(0);
    });

    it('formats UTC timestamps and returns empty string for empty or invalid values', () => {
        expect(formatUtcTimestamp(null)).toBe('');
        expect(formatUtcTimestamp(undefined)).toBe('');
        expect(formatUtcTimestamp('not-a-date')).toBe('');
        expect(formatUtcTimestamp('2026-12-31T15:05:00.000Z')).toMatch(/Dec 31.*15:05 UTC$/);
    });

    it('formats attachment byte sizes and encodes attachment URLs', () => {
        expect(formatAttachmentBytes(0)).toBe('0 B');
        expect(formatAttachmentBytes(-10)).toBe('0 B');
        expect(formatAttachmentBytes(Number.NaN)).toBe('0 B');
        expect(formatAttachmentBytes(512)).toBe('512 B');
        expect(formatAttachmentBytes(1024)).toBe('1.0 KB');
        expect(formatAttachmentBytes(1536)).toBe('1.5 KB');
        expect(formatAttachmentBytes(1024 * 1024)).toBe('1.0 MB');
        expect(formatAttachmentBytes(2.5 * 1024 * 1024)).toBe('2.5 MB');
        expect(buildAttachmentUrl('att/with space')).toBe('/attachments/att%2Fwith%20space');
    });

    it('evaluates inbox selectability for both ConversationInbox and Inbox shapes', () => {
        expect(isInboxSelectableForCreation(makeInbox({ is_active: true }))).toBe(true);
        expect(isInboxSelectableForCreation(makeInbox({ is_active: false }))).toBe(false);

        const activeFullInbox = {
            ...makeInbox({ is_active: true }),
            deleted_at: null,
        } as unknown as Inbox;
        const deletedFullInbox = {
            ...makeInbox({ is_active: true }),
            deleted_at: '2026-12-31T10:00:00.000Z',
        } as unknown as Inbox;
        expect(isInboxSelectableForCreation(activeFullInbox)).toBe(true);
        expect(isInboxSelectableForCreation(deletedFullInbox)).toBe(false);
    });

    it('resolves agents from map or returns fallback summaries', () => {
        const alice = makeAgent({ uuid: 'agent-1', kind: 'human', display_name: 'Alice' });
        const map = new Map<string, Agent>([[alice.uuid, alice]]);

        expect(resolveAgentSummary(map, undefined, 'human')).toBeNull();
        expect(resolveAgentSummary(map, 'agent-1', 'human')).toEqual(alice);
        expect(resolveAgentSummary(map, 'agent-1', 'ai')).toEqual({ ...alice, kind: 'ai' });
        expect(resolveAgentSummary(map, 'unknown-ai', 'ai')).toEqual({
            uuid: 'unknown-ai',
            kind: 'ai',
            display_name: 'AI Agent',
            is_active: true,
        });
        expect(resolveAgentSummary(map, 'unknown-human', undefined)).toEqual({
            uuid: 'unknown-human',
            kind: 'human',
            display_name: 'Agent',
            is_active: true,
        });
    });

    it('extracts simulator error messages with fallback and sanitization', () => {
        expect(extractSimulateErrorMessage(null, 'Fallback')).toBe('Fallback');
        expect(extractSimulateErrorMessage(['bad'], 'Fallback')).toBe('Fallback');
        expect(extractSimulateErrorMessage({}, 'Fallback')).toBe('Fallback');
        expect(extractSimulateErrorMessage({ errors: { body: 'Body is required' } }, 'Fallback')).toBe(
            'Body is required',
        );
        expect(extractSimulateErrorMessage({ errors: { body: ['  ', 'First error'] } }, 'Fallback')).toBe(
            'First error',
        );
        expect(extractSimulateErrorMessage({ errors: { body: ['   '] }, message: 'Top message' }, 'Fallback')).toBe(
            'Top message',
        );
        expect(extractSimulateErrorMessage({ message: '   ' }, 'Fallback')).toBe('Fallback');
    });

    it('upserts attachments immutably while preserving original created_at on update', () => {
        const initial = [makeAttachment({ uuid: 'att-1', created_at: '2026-12-31T09:00:00.000Z' })];
        const updated = upsertAttachmentOnMessage(
            initial,
            makeAttachmentEvent({
                uuid: undefined,
                attachment_uuid: 'att-1',
                updated_at: '2026-12-31T10:10:00.000Z',
            } as Partial<AttachmentUpdatedEvent>),
        );
        expect(updated).toHaveLength(1);
        expect(updated[0].created_at).toBe('2026-12-31T09:00:00.000Z');
        expect(updated[0].updated_at).toBe('2026-12-31T10:10:00.000Z');
        expect(updated[0].original_filename).toBe('updated.pdf');
        expect(initial[0].original_filename).toBe('file.pdf');

        const appended = upsertAttachmentOnMessage(
            undefined,
            makeAttachmentEvent({ attachment_uuid: 'att-2', updated_at: '2026-12-31T10:11:00.000Z' }),
        );
        expect(appended).toHaveLength(1);
        expect(appended[0].uuid).toBe('att-2');
        expect(appended[0].created_at).toBe('2026-12-31T10:11:00.000Z');
    });

    it('guards non-WhatsApp conversations in isWhatsAppWindowExpired', () => {
        const nowMs = Date.parse('2026-12-31T12:00:00.000Z');
        expect(isWhatsAppWindowExpired(null, nowMs)).toBe(false);
        expect(isWhatsAppWindowExpired(makeConversation({ inbox: makeInbox({ channel: 'email' }) }), nowMs)).toBe(
            false,
        );
        expect(
            isWhatsAppWindowExpired(
                makeConversation({
                    inbox: makeInbox({ channel: 'whatsapp' }),
                    messaging_window_expires_at: null,
                }),
                nowMs,
            ),
        ).toBe(true);
        expect(
            isWhatsAppWindowExpired(
                makeConversation({
                    inbox: makeInbox({ channel: 'whatsapp' }),
                    messaging_window_expires_at: 'invalid',
                }),
                nowMs,
            ),
        ).toBe(true);
        expect(
            isWhatsAppWindowExpired(
                makeConversation({
                    inbox: makeInbox({ channel: 'whatsapp' }),
                    messaging_window_expires_at: '2026-12-31T12:00:00.000Z',
                }),
                nowMs,
            ),
        ).toBe(true);
        expect(
            isWhatsAppWindowExpired(
                makeConversation({
                    inbox: makeInbox({ channel: 'whatsapp' }),
                    messaging_window_expires_at: '2026-12-31T12:00:01.000Z',
                }),
                nowMs,
            ),
        ).toBe(false);
    });

    it('classifies WhatsApp window states in getWhatsAppWindowState', () => {
        const nowMs = Date.parse('2026-12-31T12:00:00.000Z');
        expect(
            getWhatsAppWindowState(
                { inbox: { channel: 'email' }, messaging_window_expires_at: '2026-12-31T12:30:00.000Z' },
                nowMs,
            ),
        ).toBe('none');
        expect(
            getWhatsAppWindowState({ inbox: { channel: 'whatsapp' }, messaging_window_expires_at: null }, nowMs),
        ).toBe('expired');
        expect(
            getWhatsAppWindowState({ inbox: { channel: 'whatsapp' }, messaging_window_expires_at: 'invalid' }, nowMs),
        ).toBe('expired');
        expect(
            getWhatsAppWindowState(
                { inbox: { channel: 'whatsapp' }, messaging_window_expires_at: '2026-12-31T12:00:00.000Z' },
                nowMs,
            ),
        ).toBe('expired');
        expect(
            getWhatsAppWindowState(
                {
                    inbox: { channel: 'whatsapp' },
                    messaging_window_expires_at: new Date(nowMs - 1_000).toISOString(),
                },
                nowMs,
            ),
        ).toBe('expired');
        expect(
            getWhatsAppWindowState(
                {
                    inbox: { channel: 'whatsapp' },
                    messaging_window_expires_at: new Date(
                        nowMs + WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS - 1,
                    ).toISOString(),
                },
                nowMs,
            ),
        ).toBe('expiring');
        expect(
            getWhatsAppWindowState(
                {
                    inbox: { channel: 'whatsapp' },
                    messaging_window_expires_at: new Date(nowMs + WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS).toISOString(),
                },
                nowMs,
            ),
        ).toBe('active');
    });
});

describe('query and URL builders (UNIT002)', () => {
    it('returns exact legacy query objects and URLs when additives are absent or empty', () => {
        expect(buildFilterQueryParams({ category: '', status: '' })).toEqual({});
        expect(buildConversationHref(null, { category: '', status: '' })).toBe('/conversations');
        expect(
            buildConversationHref('conv-1', {
                category: 'support',
                status: 'open',
                assigned_agent_uuid: 'agent-1',
            }),
        ).toBe('/conversations/conv-1?category=support&status=open&assigned_agent_uuid=agent-1');
    });

    it('omits whitespace-only category, assignment, q, and null assignment while encoding populated values', () => {
        const params = buildFilterQueryParams({
            category: '   ',
            status: 'open',
            assigned_agent_uuid: null,
            inbox_uuids: [],
            channels: [],
            tab: '',
            ai_state: '',
            window: '',
            q: '   ',
        });
        expect(params).toEqual({ status: 'open' });

        const populatedInput = {
            category: ' billing ',
            status: 'resolved' as const,
            assigned_agent_uuid: '  agent-2  ',
            inbox_uuids: ['in-1', 'in-2'],
            channels: ['whatsapp', 'email'],
            tab: 'mine' as const,
            ai_state: 'ai_active' as const,
            window: 'expiring' as const,
            q: '  hello world  ',
        };
        const populated = buildFilterQueryParams(populatedInput);
        expect(populated).toEqual({
            category: 'billing',
            status: 'resolved',
            assigned_agent_uuid: 'agent-2',
            inbox_uuids: 'in-1,in-2',
            channels: 'whatsapp,email',
            tab: 'mine',
            ai_state: 'ai_active',
            window: 'expiring',
            q: 'hello world',
        });

        expect(buildConversationHref('conv/1', populatedInput)).toBe(
            '/conversations/conv%2F1?category=billing&status=resolved&assigned_agent_uuid=agent-2&inbox_uuids=in-1%2Cin-2&channels=whatsapp%2Cemail&tab=mine&ai_state=ai_active&window=expiring&q=hello+world',
        );
    });

    it('composes filter query parameters with page in buildPageHref', () => {
        expect(buildPageHref(2, { category: '', status: '' })).toBe('/conversations?page=2');
        expect(
            buildPageHref(3, {
                category: 'support',
                status: 'open',
                tab: 'mine',
                inbox_uuids: ['in-1', 'in-2'],
                q: ' refund ',
            }),
        ).toBe('/conversations?category=support&status=open&inbox_uuids=in-1%2Cin-2&tab=mine&q=refund&page=3');
    });
});

describe('conversationLiveReducer actions (UNIT003)', () => {
    it('deduplicates optimistic and Reverb-echo messages and sorts outbound recency atomically', () => {
        const convOld = makeConversation({
            uuid: 'conv-1',
            last_message_at: '2026-12-31T10:00:00.000Z',
            updated_at: '2026-12-31T10:00:00.000Z',
        });
        const convNew = makeConversation({
            uuid: 'conv-2',
            last_message_at: '2026-12-31T11:00:00.000Z',
            updated_at: '2026-12-31T11:00:00.000Z',
        });
        const optimistic = makeMessage({
            uuid: 'msg-out',
            direction: 'outbound',
            sender_type: 'agent',
            sender_agent: makeAgent(),
            delivery_status: 'pending',
            body: 'Sending...',
            created_at: '2026-12-31T12:00:00.000Z',
            updated_at: '2026-12-31T12:00:00.000Z',
        });

        const state = initialConversationLiveState(
            [convNew, convOld],
            makeConversationDetail({ ...convOld, messages: [optimistic] }),
            { tenantUuid: 't-1', nowMs: 1_000 },
        );

        const echo = makeMessage({
            uuid: 'msg-out',
            direction: 'outbound',
            sender_type: 'agent',
            sender_agent: null,
            delivery_status: 'sent',
            external_message_id: 'ext-1',
            body: 'Sending...',
            created_at: '2026-12-31T12:00:00.000Z',
            updated_at: '2026-12-31T12:00:01.000Z',
        });

        const next = conversationLiveReducer(state, {
            type: 'merge-thread-message',
            conversationUuid: 'conv-1',
            message: echo,
        });

        expect(next.liveSelectedConversation?.messages).toHaveLength(1);
        expect(next.liveSelectedConversation?.messages[0].delivery_status).toBe('sent');
        expect(next.liveSelectedConversation?.messages[0].external_message_id).toBe('ext-1');
        expect(next.liveSelectedConversation?.messages[0].sender_agent?.uuid).toBe('agent-1');
        expect(next.liveConversations.map((c) => c.uuid)).toEqual(['conv-1', 'conv-2']);
        expect(next.liveConversations[0].last_message_at).toBe('2026-12-31T12:00:00.000Z');
        expect(state.liveConversations.map((c) => c.uuid)).toEqual(['conv-2', 'conv-1']);
    });

    it('handles upsert-conversation, apply-inbox-update, apply-conversation-update (rejecting stale), apply-conversation-assign, and upsert-attachment', () => {
        const c1 = makeConversation({ uuid: 'conv-1', updated_at: '2026-12-31T10:00:00.000Z' });
        const selected = makeConversationDetail({
            ...c1,
            messages: [makeMessage({ uuid: 'msg-1', attachments: [makeAttachment({ uuid: 'att-1' })] })],
        });
        let state = initialConversationLiveState([c1], selected, { tenantUuid: 't-1' });

        // upsert-conversation
        const c2 = makeConversation({
            uuid: 'conv-2',
            last_message_at: '2026-12-31T11:00:00.000Z',
            updated_at: '2026-12-31T11:00:00.000Z',
        });
        state = conversationLiveReducer(state, { type: 'upsert-conversation', conversation: c2 });
        expect(state.liveConversations.map((c) => c.uuid)).toEqual(['conv-2', 'conv-1']);

        // apply-inbox-update
        state = conversationLiveReducer(state, {
            type: 'apply-inbox-update',
            event: {
                tenant_uuid: 'tenant-1',
                inbox_uuid: 'inbox-1',
                name: 'Renamed Inbox',
                channel: 'whatsapp',
                updated_at: '2026-12-31T12:00:00.000Z',
            },
        });
        expect(state.liveConversations[0].inbox.name).toBe('Renamed Inbox');
        expect(state.liveSelectedConversation?.inbox.channel).toBe('whatsapp');

        // apply-conversation-update (stale rejected)
        const staleState = conversationLiveReducer(state, {
            type: 'apply-conversation-update',
            event: {
                tenant_uuid: 'tenant-1',
                inbox_uuid: 'inbox-1',
                conversation_uuid: 'conv-1',
                status: 'resolved',
                updated_at: '2026-12-31T09:00:00.000Z',
            },
        });
        expect(staleState).toBe(state);

        // apply-conversation-update (fresh applied)
        state = conversationLiveReducer(state, {
            type: 'apply-conversation-update',
            event: {
                tenant_uuid: 'tenant-1',
                inbox_uuid: 'inbox-1',
                conversation_uuid: 'conv-1',
                status: 'resolved',
                subject: 'Resolved Subject',
                updated_at: '2026-12-31T12:00:00.000Z',
            },
        });
        expect(state.liveSelectedConversation?.status).toBe('resolved');
        expect(state.liveSelectedConversation?.subject).toBe('Resolved Subject');

        // apply-conversation-assign
        const agent = makeAgent({ uuid: 'agent-9', display_name: 'Bob' });
        state = conversationLiveReducer(state, {
            type: 'apply-conversation-assign',
            event: {
                tenant_uuid: 'tenant-1',
                conversation_uuid: 'conv-1',
                agent_uuid: 'agent-9',
                agent_kind: 'human',
                assigned_at: '2026-12-31T12:00:00.000Z',
            },
            agent,
        });
        expect(state.liveSelectedConversation?.assigned_agent).toEqual(agent);

        // upsert-attachment deduplicates by attachment_uuid
        state = conversationLiveReducer(state, {
            type: 'upsert-attachment',
            messageUuid: 'msg-1',
            event: makeAttachmentEvent({ attachment_uuid: 'att-1', original_filename: 'new.pdf' }),
        });
        expect(state.liveSelectedConversation?.messages[0].attachments).toHaveLength(1);
        expect(state.liveSelectedConversation?.messages[0].attachments?.[0].original_filename).toBe('new.pdf');

        // connection status & availability
        state = conversationLiveReducer(state, { type: 'set-connection-status', status: 'connected' });
        expect(state.connectionStatus).toBe('connected');
        state = conversationLiveReducer(state, { type: 'set-availability', availability: 'online' });
        expect(state.liveAvailability).toBe('online');
    });

    it('sorts conversations and upserts thread messages deterministically', () => {
        const sorted = sortConversationsByRecency([
            makeConversation({ uuid: 'a', last_message_at: '2026-12-31T09:00:00.000Z' }),
            makeConversation({ uuid: 'b', last_message_at: '2026-12-31T10:00:00.000Z' }),
        ]);
        expect(sorted.map((c) => c.uuid)).toEqual(['b', 'a']);

        const thread = upsertThreadMessage(
            [makeMessage({ uuid: 'm2', created_at: '2026-12-31T10:02:00.000Z' })],
            makeMessage({ uuid: 'm1', created_at: '2026-12-31T10:01:00.000Z' }),
        );
        expect(thread.map((m) => m.uuid)).toEqual(['m1', 'm2']);
    });
});

describe('sync-conversations and set-clock (UNIT004)', () => {
    it('preserves typing only for same non-null thread and tenant, resets availability on tenant change, retains connection status', () => {
        const selected = makeConversationDetail({ uuid: 'conv-1' });
        let state = initialConversationLiveState([selected], selected, {
            tenantUuid: 'tenant-1',
            initialAvailability: 'online',
            connectionStatus: 'connected',
            nowMs: 1_000,
        });
        state = conversationLiveReducer(state, {
            type: 'set-typing',
            event: {
                tenant_uuid: 'tenant-1',
                conversation_uuid: 'conv-1',
                agent_uuid: 'agent-1',
                agent_kind: 'human',
                is_typing: true,
            },
            agent: makeAgent({ uuid: 'agent-1', display_name: 'Alice' }),
            nowMs: 1_000,
        });

        // Same thread and tenant: keeps typing, retains connection, updates availability only if changed
        const sameThread = conversationLiveReducer(state, {
            type: 'sync-conversations',
            conversations: [selected],
            selected,
            tenantUuid: 'tenant-1',
            initialAvailability: 'online',
        });
        expect(sameThread.typingIndicators).toBe(state.typingIndicators);
        expect(sameThread.connectionStatus).toBe('connected');
        expect(sameThread.liveAvailability).toBe('online');

        // Same tenant, changed initialAvailability
        const changedAvail = conversationLiveReducer(state, {
            type: 'sync-conversations',
            conversations: [selected],
            selected,
            tenantUuid: 'tenant-1',
            initialAvailability: 'away',
        });
        expect(changedAvail.liveAvailability).toBe('away');

        // Thread removed: clears typing
        const removedThread = conversationLiveReducer(state, {
            type: 'sync-conversations',
            conversations: [selected],
            selected: null,
            tenantUuid: 'tenant-1',
        });
        expect(removedThread.typingIndicators).toEqual({});

        // Tenant changed to null: clears typing and resets availability to offline
        const tenantNull = conversationLiveReducer(state, {
            type: 'sync-conversations',
            conversations: [],
            selected: null,
            tenantUuid: null,
        });
        expect(tenantNull.tenantUuid).toBeNull();
        expect(tenantNull.typingIndicators).toEqual({});
        expect(tenantNull.liveAvailability).toBe('offline');
        expect(tenantNull.connectionStatus).toBe('connected');

        // set-clock updates nowMs
        const clocked = conversationLiveReducer(tenantNull, { type: 'set-clock', nowMs: 5_555 });
        expect(clocked.nowMs).toBe(5_555);
    });
});

describe('expire-typing and defensive reducer handling (UNIT005)', () => {
    it('expires entries at expiresAt <= nowMs, returns same reference when nothing expires, and ignores unexpected payloads', () => {
        const selected = makeConversationDetail({ uuid: 'conv-1' });
        let state: ConversationLiveState = initialConversationLiveState([selected], selected, {
            tenantUuid: 't-1',
            nowMs: 1_000,
        });
        state = conversationLiveReducer(state, {
            type: 'set-typing',
            event: {
                tenant_uuid: 't-1',
                conversation_uuid: 'conv-1',
                agent_uuid: 'a1',
                agent_kind: 'human',
                is_typing: true,
            },
            agent: makeAgent({ uuid: 'a1', display_name: 'Alice' }),
            nowMs: 1_000,
        });

        const unchanged = conversationLiveReducer(state, {
            type: 'expire-typing',
            nowMs: 1_000 + TYPING_EXPIRY_MS - 1,
        });
        expect(unchanged).toBe(state);

        const expired = conversationLiveReducer(state, { type: 'expire-typing', nowMs: 1_000 + TYPING_EXPIRY_MS });
        expect(expired).not.toBe(state);
        expect(expired.typingIndicators).toEqual({});
        expect(Object.keys(state.typingIndicators)).toEqual(['a1']);

        expect(conversationLiveReducer(state, null as unknown as ConversationLiveAction)).toBe(state);
        expect(conversationLiveReducer(state, { type: 'unknown' } as unknown as ConversationLiveAction)).toBe(state);
    });

    it('returns state unchanged without throwing for malformed known-action payloads', () => {
        const selected = makeConversationDetail({ uuid: 'conv-1' });
        const state: ConversationLiveState = initialConversationLiveState([selected], selected, {
            tenantUuid: 't-1',
            nowMs: 1_000,
        });

        expect(
            conversationLiveReducer(state, {
                type: 'sync-conversations',
                conversations: [selected],
                selected: { notUuid: true },
            } as unknown as ConversationLiveAction),
        ).toBe(state);

        expect(
            conversationLiveReducer(state, {
                type: 'upsert-conversation',
                conversation: { uuid: 'conv-2' },
            } as unknown as ConversationLiveAction),
        ).toBe(state);

        expect(
            conversationLiveReducer(state, {
                type: 'merge-thread-message',
                conversationUuid: 'conv-1',
                message: { uuid: 'msg-2' },
            } as unknown as ConversationLiveAction),
        ).toBe(state);

        expect(
            conversationLiveReducer(state, {
                type: 'apply-conversation-update',
                event: {
                    conversation_uuid: 'conv-1',
                    updated_at: '2026-12-31T12:00:00.000Z',
                    status: 123,
                },
            } as unknown as ConversationLiveAction),
        ).toBe(state);

        expect(
            conversationLiveReducer(state, {
                type: 'set-typing',
                event: {
                    tenant_uuid: 't-1',
                    conversation_uuid: 'conv-1',
                    agent_uuid: 'a1',
                    agent_kind: 'human',
                    is_typing: true,
                },
                agent: null,
                nowMs: Number.NaN,
            } as unknown as ConversationLiveAction),
        ).toBe(state);

        expect(
            conversationLiveReducer(state, {
                type: 'expire-typing',
                nowMs: Number.POSITIVE_INFINITY,
            }),
        ).toBe(state);

        expect(
            conversationLiveReducer(state, {
                type: 'set-connection-status',
                status: 42,
            } as unknown as ConversationLiveAction),
        ).toBe(state);

        expect(conversationLiveReducer(state, { type: 'set-clock', nowMs: Number.NaN })).toBe(state);
        expect(conversationLiveReducer(state, { type: 'set-clock', nowMs: Number.POSITIVE_INFINITY })).toBe(state);
    });

    it('does not regress last_message_at or updated_at when merging an older outbound message', () => {
        const conv = makeConversation({
            uuid: 'conv-1',
            last_message_at: '2026-12-31T12:00:00.000Z',
            updated_at: '2026-12-31T12:00:00.000Z',
        });
        const state = initialConversationLiveState([conv], makeConversationDetail(conv), {
            tenantUuid: 't-1',
            nowMs: 1_000,
        });
        const olderOutbound = makeMessage({
            uuid: 'msg-older',
            direction: 'outbound',
            sender_type: 'agent',
            created_at: '2026-12-31T10:00:00.000Z',
            updated_at: '2026-12-31T10:00:00.000Z',
        });

        const next = conversationLiveReducer(state, {
            type: 'merge-thread-message',
            conversationUuid: 'conv-1',
            message: olderOutbound,
        });

        expect(next.liveConversations[0].last_message_at).toBe('2026-12-31T12:00:00.000Z');
        expect(next.liveConversations[0].updated_at).toBe('2026-12-31T12:00:00.000Z');
        expect(next.liveSelectedConversation?.last_message_at).toBe('2026-12-31T12:00:00.000Z');
        expect(next.liveSelectedConversation?.updated_at).toBe('2026-12-31T12:00:00.000Z');
    });

    it('does not regress last_message_at or updated_at when merging an older inbound message', () => {
        const conv = makeConversation({
            uuid: 'conv-1',
            last_message_at: '2026-12-31T12:00:00.000Z',
            updated_at: '2026-12-31T12:00:00.000Z',
        });
        const state = initialConversationLiveState([conv], makeConversationDetail(conv), {
            tenantUuid: 't-1',
            nowMs: 1_000,
        });
        const olderInbound = makeMessage({
            uuid: 'msg-older-in',
            direction: 'inbound',
            sender_type: 'contact',
            created_at: '2026-12-31T10:00:00.000Z',
            updated_at: '2026-12-31T10:00:00.000Z',
        });

        const next = conversationLiveReducer(state, {
            type: 'merge-thread-message',
            conversationUuid: 'conv-1',
            message: olderInbound,
        });

        expect(next.liveConversations[0].last_message_at).toBe('2026-12-31T12:00:00.000Z');
        expect(next.liveConversations[0].updated_at).toBe('2026-12-31T12:00:00.000Z');
        expect(next.liveSelectedConversation?.last_message_at).toBe('2026-12-31T12:00:00.000Z');
        expect(next.liveSelectedConversation?.updated_at).toBe('2026-12-31T12:00:00.000Z');
    });

    it('does not regress valid timestamps when merging outbound or inbound messages with an invalid timestamp', () => {
        const conv = makeConversation({
            uuid: 'conv-1',
            last_message_at: '2026-12-31T12:00:00.000Z',
            updated_at: '2026-12-31T12:00:00.000Z',
        });
        const state = initialConversationLiveState([conv], makeConversationDetail(conv), {
            tenantUuid: 't-1',
            nowMs: 1_000,
        });

        for (const direction of ['outbound', 'inbound'] as const) {
            const invalidMsg = makeMessage({
                uuid: `msg-invalid-${direction}`,
                direction,
                sender_type: direction === 'outbound' ? 'agent' : 'contact',
                created_at: 'not-a-timestamp',
                updated_at: 'not-a-timestamp',
            });

            const next = conversationLiveReducer(state, {
                type: 'merge-thread-message',
                conversationUuid: 'conv-1',
                message: invalidMsg,
            });

            expect(next.liveConversations[0].last_message_at).toBe('2026-12-31T12:00:00.000Z');
            expect(next.liveConversations[0].updated_at).toBe('2026-12-31T12:00:00.000Z');
            expect(next.liveSelectedConversation?.last_message_at).toBe('2026-12-31T12:00:00.000Z');
            expect(next.liveSelectedConversation?.updated_at).toBe('2026-12-31T12:00:00.000Z');
        }
    });

    it('advances last_message_at, updated_at, and list order when merging a newer inbound message', () => {
        const olderConv = makeConversation({
            uuid: 'conv-older',
            last_message_at: '2026-12-31T10:00:00.000Z',
            updated_at: '2026-12-31T10:00:00.000Z',
        });
        const newerConv = makeConversation({
            uuid: 'conv-newer',
            last_message_at: '2026-12-31T12:00:00.000Z',
            updated_at: '2026-12-31T12:00:00.000Z',
        });
        const state = initialConversationLiveState([newerConv, olderConv], makeConversationDetail(olderConv), {
            tenantUuid: 't-1',
            nowMs: 1_000,
        });
        const newerInbound = makeMessage({
            uuid: 'msg-newer-in',
            direction: 'inbound',
            sender_type: 'contact',
            created_at: '2026-12-31T14:00:00.000Z',
            updated_at: '2026-12-31T14:00:00.000Z',
        });

        const next = conversationLiveReducer(state, {
            type: 'merge-thread-message',
            conversationUuid: 'conv-older',
            message: newerInbound,
            reorderList: true,
        });

        expect(next.liveConversations[0].uuid).toBe('conv-older');
        expect(next.liveConversations[0].last_message_at).toBe('2026-12-31T14:00:00.000Z');
        expect(next.liveConversations[0].updated_at).toBe('2026-12-31T14:00:00.000Z');
        expect(next.liveSelectedConversation?.last_message_at).toBe('2026-12-31T14:00:00.000Z');
        expect(next.liveSelectedConversation?.updated_at).toBe('2026-12-31T14:00:00.000Z');
    });
});
