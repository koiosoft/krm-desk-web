import Echo, { type ConnectionStatus } from 'laravel-echo';
import Pusher from 'pusher-js';

import {
    ATTACHMENT_STATUSES,
    type AttachmentStatus,
    type AttachmentUpdatedEvent,
    type AvailabilityUpdatedEvent,
    type ConversationAssignedEvent,
    type ConversationCreatedEvent,
    type ConversationTypingEvent,
    type ConversationUpdatedEvent,
    type InboxUpdatedEvent,
    type InternalNoteEvent,
    type MessageReceivedEvent,
    type MessageSentEvent,
} from '@/types';

export type { AvailabilityUpdatedEvent, InboxUpdatedEvent } from '@/types';

const PRIVATE_CHANNEL_PREFIX = 'private-';
const BROADCAST_AUTH_ENDPOINT = '/broadcasting/auth';
const TENANT_CHANNEL_PATTERN = /^tenant\.([^.]+)\.(inboxes|conversation\.[^.]+)$/;

/**
 * Leading-dot Echo event names matching `ws/broadcast.go` `BroadcastAs()` values.
 * Echo requires a leading dot with `namespace: false` so dots are not rewritten to backslashes.
 */
export const REALTIME_EVENTS = {
    inboxUpdated: '.inbox.updated',
    conversationCreated: '.conversation.created',
    conversationUpdated: '.conversation.updated',
    conversationAssigned: '.conversation.assigned',
    messageReceived: '.message.received',
    messageSent: '.message.sent',
    internalNoteCreated: '.internal_note.created',
    attachmentUpdated: '.attachment.updated',
    conversationTyping: '.conversation.typing',
    availabilityUpdated: '.availability.updated',
} as const;

export type DeliveryStatusEvent = MessageSentEvent;

export interface ReverbConnectionConfig {
    key: string;
    wsHost: string;
    wsPort: number;
    wssPort: number;
    forceTLS: boolean;
    authEndpoint: string;
}

export interface TenantInboxRealtimeHandlers {
    onInboxUpdated?: (event: InboxUpdatedEvent) => void;
    onConversationCreated?: (event: ConversationCreatedEvent) => void;
    onConversationUpdated?: (event: ConversationUpdatedEvent) => void;
    onConversationAssigned?: (event: ConversationAssignedEvent) => void;
    onMessageReceived?: (event: MessageReceivedEvent) => void;
    onMessageSent?: (event: MessageSentEvent) => void;
    onDeliveryStatusUpdated?: (event: DeliveryStatusEvent) => void;
    onAvailabilityUpdated?: (event: AvailabilityUpdatedEvent) => void;
    onSubscribed?: () => void;
    onError?: (error: unknown) => void;
}

export interface ConversationRealtimeHandlers {
    onConversationCreated?: (event: ConversationCreatedEvent) => void;
    onConversationUpdated?: (event: ConversationUpdatedEvent) => void;
    onConversationAssigned?: (event: ConversationAssignedEvent) => void;
    onMessageReceived?: (event: MessageReceivedEvent) => void;
    onMessageSent?: (event: MessageSentEvent) => void;
    onDeliveryStatusUpdated?: (event: DeliveryStatusEvent) => void;
    onInternalNoteCreated?: (event: InternalNoteEvent) => void;
    onAttachmentUpdated?: (event: AttachmentUpdatedEvent) => void;
    onTyping?: (event: ConversationTypingEvent) => void;
    onSubscribed?: () => void;
    onError?: (error: unknown) => void;
}

export type RealtimeUnsubscribe = () => void;

type ReverbEcho = Echo<'reverb'>;
type ReverbPrivateChannel = ReturnType<ReverbEcho['private']>;

interface ReverbViteEnv {
    readonly VITE_REVERB_APP_KEY?: string;
    readonly VITE_REVERB_HOST?: string;
    readonly VITE_REVERB_PORT?: string;
    readonly VITE_REVERB_SCHEME?: string;
}

interface TrackedChannel {
    channelName: string;
    wireChannelName: string;
    tenantUuid: string;
    kind: 'inbox' | 'conversation';
    channel: ReverbPrivateChannel;
    holders: Set<symbol>;
}

let echoInstance: ReverbEcho | null = null;
const trackedChannels = new Map<string, TrackedChannel>();

export function isBrowser(): boolean {
    return typeof window !== 'undefined';
}

