/**
 * INT003 — Conversations/Index extraction regression integration tests.
 *
 * Exercises page-to-hook-to-Inertia contracts with existing fixtures:
 *   - filter application and clearing retain exact router.get arguments
 *   - selection and pagination remain Links
 *   - status POST and simulator fetch retain existing behavior
 *   - an optimistic composer message followed by its Reverb echo appears once
 */
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor, within } from '@testing-library/react';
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

const {
    mockRouterGet,
    mockRouterPost,
    mockRouterReload,
    mockRouterVisit,
    getCapturedConversationHandlers,
    resetCapturedHandlers,
} = vi.hoisted(() => {
    let conversationHandlers: Record<string, ((event: unknown) => void) | undefined> = {};
    return {
        mockRouterGet: vi.fn(),
        mockRouterPost: vi.fn(),
        mockRouterReload: vi.fn(),
        mockRouterVisit: vi.fn(),
        getCapturedConversationHandlers: () => conversationHandlers,
        setCapturedConversationHandlers: (handlers: Record<string, (event: unknown) => void>) => {
            conversationHandlers = handlers;
        },
        resetCapturedHandlers: () => {
            conversationHandlers = {};
        },
    };
});

const realtimeState = vi.hoisted(() => {
    let convHandlers: Record<string, ((event: unknown) => void) | undefined> = {};
    return {
        setConvHandlers: (h: Record<string, (event: unknown) => void>) => {
            convHandlers = h;
        },
        getConvHandlers: () => convHandlers,
        reset: () => {
            convHandlers = {};
        },
    };
});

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
    getRealtimeSocketId: () => 'socket-123',
    isBrowser: () => true,
    onRealtimeConnectionChange: () => () => {},
    readCsrfHeaders: () => ({ 'X-CSRF-TOKEN': 'csrf-test' }),
    subscribeConversation: (
        _tenantUuid: string,
        _convUuid: string,
        handlers: Record<string, (event: unknown) => void>,
    ) => {
        realtimeState.setConvHandlers(handlers);
        return () => {};
    },
    subscribeTenantInboxes: () => () => {},
}));

vi.mock('@/lib/presence', () => ({
    startPresenceHeartbeat: () => () => {},
}));

import { useConversationFilters } from '@/hooks/useConversationFilters';
import { useConversationsRealtime } from '@/hooks/useConversationsRealtime';
import ConversationsIndex from '@/pages/Conversations/Index';

const TENANT: TenantSummary = {
    uuid: '01950000-0000-7000-8000-000000000001',
    name: 'Extraction Tenant',
    slug: 'extraction-tenant',
    brand_primary: '#0f172a',
    brand_accent: '#38bdf8',
    logo_url: null,
};

const INBOX: ConversationInbox = {
    uuid: '01950000-0000-7000-8000-000000000101',
    name: 'Support Email',
    channel: 'email',
    category: 'support',
    is_active: true,
    deleted_at: null,
};

const AGENT: Agent = {
    uuid: '01950000-0000-7000-8000-000000000201',
    kind: 'human',
    display_name: 'Support Agent',
    is_active: true,
};

const CONTACT_1: Contact = {
    uuid: '01950000-0000-7000-8000-000000000301',
    name: 'Alice Customer',
    email: 'alice@example.test',
    phone: null,
    external_id: null,
};

const CONTACT_2: Contact = {
    uuid: '01950000-0000-7000-8000-000000000302',
    name: 'Bob Customer',
    email: 'bob@example.test',
    phone: null,
    external_id: null,
};

const CONVERSATION_1: Conversation = {
    uuid: '01950000-0000-7000-8000-000000000401',
    status: 'open',
    interaction_type: 'direct_message',
    messaging_window_expires_at: null,
    subject: 'First inquiry',
    external_thread_id: null,
    channel_metadata: {},
    last_message_at: '2026-12-31T10:00:00Z',
    created_at: '2026-12-31T09:00:00Z',
    updated_at: '2026-12-31T10:00:00Z',
    inbox: INBOX,
    contact: CONTACT_1,
    assigned_agent: AGENT,
};

