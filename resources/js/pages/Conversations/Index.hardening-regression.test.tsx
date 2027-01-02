/**
 * UIT002 — Conversations/Index hardening regression tests.
 *
 * Verifies that resources/js/pages/Conversations/Index.tsx renders cleanly
 * with backend-compatible props after composite-FK hardening:
 *   - assigned_agent: null after agent deletion (both list card and detail header)
 *   - inbound contact messages (with attachment metadata)
 *   - outbound AI agent messages (sender_type: 'agent', sender_agent.kind: 'ai')
 *   - system handoff messages (sender_type: 'system', sender_agent: null)
 *   - existing interactive flows (status transitions, filters, create panel,
 *     message composer, and conversation switching) without console.error or
 *     runtime errors.
 *
 * Fully offline: @inertiajs/react, AppLayout, realtime, presence, and fetch
 * are mocked; no network or WebSocket connections.
 */
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type {
    Agent,
    AITurnTraceChunk,
    Contact,
    Conversation,
    ConversationDetail,
    ConversationInbox,
    ConversationsPageProps,
    Message,
    PaginatedData,
    TenantSummary,
} from '@/types';

const { mockRouterGet, mockRouterPost, mockRouterReload, mockRouterVisit } = vi.hoisted(() => ({
    mockRouterGet: vi.fn(),
    mockRouterPost: vi.fn(),
    mockRouterReload: vi.fn(),
    mockRouterVisit: vi.fn(),
}));