function readEnvString(value: string | undefined): string | null {
    if (typeof value !== 'string') {
        return null;
    }

    const trimmed = value.trim();
    return trimmed.length > 0 ? trimmed : null;
}

function parsePort(rawPort: string | null, fallbackPort: number): number {
    if (!rawPort) {
        return fallbackPort;
    }

    const parsed = Number.parseInt(rawPort, 10);
    if (!Number.isInteger(parsed) || parsed <= 0 || parsed > 65535) {
        return fallbackPort;
    }

    return parsed;
}

function readCookie(name: string): string | null {
    if (typeof document === 'undefined' || !document.cookie) {
        return null;
    }

    const prefix = `${name}=`;
    for (const part of document.cookie.split(';')) {
        const trimmed = part.trim();
        if (trimmed.startsWith(prefix)) {
            const rawValue = trimmed.slice(prefix.length);
            try {
                return decodeURIComponent(rawValue);
            } catch {
                return rawValue;
            }
        }
    }

    return null;
}

export function readCsrfHeaders(extraHeaders?: Record<string, string>): Record<string, string> {
    const headers: Record<string, string> = {
        Accept: 'application/json',
        ...extraHeaders,
    };

    if (typeof document === 'undefined') {
        return headers;
    }

    const metaToken = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content?.trim();
    if (metaToken) {
        headers['X-CSRF-TOKEN'] = metaToken;
    }

    const xsrfToken = readCookie('XSRF-TOKEN')?.trim();
    if (xsrfToken) {
        headers['X-XSRF-TOKEN'] = xsrfToken;
    }

    return headers;
}

function readBroadcastAuthHeaders(): Record<string, string> {
    return readCsrfHeaders();
}

function normalizeChannelSegment(value: string, label: string): string {
    const trimmed = value.trim();
    if (!trimmed || trimmed !== value || trimmed.includes('.')) {
        throw new Error(`realtime: invalid ${label}`);
    }

    return trimmed;
}

/**
 * Strips any leading `private-` prefix so Echo `.private(...)` never double-prefixes channels.
 */
export function stripPrivateChannelPrefix(channelName: string): string {
    let normalized = channelName.trim();
    while (normalized.startsWith(PRIVATE_CHANNEL_PREFIX)) {
        normalized = normalized.slice(PRIVATE_CHANNEL_PREFIX.length);
    }

    return normalized;
}

export function tenantInboxChannelName(tenantUuid: string): string {
    const normalizedTenant = normalizeChannelSegment(tenantUuid, 'tenant_uuid');
    return stripPrivateChannelPrefix(`tenant.${normalizedTenant}.inboxes`);
}

export function conversationChannelName(tenantUuid: string, conversationUuid: string): string {
    const normalizedTenant = normalizeChannelSegment(tenantUuid, 'tenant_uuid');
    const normalizedConversation = normalizeChannelSegment(conversationUuid, 'conversation_uuid');
    return stripPrivateChannelPrefix(`tenant.${normalizedTenant}.conversation.${normalizedConversation}`);
}

export function extractTenantUuidFromChannel(channelName: string): string | null {
    const normalized = stripPrivateChannelPrefix(channelName);
    const match = TENANT_CHANNEL_PATTERN.exec(normalized);
    return match ? match[1] : null;
}

/**
 * Reads browser-safe `VITE_REVERB_*` configuration. Returns `null` during SSR or when no key is set.
 */
export function readReverbConfig(): ReverbConnectionConfig | null {
    if (!isBrowser()) {
        return null;
    }

    const env = (typeof import.meta !== 'undefined' ? import.meta.env : undefined) as ReverbViteEnv | undefined;
    const key = readEnvString(env?.VITE_REVERB_APP_KEY);
    if (!key) {
        return null;
    }

    const rawScheme = readEnvString(env?.VITE_REVERB_SCHEME)?.toLowerCase();
    const defaultScheme = window.location.protocol === 'https:' ? 'https' : 'http';
    const scheme = rawScheme === 'https' || rawScheme === 'http' ? rawScheme : defaultScheme;
    const forceTLS = scheme === 'https';

    const wsHost = readEnvString(env?.VITE_REVERB_HOST) ?? window.location.hostname;
    const defaultPort = forceTLS ? 443 : 80;
    const port = parsePort(readEnvString(env?.VITE_REVERB_PORT), defaultPort);

    return {
        key,
        wsHost,
        wsPort: port,
        wssPort: port,
        forceTLS,
        authEndpoint: BROADCAST_AUTH_ENDPOINT,
    };
}

