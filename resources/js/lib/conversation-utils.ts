import type { ConnectionStatus } from 'laravel-echo';
import { Mail, MessageCircle, MessageSquare, Share2, ShoppingBag, type LucideIcon } from 'lucide-react';

import type {
    AIControlState,
    Agent,
    AgentKind,
    Attachment,
    AttachmentUpdatedEvent,
    Conversation,
    ConversationAssignedEvent,
    ConversationDetail,
    ConversationInbox,
    ConversationInteractionType,
    ConversationStatus,
    ConversationTab,
    ConversationTypingEvent,
    ConversationUpdatedEvent,
    ConversationWindowFilter,
    Inbox,
    InboxChannel,
    InboxUpdatedEvent,
    Message,
    MessageDeliveryStatus,
} from '@/types';

export type SelectableInbox = ConversationInbox | Inbox;

export interface TypingIndicatorEntry {
    agentUuid: string;
    agentKind: AgentKind;
    displayName: string;
    expiresAt: number;
}

export interface ConversationFilterInput {
    category: string;
    status: ConversationStatus | '';
    assigned_agent_uuid?: string | null;
    inbox_uuids?: string[];
    channels?: string[];
    tab?: ConversationTab | '';
    ai_state?: AIControlState | '';
    window?: ConversationWindowFilter | '';
    q?: string;
}

export const CHANNEL_LABELS: Record<InboxChannel, string> = {
    email: 'Email',
    livechat: 'Live Chat',
    whatsapp: 'WhatsApp',
    meta: 'Meta',
    mercadolibre: 'Mercado Libre',
};

export const CHANNEL_ICONS: Record<InboxChannel, LucideIcon> = {
    email: Mail,
    livechat: MessageSquare,
    whatsapp: MessageCircle,
    meta: Share2,
    mercadolibre: ShoppingBag,
};

export const CHANNEL_COLOR_CLASSES: Record<InboxChannel, string> = {
    whatsapp: 'text-channel-whatsapp',
    meta: 'text-channel-instagram',
    mercadolibre: 'text-channel-mercadolibre',
    livechat: 'text-channel-livechat',
    email: 'text-channel-email',
};

export type WhatsAppWindowState = 'none' | 'active' | 'expiring' | 'expired';

export const WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS = 4 * 60 * 60 * 1000;

export const STATUS_LABELS: Record<ConversationStatus, string> = {
    open: 'Open',
    resolved: 'Resolved',
    abandoned: 'Abandoned',
};

export const DELIVERY_STATUS_LABELS: Record<MessageDeliveryStatus, string> = {
    pending: 'Queued',
    processing: 'Sending',
    sent: 'Sent',
    failed: 'Failed',
};

export const TYPING_EXPIRY_MS = 4_500;

const UTC_TIMESTAMP_FORMATTER = new Intl.DateTimeFormat('en-US', {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
    timeZone: 'UTC',
});

export function formatUtcTimestamp(isoValue: string | null | undefined): string {
    if (!isoValue) {
        return '';
    }

    const parsed = new Date(isoValue);
    if (Number.isNaN(parsed.getTime())) {
        return '';
    }

    return `${UTC_TIMESTAMP_FORMATTER.format(parsed)} UTC`;
}

export function isInboxSelectableForCreation(inbox: SelectableInbox): boolean {
    const deletedAt = 'deleted_at' in inbox ? inbox.deleted_at : null;
    return inbox.is_active === true && deletedAt === null;
}

export function buildFilterQueryParams(filters: ConversationFilterInput): Record<string, string> {
    const params: Record<string, string> = {};

    const category = filters.category.trim();
    if (category.length > 0) {
        params.category = category;
    }

    if (filters.status) {
        params.status = filters.status;
    }

    const assignedAgentUuid = (filters.assigned_agent_uuid ?? '').trim();
    if (assignedAgentUuid.length > 0) {
        params.assigned_agent_uuid = assignedAgentUuid;
    }

    if (filters.inbox_uuids && filters.inbox_uuids.length > 0) {
        params.inbox_uuids = filters.inbox_uuids.join(',');
    }

    if (filters.channels && filters.channels.length > 0) {
        params.channels = filters.channels.join(',');
    }

    if (filters.tab) {
        params.tab = filters.tab;
    }

    if (filters.ai_state) {
        params.ai_state = filters.ai_state;
    }

    if (filters.window) {
        params.window = filters.window;
    }

    if (filters.q !== undefined) {
        const q = filters.q.trim();
        if (q.length > 0) {
            params.q = q;
        }
    }

    return params;
}

