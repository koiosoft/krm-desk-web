/**
 * UIT003 — Inboxes/Index additive backend & realtime contract compatibility tests.
 *
 * Verifies that resources/js/pages/Inboxes/Index.tsx remains compatible with
 * additive backend props (default_ai_agent, default_ai_agent_uuid,
 * media_ingestion, per-inbox unread/open counters, page-level agents/tab_counts/
 * filtered_total/filters, and extra flash keys) and with additive realtime
 * payloads on `private-tenant.{tenant_uuid}.inboxes` (`inbox.updated`,
 * `message.received` with `unread_count`, `conversation.updated` with
 * `unread_count` + `updated_fields`, and `availability.updated`) without
 * production component changes, runtime errors, or console.error output.
 *
 * Fully offline: @inertiajs/react and AppLayout are mocked; the real
 * @/lib/realtime Echo client runs in jsdom with a stubbed public Reverb key and
 * synthetic pusher-js emission (no WebSocket handshake or network requests).
 */
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import * as realtime from '@/lib/realtime';
import type { Agent, Inbox, InboxFlashData, PageProps, TenantSummary } from '@/types';

const {
    mockRouterPost,
    mockRouterDelete,
    mockRouterReload,
    mockFormSetData,
    mockFormClearErrors,
    mockFormSetError,
    mockFormTransform,
    mockFormPost,
    mockFormPut,
    mockPageState,
} = vi.hoisted(() => ({
    mockRouterPost: vi.fn(),
    mockRouterDelete: vi.fn(),
    mockRouterReload: vi.fn(),
    mockFormSetData: vi.fn(),
    mockFormClearErrors: vi.fn(),
    mockFormSetError: vi.fn(),
    mockFormTransform: vi.fn(),
    mockFormPost: vi.fn(),
    mockFormPut: vi.fn(),
    mockPageState: {
        props: {} as Record<string, unknown>,
        url: '/inboxes',
        flash: {} as InboxFlashData & Record<string, unknown>,
    },
}));

vi.mock('@inertiajs/react', async () => {
    const React = await import('react');
    return {
        Link: ({ href, children, className }: { href?: string; children?: ReactNode; className?: string }) =>
            React.createElement('a', { href, className }, children),
        router: {
            get: vi.fn(),
            post: mockRouterPost,
            delete: mockRouterDelete,
            reload: mockRouterReload,
            visit: vi.fn(),
        },
        useForm: <T extends Record<string, unknown>>(initial: T) => {
            const [data, setDataState] = React.useState<T>(initial);
            return {
                data,
                errors: {},
                processing: false,
                hasErrors: false,
                setData: (keyOrValues: keyof T | T, value?: unknown) => {
                    mockFormSetData(keyOrValues, value);
                    if (typeof keyOrValues === 'object' && keyOrValues !== null) {
                        setDataState(keyOrValues);
                        return;
                    }
                    setDataState((prev) => ({ ...prev, [keyOrValues]: value }));
                },
                post: mockFormPost,
                put: mockFormPut,
                transform: mockFormTransform,
                clearErrors: mockFormClearErrors,
                setError: mockFormSetError,
                reset: vi.fn(),
            };
        },
        usePage: () => mockPageState,
    };
});

vi.mock('@/layouts/AppLayout', async () => {
    const React = await import('react');
    return {
        default: ({ children }: { children?: ReactNode }) => React.createElement('div', null, children),
    };
});

import InboxesIndex from '@/pages/Inboxes/Index';

// ---------------------------------------------------------------------------
// Fixtures & types
// ---------------------------------------------------------------------------

const TENANT: TenantSummary = {
    uuid: '01950000-0000-7000-8000-000000000001',
    name: 'Additive Tenant',
    slug: 'additive-tenant',
    brand_primary: '#0f172a',
    brand_accent: '#38bdf8',
    logo_url: null,
};

