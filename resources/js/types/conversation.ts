import type { Agent, AgentKind } from './agent';
import type { Inbox, InboxChannel } from './inbox';
import type { PageProps } from './tenant';

export const CONVERSATION_STATUSES = ['open', 'abandoned', 'resolved'] as const;

export type ConversationStatus = (typeof CONVERSATION_STATUSES)[number];

export type AIControlState = 'ai_active' | 'ai_paused' | 'human';

export type ConversationTab = 'open' | 'unassigned' | 'mine' | 'closed';

export type ConversationWindowFilter = 'expiring' | 'expired';

export const CONVERSATION_INTERACTION_TYPES = [
    'direct_message',
    'post_comment',
    'public_question',
    'email',
    'livechat',
] as const;

export type ConversationInteractionType = (typeof CONVERSATION_INTERACTION_TYPES)[number];

export const MESSAGE_DIRECTIONS = ['inbound', 'outbound', 'internal_note'] as const;

export type MessageDirection = (typeof MESSAGE_DIRECTIONS)[number];

export const MESSAGE_SENDER_TYPES = ['contact', 'agent', 'system'] as const;

export type MessageSenderType = (typeof MESSAGE_SENDER_TYPES)[number];

export const MESSAGE_DELIVERY_STATUSES = ['pending', 'processing', 'sent', 'failed'] as const;

export type MessageDeliveryStatus = (typeof MESSAGE_DELIVERY_STATUSES)[number];

export const ATTACHMENT_STATUSES = ['pending', 'ready', 'failed'] as const;

export type AttachmentStatus = (typeof ATTACHMENT_STATUSES)[number];

/**
 * Sanitized attachment metadata serialized on messages and broadcast events.
 * Excludes storage_path, internal numeric IDs, and unsafe last_error values.
 */
export interface Attachment {
    uuid: string;
    original_filename: string;
    mime_type: string;
    size_bytes: number;
    external_media_id?: string | null;
    status: AttachmentStatus;
    created_at?: string;
    updated_at?: string;
}

/**
 * Sanitized inbox summary attached to a conversation payload.
 * Excludes encrypted_config, webhook_secret, and internal numeric IDs.
 */
export interface ConversationInbox {
    uuid: string;
    name: string;
    channel: InboxChannel;
    category: string;
    is_active: boolean;
    deleted_at: string | null;
    open_count?: number;
}

/**
 * Public contact summary serialized in conversation payloads using UUID references.
 */
export interface Contact {
    uuid: string;
    name: string;
    email: string | null;
    phone: string | null;
    external_id: string | null;
}

/**
 * Sanitized conversation list item serialized by Inertia handlers.
 */
export interface Conversation {
    uuid: string;
    status: ConversationStatus;
    interaction_type?: ConversationInteractionType;
    messaging_window_expires_at?: string | null;
    subject: string | null;
    external_thread_id: string | null;
    channel_metadata: Record<string, unknown>;
    last_message_at: string | null;
    created_at: string;
    updated_at: string;
    inbox: ConversationInbox;
    contact: Contact;
    assigned_agent: Agent | null;
    unread_count?: number;
    ai_paused?: boolean;
    ai_pause_reason?: string | null;
    ai_control_state?: AIControlState;
}

/**
 * Sanitized message item within a selected conversation.
 */
export interface Message {
    uuid: string;
    direction: MessageDirection;
    sender_type: MessageSenderType;
    sender_agent: Agent | null;
    body: string;
    delivery_status: MessageDeliveryStatus;
    external_message_id: string | null;
    channel_metadata: Record<string, unknown>;
    system_event?: string;
    system_params?: Record<string, string>;
    attempts: number;
    last_error: string | null;
    attachments?: Attachment[];
    created_at: string;
    updated_at: string;
}

/**
 * Projected retrieved knowledge chunk attached to an AI turn trace.
 */
export interface AITurnTraceChunk {
    item_uuid: string;
    collection_uuid: string;
    chunk_index: number;
    source: string;
    score: number;
    item_title: string;
}

/**
 * Sanitized AI turn trace projected on conversation detail responses.
 */
export interface AITurnTrace {
    uuid: string;
    outcome: string;
    retrieved_chunks: AITurnTraceChunk[];
    trigger_message_uuid?: string | null;
    response_message_uuid?: string | null;
    agent_name?: string | null;
    jev_verdict?: string | null;
    reason?: string | null;
    retrieval_mode?: string | null;
    retry_count?: number;
    total_tokens?: number | null;
    total_latency_ms?: number | null;
    created_at?: string;
}

/**
 * Per-tab conversation counts over the base filtered scope (excluding tab).
 */
export interface ConversationTabCounts {
    open: number;
    unassigned: number;
    mine: number;
    closed: number;
}

/**
 * Per-status conversation counts derived from ConversationStatus / CONVERSATION_STATUSES.
 */
export type ConversationStatusCounts = Record<ConversationStatus, number>;

