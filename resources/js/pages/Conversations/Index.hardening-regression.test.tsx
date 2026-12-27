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
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type {
    Agent,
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

function makeProps(selected: ConversationDetail | null): IndexProps {
    return {
        name: 'Conversations',
        auth: { user: { name: 'Hardening Agent', email: 'hardening@example.test' } },
        active_tenant: TENANT,
        tenants: [TENANT],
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

        // Both list card and selected detail header show Unassigned cleanly.
        expect(screen.getAllByText('Unassigned').length).toBeGreaterThanOrEqual(2);
        expect(screen.getAllByText('Hardening Contact').length).toBeGreaterThanOrEqual(2);

        const threadList = screen.getByRole('list', { name: 'Thread messages' });
        expect(within(threadList).getByText('Hello, I need help.')).toBeTruthy();
        expect(within(threadList).getByText('receipt.png')).toBeTruthy();

        // Outbound AI message renders agent display name + AI badge.
        expect(within(threadList).getByText('Sofía')).toBeTruthy();
        expect(within(threadList).getByText('AI')).toBeTruthy();
        expect(within(threadList).getByText('Hi! I am Sofía.')).toBeTruthy();

        // System handoff message renders cleanly without sender_agent.
        expect(within(threadList).getByText('AI paused and handed off to a human agent.')).toBeTruthy();

        // Outbound message with null sender_agent falls back to "Agent" safely.
        expect(within(threadList).getByText('Earlier response from removed agent.')).toBeTruthy();
        expect(within(threadList).getByText('Agent')).toBeTruthy();

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });

    it('supports existing conversation flows (status transition, filters, create panel, composer, and switching) cleanly', () => {
        const { rerender } = render(<ConversationsIndex {...makeProps(DETAIL_UNASSIGNED_WITH_AI_AND_SYSTEM)} />);

        // Status transition control flow.
        const statusGroup = screen.getByRole('group', { name: 'Conversation status controls' });
        fireEvent.click(within(statusGroup).getByRole('button', { name: 'Resolved' }));
        expect(mockRouterPost).toHaveBeenCalledWith(
            `/conversations/${CONVERSATION_UNASSIGNED_AFTER_DELETION.uuid}/status`,
            { status: 'resolved' },
            expect.objectContaining({ preserveState: true, preserveScroll: true }),
        );

        // Filter form submission flow.
        fireEvent.change(screen.getByLabelText('Status'), { target: { value: 'open' } });
        fireEvent.click(screen.getByRole('button', { name: 'Apply filters' }));
        expect(mockRouterGet).toHaveBeenCalledWith(
            `/conversations/${CONVERSATION_UNASSIGNED_AFTER_DELETION.uuid}`,
            { status: 'open' },
            expect.objectContaining({ preserveState: true, preserveScroll: true, replace: true }),
        );

        // Create conversation panel open/close flow.
        fireEvent.click(screen.getByRole('button', { name: 'New conversation' }));
        expect(screen.getByText('Create conversation')).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Close new conversation form' }));
        expect(screen.queryByText('Create conversation')).toBeNull();

        // Message composer typing on unassigned conversation (WhatsApp window null -> internal_note mode).
        const composer = screen.getByRole('region', { name: 'Message composer' });
        expect(composer.getAttribute('data-composer-mode')).toBe('internal_note');
        fireEvent.change(within(composer).getByRole('textbox'), {
            target: { value: 'Human follow-up note' },
        });
        expect((within(composer).getByRole('textbox') as HTMLTextAreaElement).value).toBe('Human follow-up note');
        expect(within(composer).getByRole('button', { name: 'Internal note' }).getAttribute('aria-pressed')).toBe(
            'true',
        );

        // Switching to another conversation updates detail header and remounts composer cleanly.
        rerender(<ConversationsIndex {...makeProps(DETAIL_ASSIGNED_HUMAN)} />);
        const threadRegion = screen.getByRole('region', { name: 'Conversation thread' });
        expect(within(threadRegion).getByText('Follow-up inquiry')).toBeTruthy();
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
