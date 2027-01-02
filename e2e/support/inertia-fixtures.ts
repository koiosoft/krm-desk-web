import { readFileSync } from 'node:fs';
import path from 'node:path';
import type { Page, Route } from '@playwright/test';

import type {
    AITurnTrace,
    Agent,
    Contact,
    Conversation,
    ConversationDetail,
    ConversationFilters,
    ConversationInbox,
    ConversationStatus,
    ConversationTab,
    ConversationWindowFilter,
    ConversationsPageProps,
    Message,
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
    /** Override messages keyed by conversation UUID. */
    messagesByConversation?: Record<string, Message[]>;
    /** Override AI turn traces keyed by conversation UUID. */
    aiTracesByConversation?: Record<string, AITurnTrace[]>;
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

export const FIXTURE_SYSTEM_EVENT_CODES = [
    'inactivity_abandoned',
    'reopen_human_to_bot',
    'human_takeover',
    'return_to_ai',
    'agent_assigned',
    'jev_handoff',
    'media_policy_handoff',
    'ai_fallback_handoff',
] as const;

export const FIXTURE_MESSAGES_BY_CONVERSATION: Record<string, Message[]> = {
    '01950000-0000-7000-8000-000000000401': [
        {
            uuid: '01950000-0000-7000-8000-000000000501',
            direction: 'inbound',
            sender_type: 'contact',
            sender_agent: null,
            body: 'Hi, can you check the status of my refund?',
            delivery_status: 'sent',
            external_message_id: 'ext-msg-501',
            channel_metadata: {},
            attempts: 1,
            last_error: null,
            created_at: '2027-01-01T14:00:00Z',
            updated_at: '2027-01-01T14:00:00Z',
        },
        {
            uuid: '01950000-0000-7000-8000-000000000502',
            direction: 'outbound',
            sender_type: 'agent',
            sender_agent: FIXTURE_AGENTS[1],
            body: 'I am checking your refund status now.',
            delivery_status: 'sent',
            external_message_id: 'ext-msg-502',
            channel_metadata: {},
            attempts: 1,
            last_error: null,
            created_at: '2027-01-01T14:02:00Z',
            updated_at: '2027-01-01T14:02:00Z',
        },
        {
            uuid: '01950000-0000-7000-8000-000000000503',
            direction: 'outbound',
            sender_type: 'system',
            sender_agent: null,
            body: 'Human took over conversation',
            delivery_status: 'sent',
            external_message_id: null,
            channel_metadata: {},
            system_event: 'human_takeover',
            system_params: { actor: 'Alice Agent' },
            attempts: 0,
            last_error: null,
            created_at: '2027-01-01T14:05:00Z',
            updated_at: '2027-01-01T14:05:00Z',
        },
        {
            uuid: '01950000-0000-7000-8000-000000000504',
            direction: 'outbound',
            sender_type: 'system',
            sender_agent: null,
            body: 'Assigned to Alice Agent',
            delivery_status: 'sent',
            external_message_id: null,
            channel_metadata: {},
            system_event: 'agent_assigned',
            system_params: { agent_name: 'Alice Agent' },
            attempts: 0,
            last_error: null,
            created_at: '2027-01-01T14:06:00Z',
            updated_at: '2027-01-01T14:06:00Z',
        },
        {
            uuid: '01950000-0000-7000-8000-000000000505',
            direction: 'outbound',
            sender_type: 'system',
            sender_agent: null,
            body: 'Returned to AI',
            delivery_status: 'sent',
            external_message_id: null,
            channel_metadata: {},
            system_event: 'return_to_ai',
            system_params: { agent_name: 'Sofía AI' },
            attempts: 0,
            last_error: null,
            created_at: '2027-01-01T14:10:00Z',
            updated_at: '2027-01-01T14:10:00Z',
        },
        {
            uuid: '01950000-0000-7000-8000-000000000506',
            direction: 'outbound',
            sender_type: 'system',
            sender_agent: null,
            body: 'Reopened from human to bot',
            delivery_status: 'sent',
            external_message_id: null,
            channel_metadata: {},
            system_event: 'reopen_human_to_bot',
            system_params: {},
            attempts: 0,
            last_error: null,
            created_at: '2027-01-01T14:15:00Z',
            updated_at: '2027-01-01T14:15:00Z',
        },
        {
            uuid: '01950000-0000-7000-8000-000000000507',
            direction: 'outbound',
            sender_type: 'system',
            sender_agent: null,
            body: 'Closed due to inactivity',
            delivery_status: 'sent',
            external_message_id: null,
            channel_metadata: {},
            system_event: 'inactivity_abandoned',
            system_params: {},
            attempts: 0,
            last_error: null,
            created_at: '2027-01-01T14:20:00Z',
            updated_at: '2027-01-01T14:20:00Z',
        },
        {
            uuid: '01950000-0000-7000-8000-000000000508',
            direction: 'outbound',
            sender_type: 'system',
            sender_agent: null,
            body: 'JEV handoff triggered',
            delivery_status: 'sent',
            external_message_id: null,
            channel_metadata: {},
            system_event: 'jev_handoff',
            system_params: { reason: 'policy_violation' },
            attempts: 0,
            last_error: null,
            created_at: '2027-01-01T14:25:00Z',
            updated_at: '2027-01-01T14:25:00Z',
        },
        {
            uuid: '01950000-0000-7000-8000-000000000509',
            direction: 'outbound',
            sender_type: 'system',
            sender_agent: null,
            body: 'Media policy handoff triggered',
            delivery_status: 'sent',
            external_message_id: null,
            channel_metadata: {},
            system_event: 'media_policy_handoff',
            system_params: { reason: 'unsupported_attachment' },
            attempts: 0,
            last_error: null,
            created_at: '2027-01-01T14:30:00Z',
            updated_at: '2027-01-01T14:30:00Z',
        },
        {
            uuid: '01950000-0000-7000-8000-000000000510',
            direction: 'outbound',
            sender_type: 'system',
            sender_agent: null,
            body: 'AI fallback handoff triggered',
            delivery_status: 'sent',
            external_message_id: null,
            channel_metadata: {},
            system_event: 'ai_fallback_handoff',
            system_params: { reason: 'low_confidence' },
            attempts: 0,
            last_error: null,
            created_at: '2027-01-01T14:35:00Z',
            updated_at: '2027-01-01T14:35:00Z',
        },
    ],
    '01950000-0000-7000-8000-000000000402': [
        {
            uuid: '01950000-0000-7000-8000-000000000521',
            direction: 'inbound',
            sender_type: 'contact',
            sender_agent: null,
            body: 'We need an enterprise pricing quote for 50 seats.',
            delivery_status: 'sent',
            external_message_id: 'ext-msg-521',
            channel_metadata: {},
            attempts: 1,
            last_error: null,
            created_at: '2027-01-01T13:30:00Z',
            updated_at: '2027-01-01T13:30:00Z',
        },
    ],
    '01950000-0000-7000-8000-000000000403': [
        {
            uuid: '01950000-0000-7000-8000-000000000531',
            direction: 'inbound',
            sender_type: 'contact',
            sender_agent: null,
            body: 'Could you send a copy of last month invoice?',
            delivery_status: 'sent',
            external_message_id: 'ext-msg-531',
            channel_metadata: {},
            attempts: 1,
            last_error: null,
            created_at: '2027-01-01T11:00:00Z',
            updated_at: '2027-01-01T11:00:00Z',
        },
    ],
    '01950000-0000-7000-8000-000000000404': [
        {
            uuid: '01950000-0000-7000-8000-000000000541',
            direction: 'inbound',
            sender_type: 'contact',
            sender_agent: null,
            body: 'Just following up on my previous ticket.',
            delivery_status: 'sent',
            external_message_id: 'ext-msg-541',
            channel_metadata: {},
            attempts: 1,
            last_error: null,
            created_at: '2027-01-01T09:00:00Z',
            updated_at: '2027-01-01T09:00:00Z',
        },
    ],
};

export const FIXTURE_AI_TRACES_BY_CONVERSATION: Record<string, AITurnTrace[]> = {
    '01950000-0000-7000-8000-000000000401': [
        {
            uuid: '01950000-0000-7000-8000-000000000601',
            outcome: 'replied',
            trigger_message_uuid: '01950000-0000-7000-8000-000000000501',
            response_message_uuid: '01950000-0000-7000-8000-000000000502',
            agent_name: 'Sofía AI',
            jev_verdict: 'allow',
            reason: null,
            retrieval_mode: 'hybrid',
            retry_count: 0,
            total_tokens: 420,
            total_latency_ms: 680,
            created_at: '2027-01-01T14:02:00Z',
            retrieved_chunks: [
                {
                    item_uuid: '01950000-0000-7000-8000-000000000701',
                    collection_uuid: '01950000-0000-7000-8000-000000000801',
                    chunk_index: 0,
                    source: 'kb',
                    score: 0.91,
                    item_title: 'Refund Policy Guide',
                },
                {
                    item_uuid: '01950000-0000-7000-8000-000000000702',
                    collection_uuid: '01950000-0000-7000-8000-000000000801',
                    chunk_index: 2,
                    source: 'kb',
                    score: 0.74,
                    item_title: '',
                },
            ],
        },
        {
            uuid: '01950000-0000-7000-8000-000000000602',
            outcome: 'handoff',
            trigger_message_uuid: null,
            response_message_uuid: null,
            agent_name: 'Sofía AI',
            jev_verdict: 'handoff',
            reason: 'low_confidence',
            retrieval_mode: 'hybrid',
            retry_count: 1,
            total_tokens: 310,
            total_latency_ms: 520,
            created_at: '2027-01-01T14:35:00Z',
            retrieved_chunks: [],
        },
    ],
};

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
    selectedConversationUuid: string | null = null,
): { component: string; props: ConversationsPageProps & Record<string, unknown>; url: string; version: string } {
    const allConversations = options.conversations ?? FIXTURE_CONVERSATIONS;
    const messagesMap = options.messagesByConversation ?? FIXTURE_MESSAGES_BY_CONVERSATION;
    const tracesMap = options.aiTracesByConversation ?? FIXTURE_AI_TRACES_BY_CONVERSATION;
    const inboxes = options.inboxes ?? FIXTURE_INBOXES;
    const agents = options.agents ?? FIXTURE_AGENTS;
    const { page, ...filters } = parseFiltersFromUrl(url);
    const baseFilters: ConversationFilters = { ...filters, tab: '' };
    const baseFiltered = filterConversationsInMemory(allConversations, baseFilters);
    const filtered = filterConversationsInMemory(allConversations, filters);
    const paginated = buildPaginated(filtered, url, page);

    const statusCounts: Record<ConversationStatus, number> = {
        open: baseFiltered.filter((c) => c.status === 'open').length,
        abandoned: baseFiltered.filter((c) => c.status === 'abandoned').length,
        resolved: baseFiltered.filter((c) => c.status === 'resolved').length,
    };

    const selectedBase = selectedConversationUuid
        ? (allConversations.find((c) => c.uuid === selectedConversationUuid) ?? null)
        : null;
    const selectedConversation: ConversationDetail | null = selectedBase
        ? {
              ...selectedBase,
              messages: messagesMap[selectedBase.uuid] ?? [],
          }
        : null;

    const props: ConversationsPageProps & Record<string, unknown> = {
        name: 'Conversations',
        auth: { user: { name: 'Alice Agent', email: 'alice@example.test' } },
        active_tenant: DEFAULT_TENANT,
        tenants: [DEFAULT_TENANT],
        locale: options.locale ?? 'en',
        membership: { role: 'admin', availability: 'online', last_active_at: null },
        status: null,
        conversations: paginated,
        selected_conversation: selectedConversation,
        ai_turn_traces: selectedBase ? (tracesMap[selectedBase.uuid] ?? []) : [],
        filters,
        tab_counts: {
            open: baseFiltered.filter((c) => c.status === 'open').length,
            unassigned: baseFiltered.filter((c) => c.assigned_agent === null).length,
            mine: baseFiltered.filter((c) => c.assigned_agent?.uuid === agents[0]?.uuid).length,
            closed: baseFiltered.filter((c) => c.status === 'resolved' || c.status === 'abandoned').length,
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

    const mutableConversations: FixtureConversation[] = (options.conversations ?? FIXTURE_CONVERSATIONS).map((c) => ({
        ...c,
    }));
    const sourceMessages = options.messagesByConversation ?? FIXTURE_MESSAGES_BY_CONVERSATION;
    const mutableMessages: Record<string, Message[]> = Object.fromEntries(
        Object.entries(sourceMessages).map(([k, v]) => [k, v.map((m) => ({ ...m }))]),
    );
    const mutableTraces: Record<string, AITurnTrace[]> =
        options.aiTracesByConversation ?? FIXTURE_AI_TRACES_BY_CONVERSATION;
    const agents = options.agents ?? FIXTURE_AGENTS;
    const sessionOptions: InertiaFixtureOptions = {
        ...options,
        conversations: mutableConversations,
        messagesByConversation: mutableMessages,
        aiTracesByConversation: mutableTraces,
        agents,
    };

    let messageSeq = 900;
    const nextMessageUuid = () => {
        messageSeq += 1;
        return `01950000-0000-7000-8000-${String(messageSeq).padStart(12, '0')}`;
    };

    const appendSystemMessage = (
        convUuid: string,
        systemEvent: string,
        body: string,
        systemParams: Record<string, string> = {},
    ) => {
        const nowIso = new Date().toISOString();
        const list = mutableMessages[convUuid] ?? [];
        list.push({
            uuid: nextMessageUuid(),
            direction: 'outbound',
            sender_type: 'system',
            sender_agent: null,
            body,
            delivery_status: 'sent',
            external_message_id: null,
            channel_metadata: {},
            system_event: systemEvent,
            system_params: systemParams,
            attempts: 0,
            last_error: null,
            created_at: nowIso,
            updated_at: nowIso,
        });
        mutableMessages[convUuid] = list;
    };

    const resolveRedirectTarget = (request: ReturnType<Route['request']>, fallback: string): string => {
        const referer = request.headers().referer;
        if (referer) {
            try {
                const refUrl = new URL(referer);
                return `${refUrl.pathname}${refUrl.search}`;
            } catch {
                // ignore invalid referer
            }
        }
        return fallback;
    };

    const fulfillMutation = async (route: Route, fallbackRedirect: string) => {
        const request = route.request();
        const location = resolveRedirectTarget(request, fallbackRedirect);
        if (request.headers()['x-inertia']) {
            const redirectUrl = new URL(location, request.url());
            const detailMatch = redirectUrl.pathname.match(/^\/conversations\/([^/]+)$/);
            const selectedUuid = detailMatch ? detailMatch[1] : null;
            const pageObject = buildConversationsPageObject(redirectUrl, sessionOptions, selectedUuid);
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
            status: 303,
            headers: {
                Location: location,
            },
        });
    };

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
            const method = request.method().toUpperCase();
            const actionMatch = url.pathname.match(
                /^\/conversations\/([^/]+)\/(take-control|return-to-ai|assign|status|read|messages)$/,
            );

            if (method === 'POST' && actionMatch) {
                const [, convUuid, action] = actionMatch;
                const conv = mutableConversations.find((c) => c.uuid === convUuid);
                let payload: Record<string, unknown> = {};
                try {
                    const raw = request.postData();
                    if (raw) {
                        payload = JSON.parse(raw) as Record<string, unknown>;
                    }
                } catch {
                    payload = {};
                }

                if (conv) {
                    const nowIso = new Date().toISOString();
                    if (action === 'take-control') {
                        conv.ai_paused = true;
                        conv.ai_pause_reason = 'human_takeover';
                        conv.ai_control_state = 'human';
                        conv.assigned_agent = agents[0] ?? null;
                        conv.updated_at = nowIso;
                        appendSystemMessage(convUuid, 'human_takeover', 'Human took over conversation', {
                            actor: agents[0]?.display_name ?? 'Agent',
                        });
                    } else if (action === 'return-to-ai') {
                        const aiAgent = agents.find((a) => a.kind === 'ai') ?? null;
                        conv.ai_paused = false;
                        conv.ai_pause_reason = null;
                        conv.ai_control_state = 'ai_active';
                        conv.assigned_agent = aiAgent;
                        conv.updated_at = nowIso;
                        appendSystemMessage(convUuid, 'return_to_ai', 'Returned to AI', {
                            agent_name: aiAgent?.display_name ?? 'AI',
                        });
                    } else if (action === 'assign') {
                        const targetUuid =
                            typeof payload.assigned_agent_uuid === 'string'
                                ? payload.assigned_agent_uuid
                                : typeof payload.agent_uuid === 'string'
                                  ? payload.agent_uuid
                                  : '';
                        const targetAgent = targetUuid ? (agents.find((a) => a.uuid === targetUuid) ?? null) : null;
                        conv.assigned_agent = targetAgent;
                        conv.updated_at = nowIso;
                        appendSystemMessage(
                            convUuid,
                            'agent_assigned',
                            `Assigned to ${targetAgent?.display_name ?? 'Unassigned'}`,
                            {
                                agent_name: targetAgent?.display_name ?? '',
                            },
                        );
                    } else if (action === 'status') {
                        const nextStatus = payload.status;
                        if (nextStatus === 'open' || nextStatus === 'abandoned' || nextStatus === 'resolved') {
                            conv.status = nextStatus;
                            conv.updated_at = nowIso;
                        }
                    } else if (action === 'read') {
                        conv.unread_count = 0;
                        conv.updated_at = nowIso;
                    } else if (action === 'messages') {
                        const body = typeof payload.body === 'string' ? payload.body : '';
                        const direction = payload.direction === 'internal_note' ? 'internal_note' : 'outbound';
                        const list = mutableMessages[convUuid] ?? [];
                        list.push({
                            uuid: nextMessageUuid(),
                            direction,
                            sender_type: 'agent',
                            sender_agent: agents[0] ?? null,
                            body,
                            delivery_status: 'sent',
                            external_message_id: null,
                            channel_metadata: {},
                            attempts: 1,
                            last_error: null,
                            created_at: nowIso,
                            updated_at: nowIso,
                        });
                        mutableMessages[convUuid] = list;
                        conv.last_message_at = nowIso;
                        conv.updated_at = nowIso;
                    }
                }

                await fulfillMutation(route, `/conversations/${convUuid}`);
                return;
            }

            const detailMatch = url.pathname.match(/^\/conversations\/([^/]+)$/);
            const selectedUuid = detailMatch ? detailMatch[1] : null;
            const pageObject = buildConversationsPageObject(url, sessionOptions, selectedUuid);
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