/**
 * Returns the shared browser Reverb Echo client, or `null` during SSR / when unconfigured.
 */
export function getRealtimeClient(): ReverbEcho | null {
    if (!isBrowser()) {
        return null;
    }

    if (echoInstance) {
        return echoInstance;
    }

    const config = readReverbConfig();
    if (!config) {
        return null;
    }

    echoInstance = new Echo({
        broadcaster: 'reverb',
        Pusher,
        key: config.key,
        wsHost: config.wsHost,
        wsPort: config.wsPort,
        wssPort: config.wssPort,
        forceTLS: config.forceTLS,
        enabledTransports: ['ws', 'wss'],
        namespace: false,
        authEndpoint: config.authEndpoint,
        auth: {
            headers: readBroadcastAuthHeaders(),
        },
        channelAuthorization: {
            transport: 'ajax',
            endpoint: config.authEndpoint,
            headersProvider: readBroadcastAuthHeaders,
        },
        withoutInterceptors: true,
    });

    return echoInstance;
}

export function getRealtimeSocketId(): string | undefined {
    if (!isBrowser()) {
        return undefined;
    }

    return echoInstance?.socketId();
}

export function getRealtimeConnectionStatus(): ConnectionStatus {
    if (!isBrowser() || !echoInstance) {
        return 'disconnected';
    }

    return echoInstance.connectionStatus();
}

export function onRealtimeConnectionChange(listener: (status: ConnectionStatus) => void): RealtimeUnsubscribe {
    const echo = getRealtimeClient();
    if (!echo) {
        return () => {};
    }

    return echo.connector.onConnectionChange(listener);
}

function leaveChannelNow(echo: ReverbEcho, channelName: string): void {
    const bareName = stripPrivateChannelPrefix(channelName);
    const wireName = `${PRIVATE_CHANNEL_PREFIX}${bareName}`;
    trackedChannels.delete(bareName);
    echo.leaveChannel(wireName);
}

/**
 * Unsubscribes all active tenant channels that do not belong to `activeTenantUuid`.
 * Leaves matching-tenant channels (such as the tenant inbox feed) mounted.
 */
export function cleanupForeignTenantSubscriptions(activeTenantUuid: string | null | undefined): void {
    if (!isBrowser() || !echoInstance) {
        return;
    }

    const activeUuid = activeTenantUuid?.trim() || null;

    for (const [channelName, entry] of trackedChannels.entries()) {
        if (!activeUuid || entry.tenantUuid !== activeUuid) {
            leaveChannelNow(echoInstance, channelName);
        }
    }

    for (const wireName of Object.keys(echoInstance.connector.channels)) {
        const tenantUuid = extractTenantUuidFromChannel(wireName);
        if (tenantUuid && (!activeUuid || tenantUuid !== activeUuid)) {
            leaveChannelNow(echoInstance, wireName);
        }
    }
}

export function disconnectRealtime(): void {
    if (!isBrowser() || !echoInstance) {
        trackedChannels.clear();
        return;
    }

    for (const channelName of trackedChannels.keys()) {
        leaveChannelNow(echoInstance, channelName);
    }

    echoInstance.leaveAllChannels();
    echoInstance.disconnect();
    echoInstance = null;
}

function acquirePrivateChannel(
    echo: ReverbEcho,
    channelName: string,
    tenantUuid: string,
    kind: 'inbox' | 'conversation',
): { entry: TrackedChannel; holder: symbol; release: () => void } {
    const bareName = stripPrivateChannelPrefix(channelName);
    const wireChannelName = `${PRIVATE_CHANNEL_PREFIX}${bareName}`;

    let entry = trackedChannels.get(bareName);
    if (!entry) {
        entry = {
            channelName: bareName,
            wireChannelName,
            tenantUuid,
            kind,
            channel: echo.private(bareName),
            holders: new Set<symbol>(),
        };
        trackedChannels.set(bareName, entry);
    }

    const holder = Symbol(bareName);
    entry.holders.add(holder);

    let released = false;
    const release = () => {
        if (released) {
            return;
        }
        released = true;

        const current = trackedChannels.get(bareName);
        if (!current) {
            return;
        }

        current.holders.delete(holder);
        if (current.holders.size === 0 && echoInstance) {
            leaveChannelNow(echoInstance, bareName);
        }
    };

    return { entry, holder, release };
}