const CONVERSATION_2: Conversation = {
    uuid: '01950000-0000-7000-8000-000000000402',
    status: 'open',
    interaction_type: 'direct_message',
    messaging_window_expires_at: null,
    subject: 'Second inquiry',
    external_thread_id: null,
    channel_metadata: {},
    last_message_at: '2026-12-31T09:30:00Z',
    created_at: '2026-12-31T08:30:00Z',
    updated_at: '2026-12-31T09:30:00Z',
    inbox: INBOX,
    contact: CONTACT_2,
    assigned_agent: null,
};

const INITIAL_MESSAGE: Message = {
    uuid: '01950000-0000-7000-8000-000000000501',
    direction: 'inbound',
    sender_type: 'contact',
    sender_agent: null,
    body: 'Initial customer message',
    delivery_status: 'sent',
    external_message_id: null,
    channel_metadata: {},
    attempts: 0,
    last_error: null,
    attachments: [],
    created_at: '2026-12-31T09:01:00Z',
    updated_at: '2026-12-31T09:01:00Z',
};

const DETAIL_1: ConversationDetail = {
    ...CONVERSATION_1,
    messages: [INITIAL_MESSAGE],
};

function makePaginated(data: Conversation[]): PaginatedData<Conversation> {
    return {
        current_page: 1,
        data,
        first_page_url: '/conversations?page=1',
        from: 1,
        last_page: 2,
        last_page_url: '/conversations?page=2',
        links: [
            { url: null, label: '&laquo; Previous', active: false, page: null },
            { url: '/conversations?page=1', label: '1', active: true, page: 1 },
            { url: '/conversations?page=2', label: '2', active: false, page: 2 },
            { url: '/conversations?page=2', label: 'Next &raquo;', active: false, page: 2 },
        ],
        next_page_url: '/conversations?page=2',
        path: '/conversations',
        per_page: 25,
        prev_page_url: null,
        to: data.length,
        total: 30,
    };
}

type IndexProps = ConversationsPageProps & {
    can_simulate_inbound?: boolean;
};

function makeProps(overrides: Partial<IndexProps> = {}): IndexProps {
    return {
        name: 'Conversations',
        auth: { user: { name: 'Support Agent', email: 'agent@example.test' } },
        active_tenant: TENANT,
        tenants: [TENANT],
        locale: 'en',
        membership: { role: 'admin', availability: 'online', last_active_at: null },
        status: null,
        conversations: makePaginated([CONVERSATION_1, CONVERSATION_2]),
        selected_conversation: DETAIL_1,
        filters: { category: '', status: '', assigned_agent_uuid: '' },
        inboxes: [INBOX],
        agents: [AGENT],
        contacts: [CONTACT_1, CONTACT_2],
        can_simulate_inbound: true,
        ...overrides,
    };
}