export function buildConversationHref(conversationUuid: string | null, filters: ConversationFilterInput): string {
    const basePath = conversationUuid ? `/conversations/${encodeURIComponent(conversationUuid)}` : '/conversations';
    const search = new URLSearchParams(buildFilterQueryParams(filters));
    const queryString = search.toString();

    return queryString.length > 0 ? `${basePath}?${queryString}` : basePath;
}

export function buildPageHref(page: number, filters: ConversationFilterInput): string {
    const search = new URLSearchParams(buildFilterQueryParams(filters));
    search.set('page', String(page));
    return `/conversations?${search.toString()}`;
}

export function compareIsoTimestampsAsc(left: string, right: string): number {
    const leftMs = Date.parse(left);
    const rightMs = Date.parse(right);
    const leftInvalid = Number.isNaN(leftMs);
    const rightInvalid = Number.isNaN(rightMs);

    if (leftInvalid && !rightInvalid) {
        return -1;
    }
    if (!leftInvalid && rightInvalid) {
        return 1;
    }
    if (!leftInvalid && !rightInvalid && leftMs !== rightMs) {
        return leftMs - rightMs;
    }

    return left.localeCompare(right);
}

export function upsertThreadMessage(messages: Message[], incoming: Message): Message[] {
    const existingIndex = messages.findIndex((item) => item.uuid === incoming.uuid);
    if (existingIndex === -1) {
        return [...messages, incoming].sort((a, b) => {
            const timeCmp = compareIsoTimestampsAsc(a.created_at, b.created_at);
            return timeCmp !== 0 ? timeCmp : a.uuid.localeCompare(b.uuid);
        });
    }

    const current = messages[existingIndex];
    const merged: Message = {
        ...current,
        ...incoming,
        sender_agent: incoming.sender_agent ?? current.sender_agent,
        external_message_id: incoming.external_message_id ?? current.external_message_id,
        last_error: incoming.last_error !== undefined ? incoming.last_error : current.last_error,
        attachments: incoming.attachments !== undefined ? incoming.attachments : current.attachments,
    };

    const next = [...messages];
    next[existingIndex] = merged;
    return next;
}

export function formatAttachmentBytes(sizeBytes: number): string {
    if (!Number.isFinite(sizeBytes) || sizeBytes <= 0) {
        return '0 B';
    }
    if (sizeBytes < 1024) {
        return `${sizeBytes} B`;
    }
    const kib = sizeBytes / 1024;
    if (kib < 1024) {
        return `${kib.toFixed(1)} KB`;
    }
    return `${(kib / 1024).toFixed(1)} MB`;
}

export function buildAttachmentUrl(attachmentUuid: string): string {
    return `/attachments/${encodeURIComponent(attachmentUuid)}`;
}

export function getWhatsAppWindowState(
    conversation: { inbox: { channel: string }; messaging_window_expires_at?: string | null },
    nowMs: number,
): WhatsAppWindowState {
    if (conversation.inbox.channel !== 'whatsapp') {
        return 'none';
    }

    if (!conversation.messaging_window_expires_at) {
        return 'expired';
    }

    const expiresMs = Date.parse(conversation.messaging_window_expires_at);
    if (Number.isNaN(expiresMs) || expiresMs <= nowMs) {
        return 'expired';
    }

    if (expiresMs - nowMs < WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS) {
        return 'expiring';
    }

    return 'active';
}

export function isWhatsAppWindowExpired(conversation: Conversation | null, nowMs: number): boolean {
    if (!conversation) {
        return false;
    }

    return getWhatsAppWindowState(conversation, nowMs) === 'expired';
}

export function upsertAttachmentOnMessage(
    attachments: Attachment[] | undefined,
    event: AttachmentUpdatedEvent,
): Attachment[] {
    const existingList = attachments ?? [];
    const existingIndex = existingList.findIndex((att) => att.uuid === event.attachment_uuid);
    const updatedAttachment: Attachment = {
        uuid: event.attachment_uuid,
        original_filename: event.original_filename,
        mime_type: event.mime_type,
        size_bytes: event.size_bytes,
        external_media_id: event.external_media_id ?? null,
        status: event.status,
        created_at: existingIndex >= 0 ? existingList[existingIndex].created_at : event.updated_at,
        updated_at: event.updated_at,
    };

    if (existingIndex === -1) {
        return [...existingList, updatedAttachment];
    }

    const next = [...existingList];
    next[existingIndex] = updatedAttachment;
    return next;
}