function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === 'object' && value !== null;
}

function hasNonEmptyString(record: Record<string, unknown>, key: string): boolean {
    const value = record[key];
    return typeof value === 'string' && value.trim().length > 0;
}

function matchesTenantPayload(payload: unknown, tenantUuid: string): payload is Record<string, unknown> {
    return isRecord(payload) && payload.tenant_uuid === tenantUuid;
}

function matchesConversationPayload(
    payload: unknown,
    tenantUuid: string,
    conversationUuid: string,
): payload is Record<string, unknown> {
    return matchesTenantPayload(payload, tenantUuid) && payload.conversation_uuid === conversationUuid;
}

function bindChannelLifecycle(
    channel: ReverbPrivateChannel,
    onSubscribed?: () => void,
    onError?: (error: unknown) => void,
): RealtimeUnsubscribe[] {
    const cleanups: RealtimeUnsubscribe[] = [];
    let unmounted = false;

    if (onSubscribed) {
        const handleSubscribed = () => {
            if (!unmounted) {
                onSubscribed();
            }
        };

        channel.on('pusher:subscription_succeeded', handleSubscribed);
        cleanups.push(() => {
            unmounted = true;
            channel.subscription.unbind('pusher:subscription_succeeded', handleSubscribed);
        });

        if (channel.subscription.subscribed) {
            queueMicrotask(handleSubscribed);
        }
    }

    if (onError) {
        const handleError = (error: unknown) => {
            if (!unmounted) {
                onError(error);
            }
        };

        channel.on('pusher:subscription_error', handleError);
        cleanups.push(() => {
            unmounted = true;
            channel.subscription.unbind('pusher:subscription_error', handleError);
        });
    }

    return cleanups;
}

function bindChannelEvent<T>(
    channel: ReverbPrivateChannel,
    eventName: string,
    guard: (payload: unknown) => payload is T,
    handler: ((event: T) => void) | undefined,
    cleanups: RealtimeUnsubscribe[],
): void {
    if (!handler) {
        return;
    }

    const listener = (payload: unknown) => {
        if (guard(payload)) {
            handler(payload);
        }
    };

    channel.listen(eventName, listener);
    cleanups.push(() => {
        channel.stopListening(eventName, listener);
    });
}

function isInboxUpdatedForTenant(payload: unknown, tenantUuid: string): payload is InboxUpdatedEvent {
    return matchesTenantPayload(payload, tenantUuid) && hasNonEmptyString(payload, 'inbox_uuid');
}

function isConversationEventForTenant<T extends { tenant_uuid: string; conversation_uuid: string }>(
    payload: unknown,
    tenantUuid: string,
    conversationUuid?: string,
): payload is T {
    if (conversationUuid !== undefined) {
        return matchesConversationPayload(payload, tenantUuid, conversationUuid);
    }

    return matchesTenantPayload(payload, tenantUuid) && hasNonEmptyString(payload, 'conversation_uuid');
}

function isMessageEventForTenant<T extends { tenant_uuid: string; conversation_uuid: string; message_uuid: string }>(
    payload: unknown,
    tenantUuid: string,
    conversationUuid?: string,
): payload is T {
    return (
        isConversationEventForTenant<T>(payload, tenantUuid, conversationUuid) &&
        hasNonEmptyString(payload as Record<string, unknown>, 'message_uuid')
    );
}

function isAvailabilityUpdatedForTenant(payload: unknown, tenantUuid: string): payload is AvailabilityUpdatedEvent {
    return matchesTenantPayload(payload, tenantUuid) && hasNonEmptyString(payload, 'availability');
}

function isTypingForConversation(
    payload: unknown,
    tenantUuid: string,
    conversationUuid: string,
): payload is ConversationTypingEvent {
    return (
        matchesConversationPayload(payload, tenantUuid, conversationUuid) &&
        hasNonEmptyString(payload, 'agent_uuid') &&
        typeof payload.is_typing === 'boolean'
    );
}

function isAttachmentStatus(value: unknown): value is AttachmentStatus {
    return typeof value === 'string' && ATTACHMENT_STATUSES.some((status) => status === value);
}

