import { router } from '@inertiajs/react';
import type { ConnectionStatus } from 'laravel-echo';
import { useCallback, useEffect, useMemo, useReducer, useRef } from 'react';

import {
    conversationLiveReducer,
    initialConversationLiveState,
    resolveAgentSummary,
    type ConversationFilterInput,
    type TypingIndicatorEntry,
} from '@/lib/conversation-utils';
import { startPresenceHeartbeat } from '@/lib/presence';
import {
    getRealtimeConnectionStatus,
    isBrowser,
    onRealtimeConnectionChange,
    subscribeConversation,
    subscribeTenantInboxes,
} from '@/lib/realtime';
import type {
    Agent,
    AttachmentUpdatedEvent,
    AvailabilityUpdatedEvent,
    Conversation,
    ConversationAssignedEvent,
    ConversationCreatedEvent,
    ConversationDetail,
    ConversationTypingEvent,
    ConversationUpdatedEvent,
    InboxUpdatedEvent,
    InternalNoteEvent,
    Message,
    MessageReceivedEvent,
    MessageSentEvent,
} from '@/types';

const RELOAD_ONLY_PROPS = ['conversations', 'tab_counts', 'status_counts', 'filtered_total', 'inboxes'] as const;

export interface RealtimeReloadOptions {
    only: string[];
    onFinish?: () => void;
}

export interface UseConversationsRealtimeOptions {
    activeTenantUuid: string | null;
    selectedConversationUuid: string | null;
    conversations: Conversation[];
    selectedConversation: ConversationDetail | null;
    filters: ConversationFilterInput;
    agents?: Agent[];
    initialAvailability?: string;
    reload?: (options: RealtimeReloadOptions) => void;
}

export interface UseConversationsRealtimeResult {
    liveConversations: Conversation[];
    liveSelectedConversation: ConversationDetail | null;
    typingIndicators: Record<string, TypingIndicatorEntry>;
    connectionStatus: ConnectionStatus;
    liveAvailability: string;
    setAvailability: (availability: string) => void;
    nowMs: number;
    handleComposerMessageCreated: (createdMessage: Message) => void;
}

