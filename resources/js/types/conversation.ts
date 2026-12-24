import type { Agent, AgentKind } from './agent';
import type { InboxChannel } from './inbox';
import type { PageProps } from './tenant';

export const CONVERSATION_STATUSES = ['open', 'abandoned', 'resolved'] as const;

export type ConversationStatus = (typeof CONVERSATION_STATUSES)[number];

export const MESSAGE_DIRECTIONS = ['inbound', 'outbound', 'internal_note'] as const;

export type MessageDirection = (typeof MESSAGE_DIRECTIONS)[number];

export const MESSAGE_SENDER_TYPES = ['contact', 'agent', 'system'] as const;

export type MessageSenderType = (typeof MESSAGE_SENDER_TYPES)[number];

export const MESSAGE_DELIVERY_STATUSES = ['pending', 'processing', 'sent', 'failed'] as const;

export type MessageDeliveryStatus = (typeof MESSAGE_DELIVERY_STATUSES)[number];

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
    subject: string | null;
    external_thread_id: string | null;
    channel_metadata: Record<string, unknown>;
    last_message_at: string | null;
    created_at: string;
    updated_at: string;
    inbox: ConversationInbox;
    contact: Contact;
    assigned_agent: Agent | null;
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
    attempts: number;
    last_error: string | null;
    created_at: string;
    updated_at: string;
}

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
 */
export interface ConversationsPageProps extends PageProps {
    conversations: PaginatedData<Conversation>;
    selected_conversation: ConversationDetail | null;
    filters: ConversationFilters;
}

export interface ConversationCreatedEvent {
    tenant_uuid: string;
    inbox_uuid: string;
    conversation_uuid: string;
    contact_uuid?: string;
    channel: InboxChannel;
    status: ConversationStatus;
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
    created_at: string;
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
