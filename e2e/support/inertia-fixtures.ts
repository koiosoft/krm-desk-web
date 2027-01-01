import { readFileSync } from 'node:fs';
import path from 'node:path';
import type { Page, Route } from '@playwright/test';

import type {
    Agent,
    Contact,
    Conversation,
    ConversationFilters,
    ConversationInbox,
    ConversationStatus,
    ConversationTab,
    ConversationWindowFilter,
    ConversationsPageProps,
    PaginatedData,
    PaginationLink,
    TenantSummary,
} from '@/types';

interface ViteManifestEntry {
    file: string;
    css?: string[];
    isEntry?: boolean;
}

type ViteManifest = Record<string, ViteManifestEntry>;

export interface BuiltAssets {
    script: string;
    css: string[];
}

export interface InertiaFixtureOptions {
    /** Whether to include `status_counts` in Conversations/Index props. */
    includeStatusCounts?: boolean;
    /** Optional initial URL query string override (e.g. `?status=open`). */
    initialPath?: string;
    /** Optional tenant locale. Defaults to `'en'`. */
    locale?: string;
    /** Optional directory containing `build/manifest.json`. Defaults to `public/build`. */
    buildDir?: string;
    /** Override conversation dataset. Defaults to deterministic fixture data. */
    conversations?: FixtureConversation[];
    /** Override inbox dataset. */
    inboxes?: ConversationInbox[];
    /** Override agent dataset. */
    agents?: Agent[];
}

export interface FixtureConversation extends Conversation {
    unread_count: number;
    ai_paused: boolean;
    ai_pause_reason: string | null;
    ai_control_state: 'human' | 'ai_paused' | 'ai_active';
}

export interface InertiaFixtureSession {
    consoleErrors: string[];
    pageErrors: string[];
    abortedRequests: string[];
    dispose: () => void;
}

const DEFAULT_TENANT: TenantSummary = {
    uuid: '01950000-0000-7000-8000-000000000001',
    name: 'Fixture Tenant',
    slug: 'fixture-tenant',
    brand_primary: '#0f172a',
    brand_accent: '#38bdf8',
    logo_url: null,
};

export const FIXTURE_INBOXES: ConversationInbox[] = [
    {
        uuid: '01950000-0000-7000-8000-000000000101',
        name: 'Support Email',
        channel: 'email',
        category: 'support',
        is_active: true,
        deleted_at: null,
    },
    {
        uuid: '01950000-0000-7000-8000-000000000102',
        name: 'WhatsApp Sales',
        channel: 'whatsapp',
        category: 'sales',
        is_active: true,
        deleted_at: null,
    },
    {
        uuid: '01950000-0000-7000-8000-000000000103',
        name: 'Website Live Chat',
        channel: 'livechat',
        category: 'billing',
        is_active: true,
        deleted_at: null,
    },
];

export const FIXTURE_AGENTS: Agent[] = [
    {
        uuid: '01950000-0000-7000-8000-000000000201',
        kind: 'human',
        display_name: 'Alice Agent',
        is_active: true,
    },
    {
        uuid: '01950000-0000-7000-8000-000000000202',
        kind: 'ai',
        display_name: 'Sofía AI',
        is_active: true,
    },
];

const FIXTURE_CONTACTS: Contact[] = [
    {
        uuid: '01950000-0000-7000-8000-000000000301',
        name: 'Clara Customer',
        email: 'clara@example.test',
        phone: '+5215550000001',
        external_id: null,
    },
    {
        uuid: '01950000-0000-7000-8000-000000000302',
        name: 'Diego Buyer',
        email: 'diego@example.test',
        phone: '+5215550000002',
        external_id: null,
    },
    {
        uuid: '01950000-0000-7000-8000-000000000303',
        name: 'Elena Billing',
        email: 'elena@example.test',
        phone: null,
        external_id: null,
    },
    {
        uuid: '01950000-0000-7000-8000-000000000304',
        name: 'Felix Support',
        email: 'felix@example.test',
        phone: null,
        external_id: null,
    },
];

