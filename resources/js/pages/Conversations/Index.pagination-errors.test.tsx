/**
 * UIT002 — pagination gap links with null pages + client-safe message errors.
 *
 * 1. PAGINATION (TASK017). The server contract produced by
 *    `conversationPaginationProp` (handlers/conversations/index.go:533-568)
 *    re-marshals the paginator and injects `"page": null` for gap ("...")
 *    links and for disabled prev/next entries; ordinary page links keep a
 *    numeric page. The frontend type is `PaginationLink.page: number | null`
 *    (resources/js/types/conversation.ts).
 *
 *    IMPORTANT — what the page actually renders today: Index.tsx's pagination
 *    nav (the `conversations.last_page > 1` block) renders ONLY
 *    `prev_page_url` / `next_page_url` as Previous/Next controls (enabled Link
 *    when the URL is present, disabled button otherwise). It does NOT render
 *    the `links` array at all, so gap entries never surface as controls.
 *    These tests therefore assert what IS true:
 *      - the null-page link contract is shaped correctly (fixture mirrors the
 *        Go injector), and
 *      - no control in the rendered page can select an invalid page: gap
 *        labels are absent from the DOM, every rendered pagination control
 *        targets a valid numeric page, boundary prev/next are inert disabled
 *        buttons, and clicking controls never visits a null/undefined/NaN page.
 *    No production rendering is invented or modified.
 *
 * 2. CLIENT-SAFE MESSAGE ERRORS (TASK014). `sanitizeLastError`
 *    (handlers/conversations/index.go:840-847) guarantees the prop contract:
 *    `MessageProp.last_error` is either JSON null (raw nil/whitespace) or the
 *    fixed string `clientSafeDeliveryErrorMsg` = "Message delivery failed.
 *    Please try again." — never the raw upstream body, stack trace, internal
 *    IDs, or credentials. Sanitization lives at the server boundary; the UI
 *    renders the sanitized prop verbatim (failed-message `role="alert"` block
 *    and the DeliveryStatusIndicator `title`). These tests mirror that server
 *    transformation in a test-only helper, feed dangerous RAW errors through
 *    it exactly as the handler does, and assert the rendered DOM exposes only
 *    the client-safe text (or nothing) — no raw fragment in any text node or
 *    attribute.
 *
 * Fully offline: @inertiajs/react, the realtime/presence libs and global fetch
 * are mocked (same shell as UIT001); no network, no Echo/WebSocket. The mocked
 * Inertia Link intercepts clicks and routes them through the mocked
 * `router.visit`, so click assertions observe the exact target URL.
 */
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type {
    Contact,
    Conversation,
    ConversationDetail,
    ConversationInbox,
    ConversationsPageProps,
    Message,
    MessageDeliveryStatus,
    MessageDirection,
    PaginatedData,
    PaginationLink,
    TenantSummary,
} from '@/types';