describe('Conversations/Index extraction regression (INT003)', () => {
    beforeEach(() => {
        vi.clearAllMocks();
        realtimeState.reset();
        resetCapturedHandlers();
        void getCapturedConversationHandlers;
    });

    afterEach(() => {
        cleanup();
        vi.unstubAllGlobals();
    });

    it('retains exact router.get arguments for filter application and clearing', () => {
        render(
            <ConversationsIndex
                {...makeProps({
                    filters: { category: 'support', status: 'open', assigned_agent_uuid: '' },
                })}
            />,
        );

        fireEvent.click(screen.getByRole('button', { name: /^(Open filters|Filters, \d+ active)$/ }));
        const statusSection = screen.getByRole('region', { name: 'Status' });
        fireEvent.click(within(statusSection).getByRole('button', { name: 'Resolved' }));
        fireEvent.click(screen.getByRole('button', { name: 'Apply filters' }));

        expect(mockRouterGet).toHaveBeenNthCalledWith(
            1,
            `/conversations/${CONVERSATION_1.uuid}`,
            { category: 'support', status: 'resolved' },
            { preserveState: true, preserveScroll: true, replace: true },
        );

        fireEvent.click(screen.getAllByRole('button', { name: 'Clear filters' })[0]);
        expect(mockRouterGet).toHaveBeenNthCalledWith(
            2,
            `/conversations/${CONVERSATION_1.uuid}`,
            {},
            { preserveState: true, preserveScroll: true, replace: true },
        );
    });

    it('keeps conversation selection and pagination rendered as Links', () => {
        render(<ConversationsIndex {...makeProps()} />);

        const secondLink = screen.getByRole('link', { name: /Bob Customer/i });
        expect(secondLink.tagName).toBe('A');
        expect(secondLink.getAttribute('href')).toContain(`/conversations/${CONVERSATION_2.uuid}`);

        const nextLink = screen.getByRole('link', { name: /Next/i });
        expect(nextLink.tagName).toBe('A');
        expect(nextLink.getAttribute('href')).toContain('page=2');
    });

    it('retains status POST contract and deduplicates optimistic composer message with Reverb echo', async () => {
        const createdMessage: Message = {
            uuid: '01950000-0000-7000-8000-000000000999',
            direction: 'outbound',
            sender_type: 'agent',
            sender_agent: AGENT,
            body: 'Hello from composer',
            delivery_status: 'pending',
            external_message_id: null,
            channel_metadata: {},
            attempts: 0,
            last_error: null,
            attachments: [],
            created_at: '2026-12-31T10:05:00Z',
            updated_at: '2026-12-31T10:05:00Z',
        };

        const fetchMock = vi.fn(async (url: string) => {
            if (url === `/conversations/${CONVERSATION_1.uuid}/messages`) {
                return {
                    ok: true,
                    status: 201,
                    redirected: false,
                    headers: { get: () => 'application/json' },
                    json: async () => createdMessage,
                };
            }
            return {
                ok: true,
                status: 200,
                redirected: false,
                headers: { get: () => 'application/json' },
                json: async () => ({}),
            };
        });
        vi.stubGlobal('fetch', fetchMock);

        render(<ConversationsIndex {...makeProps()} />);

        // Status transition POST
        const statusGroup = screen.getByRole('group', { name: 'Conversation status controls' });
        fireEvent.click(within(statusGroup).getByRole('button', { name: 'Resolved' }));
        expect(mockRouterPost).toHaveBeenCalledWith(
            `/conversations/${CONVERSATION_1.uuid}/status`,
            { status: 'resolved' },
            expect.objectContaining({ preserveState: true, preserveScroll: true }),
        );

        // Composer send -> optimistic merge -> Reverb echo of the same UUID appears once
        const composer = screen.getByRole('region', { name: 'Message composer' });
        fireEvent.change(within(composer).getByRole('textbox'), { target: { value: 'Hello from composer' } });
        fireEvent.click(within(composer).getByRole('button', { name: /Send/i }));

        const threadList = screen.getByRole('list', { name: 'Thread messages' });
        await waitFor(() => {
            expect(within(threadList).getAllByText('Hello from composer')).toHaveLength(1);
        });

        act(() => {
            realtimeState.getConvHandlers().onMessageSent?.({
                conversation_uuid: CONVERSATION_1.uuid,
                message_uuid: createdMessage.uuid,
                direction: 'outbound',
                sender_type: 'agent',
                agent_uuid: AGENT.uuid,
                agent_kind: 'human',
                body: 'Hello from composer',
                delivery_status: 'sent',
                external_message_id: null,
                created_at: createdMessage.created_at,
            });
        });

        expect(within(threadList).getAllByText('Hello from composer')).toHaveLength(1);
    });

    it('retains inbound simulator fetch behavior', async () => {
        const fetchMock = vi.fn(async () => ({
            ok: true,
            status: 201,
            redirected: false,
            headers: { get: () => 'application/json' },
            json: async () => ({}),
        }));
        vi.stubGlobal('fetch', fetchMock);

        render(<ConversationsIndex {...makeProps()} />);

        fireEvent.click(screen.getByRole('button', { name: 'Open simulator' }));
        fireEvent.change(screen.getByLabelText('Customer message body'), {
            target: { value: 'Simulated inbound message' },
        });
        const simulatorCard = screen.getByLabelText('Simulate inbound message');
        fireEvent.click(within(simulatorCard).getByRole('button', { name: /Queue|Simulate/i }));
        await waitFor(() => {
            expect(fetchMock).toHaveBeenCalledWith(
                `/conversations/${CONVERSATION_1.uuid}/simulate-inbound`,
                expect.objectContaining({
                    method: 'POST',
                    headers: expect.objectContaining({
                        'X-CSRF-TOKEN': 'csrf-test',
                    }),
                }),
            );
        });
    });

    it('preserves required sections and accessible labels in the extracted shell (UIT002)', () => {
        render(<ConversationsIndex {...makeProps()} />);

        expect(screen.getByLabelText('Conversation list')).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: /Open filters|Filters/i }));
        expect(screen.getByLabelText('Category')).toBeTruthy();
        expect(screen.getByLabelText('Status')).toBeTruthy();
        expect(within(screen.getByLabelText('Conversation list')).getAllByRole('link').length).toBeGreaterThanOrEqual(
            2,
        );
        expect(screen.getByRole('navigation', { name: 'Conversation pagination' })).toBeTruthy();
        expect(screen.getByLabelText('Conversation thread')).toBeTruthy();
        expect(screen.getByRole('group', { name: 'Conversation status controls' })).toBeTruthy();
        expect(screen.getByRole('list', { name: 'Thread messages' })).toBeTruthy();
        expect(screen.getByRole('region', { name: 'Message composer' })).toBeTruthy();

        fireEvent.click(screen.getByRole('button', { name: 'Open simulator' }));
        expect(screen.getByLabelText('Simulate inbound message')).toBeTruthy();

        fireEvent.click(screen.getByRole('button', { name: 'New conversation' }));
        expect(screen.getByLabelText('Create manual test conversation')).toBeTruthy();
    });

    it('does not remount MessageComposer or emit console.error warnings on live updates (UIT003)', () => {
        const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});

        try {
            render(<ConversationsIndex {...makeProps()} />);

            const composer = screen.getByRole('region', { name: 'Message composer' });
            const textarea = within(composer).getByRole('textbox') as HTMLTextAreaElement;
            fireEvent.change(textarea, { target: { value: 'Draft in progress' } });

            act(() => {
                realtimeState.getConvHandlers().onMessageSent?.({
                    conversation_uuid: CONVERSATION_1.uuid,
                    message_uuid: '01950000-0000-7000-8000-000000000888',
                    direction: 'inbound',
                    sender_type: 'contact',
                    agent_uuid: null,
                    agent_kind: null,
                    body: 'Incoming live reply',
                    delivery_status: 'sent',
                    external_message_id: null,
                    created_at: '2026-12-31T10:10:00Z',
                });
            });

            const composerAfter = screen.getByRole('region', { name: 'Message composer' });
            const textareaAfter = within(composerAfter).getByRole('textbox') as HTMLTextAreaElement;
            expect(composerAfter).toBe(composer);
            expect(textareaAfter).toBe(textarea);
            expect(textareaAfter.value).toBe('Draft in progress');
            expect(
                within(screen.getByRole('list', { name: 'Thread messages' })).getByText('Incoming live reply'),
            ).toBeTruthy();
            expect(consoleErrorSpy).not.toHaveBeenCalled();
        } finally {
            consoleErrorSpy.mockRestore();
        }
    });

    it('exposes buildPageHref on useConversationFilters preserving active filters (UNIT003)', () => {
        const visit = vi.fn();
        const filters = {
            category: 'support',
            status: 'open' as const,
            assigned_agent_uuid: 'agent-1',
            tab: 'mine' as const,
            inbox_uuids: ['in-1'],
            q: 'refund',
        };
        const { result } = renderHook(() =>
            useConversationFilters({
                filters,
                selectedConversationUuid: CONVERSATION_1.uuid,
                visit,
            }),
        );

        expect(result.current.hasActiveFilters).toBe(true);
        expect(result.current.buildPageHref(2)).toBe(
            '/conversations?category=support&status=open&assigned_agent_uuid=agent-1&inbox_uuids=in-1&tab=mine&q=refund&page=2',
        );
        expect(visit).not.toHaveBeenCalled();
    });

    it('exposes a stable setAvailability callback that updates liveAvailability without a broadcast or duplicate subscriptions (UNIT003 + INT002)', () => {
        const conversations = [CONVERSATION_1, CONVERSATION_2];
        const filters = { category: '', status: '' as const, assigned_agent_uuid: '' };
        const agents = [AGENT];
        const { result, rerender } = renderHook(
            ({ initialAvailability }: { initialAvailability: string }) =>
                useConversationsRealtime({
                    activeTenantUuid: TENANT.uuid,
                    selectedConversationUuid: DETAIL_1.uuid,
                    conversations,
                    selectedConversation: DETAIL_1,
                    filters,
                    agents,
                    initialAvailability,
                }),
            { initialProps: { initialAvailability: 'online' } },
        );

        const firstSetter = result.current.setAvailability;
        expect(result.current.liveAvailability).toBe('online');

        act(() => {
            firstSetter('away');
        });
        expect(result.current.liveAvailability).toBe('away');

        rerender({ initialAvailability: 'online' });
        expect(result.current.setAvailability).toBe(firstSetter);
        expect(result.current.liveAvailability).toBe('away');
    });

    it('resynchronizes open sidebar draft on ribbon toggles, toolbar global reset, and server filter updates with canonical navigation and one visit per apply (INT002)', () => {
        const secondInbox: ConversationInbox = {
            uuid: '01950000-0000-7000-8000-000000000102',
            name: 'WhatsApp Sales',
            channel: 'whatsapp',
            category: 'sales',
            is_active: true,
            deleted_at: null,
        };
        const baseFilters = {
            category: 'support',
            status: 'open' as const,
            assigned_agent_uuid: '',
            inbox_uuids: [INBOX.uuid],
            channels: [] as string[],
            tab: 'open' as const,
            q: 'refund',
        };

        const { rerender } = render(
            <ConversationsIndex
                {...makeProps({
                    inboxes: [INBOX, secondInbox],
                    filters: baseFilters,
                })}
            />,
        );

        // Badge counts only advanced filters (category + status = 2), excluding inbox_uuids, tab, q.
        const filtersButton = screen.getByRole('button', { name: 'Filters, 2 active' });
        expect(filtersButton.textContent?.trim()).toBe('Filters2');

        // Open the sidebar so draft state is live.
        fireEvent.click(filtersButton);
        expect((screen.getByLabelText('Category') as HTMLInputElement).value).toBe('support');

        // Mutate draft without applying.
        fireEvent.change(screen.getByLabelText('Category'), { target: { value: 'billing-draft' } });
        expect((screen.getByLabelText('Category') as HTMLInputElement).value).toBe('billing-draft');

        // Server filter update resynchronizes the open sidebar draft.
        rerender(
            <ConversationsIndex
                {...makeProps({
                    inboxes: [INBOX, secondInbox],
                    filters: { ...baseFilters, category: 'sales' },
                })}
            />,
        );
        expect((screen.getByLabelText('Category') as HTMLInputElement).value).toBe('sales');
        expect(screen.getByRole('button', { name: 'Filters, 2 active' })).toBeTruthy();

        // Applying filters emits exactly one router.get visit with canonical params.
        mockRouterGet.mockClear();
        fireEvent.click(screen.getByRole('button', { name: 'Apply filters' }));
        expect(mockRouterGet).toHaveBeenCalledTimes(1);
        expect(mockRouterGet).toHaveBeenCalledWith(
            `/conversations/${CONVERSATION_1.uuid}`,
            expect.objectContaining({
                category: 'sales',
                status: 'open',
                inbox_uuids: INBOX.uuid,
                tab: 'open',
                q: 'refund',
            }),
            { preserveState: true, preserveScroll: true, replace: true },
        );

        // Ribbon remove chip triggers canonical navigation.
        mockRouterGet.mockClear();
        fireEvent.click(screen.getByRole('button', { name: `Remove ${INBOX.name}` }));
        expect(mockRouterGet).toHaveBeenCalledTimes(1);
        const ribbonArgs = mockRouterGet.mock.calls[0][1] as Record<string, unknown>;
        expect(ribbonArgs.inbox_uuids).toBeUndefined();

        // Toolbar global reset clears filters in one visit.
        mockRouterGet.mockClear();
        fireEvent.click(screen.getAllByRole('button', { name: 'Clear filters' })[0]);
        expect(mockRouterGet).toHaveBeenCalledTimes(1);
        expect(mockRouterGet).toHaveBeenCalledWith(
            `/conversations/${CONVERSATION_1.uuid}`,
            {},
            { preserveState: true, preserveScroll: true, replace: true },
        );
    });
});
