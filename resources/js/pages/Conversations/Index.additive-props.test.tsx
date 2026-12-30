/**
 * UIT001 — Conversations/Index additive props compatibility tests.
 *
 * Renders resources/js/pages/Conversations/Index.tsx with additive backend
 * props: locale, supported_locales, inbox open_count (including 0), retrieved
 * chunk item_title, system_event/system_params, and historical notes that
 * retain a body fallback. Asserts clean rendering without console errors using
 * local test types and narrow casts without `any`.
 */
import { cleanup, render, screen } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type {
    Contact,
    Conversation,
    ConversationDetail,
    ConversationInbox,
    ConversationsPageProps,
    Message,
    PaginatedData,
    TenantSummary,
} from '@/types';

vi.mock('@inertiajs/react', async () => {
    const React = await import('react');
    return {
        Link: ({ href, children }: { href?: string; children?: ReactNode }) =>
            React.createElement('a', { href }, children),
        router: {
            get: vi.fn(),
            post: vi.fn(),
            reload: vi.fn(),
            visit: vi.fn(),
        },
        useForm: (initial: Record<string, unknown>) => ({
            data: initial,
            errors: {},
            processing: false,
            hasErrors: false,
            setData: vi.fn(),
            post: vi.fn(),
            transform: vi.fn(),
            clearErrors: vi.fn(),
            reset: vi.fn(),
        }),
        usePage: () => ({ props: {}, url: '/conversations' }),
    };
});

vi.mock('@/layouts/AppLayout', async () => {
    const React = await import('react');
    return {
        default: ({ children }: { children?: ReactNode }) => React.createElement('div', null, children),
    };
});

vi.mock('@/lib/realtime', () => ({
    getRealtimeConnectionStatus: () => 'connected',
    getRealtimeSocketId: () => null,
    isBrowser: () => true,
    onRealtimeConnectionChange: () => () => {},
    readCsrfHeaders: () => ({}),
    subscribeConversation: () => () => {},
    subscribeTenantInboxes: () => () => {},
}));

vi.mock('@/lib/presence', () => ({
    startPresenceHeartbeat: () => () => {},
}));

import ConversationsIndex from '@/pages/Conversations/Index';

// ---------------------------------------------------------------------------
// Local additive test types (no `any`)
// ---------------------------------------------------------------------------

type AdditiveInbox = ConversationInbox & {
    open_count?: number;
};

type AdditiveRetrievedChunk = {
    chunk_uuid: string;
    item_title?: string;
    score?: number;
    excerpt?: string;
};

type AdditiveMessage = Message & {
    system_event?: string | null;
    system_params?: Record<string, string | number | boolean | null> | null;
    retrieved_chunks?: AdditiveRetrievedChunk[];
};

type AdditiveConversationDetail = Omit<ConversationDetail, 'inbox' | 'messages'> & {
    inbox: AdditiveInbox;
    messages: AdditiveMessage[];
};

type AdditiveConversationsPageProps = Omit<ConversationsPageProps, 'inboxes' | 'selected_conversation'> & {
    locale?: string;
    supported_locales?: string[];
    inboxes?: AdditiveInbox[];
    selected_conversation?: AdditiveConversationDetail | null;
};

// ---------------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------------

const TENANT: TenantSummary = {
    uuid: 'tenant-additive-1',
    name: 'Additive Desk Tenant',
    slug: 'additive-desk',
    brand_primary: '#0f172a',
    brand_accent: '#2563eb',
    logo_url: null,
};

const INBOX_ZERO: AdditiveInbox = {
    uuid: 'inbox-zero-1',
    name: 'Email Support',
    channel: 'email',
    category: 'support',
    is_active: true,
    deleted_at: null,
    open_count: 0,
};

const INBOX_OPEN: AdditiveInbox = {
    uuid: 'inbox-open-1',
    name: 'WhatsApp Desk',
    channel: 'whatsapp',
    category: 'support',
    is_active: true,
    deleted_at: null,
    open_count: 4,
};

const CONTACT: Contact = {
    uuid: 'contact-additive-1',
    name: 'Elena Rostova',
    email: 'elena@example.test',
    phone: null,
    external_id: null,
};

const CONVERSATION: Conversation = {
    uuid: 'conv-additive-1',
    status: 'open',
    subject: 'Order tracking question',
    external_thread_id: null,
    channel_metadata: {},
    last_message_at: '2026-12-30T12:00:00Z',
    created_at: '2026-12-30T11:00:00Z',
    updated_at: '2026-12-30T12:00:00Z',
    inbox: INBOX_OPEN,
    contact: CONTACT,
    assigned_agent: null,
};