export const FIXTURE_CONVERSATIONS: FixtureConversation[] = [
    {
        uuid: '01950000-0000-7000-8000-000000000401',
        status: 'open',
        interaction_type: 'direct_message',
        messaging_window_expires_at: null,
        subject: 'Order refund status',
        external_thread_id: null,
        channel_metadata: {},
        last_message_at: '2027-01-01T15:00:00Z',
        created_at: '2027-01-01T14:00:00Z',
        updated_at: '2027-01-01T15:00:00Z',
        inbox: FIXTURE_INBOXES[0],
        contact: FIXTURE_CONTACTS[0],
        assigned_agent: FIXTURE_AGENTS[0],
        unread_count: 2,
        ai_paused: true,
        ai_pause_reason: 'human_takeover',
        ai_control_state: 'human',
    },
    {
        uuid: '01950000-0000-7000-8000-000000000402',
        status: 'open',
        interaction_type: 'direct_message',
        messaging_window_expires_at: '2027-01-01T18:00:00Z',
        subject: 'Enterprise pricing quote',
        external_thread_id: null,
        channel_metadata: {},
        last_message_at: '2027-01-01T14:45:00Z',
        created_at: '2027-01-01T13:30:00Z',
        updated_at: '2027-01-01T14:45:00Z',
        inbox: FIXTURE_INBOXES[1],
        contact: FIXTURE_CONTACTS[1],
        assigned_agent: null,
        unread_count: 1,
        ai_paused: true,
        ai_pause_reason: 'handoff_human',
        ai_control_state: 'ai_paused',
    },
    {
        uuid: '01950000-0000-7000-8000-000000000403',
        status: 'resolved',
        interaction_type: 'livechat',
        messaging_window_expires_at: '2026-12-30T10:00:00Z',
        subject: 'Invoice copy request',
        external_thread_id: null,
        channel_metadata: {},
        last_message_at: '2027-01-01T12:00:00Z',
        created_at: '2027-01-01T11:00:00Z',
        updated_at: '2027-01-01T12:00:00Z',
        inbox: FIXTURE_INBOXES[2],
        contact: FIXTURE_CONTACTS[2],
        assigned_agent: FIXTURE_AGENTS[1],
        unread_count: 0,
        ai_paused: false,
        ai_pause_reason: null,
        ai_control_state: 'ai_active',
    },
    {
        uuid: '01950000-0000-7000-8000-000000000404',
        status: 'abandoned',
        interaction_type: 'direct_message',
        messaging_window_expires_at: null,
        subject: 'Unanswered follow-up',
        external_thread_id: null,
        channel_metadata: {},
        last_message_at: '2027-01-01T10:00:00Z',
        created_at: '2027-01-01T09:00:00Z',
        updated_at: '2027-01-01T10:00:00Z',
        inbox: FIXTURE_INBOXES[0],
        contact: FIXTURE_CONTACTS[3],
        assigned_agent: null,
        unread_count: 0,
        ai_paused: false,
        ai_pause_reason: null,
        ai_control_state: 'ai_active',
    },
];

const MIME_TYPES: Record<string, string> = {
    '.js': 'application/javascript; charset=utf-8',
    '.mjs': 'application/javascript; charset=utf-8',
    '.css': 'text/css; charset=utf-8',
    '.json': 'application/json; charset=utf-8',
    '.svg': 'image/svg+xml',
    '.png': 'image/png',
    '.woff2': 'font/woff2',
};

export function resolveBuiltAssets(buildDir = path.resolve(process.cwd(), 'public/build')): BuiltAssets {
    const manifestPath = path.join(buildDir, 'manifest.json');
    const manifest = JSON.parse(readFileSync(manifestPath, 'utf8')) as ViteManifest;
    const entry = manifest['resources/js/app.tsx'];
    if (!entry) {
        throw new Error(`Missing resources/js/app.tsx entry in ${manifestPath}`);
    }
    return {
        script: `/build/${entry.file}`,
        css: (entry.css ?? []).map((href) => `/build/${href}`),
    };
}