export function sortConversationsByRecency(items: Conversation[]): Conversation[] {
    return [...items].sort((a, b) => {
        const aTime = a.last_message_at ?? a.created_at;
        const bTime = b.last_message_at ?? b.created_at;
        const cmp = compareIsoTimestampsAsc(bTime, aTime);
        return cmp !== 0 ? cmp : b.uuid.localeCompare(a.uuid);
    });
}

export function resolveAgentSummary(
    agentsByUuid: ReadonlyMap<string, Agent>,
    agentUuid: string | undefined,
    agentKind: AgentKind | undefined,
): Agent | null {
    if (!agentUuid) {
        return null;
    }

    const known = agentsByUuid.get(agentUuid);
    if (known) {
        return {
            ...known,
            kind: agentKind ?? known.kind,
        };
    }

    const resolvedKind: AgentKind = agentKind === 'ai' ? 'ai' : 'human';
    return {
        uuid: agentUuid,
        kind: resolvedKind,
        display_name: resolvedKind === 'ai' ? 'AI Agent' : 'Agent',
        is_active: true,
    };
}

function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export function extractSimulateErrorMessage(payload: unknown, fallback: string): string {
    if (!isRecord(payload)) {
        return fallback;
    }

    const errors = payload.errors;
    if (isRecord(errors)) {
        for (const value of Object.values(errors)) {
            if (typeof value === 'string' && value.trim().length > 0) {
                return value;
            }
            if (Array.isArray(value)) {
                const first = value.find((item): item is string => typeof item === 'string' && item.trim().length > 0);
                if (first) {
                    return first;
                }
            }
        }
    }

    if (typeof payload.message === 'string' && payload.message.trim().length > 0) {
        return payload.message;
    }

    return fallback;
}

export function getStatusBadgeVariant(status: ConversationStatus): 'default' | 'secondary' | 'outline' {
    switch (status) {
        case 'open':
            return 'default';
        case 'resolved':
            return 'secondary';
        case 'abandoned':
            return 'outline';
    }
}

export function getConnectionDotClass(status: ConnectionStatus): string {
    switch (status) {
        case 'connected':
            return 'bg-primary';
        case 'connecting':
        case 'reconnecting':
            return 'bg-accent';
        default:
            return 'bg-muted-foreground';
    }
}

export function getAvailabilityDotClass(availability: string): string {
    switch (availability.toLowerCase()) {
        case 'online':
            return 'bg-primary';
        case 'away':
        case 'busy':
            return 'bg-accent';
        default:
            return 'bg-muted-foreground';
    }
}

export interface ConversationLiveState {
    liveConversations: Conversation[];
    liveSelectedConversation: ConversationDetail | null;
    typingIndicators: Record<string, TypingIndicatorEntry>;
    connectionStatus: ConnectionStatus;
    liveAvailability: string;
    tenantUuid: string | null;
    nowMs: number;
}

export type ConversationLiveAction =
    | {
          type: 'sync-conversations';
          conversations: Conversation[];
          selected: ConversationDetail | null;
          tenantUuid?: string | null;
          initialAvailability?: string;
      }
    | { type: 'upsert-conversation'; conversation: Conversation }
    | { type: 'apply-inbox-update'; event: InboxUpdatedEvent }
    | { type: 'apply-conversation-update'; event: ConversationUpdatedEvent }
    | { type: 'apply-conversation-assign'; event: ConversationAssignedEvent; agent: Agent | null }
    | {
          type: 'merge-thread-message';
          conversationUuid: string;
          message: Message;
          interactionType?: ConversationInteractionType;
          messagingWindowExpiresAt?: string | null;
          reorderList?: boolean;
      }
    | { type: 'upsert-attachment'; messageUuid: string; event: AttachmentUpdatedEvent }
    | { type: 'set-typing'; event: ConversationTypingEvent; agent: Agent | null; nowMs: number }
    | { type: 'expire-typing'; nowMs: number }
    | { type: 'set-connection-status'; status: ConnectionStatus }
    | { type: 'set-availability'; availability: string }
    | { type: 'set-clock'; nowMs: number };