const OTHER_TENANT_UUID = '01950000-0000-7000-8000-000000000099';
const INBOX_WIRE = `private-tenant.${TENANT.uuid}.inboxes`;
const TIMESTAMP = '2026-12-29T19:00:00Z';

const AI_AGENT_SOFIA: Agent = {
    uuid: '01950000-0000-7000-8000-000000000201',
    kind: 'ai',
    display_name: 'Sofía',
    is_active: true,
};

type MediaIngestionMode = 'store' | 'ignore' | 'reject';

type AdditiveInbox = Inbox & {
    default_ai_agent?: Agent | null;
    default_ai_agent_uuid?: string | null;
    media_ingestion?: MediaIngestionMode;
    unread_count?: number;
    open_conversations_count?: number;
};

interface AdditiveInboxesPageProps extends PageProps {
    inboxes?: AdditiveInbox[];
    agents?: Agent[];
    filtered_total?: number;
    tab_counts?: {
        all: number;
        active: number;
        inactive: number;
    };
    filters?: {
        active: boolean | null;
    };
}

const WHATSAPP_ADDITIVE_INBOX: AdditiveInbox = {
    uuid: '01950000-0000-7000-8000-000000000101',
    name: 'WhatsApp Primary',
    channel: 'whatsapp',
    category: 'support',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: true,
    has_secret: true,
    webhook_url: `/webhooks/whatsapp/${TENANT.uuid}/01950000-0000-7000-8000-000000000101`,
    whatsapp_config: {
        phone_number_id: '15551234567',
        waba_id: 'waba-additive-01',
        api_version: 'v22.0',
        has_access_token: true,
        has_verify_token: true,
        has_app_secret: true,
    },
    default_ai_agent: AI_AGENT_SOFIA,
    default_ai_agent_uuid: AI_AGENT_SOFIA.uuid,
    media_ingestion: 'store',
    unread_count: 4,
    open_conversations_count: 9,
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-29T18:00:00Z',
};

const EMAIL_ADDITIVE_INBOX: AdditiveInbox = {
    uuid: '01950000-0000-7000-8000-000000000102',
    name: 'Billing Email',
    channel: 'email',
    category: 'billing',
    from_address: 'billing@additive.test',
    from_name_template: '{{tenant.name}} Billing',
    reply_to_address: 'reply@additive.test',
    is_active: true,
    has_secret: true,
    webhook_url: '',
    whatsapp_config: null,
    default_ai_agent: null,
    default_ai_agent_uuid: null,
    media_ingestion: 'ignore',
    unread_count: 0,
    open_conversations_count: 2,
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-29T18:00:00Z',
};

const LIVECHAT_ADDITIVE_INBOX: AdditiveInbox = {
    uuid: '01950000-0000-7000-8000-000000000103',
    name: 'Widget Live Chat',
    channel: 'livechat',
    category: 'sales',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: false,
    has_secret: false,
    webhook_url: '',
    default_ai_agent: null,
    default_ai_agent_uuid: null,
    media_ingestion: 'reject',
    unread_count: 1,
    open_conversations_count: 1,
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-29T18:00:00Z',
};

const META_ADDITIVE_INBOX: AdditiveInbox = {
    uuid: '01950000-0000-7000-8000-000000000104',
    name: 'Meta Messenger',
    channel: 'meta',
    category: 'marketing',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: true,
    has_secret: true,
    webhook_url: '',
    default_ai_agent: AI_AGENT_SOFIA,
    default_ai_agent_uuid: AI_AGENT_SOFIA.uuid,
    media_ingestion: 'store',
    unread_count: 2,
    open_conversations_count: 3,
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-29T18:00:00Z',
};

const MERCADOLIBRE_ADDITIVE_INBOX: AdditiveInbox = {
    uuid: '01950000-0000-7000-8000-000000000105',
    name: 'Mercado Libre Store',
    channel: 'mercadolibre',
    category: 'commerce',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: true,
    has_secret: true,
    webhook_url: '',
    default_ai_agent: null,
    default_ai_agent_uuid: null,
    media_ingestion: 'store',
    unread_count: 0,
    open_conversations_count: 0,
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-29T18:00:00Z',
};

