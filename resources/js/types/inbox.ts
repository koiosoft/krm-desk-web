export const INBOX_CHANNELS = ['email', 'livechat', 'whatsapp', 'meta', 'mercadolibre'] as const;

export type InboxChannel = (typeof INBOX_CHANNELS)[number];

/**
 * Safe public inbox payload serialized by Inertia handlers.
 * Excludes encrypted_config, webhook_secret, and internal numeric IDs.
 */
export interface Inbox {
    uuid: string;
    name: string;
    channel: InboxChannel;
    category: string;
    from_address: string | null;
    from_name_template: string | null;
    reply_to_address: string | null;
    is_active: boolean;
    has_secret: boolean;
    readonly webhook_url: string;
    created_at: string;
    updated_at: string;
}

/**
 * One-time Inertia session flash payload emitted on inbox creation or webhook secret rotation.
 * Kept separate from {@link Inbox} because it is ephemeral flash data, not persisted inbox state.
 */
export type InboxFlashData = {
    revealed_webhook_secret?: string | null;
};

export interface InboxUpdatedEvent {
    tenant_uuid: string;
    inbox_uuid: string;
    name?: string;
    channel?: InboxChannel;
    category?: string;
    is_active?: boolean;
    action?: string;
    updated_at: string;
}