vi.mock('@inertiajs/react', async () => {
    const React = await import('react');
    return {
        Link: ({
            href,
            children,
            className,
            ...rest
        }: {
            href?: string;
            children?: ReactNode;
            className?: string;
            'aria-current'?: 'true' | undefined;
        }) => React.createElement('a', { href, className, 'aria-current': rest['aria-current'] }, children),
        router: {
            get: mockRouterGet,
            post: mockRouterPost,
            reload: mockRouterReload,
            visit: mockRouterVisit,
        },
        useForm: <T extends Record<string, unknown>>(initial: T) => {
            const [data, setDataState] = React.useState<T>(initial);
            return {
                data,
                errors: {},
                processing: false,
                hasErrors: false,
                setData: (keyOrValues: keyof T | T, value?: unknown) => {
                    if (typeof keyOrValues === 'object' && keyOrValues !== null) {
                        setDataState(keyOrValues);
                        return;
                    }
                    setDataState((prev) => ({ ...prev, [keyOrValues]: value }));
                },
                post: vi.fn(),
                transform: vi.fn(),
                clearErrors: vi.fn(),
                reset: vi.fn(),
            };
        },
        usePage: () => ({ props: { locale: 'en' }, url: '/conversations' }),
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
// Fixtures
// ---------------------------------------------------------------------------

const TENANT: TenantSummary = {
    uuid: '01950000-0000-7000-8000-000000000001',
    name: 'Hardening Tenant',
    slug: 'hardening-tenant',
    brand_primary: '#0f172a',
    brand_accent: '#38bdf8',
    logo_url: null,
};

const WHATSAPP_INBOX: ConversationInbox = {
    uuid: '01950000-0000-7000-8000-000000000101',
    name: 'WhatsApp Main',
    channel: 'whatsapp',
    category: 'general',
    is_active: true,
    deleted_at: null,
};

const AI_AGENT_SOFIA: Agent = {
    uuid: '01950000-0000-7000-8000-000000000201',
    kind: 'ai',
    display_name: 'Sofía',
    is_active: true,
};

const HUMAN_AGENT: Agent = {
    uuid: '01950000-0000-7000-8000-000000000202',
    kind: 'human',
    display_name: 'Hardening Agent',
    is_active: true,
};

const CONTACT_PRIMARY: Contact = {
    uuid: '01950000-0000-7000-8000-000000000301',
    name: 'Hardening Contact',
    email: null,
    phone: '+5215550001111',
    external_id: null,
};

const CONTACT_SECONDARY: Contact = {
    uuid: '01950000-0000-7000-8000-000000000302',
    name: 'Second Contact',
    email: 'second@example.test',
    phone: null,
    external_id: null,
};

const CONVERSATION_UNASSIGNED_AFTER_DELETION: Conversation = {
    uuid: '01950000-0000-7000-8000-000000000401',
    status: 'open',
    interaction_type: 'direct_message',
    messaging_window_expires_at: null,
    subject: null,
    external_thread_id: null,
    channel_metadata: {},
    last_message_at: '2026-12-27T14:05:00Z',
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-27T14:05:00Z',
    inbox: WHATSAPP_INBOX,
    contact: CONTACT_PRIMARY,
    assigned_agent: null,
};

const CONVERSATION_ASSIGNED_HUMAN: Conversation = {
    uuid: '01950000-0000-7000-8000-000000000402',
    status: 'open',
    interaction_type: 'direct_message',
    messaging_window_expires_at: null,
    subject: 'Follow-up inquiry',
    external_thread_id: null,
    channel_metadata: {},
    last_message_at: '2026-12-27T13:50:00Z',
    created_at: '2026-12-27T13:40:00Z',
    updated_at: '2026-12-27T13:50:00Z',
    inbox: WHATSAPP_INBOX,
    contact: CONTACT_SECONDARY,
    assigned_agent: HUMAN_AGENT,
};

const INBOUND_WITH_ATTACHMENT: Message = {
    uuid: '01950000-0000-7000-8000-000000000501',
    direction: 'inbound',
    sender_type: 'contact',
    sender_agent: null,
    body: 'Hello, I need help.',
    delivery_status: 'sent',
    external_message_id: null,
    channel_metadata: {},
    attempts: 0,
    last_error: null,
    attachments: [
        {
            uuid: '01950000-0000-7000-8000-000000000601',
            original_filename: 'receipt.png',
            mime_type: 'image/png',
            size_bytes: 256,
            external_media_id: null,
            status: 'ready',
            created_at: '2026-12-27T14:01:00Z',
            updated_at: '2026-12-27T14:01:00Z',
        },
    ],
    created_at: '2026-12-27T14:01:00Z',
    updated_at: '2026-12-27T14:01:00Z',
};

const OUTBOUND_AI_MESSAGE: Message = {
    uuid: '01950000-0000-7000-8000-000000000502',
    direction: 'outbound',
    sender_type: 'agent',
    sender_agent: AI_AGENT_SOFIA,
    body: 'Hi! I am Sofía.',
    delivery_status: 'sent',
    external_message_id: null,
    channel_metadata: {},
    attempts: 1,
    last_error: null,
    attachments: [],
    created_at: '2026-12-27T14:02:00Z',
    updated_at: '2026-12-27T14:02:00Z',
};

const SYSTEM_HANDOFF_MESSAGE: Message = {
    uuid: '01950000-0000-7000-8000-000000000503',
    direction: 'internal_note',
    sender_type: 'system',
    sender_agent: null,
    body: 'AI paused and handed off to a human agent.',
    delivery_status: 'sent',
    external_message_id: null,
    channel_metadata: {},
    attempts: 0,
    last_error: null,
    attachments: [],
    created_at: '2026-12-27T14:03:00Z',
    updated_at: '2026-12-27T14:03:00Z',
};

const OUTBOUND_DELETED_SENDER_FALLBACK: Message = {
    uuid: '01950000-0000-7000-8000-000000000504',
    direction: 'outbound',
    sender_type: 'agent',
    sender_agent: null,
    body: 'Earlier response from removed agent.',
    delivery_status: 'sent',
    external_message_id: null,
    channel_metadata: {},
    attempts: 1,
    last_error: null,
    attachments: [],
    created_at: '2026-12-27T14:04:00Z',
    updated_at: '2026-12-27T14:04:00Z',
};

const DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM: ConversationDetail = {
    ...CONVERSATION_UNASSIGNED_AFTER_DELETION,
    messages: [INBOUND_WITH_ATTACHMENT, OUTBOUND_AI_MESSAGE, SYSTEM_HANDOFF_MESSAGE, OUTBOUND_DELETED_SENDER_FALLBACK],
};

const DETAIL_ASSIGNED_HUMAN: ConversationDetail = {
    ...CONVERSATION_ASSIGNED_HUMAN,
    messages: [INBOUND_WITH_ATTACHMENT],
};

function paginate(data: Conversation[]): PaginatedData<Conversation> {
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

type IndexProps = ConversationsPageProps & {
    inboxes: ConversationInbox[];
    agents: Agent[];
    contacts: Contact[];
    can_simulate_inbound: boolean;
};

type AIControlState = 'human' | 'ai_paused' | 'ai_active';

interface ConversationTabCounts {
    open: number;
    unassigned: number;
    mine: number;
    closed: number;
}

interface AITurnTrace {
    uuid: string;
    trigger_message_uuid: string | null;
    response_message_uuid: string | null;
    agent_name: string | null;
    outcome: string;
    jev_verdict: string | null;
    reason: string | null;
    retrieval_mode: string | null;
    retrieved_chunks: AITurnTraceChunk[];
    retry_count: number;
    total_tokens: number | null;
    total_latency_ms: number | null;
    created_at: string;
}

type AdditiveConversation = Conversation & {
    unread_count: number;
    ai_paused: boolean;
    ai_pause_reason: string | null;
    ai_control_state: AIControlState;
};

type AdditiveConversationDetail = ConversationDetail & {
    unread_count: number;
    ai_paused: boolean;
    ai_pause_reason: string | null;
    ai_control_state: AIControlState;
};

type AdditiveIndexProps = IndexProps & {
    conversations: PaginatedData<AdditiveConversation>;
    selected_conversation: AdditiveConversationDetail | null;
    tab_counts: ConversationTabCounts;
    filtered_total: number;
    ai_turn_traces?: AITurnTrace[];
};

const CONTACT_AI_ACTIVE: Contact = {
    uuid: '01950000-0000-7000-8000-000000000303',
    name: 'AI Active Contact',
    email: 'ai-active@example.test',
    phone: null,
    external_id: null,
};

const ADDITIVE_CONVERSATION_AI_PAUSED: AdditiveConversation = {
    ...CONVERSATION_UNASSIGNED_AFTER_DELETION,
    unread_count: 3,
    ai_paused: true,
    ai_pause_reason: 'handoff_human',
    ai_control_state: 'ai_paused',
};

const ADDITIVE_CONVERSATION_HUMAN: AdditiveConversation = {
    ...CONVERSATION_ASSIGNED_HUMAN,
    unread_count: 0,
    ai_paused: true,
    ai_pause_reason: 'human_takeover',
    ai_control_state: 'human',
};

const ADDITIVE_CONVERSATION_AI_ACTIVE: AdditiveConversation = {
    uuid: '01950000-0000-7000-8000-000000000403',
    status: 'open',
    interaction_type: 'livechat',
    messaging_window_expires_at: null,
    subject: 'Automated billing question',
    external_thread_id: null,
    channel_metadata: {},
    last_message_at: '2026-12-27T14:06:00Z',
    created_at: '2026-12-27T14:04:00Z',
    updated_at: '2026-12-27T14:06:00Z',
    inbox: {
        uuid: '01950000-0000-7000-8000-000000000102',
        name: 'Support Live Chat',
        channel: 'livechat',
        category: 'support',
        is_active: true,
        deleted_at: null,
    },
    contact: CONTACT_AI_ACTIVE,
    assigned_agent: AI_AGENT_SOFIA,
    unread_count: 1,
    ai_paused: false,
    ai_pause_reason: null,
    ai_control_state: 'ai_active',
};

const SANITIZED_AI_TURN_TRACES: AITurnTrace[] = [
    {
        uuid: '01950000-0000-7000-8000-000000000701',
        trigger_message_uuid: INBOUND_WITH_ATTACHMENT.uuid,
        response_message_uuid: OUTBOUND_AI_MESSAGE.uuid,
        agent_name: 'Sofía',
        outcome: 'handoff_human',
        jev_verdict: 'handoff_human',
        reason: 'Customer requested human review; path [REDACTED].',
        retrieval_mode: 'hybrid',
        retrieved_chunks: [
            {
                item_uuid: '01950000-0000-7000-8000-000000000801',
                collection_uuid: '01950000-0000-7000-8000-000000000802',
                chunk_index: 0,
                source: 'Refund Policy',
                score: 0.91,
                item_title: 'Refund Policy',
            },
        ],
        retry_count: 0,
        total_tokens: 420,
        total_latency_ms: 860,
        created_at: '2026-12-27T14:02:00Z',
    },
    {
        uuid: '01950000-0000-7000-8000-000000000702',
        trigger_message_uuid: null,
        response_message_uuid: null,
        agent_name: null,
        outcome: 'skipped_ai_paused',
        jev_verdict: null,
        reason: null,
        retrieval_mode: null,
        retrieved_chunks: [],
        retry_count: 1,
        total_tokens: null,
        total_latency_ms: null,
        created_at: '2026-12-27T14:03:00Z',
    },
];

function paginateAdditive(data: AdditiveConversation[]): PaginatedData<AdditiveConversation> {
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

function makeAdditiveProps(
    selected: AdditiveConversationDetail | null,
    aiTurnTraces?: AITurnTrace[],
): AdditiveIndexProps {
    const items = [ADDITIVE_CONVERSATION_AI_PAUSED, ADDITIVE_CONVERSATION_HUMAN, ADDITIVE_CONVERSATION_AI_ACTIVE];
    const props: AdditiveIndexProps = {
        name: 'Conversations',
        auth: { user: { name: 'Hardening Agent', email: 'hardening@example.test' } },
        active_tenant: TENANT,
        tenants: [TENANT],
        locale: 'en',
        membership: { role: 'admin', availability: 'online', last_active_at: null },
        status: null,
        conversations: paginateAdditive(items),
        selected_conversation: selected,
        filters: { category: '', status: '', assigned_agent_uuid: '' },
        tab_counts: {
            open: 3,
            unassigned: 1,
            mine: 1,
            closed: 0,
        },
        filtered_total: items.length,
        inboxes: [WHATSAPP_INBOX, ADDITIVE_CONVERSATION_AI_ACTIVE.inbox],
        agents: [AI_AGENT_SOFIA, HUMAN_AGENT],
        contacts: [CONTACT_PRIMARY, CONTACT_SECONDARY, CONTACT_AI_ACTIVE],
        can_simulate_inbound: false,
    };

    if (aiTurnTraces !== undefined) {
        props.ai_turn_traces = aiTurnTraces;
    }

    return props;
}

function makeProps(selected: ConversationDetail | null): IndexProps {
    return {
        name: 'Conversations',
        auth: { user: { name: 'Hardening Agent', email: 'hardening@example.test' } },
        active_tenant: TENANT,
        tenants: [TENANT],
        locale: 'en',
        membership: { role: 'admin', availability: 'online', last_active_at: null },
        status: null,
        conversations: paginate([CONVERSATION_UNASSIGNED_AFTER_DELETION, CONVERSATION_ASSIGNED_HUMAN]),
        selected_conversation: selected,
        filters: { category: '', status: '', assigned_agent_uuid: '' },
        inboxes: [WHATSAPP_INBOX],
        agents: [AI_AGENT_SOFIA, HUMAN_AGENT],
        contacts: [CONTACT_PRIMARY, CONTACT_SECONDARY],
        can_simulate_inbound: false,
    };
}

let consoleErrorSpy: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
    vi.clearAllMocks();
    vi.useFakeTimers();
    vi.stubGlobal(
        'fetch',
        vi.fn(async () => ({
            ok: true,
            status: 200,
            redirected: false,
            headers: { get: () => 'application/json' },
            json: async () => ({}),
        })),
    );
    consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
});

afterEach(() => {
    vi.clearAllTimers();
    vi.useRealTimers();
    cleanup();
    vi.unstubAllGlobals();
    expect(consoleErrorSpy).not.toHaveBeenCalled();
    consoleErrorSpy.mockRestore();
});

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('Conversations/Index hardening regression (UIT002)', () => {
    it('renders unassigned conversation after agent deletion alongside AI and system messages without console.error', () => {
        render(<ConversationsIndex {...makeProps(DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM)} />);

        // Both list card and selected detail header show Unassigned / contact cleanly.
        expect(screen.getAllByText('Hardening Contact').length).toBeGreaterThanOrEqual(2);
        expect(screen.getByText('Hello, I need help.')).toBeTruthy();
        expect(screen.getByText('receipt.png')).toBeTruthy();

        // Outbound AI message renders cleanly.
        expect(screen.getByText('Hi! I am Sofía.')).toBeTruthy();

        // System handoff message renders cleanly without sender_agent.
        expect(screen.getByText('AI paused and handed off to a human agent.')).toBeTruthy();

        // Outbound message with null sender_agent renders cleanly.
        expect(screen.getByText('Earlier response from removed agent.')).toBeTruthy();

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });

    it('supports existing conversation flows (status transition, filters, composer, and switching) cleanly', () => {
        const { rerender } = render(<ConversationsIndex {...makeProps(DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM)} />);

        // Status transition control flow via modular ChatHeader Resolve action.
        fireEvent.click(screen.getByRole('button', { name: 'Resolve' }));
        expect(mockRouterPost).toHaveBeenCalledWith(
            `/conversations/${CONVERSATION_UNASSIGNED_AFTER_DELETION.uuid}/status`,
            { status: 'resolved' },
            expect.objectContaining({ preserveState: true, preserveScroll: true }),
        );

        // Filter form submission flow (open initially closed filters panel first).
        fireEvent.click(screen.getByRole('button', { name: /^(Open filters|Filters, \d+ active)$/ }));
        const statusSection = screen.getByRole('region', { name: 'Status' });
        fireEvent.click(within(statusSection).getByRole('button', { name: 'Open' }));
        fireEvent.click(screen.getByRole('button', { name: 'Apply filters' }));
        expect(mockRouterGet).toHaveBeenCalledWith(
            `/conversations/${CONVERSATION_UNASSIGNED_AFTER_DELETION.uuid}`,
            { status: 'open' },
            expect.objectContaining({ preserveState: true, preserveScroll: true, replace: true }),
        );

        // Retired manual create control is absent in modular viewer.
        expect(screen.queryByRole('button', { name: 'New conversation' })).toBeNull();

        // Message composer typing on unassigned conversation (WhatsApp window null -> internal_note mode).
        const composer = screen.getByRole('region', { name: 'Message composer' });
        expect(composer.getAttribute('data-composer-mode')).toBe('internal_note');
        fireEvent.change(within(composer).getByRole('textbox'), {
            target: { value: 'Human follow-up note' },
        });
        expect((within(composer).getByRole('textbox') as HTMLTextAreaElement).value).toBe('Human follow-up note');
        expect(within(composer).getByRole('button', { name: 'Internal Note' }).getAttribute('aria-pressed')).toBe(
            'true',
        );

        // Switching to another conversation updates detail header and remounts composer cleanly.
        rerender(<ConversationsIndex {...makeProps(DETAIL_ASSIGNED_HUMAN)} />);
        expect(screen.getByText('Follow-up inquiry')).toBeTruthy();
        expect(
            (
                within(screen.getByRole('region', { name: 'Message composer' })).getByRole(
                    'textbox',
                ) as HTMLTextAreaElement
            ).value,
        ).toBe('');

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });
});

describe('Conversations/Index additive Sprint 2B-2A props compatibility (UIT001)', () => {
    it('renders index props with unread_count, ai_paused, ai_pause_reason, ai_control_state, tab_counts, and filtered_total while omitting ai_turn_traces', () => {
        const indexProps = makeAdditiveProps(null);
        expect('ai_turn_traces' in indexProps).toBe(false);
        expect(indexProps.filtered_total).toBe(indexProps.conversations.total);
        expect(indexProps.tab_counts).toEqual({ open: 3, unassigned: 1, mine: 1, closed: 0 });

        render(<ConversationsIndex {...indexProps} />);

        // All three AI control state variants in the list render cleanly without an open detail pane.
        expect(screen.getByText('Hardening Contact')).toBeTruthy();
        expect(screen.getByText('Second Contact')).toBeTruthy();
        expect(screen.getByText('AI Active Contact')).toBeTruthy();
        expect(screen.getByText('Automated billing question')).toBeTruthy();
        expect(screen.queryByRole('region', { name: 'Message composer' })).toBeNull();

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });

    it('renders detail props with additive conversation fields and detail-only sanitized ai_turn_traces cleanly', () => {
        const detailProps = makeAdditiveProps(
            {
                ...DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM,
                unread_count: 3,
                ai_paused: true,
                ai_pause_reason: 'handoff_human',
                ai_control_state: 'ai_paused',
            },
            SANITIZED_AI_TURN_TRACES,
        );

        const { rerender } = render(<ConversationsIndex {...detailProps} />);

        expect(screen.getByText('Hello, I need help.')).toBeTruthy();
        expect(screen.getByText('Hi! I am Sofía.')).toBeTruthy();
        expect(screen.getByText('AI paused and handed off to a human agent.')).toBeTruthy();

        // Status transition works cleanly with additive props + ai_turn_traces present.
        fireEvent.click(screen.getByRole('button', { name: 'Resolve' }));
        expect(mockRouterPost).toHaveBeenCalledWith(
            `/conversations/${CONVERSATION_UNASSIGNED_AFTER_DELETION.uuid}/status`,
            { status: 'resolved' },
            expect.objectContaining({ preserveState: true, preserveScroll: true }),
        );

        // Switching to a detail conversation with empty [] ai_turn_traces and human control state stays clean.
        rerender(
            <ConversationsIndex
                {...makeAdditiveProps(
                    {
                        ...DETAIL_ASSIGNED_HUMAN,
                        unread_count: 0,
                        ai_paused: true,
                        ai_pause_reason: 'human_takeover',
                        ai_control_state: 'human',
                    },
                    [],
                )}
            />,
        );
        expect(screen.getByText('Follow-up inquiry')).toBeTruthy();

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });

    it('switches cleanly between legacy props and additive props on the same mounted page instance', () => {
        const legacyProps = makeProps(DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM);
        const { rerender } = render(<ConversationsIndex {...legacyProps} />);

        expect(screen.getByText('Earlier response from removed agent.')).toBeTruthy();

        const additiveProps = makeAdditiveProps(
            {
                ...DETAIL_ASSIGNED_HUMAN,
                unread_count: 2,
                ai_paused: false,
                ai_pause_reason: null,
                ai_control_state: 'ai_active',
            },
            SANITIZED_AI_TURN_TRACES,
        );
        rerender(<ConversationsIndex {...additiveProps} />);

        expect(screen.getByText('Follow-up inquiry')).toBeTruthy();

        // Switching back to legacy index props (no tab_counts, no filtered_total, no ai_turn_traces) remains safe.
        rerender(<ConversationsIndex {...makeProps(null)} />);
        expect(screen.queryByRole('region', { name: 'Message composer' })).toBeNull();

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });

    it('counts active advanced filters excluding tab, q, inbox_uuids and ignoring whitespace-only values (UNIT008 + INT004)', () => {
        const props = makeProps(DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM);
        const { rerender } = render(
            <ConversationsIndex
                {...props}
                filters={{
                    category: '   ',
                    status: '',
                    assigned_agent_uuid: '  ',
                    tab: 'mine',
                    q: 'refund',
                    inbox_uuids: [WHATSAPP_INBOX.uuid],
                }}
            />,
        );

        const filterButton = screen.getByRole('button', { name: 'Open filters' });
        expect(filterButton.getAttribute('aria-label')).toBe('Open filters');
        expect(filterButton.textContent?.trim()).toBe('Filters');

        rerender(
            <ConversationsIndex
                {...props}
                filters={{
                    category: 'billing',
                    status: 'open',
                    assigned_agent_uuid: 'agent-123',
                    tab: 'mine',
                    q: 'refund',
                    inbox_uuids: [WHATSAPP_INBOX.uuid],
                }}
            />,
        );

        const activeFilterButton = screen.getByRole('button', { name: 'Filters, 3 active' });
        expect(activeFilterButton.textContent?.trim()).toBe('Filters3');
        fireEvent.click(activeFilterButton);
        expect(screen.getByLabelText('Status')).toBeTruthy();
        expect(screen.getByRole('button', { name: 'Apply filters' })).toBeTruthy();
        expect(screen.queryByRole('button', { name: 'New conversation' })).toBeNull();
        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });
});

describe('Conversations/Index read acknowledgement deduplication (UNIT006)', () => {
    it('deduplicates read ack across rerenders, ignores late error callbacks after thread switch, and re-posts on new unread after zero', () => {
        const unreadA = makeAdditiveProps({
            ...DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM,
            ai_paused: Boolean(DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM.ai_paused),
            ai_pause_reason: DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM.ai_pause_reason ?? null,
            ai_control_state: DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM.ai_control_state ?? 'ai_active',
            unread_count: 2,
        });

        const { rerender } = render(<ConversationsIndex {...unreadA} />);

        const readCalls = () =>
            mockRouterPost.mock.calls.filter(([url]) => typeof url === 'string' && url.endsWith('/read'));

        expect(readCalls()).toHaveLength(1);
        expect(readCalls()[0][0]).toBe(`/conversations/${CONVERSATION_UNASSIGNED_AFTER_DELETION.uuid}/read`);

        // Rerendering with the same unread count does not fire a duplicate POST.
        rerender(<ConversationsIndex {...makeAdditiveProps({ ...unreadA.selected_conversation!, unread_count: 2 })} />);
        expect(readCalls()).toHaveLength(1);

        // Capture callbacks from the first call to simulate a late error after switching threads.
        const firstOptions = readCalls()[0][2] as {
            onError?: (errors: Record<string, unknown>) => void;
            onFinish?: () => void;
        };

        // Switch to conversation B (unread 0 -> no read ack).
        rerender(
            <ConversationsIndex
                {...makeAdditiveProps({
                    ...DETAIL_ASSIGNED_HUMAN,
                    ai_paused: Boolean(DETAIL_ASSIGNED_HUMAN.ai_paused),
                    ai_pause_reason: DETAIL_ASSIGNED_HUMAN.ai_pause_reason ?? null,
                    ai_control_state: DETAIL_ASSIGNED_HUMAN.ai_control_state ?? 'human',
                    unread_count: 0,
                })}
            />,
        );
        expect(readCalls()).toHaveLength(1);

        // Late error callback from conversation A is ignored on conversation B.
        act(() => {
            firstOptions?.onError?.({ conversation: 'Stale read error from A' });
            firstOptions?.onFinish?.();
        });
        expect(screen.queryByText('Stale read error from A')).toBeNull();

        // New unread on conversation B triggers a fresh read ack.
        rerender(
            <ConversationsIndex
                {...makeAdditiveProps({
                    ...DETAIL_ASSIGNED_HUMAN,
                    ai_paused: Boolean(DETAIL_ASSIGNED_HUMAN.ai_paused),
                    ai_pause_reason: DETAIL_ASSIGNED_HUMAN.ai_pause_reason ?? null,
                    ai_control_state: DETAIL_ASSIGNED_HUMAN.ai_control_state ?? 'human',
                    unread_count: 1,
                })}
            />,
        );
        expect(readCalls()).toHaveLength(2);
        expect(readCalls()[1][0]).toBe(`/conversations/${CONVERSATION_ASSIGNED_HUMAN.uuid}/read`);
    });
});