const ALL_ADDITIVE_INBOXES: AdditiveInbox[] = [
    WHATSAPP_ADDITIVE_INBOX,
    EMAIL_ADDITIVE_INBOX,
    LIVECHAT_ADDITIVE_INBOX,
    META_ADDITIVE_INBOX,
    MERCADOLIBRE_ADDITIVE_INBOX,
];

function makeAdditiveProps(inboxes: AdditiveInbox[]): AdditiveInboxesPageProps {
    const activeCount = inboxes.filter((item) => item.is_active).length;
    return {
        name: 'Inboxes',
        auth: { user: { name: 'Additive Admin', email: 'admin@additive.test' } },
        active_tenant: TENANT,
        tenants: [TENANT],
        membership: { role: 'admin', availability: 'online', last_active_at: null },
        status: null,
        inboxes,
        agents: [AI_AGENT_SOFIA],
        filtered_total: inboxes.length,
        tab_counts: {
            all: inboxes.length,
            active: activeCount,
            inactive: inboxes.length - activeCount,
        },
        filters: { active: null },
    };
}

function webhookInputFor(uuid: string): HTMLInputElement {
    const element = document.getElementById(`webhook-url-${uuid}`);
    if (!(element instanceof HTMLInputElement)) {
        throw new Error(`Missing webhook URL input for inbox ${uuid}`);
    }
    return element;
}

interface WireSubscription {
    emit: (eventName: string, data?: unknown) => void;
}

interface WireChannel {
    subscription: WireSubscription;
}

function emitOnInboxWire(eventName: string, payload: unknown): void {
    const echo = realtime.getRealtimeClient();
    if (!echo) {
        throw new Error('Expected configured Echo client');
    }
    const channels = (echo as unknown as { connector: { channels: Record<string, WireChannel> } }).connector.channels;
    const wire = channels[INBOX_WIRE];
    if (!wire) {
        throw new Error(`Missing wire channel ${INBOX_WIRE}`);
    }
    wire.subscription.emit(eventName, payload);
}

let consoleErrorSpy: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
    vi.clearAllMocks();
    vi.stubEnv('VITE_REVERB_APP_KEY', 'uit003-inboxes-additive-key');
    mockPageState.props = {};
    mockPageState.url = '/inboxes';
    mockPageState.flash = { revealed_webhook_secret: null };
    consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
});