const MESSAGES: AdditiveMessage[] = [
    {
        uuid: 'msg-inbound-1',
        direction: 'inbound',
        sender_type: 'contact',
        sender_agent: null,
        body: 'Where is my package?',
        delivery_status: 'sent',
        external_message_id: null,
        channel_metadata: {},
        attempts: 0,
        last_error: null,
        created_at: '2026-12-30T11:00:00Z',
        updated_at: '2026-12-30T11:00:00Z',
    },
    {
        uuid: 'msg-ai-1',
        direction: 'outbound',
        sender_type: 'agent',
        sender_agent: null,
        body: 'Your order is in transit according to our Shipping Policy.',
        delivery_status: 'sent',
        external_message_id: null,
        channel_metadata: {
            retrieved_chunks: [
                {
                    chunk_uuid: 'chunk-1',
                    item_title: 'Shipping Policy FAQ',
                    score: 0.91,
                },
            ],
        },
        retrieved_chunks: [
            {
                chunk_uuid: 'chunk-1',
                item_title: 'Shipping Policy FAQ',
                score: 0.91,
                excerpt: 'Orders typically arrive within 3–5 business days.',
            },
        ],
        attempts: 0,
        last_error: null,
        created_at: '2026-12-30T11:02:00Z',
        updated_at: '2026-12-30T11:02:00Z',
    },
    {
        uuid: 'msg-system-1',
        direction: 'internal_note',
        sender_type: 'system',
        sender_agent: null,
        body: 'Conversation assigned to Support Team.',
        system_event: 'conversation.assigned',
        system_params: {
            assignee_name: 'Support Team',
            count: 1,
        },
        delivery_status: 'sent',
        external_message_id: null,
        channel_metadata: {},
        attempts: 0,
        last_error: null,
        created_at: '2026-12-30T11:05:00Z',
        updated_at: '2026-12-30T11:05:00Z',
    },
    {
        uuid: 'msg-historical-note-1',
        direction: 'internal_note',
        sender_type: 'agent',
        sender_agent: null,
        body: 'Historical internal note retaining body fallback.',
        delivery_status: 'sent',
        external_message_id: null,
        channel_metadata: {},
        attempts: 0,
        last_error: null,
        created_at: '2026-12-30T11:10:00Z',
        updated_at: '2026-12-30T11:10:00Z',
    },
];

function makePaginated(data: Conversation[]): PaginatedData<Conversation> {
    return {
        current_page: 1,
        data,
        first_page_url: '/conversations?page=1',
        from: data.length > 0 ? 1 : null,
        last_page: 1,
        last_page_url: '/conversations?page=1',
        links: [],
        next_page_url: null,
        path: '/conversations',
        per_page: 25,
        prev_page_url: null,
        to: data.length > 0 ? data.length : null,
        total: data.length,
    };
}

function makeProps(overrides: Partial<AdditiveConversationsPageProps> = {}): AdditiveConversationsPageProps {
    const selected: AdditiveConversationDetail = {
        ...CONVERSATION,
        inbox: INBOX_OPEN,
        messages: MESSAGES,
    };

    return {
        name: 'Conversations',
        auth: { user: { name: 'Agent Smith', email: 'agent@example.test' } },
        active_tenant: TENANT,
        tenants: [TENANT],
        membership: { role: 'agent', availability: 'online', last_active_at: null },
        status: null,
        locale: 'en',
        supported_locales: ['en', 'es'],
        inboxes: [INBOX_ZERO, INBOX_OPEN],
        conversations: makePaginated([CONVERSATION]),
        selected_conversation: selected,
        filters: {
            category: '',
            status: 'open',
            assigned_agent_uuid: '',
        },
        agents: [],
        contacts: [CONTACT],
        can_simulate_inbound: false,
        ...overrides,
    };
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('Conversations/Index additive props', () => {
    let consoleErrorSpy: ReturnType<typeof vi.spyOn>;

    beforeEach(() => {
        consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    });

    afterEach(() => {
        cleanup();
        consoleErrorSpy.mockRestore();
        vi.clearAllMocks();
    });

    it('renders cleanly with locale, supported_locales, inbox open_count (including 0), chunk item_title, system_event/system_params, and historical note body fallback', () => {
        const props = makeProps();
        render(<ConversationsIndex {...(props as unknown as ConversationsPageProps)} />);

        expect(screen.getAllByText('Elena Rostova').length).toBeGreaterThan(0);
        expect(screen.getByText('Where is my package?')).toBeTruthy();
        expect(screen.getByText('Your order is in transit according to our Shipping Policy.')).toBeTruthy();
        expect(screen.getByText('Conversation assigned to Support Team.')).toBeTruthy();
        expect(screen.getByText('Historical internal note retaining body fallback.')).toBeTruthy();
        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });
});