vi.mock('@inertiajs/react', async () => {
    const React = await import('react');
    const router = {
        get: vi.fn(),
        post: vi.fn(),
        reload: vi.fn(),
        visit: vi.fn(),
    };
    return {
        // Mimic Inertia's Link: an anchor whose click is intercepted and
        // dispatched through router.visit (never a real browser navigation).
        Link: ({
            href,
            children,
            preserveState,
            preserveScroll,
        }: {
            href?: string;
            children?: ReactNode;
            preserveState?: boolean;
            preserveScroll?: boolean;
        }) =>
            React.createElement(
                'a',
                {
                    href,
                    onClick: (event: React.MouseEvent) => {
                        event.preventDefault();
                        if (href) {
                            router.visit(href, { preserveState, preserveScroll });
                        }
                    },
                },
                children,
            ),
        router,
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

// The layout shell (nav / tenant switcher / branding) is irrelevant here;
// render children directly.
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

import { router } from '@inertiajs/react';
import ConversationsIndex from '@/pages/Conversations/Index';

// ---------------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------------

const TENANT: TenantSummary = {
    uuid: 'tenant-uuid-1',
    name: 'Test Tenant',
    slug: 'test-tenant',
    brand_primary: '#101010',
    brand_accent: '#202020',
    logo_url: null,
};

const INBOX: ConversationInbox = {
    uuid: 'inbox-uuid-1',
    name: 'Support Live Chat',
    channel: 'livechat',
    category: 'support',
    is_active: true,
    deleted_at: null,
};

function makeContact(suffix: string, name: string): Contact {
    return {
        uuid: `contact-uuid-${suffix}`,
        name,
        email: `${suffix}@example.test`,
        phone: null,
        external_id: null,
    };
}

function makeConversation(suffix: string, contactName: string): Conversation {
    return {
        uuid: `conversation-uuid-${suffix}`,
        status: 'open',
        subject: null,
        external_thread_id: null,
        channel_metadata: {},
        last_message_at: '2026-12-25T10:00:00Z',
        created_at: '2026-12-25T09:00:00Z',
        updated_at: '2026-12-25T10:00:00Z',
        inbox: INBOX,
        contact: makeContact(suffix, contactName),
        assigned_agent: null,
    };
}

const CONVERSATION_A = makeConversation('a', 'Alice Anderson');
const CONVERSATION_B = makeConversation('b', 'Bob Brown');

function makeMessage(overrides: {
    suffix: string;
    direction?: MessageDirection;
    delivery_status?: MessageDeliveryStatus;
    last_error?: string | null;
    attempts?: number;
    body?: string;
}): Message {
    return {
        uuid: `message-uuid-${overrides.suffix}`,
        direction: overrides.direction ?? 'outbound',
        sender_type: overrides.direction === 'inbound' ? 'contact' : 'agent',
        sender_agent: null,
        body: overrides.body ?? 'Reply that failed to send',
        delivery_status: overrides.delivery_status ?? 'failed',
        external_message_id: null,
        channel_metadata: {},
        attempts: overrides.attempts ?? 3,
        last_error: overrides.last_error ?? null,
        created_at: '2026-12-25T10:00:00Z',
        updated_at: '2026-12-25T10:00:00Z',
    };
}

function makeDetail(conversation: Conversation, messages: Message[]): ConversationDetail {
    return { ...conversation, messages };
}

/**
 * Build the paginator prop exactly as the server delivers it:
 * `conversationPaginationProp` (handlers/conversations/index.go:533-568)
 * injects `page: null` for gap ("...") links and for disabled prev/next
 * entries (URL empty), while ordinary page links keep a numeric page.
 */
function serverLink(page: number | null, label: string, active = false): PaginationLink {
    return {
        url: page === null ? null : `/conversations?page=${page}`,
        label,
        page,
        active,
    };
}

function buildServerLinks(currentPage: number, lastPage: number): PaginationLink[] {
    const links: PaginationLink[] = [];
    links.push(
        currentPage > 1
            ? serverLink(currentPage - 1, '&laquo; Previous')
            : serverLink(null, '&laquo; Previous'),
    );
    const windowPages = new Set<number>([1, 2, lastPage - 1, lastPage]);
    for (let p = currentPage - 1; p <= currentPage + 1; p += 1) {
        if (p >= 1 && p <= lastPage) windowPages.add(p);
    }
    const sorted = [...windowPages].filter((p) => p >= 1 && p <= lastPage).sort((a, b) => a - b);
    let previous = 0;
    for (const p of sorted) {
        if (previous > 0 && p - previous > 1) {
            links.push(serverLink(null, '...')); // gap: null page, null URL
        }
        links.push(serverLink(p, String(p), p === currentPage));
        previous = p;
    }
    links.push(
        currentPage < lastPage
            ? serverLink(currentPage + 1, 'Next &raquo;')
            : serverLink(null, 'Next &raquo;'),
    );
    return links;
}

function buildServerPaginator(
    data: Conversation[],
    currentPage: number,
    lastPage: number,
): PaginatedData<Conversation> {
    const perPage = 25;
    const total = lastPage * perPage;
    return {
        current_page: currentPage,
        data,
        first_page_url: '/conversations?page=1',
        from: (currentPage - 1) * perPage + 1,
        last_page: lastPage,
        last_page_url: `/conversations?page=${lastPage}`,
        links: buildServerLinks(currentPage, lastPage),
        next_page_url: currentPage < lastPage ? `/conversations?page=${currentPage + 1}` : null,
        path: '/conversations',
        per_page: perPage,
        prev_page_url: currentPage > 1 ? `/conversations?page=${currentPage - 1}` : null,
        to: Math.min(currentPage * perPage, total),
        total,
    };
}

/**
 * Test-only mirror of the TASK014 server boundary:
 * `sanitizeLastError` (handlers/conversations/index.go:840-847) maps a nil or
 * whitespace-only raw error to null and ANY other raw value to the fixed
 * `clientSafeDeliveryErrorMsg` (index.go:838). The UI only ever receives the
 * sanitized prop; this helper reproduces that transformation so the tests can
 * start from dangerous RAW errors and assert what actually reaches the DOM.
 */
const CLIENT_SAFE_DELIVERY_ERROR_MSG = 'Message delivery failed. Please try again.';

function sanitizeLastError(raw: string | null): string | null {
    if (raw === null || raw.trim() === '') {
        return null;
    }
    return CLIENT_SAFE_DELIVERY_ERROR_MSG;
}

type IndexProps = ConversationsPageProps & {
    inboxes: ConversationInbox[];
    agents: [];
    contacts: Contact[];
    can_simulate_inbound: boolean;
};

function makeProps(options: {
    paginator: PaginatedData<Conversation>;
    selected: ConversationDetail | null;
}): IndexProps {
    return {
        name: 'Conversations',
        auth: { user: { name: 'Agent Smith', email: 'agent@example.test' } },
        active_tenant: TENANT,
        tenants: [TENANT],
        membership: { role: 'agent', availability: 'online', last_active_at: null },
        status: null,
        conversations: options.paginator,
        selected_conversation: options.selected,
        filters: { category: '', status: '', assigned_agent_uuid: '' },
        inboxes: [INBOX],
        agents: [],
        contacts: [CONVERSATION_A.contact, CONVERSATION_B.contact],
        can_simulate_inbound: false,
    };
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

/** Offline fetch stub: no request may hit the network. */
function stubFetch(): void {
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
}

function getPaginationNav(): HTMLElement {
    return screen.getByRole('navigation', { name: 'Conversation pagination' });
}

/** Extract the `page` query param from a pagination href, if any. */
function pageParamOf(href: string): string | null {
    return new URL(href, 'http://localhost').searchParams.get('page');
}

function expectValidPageParam(href: string, lastPage: number): void {
    const raw = pageParamOf(href);
    expect(raw).not.toBeNull();
    expect(raw).toMatch(/^\d+$/); // never "null", "undefined", "NaN", ""
    const page = Number(raw);
    expect(Number.isInteger(page)).toBe(true);
    expect(page).toBeGreaterThanOrEqual(1);
    expect(page).toBeLessThanOrEqual(lastPage);
}

/** Every URL the mocked router was asked to visit must carry a valid page. */
function expectAllVisitsTargetValidPages(lastPage: number): void {
    const visit = vi.mocked(router.visit);
    for (const call of visit.mock.calls) {
        const url = String(call[0]);
        if (url.includes('page=')) {
            expectValidPageParam(url, lastPage);
        }
    }
    // No other navigation API may have been used to select a page either.
    for (const call of vi.mocked(router.get).mock.calls) {
        expect(String(call[0])).not.toMatch(/page=(null|undefined|NaN|0|-)/);
    }
}

beforeEach(() => {
    stubFetch();
});

afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
});

// ---------------------------------------------------------------------------
// 1. Pagination gap links with null pages (TASK017)
// ---------------------------------------------------------------------------

describe('Conversations/Index pagination null-page safety (UIT002)', () => {
    it('delivers the server link contract: gaps and disabled prev/next carry page:null, real pages stay numeric', () => {
        const paginator = buildServerPaginator([CONVERSATION_A, CONVERSATION_B], 5, 12);

        const gaps = paginator.links.filter((link) => link.label === '...');
        expect(gaps.length).toBeGreaterThan(0);
        for (const gap of gaps) {
            expect(gap.page).toBeNull();
            expect(gap.url).toBeNull();
            expect(gap.active).toBe(false);
        }

        const numeric = paginator.links.filter((link) => link.label !== '...');
        for (const link of numeric) {
            if (link.url === null) {
                // Disabled prev/next boundary entries also carry null pages.
                expect(link.page).toBeNull();
            } else {
                expect(typeof link.page).toBe('number');
                expect(Number.isInteger(link.page)).toBe(true);
                expect(link.page).toBeGreaterThanOrEqual(1);
                expect(link.page).toBeLessThanOrEqual(12);
            }
        }
        expect(paginator.links.find((link) => link.active)?.page).toBe(5);
    });

    it('renders no gap-link control: null-page entries never become selectable, and every pagination control targets a valid page', () => {
        const paginator = buildServerPaginator([CONVERSATION_A, CONVERSATION_B], 5, 12);
        render(<ConversationsIndex {...makeProps({ paginator, selected: null })} />);

        const nav = getPaginationNav();
        expect(within(nav).getByText('Page 5 of 12')).toBeTruthy();

        // The page renders ONLY prev/next from prev_page_url/next_page_url;
        // the links array (including "..." gaps) is not rendered at all.
        expect(screen.queryByText('...')).toBeNull();
        const controls = within(nav).getAllByRole('link');
        expect(controls).toHaveLength(2);
        expect(within(nav).queryAllByRole('button')).toHaveLength(0);
        expect(controls[0].textContent).toBe('Previous');
        expect(controls[1].textContent).toBe('Next');

        // Every rendered pagination control targets a valid numeric page.
        for (const control of controls) {
            expectValidPageParam(control.getAttribute('href') ?? '', 12);
        }
        expect(pageParamOf(controls[0].getAttribute('href') ?? '')).toBe('4');
        expect(pageParamOf(controls[1].getAttribute('href') ?? '')).toBe('6');

        // No anchor anywhere in the page can select an invalid page.
        for (const anchor of Array.from(document.querySelectorAll('a[href]'))) {
            const href = anchor.getAttribute('href') ?? '';
            expect(href).not.toMatch(/page=(null|undefined|NaN)(&|$)/);
            expect(href).not.toMatch(/page=(&|$)/);
            if (href.includes('page=')) {
                expectValidPageParam(href, 12);
            }
        }

        // No rendered control corresponds to a null-page link entry.
        for (const link of paginator.links.filter((entry) => entry.page === null)) {
            expect(link.url).toBeNull();
            expect(within(nav).queryByText(link.label)).toBeNull();
        }
    });

    it('clicking pagination controls never selects an invalid page', () => {
        const paginator = buildServerPaginator([CONVERSATION_A, CONVERSATION_B], 5, 12);
        render(<ConversationsIndex {...makeProps({ paginator, selected: null })} />);

        const nav = getPaginationNav();
        // There is no gap control to click — null-page entries are not rendered.
        expect(screen.queryByText('...')).toBeNull();

        fireEvent.click(within(nav).getByRole('link', { name: 'Previous' }));
        fireEvent.click(within(nav).getByRole('link', { name: 'Next' }));

        const visit = vi.mocked(router.visit);
        expect(visit).toHaveBeenCalledTimes(2);
        expect(visit.mock.calls[0][0]).toBe('/conversations?page=4');
        expect(visit.mock.calls[1][0]).toBe('/conversations?page=6');
        expectAllVisitsTargetValidPages(12);
    });

    it('boundary pages render inert disabled buttons, not links to invalid pages', () => {
        // First page: Previous disabled, Next valid.
        const first = buildServerPaginator([CONVERSATION_A, CONVERSATION_B], 1, 12);
        const { unmount } = render(<ConversationsIndex {...makeProps({ paginator: first, selected: null })} />);

        let nav = getPaginationNav();
        const disabledPrevious = within(nav).getByRole('button', { name: 'Previous' }) as HTMLButtonElement;
        expect(disabledPrevious.disabled).toBe(true);
        expect(disabledPrevious.getAttribute('href')).toBeNull();
        expectValidPageParam(
            within(nav).getByRole('link', { name: 'Next' }).getAttribute('href') ?? '',
            12,
        );
        fireEvent.click(disabledPrevious);
        expect(vi.mocked(router.visit)).not.toHaveBeenCalled();
        unmount();

        // Last page: Next disabled, Previous valid.
        const last = buildServerPaginator([CONVERSATION_A, CONVERSATION_B], 12, 12);
        render(<ConversationsIndex {...makeProps({ paginator: last, selected: null })} />);

        nav = getPaginationNav();
        const disabledNext = within(nav).getByRole('button', { name: 'Next' }) as HTMLButtonElement;
        expect(disabledNext.disabled).toBe(true);
        expect(disabledNext.getAttribute('href')).toBeNull();
        expectValidPageParam(
            within(nav).getByRole('link', { name: 'Previous' }).getAttribute('href') ?? '',
            12,
        );
        fireEvent.click(disabledNext);
        expect(vi.mocked(router.visit)).not.toHaveBeenCalled();
    });

    it('single-page results render no pagination controls at all, even with null-page link entries', () => {
        const paginator = buildServerPaginator([CONVERSATION_A], 1, 1);
        // The contract still carries disabled prev/next entries with page:null.
        expect(paginator.links.some((link) => link.page === null)).toBe(true);

        render(<ConversationsIndex {...makeProps({ paginator, selected: null })} />);
        expect(screen.queryByRole('navigation', { name: 'Conversation pagination' })).toBeNull();
        expect(screen.queryByText('...')).toBeNull();
        expect(vi.mocked(router.visit)).not.toHaveBeenCalled();
    });
});

// ---------------------------------------------------------------------------
// 2. Client-safe message errors (TASK014)
// ---------------------------------------------------------------------------

/** Dangerous RAW last_error values as they exist upstream / in the database. */
const RAW_DANGEROUS_ERRORS: Array<{ name: string; raw: string; fragments: string[] }> = [
    {
        name: 'stack trace with internal source paths',
        raw:
            'panic: upstream send failed\n' +
            '\tat WhatsAppSender.send (/app/internal/channels/whatsapp.go:214)\n' +
            '\tat runtime.gopanic (/usr/local/go/src/runtime/panic.go:88)\n' +
            'internal trace-id-7731 goroutine 42',
        fragments: [
            '/app/internal/channels/whatsapp.go:214',
            'runtime.gopanic',
            'panic.go:88',
            'trace-id-7731',
        ],
    },
    {
        name: 'database credentials and internal host',
        raw:
            'dial tcp 10.20.30.40:5432: postgres://desk_admin:Sup3rS3cret-Pw@db.internal:5432/krm' +
            ' — password authentication failed for user desk_admin',
        fragments: ['Sup3rS3cret-Pw', 'desk_admin', 'db.internal', '10.20.30.40'],
    },
    {
        name: 'upstream error body with internal ids and API keys',
        raw:
            'upstream responded 500: code=RATE_LIMIT account_id=4211 trace=trc_9f8e7d ' +
            'api_key=sk-live-ABC123XYZ secret=whsec_998877',
        fragments: ['sk-live-ABC123XYZ', 'whsec_998877', 'trc_9f8e7d', 'account_id=4211'],
    },
];

function renderWithFailedMessage(lastError: string | null, direction: MessageDirection = 'outbound') {
    const message = makeMessage({
        suffix: 'failed-1',
        direction,
        delivery_status: 'failed',
        last_error: lastError,
        attempts: 3,
    });
    const detail = makeDetail(CONVERSATION_A, [message]);
    const paginator = buildServerPaginator([CONVERSATION_A, CONVERSATION_B], 1, 1);
    return render(<ConversationsIndex {...makeProps({ paginator, selected: detail })} />);
}

/** Assert no raw fragment leaks into any text node or attribute of the DOM. */
function expectNoInternalDetailsLeak(fragments: string[], raw: string): void {
    const body = document.body;
    for (const fragment of [...fragments, raw]) {
        expect(body.textContent ?? '').not.toContain(fragment);
        // innerHTML covers attribute values (title, aria-*, href, ...) too.
        expect(body.innerHTML).not.toContain(fragment);
    }
}

describe('Conversations/Index client-safe delivery errors (UIT002)', () => {
    for (const { name, raw, fragments } of RAW_DANGEROUS_ERRORS) {
        it(`shows only the fixed client-safe text when the raw last_error is a ${name}`, () => {
            // Server boundary (TASK014): the dangerous raw value never reaches
            // the client; the prop is the fixed safe message.
            const sanitized = sanitizeLastError(raw);
            expect(sanitized).toBe(CLIENT_SAFE_DELIVERY_ERROR_MSG);

            renderWithFailedMessage(sanitized);

            // The failed-message alert shows exactly the client-safe text.
            const alert = screen.getByRole('alert');
            expect(alert.textContent).toBe(CLIENT_SAFE_DELIVERY_ERROR_MSG);

            // The delivery indicator tooltip carries only the safe text too.
            const indicator = document.querySelector('[data-delivery-status="failed"]');
            expect(indicator).not.toBeNull();
            expect(indicator?.getAttribute('title')).toBe(`Failed: ${CLIENT_SAFE_DELIVERY_ERROR_MSG}`);

            // No raw fragment anywhere in the rendered DOM (text or attributes).
            expectNoInternalDetailsLeak(fragments, raw);

            // The message itself still renders normally.
            expect(screen.getByText('Reply that failed to send')).toBeTruthy();
        });
    }

    it('renders no error alert and an attempt-count tooltip when last_error is null', () => {
        renderWithFailedMessage(sanitizeLastError(null));

        expect(screen.queryByRole('alert')).toBeNull();
        const indicator = document.querySelector('[data-delivery-status="failed"]');
        expect(indicator?.getAttribute('title')).toBe('Failed (3 attempts)');
        expect(document.body.textContent ?? '').not.toContain(CLIENT_SAFE_DELIVERY_ERROR_MSG);
    });

    it('treats a whitespace-only raw error as null: no alert, no error text', () => {
        const sanitized = sanitizeLastError('   \n\t  ');
        expect(sanitized).toBeNull();

        renderWithFailedMessage(sanitized);

        expect(screen.queryByRole('alert')).toBeNull();
        const indicator = document.querySelector('[data-delivery-status="failed"]');
        expect(indicator?.getAttribute('title')).toBe('Failed (3 attempts)');
        expect(document.body.textContent ?? '').not.toContain(CLIENT_SAFE_DELIVERY_ERROR_MSG);
    });

    it('never shows a delivery error alert for inbound messages', () => {
        renderWithFailedMessage(CLIENT_SAFE_DELIVERY_ERROR_MSG, 'inbound');

        expect(screen.queryByRole('alert')).toBeNull();
        expect(document.querySelector('[data-delivery-status]')).toBeNull();
    });

    it('the UI adds nothing beyond the sanitized prop: alert text equals the prop exactly', () => {
        // Whatever the raw error was, the only error text the UI may display
        // is the prop value itself — no internal details are introduced client-side.
        for (const { raw } of RAW_DANGEROUS_ERRORS) {
            const sanitized = sanitizeLastError(raw);
            const { unmount } = renderWithFailedMessage(sanitized);
            const alert = screen.getByRole('alert');
            expect(alert.textContent).toBe(sanitized);
            expect(alert.childNodes).toHaveLength(1); // single text node, no extra markup
            unmount();
        }
    });
});