afterEach(() => {
    realtime.disconnectRealtime();
    vi.unstubAllEnvs();
    cleanup();
    expect(consoleErrorSpy).not.toHaveBeenCalled();
    consoleErrorSpy.mockRestore();
});

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('Inboxes/Index additive backend contract compatibility (UIT003)', () => {
    it('renders all channels cleanly with additive AI, media_ingestion, counter, and page-level props', () => {
        mockPageState.flash = {
            revealed_webhook_secret: 'whsec_additive_contract_secret',
            notice: 'Inbox saved.',
        };

        render(<InboxesIndex {...makeAdditiveProps(ALL_ADDITIVE_INBOXES)} />);

        expect(screen.getByRole('heading', { name: 'Inboxes' })).toBeTruthy();
        expect(screen.getByText('Additive Tenant')).toBeTruthy();
        expect(screen.getByDisplayValue('whsec_additive_contract_secret')).toBeTruthy();

        const listSection = screen.getByRole('region', { name: 'Tenant inboxes' });
        for (const inbox of ALL_ADDITIVE_INBOXES) {
            expect(within(listSection).getByText(inbox.name)).toBeTruthy();
        }

        // WhatsApp preserves its webhook_url and masked secret badges; non-WhatsApp rows remain empty.
        expect(webhookInputFor(WHATSAPP_ADDITIVE_INBOX.uuid).value).toBe(
            `/webhooks/whatsapp/${TENANT.uuid}/${WHATSAPP_ADDITIVE_INBOX.uuid}`,
        );
        for (const nonWhatsApp of [
            EMAIL_ADDITIVE_INBOX,
            LIVECHAT_ADDITIVE_INBOX,
            META_ADDITIVE_INBOX,
            MERCADOLIBRE_ADDITIVE_INBOX,
        ]) {
            expect(webhookInputFor(nonWhatsApp.uuid).value).toBe('');
        }

        // Email and WhatsApp details render cleanly while keeping secrets masked.
        expect(within(listSection).getByText('billing@additive.test')).toBeTruthy();
        expect(within(listSection).getByText('15551234567')).toBeTruthy();
        expect(within(listSection).getByText('waba-additive-01')).toBeTruthy();
        expect(within(listSection).getByText('v22.0')).toBeTruthy();
        expect(within(listSection).getByText('No secret')).toBeTruthy();
    });

    it('preserves edit, toggle, rotate-secret, and delete flows when additive inbox fields are present', () => {
        render(<InboxesIndex {...makeAdditiveProps([WHATSAPP_ADDITIVE_INBOX, EMAIL_ADDITIVE_INBOX])} />);

        // Enter edit mode on WhatsApp inbox carrying additive fields and verify fields populate cleanly.
        const editButtons = screen.getAllByRole('button', { name: 'Edit' });
        fireEvent.click(editButtons[0]);
        expect(screen.getByText('Edit inbox: WhatsApp Primary')).toBeTruthy();
        expect((screen.getByLabelText('Phone Number ID') as HTMLInputElement).value).toBe('15551234567');

        // Toggle active state calls POST /inboxes/{uuid}/toggle cleanly.
        const deactivateButtons = screen.getAllByRole('button', { name: 'Deactivate' });
        fireEvent.click(deactivateButtons[0]);
        expect(mockRouterPost).toHaveBeenCalledWith(
            `/inboxes/${WHATSAPP_ADDITIVE_INBOX.uuid}/toggle`,
            {},
            expect.objectContaining({ preserveScroll: true }),
        );

        // Inline rotate-secret and delete confirmation flows still work cleanly.
        fireEvent.click(screen.getAllByRole('button', { name: 'Rotate secret' })[1]);
        expect(screen.getByRole('button', { name: 'Confirm rotate' })).toBeTruthy();

        fireEvent.click(screen.getAllByRole('button', { name: 'Delete' })[1]);
        expect(screen.getByRole('button', { name: 'Confirm delete' })).toBeTruthy();

        fireEvent.click(screen.getByRole('button', { name: 'Confirm delete' }));
        expect(mockRouterDelete).toHaveBeenCalledWith(
            `/inboxes/${EMAIL_ADDITIVE_INBOX.uuid}`,
            expect.objectContaining({ preserveScroll: true }),
        );
    });
});

