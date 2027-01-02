/**
 * INT003 — SSR & responsive breakpoint integration tests for Conversations/Index.
 *
 * Verifies:
 *   - rendering under jsdom with no window.matchMedia throws no exception
 *   - SSR renderToString produces valid markup without throwing
 *   - simulating client breakpoint changes preserves applied filter state
 *     and never duplicates active filter controls
 */
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import type { ReactNode } from 'react';
import { renderToString } from 'react-dom/server';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type {
    Agent,
    Contact,
    Conversation,
    ConversationInbox,
    ConversationsPageProps,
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
        useForm: <T extends Record<string, unknown>>(initial: T) => ({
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

const TENANT: TenantSummary = {
    uuid: '01950000-0000-7000-8000-000000000001',
    name: 'Responsive Tenant',
    slug: 'responsive-tenant',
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

const CONTACT: Contact = {
    uuid: '01950000-0000-7000-8000-000000000301',
    name: 'Alice Customer',
    email: 'alice@example.test',
    phone: null,
    external_id: null,
};

const CONVERSATION: Conversation = {
    uuid: '01950000-0000-7000-8000-000000000401',
    status: 'open',
    interaction_type: 'direct_message',
    messaging_window_expires_at: null,
    subject: 'Responsive test',
    external_thread_id: null,
    channel_metadata: {},
    last_message_at: '2026-12-31T10:00:00Z',
    created_at: '2026-12-31T09:00:00Z',
    updated_at: '2026-12-31T10:00:00Z',
    inbox: INBOX,
    contact: CONTACT,
    assigned_agent: AGENT,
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

function makeProps(): ConversationsPageProps & {
    inboxes: ConversationInbox[];
    agents: Agent[];
    contacts: Contact[];
    can_simulate_inbound: boolean;
} {
    return {
        name: 'Conversations',
        auth: { user: { name: 'Support Agent', email: 'agent@example.test' } },
        active_tenant: TENANT,
        tenants: [TENANT],
        locale: 'en',
        membership: { role: 'admin', availability: 'online', last_active_at: null },
        status: null,
        conversations: makePaginated([CONVERSATION]),
        selected_conversation: null,
        filters: { category: 'support', status: 'open', assigned_agent_uuid: '' },
        inboxes: [INBOX],
        agents: [AGENT],
        contacts: [CONTACT],
        can_simulate_inbound: false,
    };
}

function createMatchMediaController(initialMatches: boolean) {
    let matches = initialMatches;
    const listeners = new Set<(event: MediaQueryListEvent) => void>();

    const matchMedia = vi.fn((query: string): MediaQueryList => ({
        get matches() {
            return matches;
        },
        media: query,
        onchange: null,
        addListener: (cb) => {
            if (cb) listeners.add(cb);
        },
        removeListener: (cb) => {
            if (cb) listeners.delete(cb);
        },
        addEventListener: (_type: string, cb: EventListenerOrEventListenerObject) => {
            if (typeof cb === 'function') listeners.add(cb as (event: MediaQueryListEvent) => void);
        },
        removeEventListener: (_type: string, cb: EventListenerOrEventListenerObject) => {
            if (typeof cb === 'function') listeners.delete(cb as (event: MediaQueryListEvent) => void);
        },
        dispatchEvent: () => false,
    }));

    return {
        matchMedia,
        setMatches(next: boolean) {
            matches = next;
            for (const listener of listeners) {
                listener({ matches: next, media: '(min-width: 1024px)' } as MediaQueryListEvent);
            }
        },
    };
}

describe('Conversations/Index SSR & responsive breakpoints (INT003)', () => {
    const originalMatchMedia = window.matchMedia;

    beforeEach(() => {
        vi.clearAllMocks();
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
    });

    afterEach(() => {
        cleanup();
        vi.unstubAllGlobals();
        Object.defineProperty(window, 'matchMedia', {
            configurable: true,
            writable: true,
            value: originalMatchMedia,
        });
    });

    it('renders cleanly in jsdom when window.matchMedia is undefined', () => {
        Object.defineProperty(window, 'matchMedia', {
            configurable: true,
            writable: true,
            value: undefined,
        });

        expect(() => render(<ConversationsIndex {...makeProps()} />)).not.toThrow();
        expect(screen.getByRole('button', { name: 'Filters, 2 active' })).toBeTruthy();
        expect(screen.getByLabelText('Conversation list')).toBeTruthy();
    });

    it('renders valid SSR HTML with renderToString and no exceptions', () => {
        const html = renderToString(<ConversationsIndex {...makeProps()} />);
        expect(html).toContain('Alice Customer');
        expect(html).toContain('Filters, 2 active');
    });

    it('preserves applied filter state and avoids duplicate active content across breakpoint changes', () => {
        const controller = createMatchMediaController(true);
        Object.defineProperty(window, 'matchMedia', {
            configurable: true,
            writable: true,
            value: controller.matchMedia,
        });

        render(<ConversationsIndex {...makeProps()} />);

        // Open filters on desktop.
        fireEvent.click(screen.getByRole('button', { name: 'Filters, 2 active' }));
        expect(screen.getAllByRole('button', { name: 'Apply filters' })).toHaveLength(1);
        expect((screen.getByLabelText('Category') as HTMLInputElement).value).toBe('support');

        // Simulate transition from desktop -> mobile -> desktop.
        act(() => {
            controller.setMatches(false);
        });
        expect(screen.getByRole('dialog', { name: 'Filters' })).toBeTruthy();
        expect(screen.getByRole('button', { name: 'Filters, 2 active', hidden: true })).toBeTruthy();
        expect(screen.queryAllByRole('button', { name: 'Apply filters' }).length).toBeLessThanOrEqual(1);

        act(() => {
            controller.setMatches(true);
        });
        expect(screen.getByRole('button', { name: 'Filters, 2 active', hidden: true })).toBeTruthy();
        expect(screen.queryAllByRole('button', { name: 'Apply filters' }).length).toBeLessThanOrEqual(1);
    });
});