function isAttachmentUpdatedForConversation(
    payload: unknown,
    tenantUuid: string,
    conversationUuid: string,
): payload is AttachmentUpdatedEvent {
    return (
        matchesConversationPayload(payload, tenantUuid, conversationUuid) &&
        hasNonEmptyString(payload, 'message_uuid') &&
        hasNonEmptyString(payload, 'attachment_uuid') &&
        isAttachmentStatus(payload.status)
    );
}

/**
 * Retains the tenant inbox subscription across thread navigation without attaching listeners.
 * Automatically cleans up any subscriptions belonging to other tenants.
 */
export function retainTenantInboxSubscription(tenantUuid: string): RealtimeUnsubscribe {
    const echo = getRealtimeClient();
    if (!echo) {
        return () => {};
    }

    const normalizedTenant = normalizeChannelSegment(tenantUuid, 'tenant_uuid');
    cleanupForeignTenantSubscriptions(normalizedTenant);

    const channelName = tenantInboxChannelName(normalizedTenant);
    const { release } = acquirePrivateChannel(echo, channelName, normalizedTenant, 'inbox');
    return release;
}

/**
 * Subscribes to `private-tenant.{tenant_uuid}.inboxes` and cleans up foreign-tenant subscriptions.
 * Multiple callers for the same tenant share the underlying Reverb subscription until all unsubscribe.
 */
export function subscribeTenantInboxes(tenantUuid: string, handlers: TenantInboxRealtimeHandlers): RealtimeUnsubscribe {
    const echo = getRealtimeClient();
    if (!echo) {
        return () => {};
    }

    const normalizedTenant = normalizeChannelSegment(tenantUuid, 'tenant_uuid');
    cleanupForeignTenantSubscriptions(normalizedTenant);

    const channelName = tenantInboxChannelName(normalizedTenant);
    const { entry, release } = acquirePrivateChannel(echo, channelName, normalizedTenant, 'inbox');
    const { channel } = entry;
    const cleanups: RealtimeUnsubscribe[] = bindChannelLifecycle(channel, handlers.onSubscribed, handlers.onError);

    bindChannelEvent(
        channel,
        REALTIME_EVENTS.inboxUpdated,
        (payload): payload is InboxUpdatedEvent => isInboxUpdatedForTenant(payload, normalizedTenant),
        handlers.onInboxUpdated,
        cleanups,
    );
    bindChannelEvent(
        channel,
        REALTIME_EVENTS.conversationCreated,
        (payload): payload is ConversationCreatedEvent =>
            isConversationEventForTenant<ConversationCreatedEvent>(payload, normalizedTenant),
        handlers.onConversationCreated,
        cleanups,
    );
    bindChannelEvent(
        channel,
        REALTIME_EVENTS.conversationUpdated,
        (payload): payload is ConversationUpdatedEvent =>
            isConversationEventForTenant<ConversationUpdatedEvent>(payload, normalizedTenant),
        handlers.onConversationUpdated,
        cleanups,
    );
    bindChannelEvent(
        channel,
        REALTIME_EVENTS.conversationAssigned,
        (payload): payload is ConversationAssignedEvent =>
            isConversationEventForTenant<ConversationAssignedEvent>(payload, normalizedTenant),
        handlers.onConversationAssigned,
        cleanups,
    );
    bindChannelEvent(
        channel,
        REALTIME_EVENTS.messageReceived,
        (payload): payload is MessageReceivedEvent =>
            isMessageEventForTenant<MessageReceivedEvent>(payload, normalizedTenant),
        handlers.onMessageReceived,
        cleanups,
    );

    if (handlers.onMessageSent || handlers.onDeliveryStatusUpdated) {
        bindChannelEvent(
            channel,
            REALTIME_EVENTS.messageSent,
            (payload): payload is MessageSentEvent =>
                isMessageEventForTenant<MessageSentEvent>(payload, normalizedTenant),
            (event) => {
                handlers.onMessageSent?.(event);
                if (typeof event.delivery_status === 'string' && event.delivery_status.length > 0) {
                    handlers.onDeliveryStatusUpdated?.(event);
                }
            },
            cleanups,
        );
    }

    bindChannelEvent(
        channel,
        REALTIME_EVENTS.availabilityUpdated,
        (payload): payload is AvailabilityUpdatedEvent => isAvailabilityUpdatedForTenant(payload, normalizedTenant),
        handlers.onAvailabilityUpdated,
        cleanups,
    );

    let unsubscribed = false;
    return () => {
        if (unsubscribed) {
            return;
        }
        unsubscribed = true;

        for (const cleanup of cleanups) {
            cleanup();
        }
        release();
    };
}