describe('Inboxes/Index additive realtime contract compatibility (UIT003)', () => {
    it('remains compatible with subscribeTenantInboxes additive inbox.updated, message.received, conversation.updated, and availability.updated events', () => {
        const onInboxUpdated = vi.fn();
        const onMessageReceived = vi.fn();
        const onConversationUpdated = vi.fn();
        const onAvailabilityUpdated = vi.fn();

        const unsubscribe = realtime.subscribeTenantInboxes(TENANT.uuid, {
            onInboxUpdated,
            onMessageReceived,
            onConversationUpdated,
            onAvailabilityUpdated,
        });

        const { rerender } = render(<InboxesIndex {...makeAdditiveProps([WHATSAPP_ADDITIVE_INBOX])} />);

        const additiveInboxUpdatedPayload = {
            tenant_uuid: TENANT.uuid,
            inbox_uuid: WHATSAPP_ADDITIVE_INBOX.uuid,
            name: 'WhatsApp Primary Renamed',
            channel: 'whatsapp',
            category: 'support',
            is_active: false,
            action: 'toggled',
            default_ai_agent_uuid: AI_AGENT_SOFIA.uuid,
            media_ingestion: 'store',
            updated_at: TIMESTAMP,
        };
        const additiveMessageReceivedPayload = {
            tenant_uuid: TENANT.uuid,
            inbox_uuid: WHATSAPP_ADDITIVE_INBOX.uuid,
            conversation_uuid: '01950000-0000-7000-8000-000000000401',
            contact_uuid: '01950000-0000-7000-8000-000000000301',
            message_uuid: '01950000-0000-7000-8000-000000000501',
            channel: 'whatsapp',
            direction: 'inbound',
            sender_type: 'contact',
            body: 'New message while viewing inboxes',
            interaction_type: 'direct_message',
            messaging_window_expires_at: '2026-12-30T19:00:00Z',
            unread_count: 5,
            attachments: [],
            created_at: TIMESTAMP,
        };
        const additiveConversationUpdatedPayload = {
            tenant_uuid: TENANT.uuid,
            inbox_uuid: WHATSAPP_ADDITIVE_INBOX.uuid,
            conversation_uuid: '01950000-0000-7000-8000-000000000401',
            contact_uuid: '01950000-0000-7000-8000-000000000301',
            status: 'open',
            unread_count: 0,
            updated_fields: ['ai_paused', 'ai_pause_reason', 'unread_count'],
            updated_at: TIMESTAMP,
        };
        const nullableAgentAvailabilityPayload = {
            tenant_uuid: TENANT.uuid,
            agent_uuid: null,
            availability: 'away',
            last_active_at: TIMESTAMP,
            updated_at: TIMESTAMP,
        };

        emitOnInboxWire('inbox.updated', additiveInboxUpdatedPayload);
        emitOnInboxWire('message.received', additiveMessageReceivedPayload);
        emitOnInboxWire('conversation.updated', additiveConversationUpdatedPayload);
        emitOnInboxWire('availability.updated', nullableAgentAvailabilityPayload);

        // Foreign-tenant and camelCase payloads must still be rejected by the realtime contract.
        emitOnInboxWire('inbox.updated', {
            ...additiveInboxUpdatedPayload,
            tenant_uuid: OTHER_TENANT_UUID,
        });
        emitOnInboxWire('inbox.updated', {
            tenantUuid: TENANT.uuid,
            inboxUuid: WHATSAPP_ADDITIVE_INBOX.uuid,
            updatedAt: TIMESTAMP,
        });

        expect(onInboxUpdated).toHaveBeenCalledTimes(1);
        expect(onInboxUpdated).toHaveBeenCalledWith(additiveInboxUpdatedPayload);
        expect(onMessageReceived).toHaveBeenCalledTimes(1);
        expect(onMessageReceived).toHaveBeenCalledWith(additiveMessageReceivedPayload);
        expect(onConversationUpdated).toHaveBeenCalledTimes(1);
        expect(onConversationUpdated).toHaveBeenCalledWith(additiveConversationUpdatedPayload);
        expect(onAvailabilityUpdated).toHaveBeenCalledTimes(1);
        expect(onAvailabilityUpdated).toHaveBeenCalledWith(nullableAgentAvailabilityPayload);

        // Rerendering InboxesIndex with updated additive inbox state after inbox.updated stays clean.
        rerender(
            <InboxesIndex
                {...makeAdditiveProps([
                    {
                        ...WHATSAPP_ADDITIVE_INBOX,
                        name: additiveInboxUpdatedPayload.name,
                        is_active: additiveInboxUpdatedPayload.is_active,
                        updated_at: additiveInboxUpdatedPayload.updated_at,
                    },
                ])}
            />,
        );

        expect(screen.getByText('WhatsApp Primary Renamed')).toBeTruthy();
        const listSection = screen.getByRole('region', { name: 'Tenant inboxes' });
        expect(within(listSection).getByText('Inactive')).toBeTruthy();

        unsubscribe();
    });
});