export function initialConversationLiveState(
    conversations: Conversation[],
    selected: ConversationDetail | null,
    options?: {
        tenantUuid?: string | null;
        initialAvailability?: string;
        connectionStatus?: ConnectionStatus;
        nowMs?: number;
    },
): ConversationLiveState {
    return {
        liveConversations: conversations,
        liveSelectedConversation: selected,
        typingIndicators: {},
        connectionStatus: options?.connectionStatus ?? 'connecting',
        liveAvailability: options?.initialAvailability ?? 'offline',
        tenantUuid: options?.tenantUuid ?? null,
        nowMs: options?.nowMs ?? Date.now(),
    };
}

function mergeConversationUpdateFields<T extends Conversation>(target: T, event: ConversationUpdatedEvent): T {
    return {
        ...target,
        status: event.status,
        interaction_type: event.interaction_type ?? target.interaction_type,
        messaging_window_expires_at:
            event.messaging_window_expires_at !== undefined
                ? event.messaging_window_expires_at
                : target.messaging_window_expires_at,
        subject: event.subject !== undefined ? event.subject : target.subject,
        updated_at: event.updated_at,
    };
}

function mergeInboxUpdateFields(inbox: ConversationInbox, event: InboxUpdatedEvent): ConversationInbox {
    return {
        ...inbox,
        name: event.name !== undefined ? event.name : inbox.name,
        channel: event.channel !== undefined ? event.channel : inbox.channel,
        category: event.category !== undefined ? event.category : inbox.category,
        is_active: event.is_active !== undefined ? event.is_active : inbox.is_active,
    };
}

