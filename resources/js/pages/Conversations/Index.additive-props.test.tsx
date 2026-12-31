/**
 * INT004 / UIT001 — Conversations/Index additive props compatibility tests.
 *
 * Imports contract types directly from '@/types', compiles a full additive
 * ConversationsPageProps payload (with only a narrow legacy intersection for
 * inboxes, agents, contacts, and can_simulate_inbound), renders the protected
 * Conversations/Index page under jsdom, and verifies clean rendering, no
 * console.error calls, and unchanged legacy message-body fallback.
 */
import { cleanup, render, screen } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type {
    Agent,
    AITurnTrace,
    Contact,
    Conversation,
    ConversationDetail,
    ConversationInbox,
    ConversationsPageProps,
    ConversationTabCounts,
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
// Legacy-only intersection (additive contract fields come from '@/types')
// ---------------------------------------------------------------------------

type LegacyConversationsPageProps = ConversationsPageProps & {
    inboxes: ConversationInbox[];
    agents: Agent[];
    contacts: Contact[];
    can_simulate_inbound: boolean;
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

const INBOX_ZERO: ConversationInbox = {
    uuid: 'inbox-zero-1',
    name: 'Email Support',
    channel: 'email',
    category: 'support',
    is_active: true,
    deleted_at: null,
    open_count: 0,
};

const INBOX_OPEN: ConversationInbox = {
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
    unread_count: 2,
    ai_control_state: 'ai_active',
};

const MESSAGES: Message[] = [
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
        channel_metadata: {},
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
        system_event: 'agent_assigned',
        system_params: {
            agent_name: 'Support Team',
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

const AI_TURN_TRACE: AITurnTrace = {
    uuid: '01950000-0000-7000-8000-000000000201',
    outcome: 'replied',
    retrieved_chunks: [
        {
            item_uuid: '01950000-0000-7000-8000-000000000301',
            collection_uuid: '01950000-0000-7000-8000-000000000401',
            chunk_index: 0,
            source: 'hybrid',
            score: 0.91,
            item_title: 'Shipping Policy FAQ',
        },
    ],
    trigger_message_uuid: 'msg-inbound-1',
    response_message_uuid: 'msg-ai-1',
    agent_name: 'Support Assistant',
    jev_verdict: 'pass',
    reason: 'Grounded answer matched shipping policy.',
    retrieval_mode: 'hybrid',
    retry_count: 0,
    total_tokens: 412,
    total_latency_ms: 840,
    created_at: '2026-12-30T11:02:00Z',
};

const TAB_COUNTS: ConversationTabCounts = {
    open: 1,
    unassigned: 1,
    mine: 0,
    closed: 0,
};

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

function makeProps(overrides: Partial<LegacyConversationsPageProps> = {}): LegacyConversationsPageProps {
    const selected: ConversationDetail = {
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
        supported_locales: ['es', 'en'],
        inboxes: [INBOX_ZERO, INBOX_OPEN],
        conversations: makePaginated([CONVERSATION]),
        selected_conversation: selected,
        tab_counts: TAB_COUNTS,
        filtered_total: 1,
        ai_turn_traces: [AI_TURN_TRACE],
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

    it('renders cleanly with the full typed additive payload and preserves legacy message-body fallback', () => {
        const props = makeProps();
        render(<ConversationsIndex {...props} />);

        expect(screen.getAllByText('Elena Rostova').length).toBeGreaterThan(0);
        expect(screen.getByText('Where is my package?')).toBeTruthy();
        expect(screen.getByText('Your order is in transit according to our Shipping Policy.')).toBeTruthy();
        expect(screen.getByText('Conversation assigned to Support Team.')).toBeTruthy();
        expect(screen.getByText('Historical internal note retaining body fallback.')).toBeTruthy();
        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });
});