function escapeHtmlAttr(value: string): string {
    return value.replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

export function renderInertiaBootstrapHtml(pageObject: Record<string, unknown>, assets: BuiltAssets): string {
    const serialized = JSON.stringify(pageObject).replace(/</g, '\\u003c');
    const cssLinks = assets.css.map((href) => `<link rel="stylesheet" href="${escapeHtmlAttr(href)}" />`).join('\n');

    return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<meta name="csrf-token" content="fixture-csrf-token" />
<title>KRM Desk Fixture</title>
${cssLinks}
</head>
<body>
<script data-page="app" type="application/json">${serialized}</script>
<div id="app"></div>
<script type="module" src="${escapeHtmlAttr(assets.script)}"></script>
</body>
</html>`;
}

function parseCsvParam(params: URLSearchParams, key: string): string[] {
    const raw = params.get(key);
    if (!raw) return [];
    return raw
        .split(',')
        .map((item) => item.trim())
        .filter((item) => item.length > 0);
}

export function parseFiltersFromUrl(url: URL): ConversationFilters & { page: number } {
    const rawPage = Number(url.searchParams.get('page') ?? '1');
    const page = Number.isInteger(rawPage) && rawPage >= 1 ? rawPage : 1;

    return {
        inbox_uuids: parseCsvParam(url.searchParams, 'inbox_uuids'),
        channels: parseCsvParam(url.searchParams, 'channels'),
        tab: (url.searchParams.get('tab') ?? '') as ConversationTab | '',
        ai_state: (url.searchParams.get('ai_state') ?? '') as 'human' | 'ai_paused' | 'ai_active' | '',
        window: (url.searchParams.get('window') ?? '') as ConversationWindowFilter | '',
        category: url.searchParams.get('category') ?? '',
        q: url.searchParams.get('q') ?? '',
        status: (url.searchParams.get('status') ?? '') as ConversationStatus | '',
        assigned_agent_uuid: url.searchParams.get('assigned_agent_uuid') ?? '',
        page,
    };
}

export function filterConversationsInMemory(
    conversations: FixtureConversation[],
    filters: ConversationFilters,
): FixtureConversation[] {
    const inboxSet = new Set(filters.inbox_uuids ?? []);
    const channelSet = new Set(filters.channels ?? []);
    const q = (filters.q ?? '').trim().toLowerCase();
    const category = (filters.category ?? '').trim().toLowerCase();
    const now = Date.parse('2027-01-01T15:30:00Z');

    return conversations.filter((conv) => {
        if (inboxSet.size > 0 && !inboxSet.has(conv.inbox.uuid)) return false;
        if (channelSet.size > 0 && !channelSet.has(conv.inbox.channel)) return false;
        if (category && conv.inbox.category.toLowerCase() !== category) return false;
        if (filters.status && conv.status !== filters.status) return false;
        if (filters.assigned_agent_uuid && conv.assigned_agent?.uuid !== filters.assigned_agent_uuid) return false;
        if (filters.ai_state && conv.ai_control_state !== filters.ai_state) return false;
        if (filters.tab === 'open' && conv.status !== 'open') return false;
        if (filters.tab === 'unassigned' && conv.assigned_agent !== null) return false;
        if (filters.tab === 'closed' && conv.status !== 'resolved' && conv.status !== 'abandoned') return false;
        if (filters.tab === 'mine' && conv.assigned_agent?.uuid !== FIXTURE_AGENTS[0].uuid) return false;
        if (filters.window === 'expiring') {
            if (!conv.messaging_window_expires_at) return false;
            const expires = Date.parse(conv.messaging_window_expires_at);
            if (!(expires > now && expires - now <= 6 * 60 * 60 * 1000)) return false;
        }
        if (filters.window === 'expired') {
            if (!conv.messaging_window_expires_at) return false;
            if (!(Date.parse(conv.messaging_window_expires_at) <= now)) return false;
        }
        if (q) {
            const haystack = [conv.contact.name, conv.contact.email ?? '', conv.subject ?? '', conv.inbox.name]
                .join(' ')
                .toLowerCase();
            if (!haystack.includes(q)) return false;
        }
        return true;
    });
}

function buildPaginated(
    items: FixtureConversation[],
    baseUrl: URL,
    page: number,
    perPage = 25,
): PaginatedData<FixtureConversation> {
    const total = items.length;
    const lastPage = Math.max(1, Math.ceil(total / perPage));
    const currentPage = Math.min(Math.max(1, page), lastPage);
    const start = (currentPage - 1) * perPage;
    const data = items.slice(start, start + perPage);

    const urlForPage = (target: number) => {
        const next = new URL(baseUrl.toString());
        next.searchParams.set('page', String(target));
        return `${next.pathname}${next.search}`;
    };

    const links: PaginationLink[] = [
        {
            url: currentPage > 1 ? urlForPage(currentPage - 1) : null,
            label: '&laquo; Previous',
            page: currentPage > 1 ? currentPage - 1 : null,
            active: false,
        },
        ...Array.from({ length: lastPage }, (_, index) => {
            const p = index + 1;
            return {
                url: urlForPage(p),
                label: String(p),
                page: p,
                active: p === currentPage,
            };
        }),
        {
            url: currentPage < lastPage ? urlForPage(currentPage + 1) : null,
            label: 'Next &raquo;',
            page: currentPage < lastPage ? currentPage + 1 : null,
            active: false,
        },
    ];

    return {
        current_page: currentPage,
        data,
        first_page_url: urlForPage(1),
        from: data.length > 0 ? start + 1 : null,
        last_page: lastPage,
        last_page_url: urlForPage(lastPage),
        links,
        next_page_url: currentPage < lastPage ? urlForPage(currentPage + 1) : null,
        path: baseUrl.pathname,
        per_page: perPage,
        prev_page_url: currentPage > 1 ? urlForPage(currentPage - 1) : null,
        to: data.length > 0 ? start + data.length : null,
        total,
    };
}

export function buildConversationsPageObject(
    url: URL,
    options: InertiaFixtureOptions = {},
): { component: string; props: ConversationsPageProps & Record<string, unknown>; url: string; version: string } {
    const allConversations = options.conversations ?? FIXTURE_CONVERSATIONS;
    const inboxes = options.inboxes ?? FIXTURE_INBOXES;
    const agents = options.agents ?? FIXTURE_AGENTS;
    const { page, ...filters } = parseFiltersFromUrl(url);
    const filtered = filterConversationsInMemory(allConversations, filters);
    const paginated = buildPaginated(filtered, url, page);

    const statusCounts: Record<ConversationStatus, number> = {
        open: allConversations.filter((c) => c.status === 'open').length,
        abandoned: allConversations.filter((c) => c.status === 'abandoned').length,
        resolved: allConversations.filter((c) => c.status === 'resolved').length,
    };

    const props: ConversationsPageProps & Record<string, unknown> = {
        name: 'Conversations',
        auth: { user: { name: 'Alice Agent', email: 'alice@example.test' } },
        active_tenant: DEFAULT_TENANT,
        tenants: [DEFAULT_TENANT],
        locale: options.locale ?? 'en',
        membership: { role: 'admin', availability: 'online', last_active_at: null },
        status: null,
        conversations: paginated,
        selected_conversation: null,
        filters,
        tab_counts: {
            open: allConversations.filter((c) => c.status === 'open').length,
            unassigned: allConversations.filter((c) => c.assigned_agent === null).length,
            mine: allConversations.filter((c) => c.assigned_agent?.uuid === FIXTURE_AGENTS[0].uuid).length,
            closed: allConversations.filter((c) => c.status === 'resolved' || c.status === 'abandoned').length,
        },
        filtered_total: paginated.total,
        inboxes,
        agents,
        contacts: FIXTURE_CONTACTS,
        can_simulate_inbound: false,
        ...(options.includeStatusCounts !== false ? { status_counts: statusCounts } : {}),
    };

    return {
        component: 'Conversations/Index',
        props,
        url: `${url.pathname}${url.search}`,
        version: 'fixture-v1',
    };
}

export async function installInertiaFixtures(
    page: Page,
    options: InertiaFixtureOptions = {},
): Promise<InertiaFixtureSession> {
    const buildDir = options.buildDir ?? path.resolve(process.cwd(), 'public/build');
    const assets = resolveBuiltAssets(buildDir);
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    const abortedRequests: string[] = [];

    const onConsole = (msg: { type: () => string; text: () => string }) => {
        if (msg.type() === 'error') {
            consoleErrors.push(msg.text());
        }
    };
    const onPageError = (err: Error) => {
        pageErrors.push(err.message);
    };

    page.on('console', onConsole);
    page.on('pageerror', onPageError);

    await page.route('**/*', async (route: Route) => {
        const request = route.request();
        const url = new URL(request.url());

        if (url.protocol === 'ws:' || url.protocol === 'wss:') {
            abortedRequests.push(request.url());
            await route.abort();
            return;
        }

        if (url.pathname.startsWith('/build/')) {
            const rel = url.pathname.replace(/^\/build\//, '');
            const filePath = path.join(buildDir, rel);
            const ext = path.extname(filePath);
            try {
                const body = readFileSync(filePath);
                await route.fulfill({
                    status: 200,
                    contentType: MIME_TYPES[ext] ?? 'application/octet-stream',
                    body,
                });
            } catch {
                await route.fulfill({ status: 404, body: 'Not found' });
            }
            return;
        }

        if (url.pathname === '/api/presence/heartbeat' || url.pathname === '/api/presence/availability') {
            await route.fulfill({
                status: 200,
                contentType: 'application/json',
                body: JSON.stringify({ status: 'ok', availability: 'online' }),
            });
            return;
        }

        if (url.pathname === '/api/presence/disconnect' || url.pathname === '/broadcasting/disconnect') {
            await route.fulfill({ status: 204 });
            return;
        }

        if (url.pathname === '/locale' || url.pathname === '/api/locale') {
            await route.fulfill({
                status: 200,
                contentType: 'application/json',
                body: JSON.stringify({ locale: options.locale ?? 'en' }),
            });
            return;
        }

        if (url.pathname === '/conversations' || url.pathname.startsWith('/conversations/')) {
            const pageObject = buildConversationsPageObject(url, options);
            if (request.headers()['x-inertia']) {
                await route.fulfill({
                    status: 200,
                    headers: {
                        'Content-Type': 'application/json',
                        'X-Inertia': 'true',
                        Vary: 'X-Inertia',
                    },
                    body: JSON.stringify(pageObject),
                });
                return;
            }
            await route.fulfill({
                status: 200,
                contentType: 'text/html; charset=utf-8',
                body: renderInertiaBootstrapHtml(pageObject, assets),
            });
            return;
        }

        abortedRequests.push(request.url());
        await route.abort();
    });

    return {
        consoleErrors,
        pageErrors,
        abortedRequests,
        dispose: () => {
            page.off('console', onConsole);
            page.off('pageerror', onPageError);
        },
    };
}