export function conversationLiveReducer(
    state: ConversationLiveState,
    action: ConversationLiveAction,
): ConversationLiveState {
    if (!action || typeof action !== 'object' || typeof action.type !== 'string') {
        return state;
    }

    switch (action.type) {
        case 'sync-conversations': {
            if (
                !Array.isArray(action.conversations) ||
                !(action.selected === null || (isRecord(action.selected) && typeof action.selected.uuid === 'string'))
            ) {
                return state;
            }

            const hasExplicitTenant = 'tenantUuid' in action && action.tenantUuid !== undefined;
            const nextTenantUuid = hasExplicitTenant ? (action.tenantUuid ?? null) : state.tenantUuid;
            const tenantChanged = hasExplicitTenant && nextTenantUuid !== state.tenantUuid;

            const sameSelectedThread =
                !tenantChanged &&
                state.liveSelectedConversation !== null &&
                action.selected !== null &&
                state.liveSelectedConversation.uuid === action.selected.uuid;

            const nextAvailability = tenantChanged
                ? (action.initialAvailability ?? 'offline')
                : action.initialAvailability !== undefined && action.initialAvailability !== state.liveAvailability
                  ? action.initialAvailability
                  : state.liveAvailability;

            return {
                ...state,
                liveConversations: action.conversations,
                liveSelectedConversation: action.selected,
                typingIndicators: sameSelectedThread ? state.typingIndicators : {},
                connectionStatus: state.connectionStatus,
                liveAvailability: nextAvailability,
                tenantUuid: nextTenantUuid,
            };
        }

        case 'upsert-conversation': {
            if (
                !isRecord(action.conversation) ||
                typeof action.conversation.uuid !== 'string' ||
                typeof action.conversation.created_at !== 'string'
            ) {
                return state;
            }

            const existingIndex = state.liveConversations.findIndex((conv) => conv.uuid === action.conversation.uuid);
            const nextList =
                existingIndex === -1
                    ? [...state.liveConversations, action.conversation]
                    : state.liveConversations.map((conv, index) =>
                          index === existingIndex ? action.conversation : conv,
                      );

            return {
                ...state,
                liveConversations: sortConversationsByRecency(nextList),
            };
        }

        case 'apply-inbox-update': {
            const event = action.event;
            if (!event || typeof event.inbox_uuid !== 'string') {
                return state;
            }

            let listChanged = false;
            const nextList = state.liveConversations.map((conv) => {
                if (conv.inbox.uuid !== event.inbox_uuid) {
                    return conv;
                }
                listChanged = true;
                return {
                    ...conv,
                    inbox: mergeInboxUpdateFields(conv.inbox, event),
                };
            });

            const selectedMatches =
                state.liveSelectedConversation !== null &&
                state.liveSelectedConversation.inbox.uuid === event.inbox_uuid;
            const nextSelected = selectedMatches
                ? {
                      ...state.liveSelectedConversation!,
                      inbox: mergeInboxUpdateFields(state.liveSelectedConversation!.inbox, event),
                  }
                : state.liveSelectedConversation;

            if (!listChanged && !selectedMatches) {
                return state;
            }

            return {
                ...state,
                liveConversations: listChanged ? nextList : state.liveConversations,
                liveSelectedConversation: nextSelected,
            };
        }

        case 'apply-conversation-update': {
            const event = action.event;
            if (
                !event ||
                typeof event.conversation_uuid !== 'string' ||
                typeof event.updated_at !== 'string' ||
                typeof event.status !== 'string'
            ) {
                return state;
            }

            let listChanged = false;
            const nextList = state.liveConversations.map((conv) => {
                if (conv.uuid !== event.conversation_uuid) {
                    return conv;
                }
                if (compareIsoTimestampsAsc(event.updated_at, conv.updated_at) < 0) {
                    return conv;
                }
                listChanged = true;
                return mergeConversationUpdateFields(conv, event);
            });

            let selectedChanged = false;
            let nextSelected = state.liveSelectedConversation;
            if (nextSelected && nextSelected.uuid === event.conversation_uuid) {
                if (compareIsoTimestampsAsc(event.updated_at, nextSelected.updated_at) >= 0) {
                    selectedChanged = true;
                    nextSelected = mergeConversationUpdateFields(nextSelected, event);
                }
            }

            if (!listChanged && !selectedChanged) {
                return state;
            }

            return {
                ...state,
                liveConversations: listChanged ? nextList : state.liveConversations,
                liveSelectedConversation: nextSelected,
            };
        }

        case 'apply-conversation-assign': {
            const event = action.event;
            if (!event || typeof event.conversation_uuid !== 'string') {
                return state;
            }

            let listChanged = false;
            const nextList = state.liveConversations.map((conv) => {
                if (conv.uuid !== event.conversation_uuid) {
                    return conv;
                }
                listChanged = true;
                return {
                    ...conv,
                    assigned_agent: action.agent,
                };
            });

            const selectedMatches =
                state.liveSelectedConversation !== null &&
                state.liveSelectedConversation.uuid === event.conversation_uuid;
            const nextSelected = selectedMatches
                ? {
                      ...state.liveSelectedConversation!,
                      assigned_agent: action.agent,
                  }
                : state.liveSelectedConversation;

            if (!listChanged && !selectedMatches) {
                return state;
            }

            return {
                ...state,
                liveConversations: listChanged ? nextList : state.liveConversations,
                liveSelectedConversation: nextSelected,
            };
        }

        case 'merge-thread-message': {
            if (
                typeof action.conversationUuid !== 'string' ||
                !isRecord(action.message) ||
                typeof action.message.uuid !== 'string' ||
                typeof action.message.created_at !== 'string'
            ) {
                return state;
            }

            const selectedMatches =
                state.liveSelectedConversation !== null &&
                state.liveSelectedConversation.uuid === action.conversationUuid;

            const isOutbound = action.message.direction === 'outbound';
            const isInboundOrOutbound = isOutbound || action.message.direction === 'inbound';
            const nextSelected = selectedMatches
                ? {
                      ...state.liveSelectedConversation!,
                      last_message_at:
                          isInboundOrOutbound &&
                          (!state.liveSelectedConversation!.last_message_at ||
                              compareIsoTimestampsAsc(
                                  action.message.created_at,
                                  state.liveSelectedConversation!.last_message_at,
                              ) > 0)
                              ? action.message.created_at
                              : state.liveSelectedConversation!.last_message_at,
                      updated_at:
                          isInboundOrOutbound &&
                          compareIsoTimestampsAsc(
                              action.message.created_at,
                              state.liveSelectedConversation!.updated_at,
                          ) > 0
                              ? action.message.created_at
                              : state.liveSelectedConversation!.updated_at,
                      interaction_type: action.interactionType ?? state.liveSelectedConversation!.interaction_type,
                      messaging_window_expires_at:
                          action.messagingWindowExpiresAt !== undefined
                              ? action.messagingWindowExpiresAt
                              : state.liveSelectedConversation!.messaging_window_expires_at,
                      messages: upsertThreadMessage(state.liveSelectedConversation!.messages, action.message),
                  }
                : state.liveSelectedConversation;

            let listChanged = false;
            let nextList = state.liveConversations;
            if (isOutbound || action.reorderList) {
                const updatedList = state.liveConversations.map((conv) => {
                    if (conv.uuid !== action.conversationUuid) {
                        return conv;
                    }
                    listChanged = true;
                    const nextLastMessageAt =
                        !conv.last_message_at ||
                        compareIsoTimestampsAsc(action.message.created_at, conv.last_message_at) > 0
                            ? action.message.created_at
                            : conv.last_message_at;
                    const nextUpdatedAt =
                        compareIsoTimestampsAsc(action.message.created_at, conv.updated_at) > 0
                            ? action.message.created_at
                            : conv.updated_at;
                    return {
                        ...conv,
                        last_message_at: nextLastMessageAt,
                        updated_at: nextUpdatedAt,
                        interaction_type: action.interactionType ?? conv.interaction_type,
                        messaging_window_expires_at:
                            action.messagingWindowExpiresAt !== undefined
                                ? action.messagingWindowExpiresAt
                                : conv.messaging_window_expires_at,
                    };
                });
                if (listChanged) {
                    nextList = sortConversationsByRecency(updatedList);
                }
            }

            if (!selectedMatches && !listChanged) {
                return state;
            }

            return {
                ...state,
                liveConversations: listChanged ? nextList : state.liveConversations,
                liveSelectedConversation: nextSelected,
            };
        }

        case 'upsert-attachment': {
            const event = action.event;
            if (!event || typeof action.messageUuid !== 'string' || typeof event.conversation_uuid !== 'string') {
                return state;
            }

            if (!state.liveSelectedConversation || state.liveSelectedConversation.uuid !== event.conversation_uuid) {
                return state;
            }

            let matched = false;
            const updatedMessages = state.liveSelectedConversation.messages.map((msg) => {
                if (msg.uuid !== action.messageUuid) {
                    return msg;
                }
                matched = true;
                return {
                    ...msg,
                    attachments: upsertAttachmentOnMessage(msg.attachments, event),
                };
            });

            if (!matched) {
                return state;
            }

            return {
                ...state,
                liveSelectedConversation: {
                    ...state.liveSelectedConversation,
                    messages: updatedMessages,
                },
            };
        }

        case 'set-typing': {
            const event = action.event;
            if (!event || typeof event.conversation_uuid !== 'string' || typeof event.agent_uuid !== 'string') {
                return state;
            }

            if (!state.liveSelectedConversation || event.conversation_uuid !== state.liveSelectedConversation.uuid) {
                return state;
            }

            if (!event.is_typing) {
                if (!(event.agent_uuid in state.typingIndicators)) {
                    return state;
                }
                const nextTyping = { ...state.typingIndicators };
                delete nextTyping[event.agent_uuid];
                return {
                    ...state,
                    typingIndicators: nextTyping,
                };
            }

            if (typeof action.nowMs !== 'number' || !Number.isFinite(action.nowMs)) {
                return state;
            }
            return {
                ...state,
                typingIndicators: {
                    ...state.typingIndicators,
                    [event.agent_uuid]: {
                        agentUuid: event.agent_uuid,
                        agentKind: event.agent_kind,
                        displayName: action.agent?.display_name ?? (event.agent_kind === 'ai' ? 'AI Agent' : 'Agent'),
                        expiresAt: action.nowMs + TYPING_EXPIRY_MS,
                    },
                },
            };
        }

        case 'expire-typing': {
            if (typeof action.nowMs !== 'number' || !Number.isFinite(action.nowMs)) {
                return state;
            }

            const entries = Object.entries(state.typingIndicators);
            if (entries.length === 0) {
                return state;
            }

            let expired = false;
            const nextTyping: Record<string, TypingIndicatorEntry> = {};
            for (const [key, entry] of entries) {
                if (entry.expiresAt <= action.nowMs) {
                    expired = true;
                } else {
                    nextTyping[key] = entry;
                }
            }

            if (!expired) {
                return state;
            }

            return {
                ...state,
                typingIndicators: nextTyping,
            };
        }

        case 'set-connection-status': {
            if (typeof action.status !== 'string' || state.connectionStatus === action.status) {
                return state;
            }
            return {
                ...state,
                connectionStatus: action.status,
            };
        }

        case 'set-availability': {
            if (typeof action.availability !== 'string' || state.liveAvailability === action.availability) {
                return state;
            }
            return {
                ...state,
                liveAvailability: action.availability,
            };
        }

        case 'set-clock': {
            if (typeof action.nowMs !== 'number' || !Number.isFinite(action.nowMs)) {
                return state;
            }
            return {
                ...state,
                nowMs: action.nowMs,
            };
        }

        default:
            return state;
    }
}