/**
 * Subscribes to `private-tenant.{tenant_uuid}.conversation.{conversation_uuid}`.
 * Cleans up foreign-tenant channels while leaving the active tenant inbox subscription mounted.
 */
export function subscribeConversation(
    tenantUuid: string,
    conversationUuid: string,
    handlers: ConversationRealtimeHandlers,
): RealtimeUnsubscribe {
    const echo = getRealtimeClient();
    if (!echo) {
        return () => {};
    }

    const normalizedTenant = normalizeChannelSegment(tenantUuid, 'tenant_uuid');
    const normalizedConversation = normalizeChannelSegment(conversationUuid, 'conversation_uuid');
    cleanupForeignTenantSubscriptions(normalizedTenant);

    const channelName = conversationChannelName(normalizedTenant, normalizedConversation);
    const { entry, release } = acquirePrivateChannel(echo, channelName, normalizedTenant, 'conversation');
    const { channel } = entry;
    const cleanups: RealtimeUnsubscribe[] = bindChannelLifecycle(channel, handlers.onSubscribed, handlers.onError);

    bindChannelEvent(
        channel,
        REALTIME_EVENTS.conversationCreated,
        (payload): payload is ConversationCreatedEvent =>
            isConversationEventForTenant<ConversationCreatedEvent>(payload, normalizedTenant, normalizedConversation),
        handlers.onConversationCreated,
        cleanups,
    );
    bindChannelEvent(
        channel,
        REALTIME_EVENTS.conversationUpdated,
        (payload): payload is ConversationUpdatedEvent =>
            isConversationEventForTenant<ConversationUpdatedEvent>(payload, normalizedTenant, normalizedConversation),
        handlers.onConversationUpdated,
        cleanups,
    );
    bindChannelEvent(
        channel,
        REALTIME_EVENTS.conversationAssigned,
        (payload): payload is ConversationAssignedEvent =>
            isConversationEventForTenant<ConversationAssignedEvent>(payload, normalizedTenant, normalizedConversation),
        handlers.onConversationAssigned,
        cleanups,
    );
    bindChannelEvent(
        channel,
        REALTIME_EVENTS.messageReceived,
        (payload): payload is MessageReceivedEvent =>
            isMessageEventForTenant<MessageReceivedEvent>(payload, normalizedTenant, normalizedConversation),
        handlers.onMessageReceived,
        cleanups,
    );

    if (handlers.onMessageSent || handlers.onDeliveryStatusUpdated) {
        bindChannelEvent(
            channel,
            REALTIME_EVENTS.messageSent,
            (payload): payload is MessageSentEvent =>
                isMessageEventForTenant<MessageSentEvent>(payload, normalizedTenant, normalizedConversation),
            (event) => {
                handlers.onMessageSent?.(event);
                if (typeof event.delivery_status === 'string' && event.delivery_status.length > 0) {
                    handlers.onDeliveryStatusUpdated?.(event);
                }
            },
            cleanups,
        );
    }

    bindChannelEvent(
        channel,
        REALTIME_EVENTS.internalNoteCreated,
        (payload): payload is InternalNoteEvent =>
            isMessageEventForTenant<InternalNoteEvent>(payload, normalizedTenant, normalizedConversation),
        handlers.onInternalNoteCreated,
        cleanups,
    );
    bindChannelEvent(
        channel,
        REALTIME_EVENTS.attachmentUpdated,
        (payload): payload is AttachmentUpdatedEvent =>
            isAttachmentUpdatedForConversation(payload, normalizedTenant, normalizedConversation),
        handlers.onAttachmentUpdated,
        cleanups,
    );
    bindChannelEvent(
        channel,
        REALTIME_EVENTS.conversationTyping,
        (payload): payload is ConversationTypingEvent =>
            isTypingForConversation(payload, normalizedTenant, normalizedConversation),
        handlers.onTyping,
        cleanups,
    );

    let unsubscribed = false;
    return () => {
        if (unsubscribed) {
            return;
        }
        unsubscribed = true;

        for (const cleanup of cleanups) {
            cleanup();
        }
        release();
    };
}