/**
 * Selected conversation payload including ordered messages.
 */
export interface ConversationDetail extends Conversation {
    messages: Message[];
}

/**
 * Active query-string filters for the conversations index.
 */
export interface ConversationFilters {
    category: string;
    status: ConversationStatus | '';
    assigned_agent_uuid: string | null;
    inbox_uuids?: string[];
    channels?: string[];
    tab?: ConversationTab | '';
    ai_state?: AIControlState | '';
    window?: ConversationWindowFilter | '';
    q?: string;
}

export interface PaginationLink {
    url: string | null;
    label: string;
    page: number | null;
    active: boolean;
}

export interface PaginatedData<T> {
    current_page: number;
    data: T[];
    first_page_url: string;
    from: number | null;
    last_page: number;
    last_page_url: string;
    links: PaginationLink[];
    next_page_url: string | null;
    path: string;
    per_page: number;
    prev_page_url: string | null;
    to: number | null;
    total: number;
}

/**
 * Inertia page props for Conversations/Index.
 * When present, filtered_total satisfies filtered_total <= conversations.total.
 */
export interface ConversationsPageProps extends PageProps {
    conversations: PaginatedData<Conversation>;
    selected_conversation: ConversationDetail | null;
    filters: ConversationFilters;
    inboxes?: Array<ConversationInbox | Inbox>;
    agents?: Agent[];
    contacts?: Contact[];
    tab_counts?: ConversationTabCounts;
    status_counts?: ConversationStatusCounts;
    filtered_total?: number;
    ai_turn_traces?: AITurnTrace[];
}

export interface ConversationCreatedEvent {
    tenant_uuid: string;
    inbox_uuid: string;
    conversation_uuid: string;
    contact_uuid?: string;
    channel: InboxChannel;
    status: ConversationStatus;
    interaction_type?: ConversationInteractionType;
    messaging_window_expires_at?: string | null;
    subject?: string | null;
    agent_uuid?: string;
    agent_kind?: AgentKind;
    created_at: string;
}

export interface ConversationUpdatedEvent {
    tenant_uuid: string;
    inbox_uuid: string;
    conversation_uuid: string;
    contact_uuid?: string;
    status: ConversationStatus;
    previous_status?: ConversationStatus;
    interaction_type?: ConversationInteractionType;
    messaging_window_expires_at?: string | null;
    subject?: string | null;
    agent_uuid?: string;
    agent_kind?: AgentKind;
    updated_fields?: string[];
    updated_at: string;
}

export interface ConversationAssignedEvent {
    tenant_uuid: string;
    inbox_uuid?: string;
    conversation_uuid: string;
    agent_uuid?: string;
    agent_kind?: AgentKind;
    previous_agent_uuid?: string;
    previous_agent_kind?: AgentKind;
    assigned_at: string;
}

export interface MessageReceivedEvent {
    tenant_uuid: string;
    inbox_uuid: string;
    conversation_uuid: string;
    contact_uuid?: string;
    message_uuid: string;
    channel: InboxChannel;
    direction: MessageDirection;
    sender_type: MessageSenderType;
    body: string;
    external_message_id?: string | null;
    interaction_type?: ConversationInteractionType;
    messaging_window_expires_at?: string | null;
    attachments?: Attachment[];
    created_at: string;
}

export interface MessageSentEvent {
    tenant_uuid: string;
    inbox_uuid: string;
    conversation_uuid: string;
    contact_uuid?: string;
    message_uuid: string;
    channel: InboxChannel;
    direction: MessageDirection;
    sender_type: MessageSenderType;
    agent_uuid?: string;
    agent_kind?: AgentKind;
    delivery_status: MessageDeliveryStatus;
    body: string;
    external_message_id?: string | null;
    interaction_type?: ConversationInteractionType;
    messaging_window_expires_at?: string | null;
    attachments?: Attachment[];
    created_at: string;
}

export interface InternalNoteEvent {
    tenant_uuid: string;
    inbox_uuid?: string;
    conversation_uuid: string;
    message_uuid: string;
    direction: Extract<MessageDirection, 'internal_note'>;
    sender_type: MessageSenderType;
    agent_uuid?: string;
    agent_kind?: AgentKind;
    body: string;
    attachments?: Attachment[];
    created_at: string;
}

export interface AttachmentUpdatedEvent {
    tenant_uuid: string;
    inbox_uuid: string;
    conversation_uuid: string;
    message_uuid: string;
    attachment_uuid: string;
    original_filename: string;
    mime_type: string;
    size_bytes: number;
    external_media_id?: string | null;
    status: AttachmentStatus;
    updated_at: string;
}

export interface ConversationTypingEvent {
    tenant_uuid: string;
    inbox_uuid?: string;
    conversation_uuid: string;
    agent_uuid: string;
    agent_kind: AgentKind;
    is_typing: boolean;
    sent_at?: string;
}