export function useConversationsRealtime({
    activeTenantUuid,
    selectedConversationUuid,
    conversations,
    selectedConversation,
    filters,
    agents,
    initialAvailability,
    reload,
}: UseConversationsRealtimeOptions): UseConversationsRealtimeResult {
    const [state, dispatch] = useReducer(
        conversationLiveReducer,
        {
            conversations,
            selectedConversation,
            activeTenantUuid,
            initialAvailability,
        },
        (init) =>
            initialConversationLiveState(init.conversations, init.selectedConversation, {
                tenantUuid: init.activeTenantUuid,
                initialAvailability: init.initialAvailability,
            }),
    );

    const mountedRef = useRef(true);
    const reloadInFlightRef = useRef(false);
    const reloadQueuedRef = useRef(false);
    const prevTenantUuidRef = useRef(activeTenantUuid);
    const prevInitialAvailabilityRef = useRef(initialAvailability);

    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
            reloadInFlightRef.current = false;
            reloadQueuedRef.current = false;
        };
    }, []);

    // Sync server props when Inertia reloads, thread selection, tenant, or availability change.
    useEffect(() => {
        const shouldSyncAvailability =
            activeTenantUuid !== prevTenantUuidRef.current ||
            initialAvailability !== prevInitialAvailabilityRef.current;

        dispatch({
            type: 'sync-conversations',
            conversations,
            selected: selectedConversation,
            tenantUuid: activeTenantUuid,
            ...(shouldSyncAvailability ? { initialAvailability } : {}),
        });

        prevTenantUuidRef.current = activeTenantUuid;
        prevInitialAvailabilityRef.current = initialAvailability;
    }, [conversations, selectedConversation, activeTenantUuid, initialAvailability]);

    // Refresh render clock whenever the selected conversation changes.
    useEffect(() => {
        dispatch({
            type: 'set-clock',
            nowMs: Date.now(),
        });
    }, [selectedConversation]);

    // Build combined agent catalog from agents prop, list entries, and selected thread messages.
    const knownAgentsMap = useMemo(() => {
        const map = new Map<string, Agent>();
        for (const agent of agents ?? []) {
            map.set(agent.uuid, agent);
        }
        for (const conv of state.liveConversations) {
            if (conv.assigned_agent) {
                map.set(conv.assigned_agent.uuid, conv.assigned_agent);
            }
        }
        if (state.liveSelectedConversation) {
            if (state.liveSelectedConversation.assigned_agent) {
                map.set(
                    state.liveSelectedConversation.assigned_agent.uuid,
                    state.liveSelectedConversation.assigned_agent,
                );
            }
            for (const msg of state.liveSelectedConversation.messages) {
                if (msg.sender_agent) {
                    map.set(msg.sender_agent.uuid, msg.sender_agent);
                }
            }
        }
        return map;
    }, [agents, state.liveConversations, state.liveSelectedConversation]);

    // Refs allow long-lived subscriptions to read fresh inputs without remounting.
    const knownAgentsRef = useRef(knownAgentsMap);
    const liveConversationsRef = useRef(state.liveConversations);
    const selectedUuidRef = useRef(selectedConversationUuid);
    const filtersRef = useRef(filters);
    const reloadRef = useRef(reload);

    useEffect(() => {
        knownAgentsRef.current = knownAgentsMap;
        liveConversationsRef.current = state.liveConversations;
        selectedUuidRef.current = selectedConversationUuid;
        filtersRef.current = filters;
        reloadRef.current = reload;
    }, [knownAgentsMap, state.liveConversations, selectedConversationUuid, filters, reload]);

    // Single-flight partial reload scheduler shared by the three Reverb reload triggers.
    const scheduleReload = useCallback(() => {
        if (!mountedRef.current) {
            return;
        }

        if (reloadInFlightRef.current) {
            reloadQueuedRef.current = true;
            return;
        }

        const runReload = () => {
            if (!mountedRef.current) {
                reloadInFlightRef.current = false;
                reloadQueuedRef.current = false;
                return;
            }

            reloadInFlightRef.current = true;
            const reloadFn = reloadRef.current ?? ((opts: RealtimeReloadOptions) => router.reload(opts));

            try {
                reloadFn({
                    only: [...RELOAD_ONLY_PROPS],
                    onFinish: () => {
                        reloadInFlightRef.current = false;
                        if (!mountedRef.current) {
                            reloadQueuedRef.current = false;
                            return;
                        }
                        if (reloadQueuedRef.current) {
                            reloadQueuedRef.current = false;
                            runReload();
                        }
                    },
                });
            } catch {
                reloadInFlightRef.current = false;
                reloadQueuedRef.current = false;
            }
        };

        runReload();
    }, []);

    // Tenant-wide Reverb subscription, connection status, and presence heartbeat lifecycle.
    useEffect(() => {
        if (!activeTenantUuid) {
            return;
        }

        let active = true;

        const unsubscribeStatus = onRealtimeConnectionChange((nextStatus) => {
            if (!active) {
                return;
            }
            dispatch({ type: 'set-connection-status', status: nextStatus });
        });

        dispatch({ type: 'set-connection-status', status: getRealtimeConnectionStatus() });

        const stopPresence = startPresenceHeartbeat({
            onHeartbeat: (result) => {
                if (!active || !result.availability) {
                    return;
                }
                dispatch({ type: 'set-availability', availability: result.availability });
            },
        });

        const unsubscribeTenant = subscribeTenantInboxes(activeTenantUuid, {
            onInboxUpdated: (event: InboxUpdatedEvent) => {
                if (!active) {
                    return;
                }
                dispatch({ type: 'apply-inbox-update', event });
            },
            onConversationCreated: (event: ConversationCreatedEvent) => {
                if (!active) {
                    return;
                }
                const alreadyExists = liveConversationsRef.current.some(
                    (conv) => conv.uuid === event.conversation_uuid,
                );
                if (!alreadyExists) {
                    scheduleReload();
                }
            },
            onConversationUpdated: (event: ConversationUpdatedEvent) => {
                if (!active) {
                    return;
                }
                const matchesExisting = liveConversationsRef.current.some(
                    (conv) => conv.uuid === event.conversation_uuid,
                );
                if (!matchesExisting) {
                    if (filtersRef.current.status === event.status || !filtersRef.current.status) {
                        scheduleReload();
                    }
                    return;
                }
                dispatch({ type: 'apply-conversation-update', event });
            },
            onConversationAssigned: (event: ConversationAssignedEvent) => {
                if (!active) {
                    return;
                }
                const nextAgent = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                dispatch({ type: 'apply-conversation-assign', event, agent: nextAgent });
            },
            onMessageReceived: (event: MessageReceivedEvent) => {
                if (!active) {
                    return;
                }
                const inList = liveConversationsRef.current.some((conv) => conv.uuid === event.conversation_uuid);
                if (!inList) {
                    scheduleReload();
                    return;
                }
                dispatch({
                    type: 'merge-thread-message',
                    conversationUuid: event.conversation_uuid,
                    message: {
                        uuid: event.message_uuid,
                        direction: event.direction,
                        sender_type: event.sender_type,
                        sender_agent: null,
                        body: event.body,
                        delivery_status: 'sent',
                        external_message_id: event.external_message_id ?? null,
                        channel_metadata: {},
                        attempts: 0,
                        last_error: null,
                        attachments: event.attachments,
                        created_at: event.created_at,
                        updated_at: event.created_at,
                    },
                    interactionType: event.interaction_type,
                    messagingWindowExpiresAt: event.messaging_window_expires_at,
                    reorderList: true,
                });
            },
            onMessageSent: (event: MessageSentEvent) => {
                if (!active || event.direction !== 'outbound') {
                    return;
                }
                const senderAgent = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                dispatch({
                    type: 'merge-thread-message',
                    conversationUuid: event.conversation_uuid,
                    message: {
                        uuid: event.message_uuid,
                        direction: event.direction,
                        sender_type: event.sender_type,
                        sender_agent: senderAgent,
                        body: event.body,
                        delivery_status: event.delivery_status,
                        external_message_id: event.external_message_id ?? null,
                        channel_metadata: {},
                        attempts: 0,
                        last_error: null,
                        attachments: event.attachments,
                        created_at: event.created_at,
                        updated_at: event.created_at,
                    },
                    interactionType: event.interaction_type,
                    messagingWindowExpiresAt: event.messaging_window_expires_at,
                    reorderList: true,
                });
            },
            onAvailabilityUpdated: (event: AvailabilityUpdatedEvent) => {
                if (!active || !event.availability) {
                    return;
                }
                dispatch({ type: 'set-availability', availability: event.availability });
            },
        });

        return () => {
            active = false;
            unsubscribeTenant();
            stopPresence();
            unsubscribeStatus();
        };
    }, [activeTenantUuid, scheduleReload]);

    // Selected conversation Reverb subscription: scoped to the active thread only.
    useEffect(() => {
        if (!activeTenantUuid || !selectedConversationUuid) {
            return;
        }

        let active = true;

        const unsubscribeConversation = subscribeConversation(activeTenantUuid, selectedConversationUuid, {
            onConversationUpdated: (event: ConversationUpdatedEvent) => {
                if (!active || event.conversation_uuid !== selectedUuidRef.current) {
                    return;
                }
                dispatch({ type: 'apply-conversation-update', event });
            },
            onConversationAssigned: (event: ConversationAssignedEvent) => {
                if (!active || event.conversation_uuid !== selectedUuidRef.current) {
                    return;
                }
                const nextAgent = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                dispatch({ type: 'apply-conversation-assign', event, agent: nextAgent });
            },
            onMessageReceived: (event: MessageReceivedEvent) => {
                if (!active || event.conversation_uuid !== selectedUuidRef.current) {
                    return;
                }
                dispatch({
                    type: 'merge-thread-message',
                    conversationUuid: event.conversation_uuid,
                    message: {
                        uuid: event.message_uuid,
                        direction: event.direction,
                        sender_type: event.sender_type,
                        sender_agent: null,
                        body: event.body,
                        delivery_status: 'sent',
                        external_message_id: event.external_message_id ?? null,
                        channel_metadata: {},
                        attempts: 0,
                        last_error: null,
                        attachments: event.attachments,
                        created_at: event.created_at,
                        updated_at: event.created_at,
                    },
                    interactionType: event.interaction_type,
                    messagingWindowExpiresAt: event.messaging_window_expires_at,
                });
            },
            onMessageSent: (event: MessageSentEvent) => {
                if (!active || event.conversation_uuid !== selectedUuidRef.current) {
                    return;
                }
                const senderAgent = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                dispatch({
                    type: 'merge-thread-message',
                    conversationUuid: event.conversation_uuid,
                    message: {
                        uuid: event.message_uuid,
                        direction: event.direction,
                        sender_type: event.sender_type,
                        sender_agent: senderAgent,
                        body: event.body,
                        delivery_status: event.delivery_status,
                        external_message_id: event.external_message_id ?? null,
                        channel_metadata: {},
                        attempts: 0,
                        last_error: null,
                        attachments: event.attachments,
                        created_at: event.created_at,
                        updated_at: event.created_at,
                    },
                    interactionType: event.interaction_type,
                    messagingWindowExpiresAt: event.messaging_window_expires_at,
                });
            },
            onInternalNoteCreated: (event: InternalNoteEvent) => {
                if (!active || event.conversation_uuid !== selectedUuidRef.current) {
                    return;
                }
                const senderAgent = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                dispatch({
                    type: 'merge-thread-message',
                    conversationUuid: event.conversation_uuid,
                    message: {
                        uuid: event.message_uuid,
                        direction: 'internal_note',
                        sender_type: event.sender_type,
                        sender_agent: senderAgent,
                        body: event.body,
                        delivery_status: 'sent',
                        external_message_id: null,
                        channel_metadata: {},
                        attempts: 0,
                        last_error: null,
                        attachments: event.attachments,
                        created_at: event.created_at,
                        updated_at: event.created_at,
                    },
                });
            },
            onAttachmentUpdated: (event: AttachmentUpdatedEvent) => {
                if (!active || event.conversation_uuid !== selectedUuidRef.current) {
                    return;
                }
                dispatch({ type: 'upsert-attachment', messageUuid: event.message_uuid, event });
            },
            onTyping: (event: ConversationTypingEvent) => {
                if (!active || event.conversation_uuid !== selectedUuidRef.current) {
                    return;
                }
                const resolved = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                dispatch({ type: 'set-typing', event, agent: resolved, nowMs: Date.now() });
            },
        });

        return () => {
            active = false;
            unsubscribeConversation();
        };
    }, [activeTenantUuid, selectedConversationUuid]);

    // Expire stale typing indicators only while entries exist.
    useEffect(() => {
        if (!isBrowser()) {
            return;
        }
        if (Object.keys(state.typingIndicators).length === 0) {
            return;
        }

        const timer = window.setInterval(() => {
            dispatch({ type: 'expire-typing', nowMs: Date.now() });
        }, 1_000);

        return () => window.clearInterval(timer);
    }, [state.typingIndicators]);

    // Schedule a one-shot clock refresh when an active WhatsApp 24h window expires while open.
    useEffect(() => {
        if (!isBrowser()) {
            return;
        }

        const selected = state.liveSelectedConversation;
        if (!selected || selected.inbox.channel !== 'whatsapp') {
            return;
        }

        const expiresAt = selected.messaging_window_expires_at;
        if (!expiresAt) {
            return;
        }

        const expiresMs = Date.parse(expiresAt);
        const currentNow = Date.now();
        if (Number.isNaN(expiresMs) || expiresMs <= currentNow) {
            return;
        }

        const delayMs = Math.min(expiresMs - currentNow + 50, 2_147_483_647);
        const timer = window.setTimeout(() => {
            dispatch({ type: 'set-clock', nowMs: Date.now() });
        }, delayMs);

        return () => window.clearTimeout(timer);
    }, [state.liveSelectedConversation]);

    const setAvailability = useCallback((availability: string) => {
        dispatch({ type: 'set-availability', availability });
    }, []);

    const handleComposerMessageCreated = useCallback((createdMessage: Message) => {
        const targetUuid = selectedUuidRef.current;
        if (!targetUuid) {
            return;
        }
        dispatch({
            type: 'merge-thread-message',
            conversationUuid: targetUuid,
            message: createdMessage,
            reorderList: createdMessage.direction === 'outbound',
        });
    }, []);

    return {
        liveConversations: state.liveConversations,
        liveSelectedConversation: state.liveSelectedConversation,
        typingIndicators: state.typingIndicators,
        connectionStatus: state.connectionStatus,
        liveAvailability: state.liveAvailability,
        setAvailability,
        nowMs: state.nowMs,
        handleComposerMessageCreated,
    };
}
