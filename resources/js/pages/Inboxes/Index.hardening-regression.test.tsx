/**
 * UIT001 — Inboxes/Index hardening regression tests.
 *
 * Verifies that resources/js/pages/Inboxes/Index.tsx renders cleanly with
 * backend-compatible props from GET /inboxes after composite-FK hardening
 * (nullable default_ai_agent data after agent deletion, nullable email fields,
 * nullable whatsapp_config, and nullable tenant/membership/flash fields)
 * without runtime errors or console.error output.
 *
 * Fully offline: @inertiajs/react and AppLayout are mocked; no network requests.
 */
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Inbox, InboxFlashData, PageProps, TenantSummary } from '@/types';

const {
    mockRouterPost,
    mockRouterDelete,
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
    mockFormSetData: vi.fn(),
    mockFormClearErrors: vi.fn(),
    mockFormSetError: vi.fn(),
    mockFormTransform: vi.fn(),
    mockFormPost: vi.fn(),
    mockFormPut: vi.fn(),
    mockPageState: {
        props: {} as Record<string, unknown>,
        url: '/inboxes',
        flash: {} as InboxFlashData,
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
            reload: vi.fn(),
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

type BackendCompatibleInbox = Inbox & {
    default_ai_agent?: null;
    default_ai_agent_uuid?: null;
};

interface InboxesTestPageProps extends PageProps {
    inboxes?: BackendCompatibleInbox[];
}

const WHATSAPP_INBOX_NULL_AGENT: BackendCompatibleInbox = {
    uuid: '01950000-0000-7000-8000-000000000101',
    name: 'WhatsApp Main',
    channel: 'whatsapp',
    category: 'general',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: true,
    has_secret: true,
    webhook_url: `/webhooks/whatsapp/${TENANT.uuid}/01950000-0000-7000-8000-000000000101`,
    whatsapp_config: {
        phone_number_id: '100200300400',
        waba_id: '',
        api_version: 'v21.0',
        has_access_token: true,
        has_verify_token: true,
        has_app_secret: false,
    },
    default_ai_agent: null,
    default_ai_agent_uuid: null,
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-27T14:00:00Z',
};

const EMAIL_INBOX_NULLABLE_FIELDS: BackendCompatibleInbox = {
    uuid: '01950000-0000-7000-8000-000000000102',
    name: 'Support Email',
    channel: 'email',
    category: 'support',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: false,
    has_secret: false,
    webhook_url: '',
    whatsapp_config: null,
    default_ai_agent: null,
    default_ai_agent_uuid: null,
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-27T14:00:00Z',
};

const LIVECHAT_INBOX: BackendCompatibleInbox = {
    uuid: '01950000-0000-7000-8000-000000000103',
    name: 'Website Live Chat',
    channel: 'livechat',
    category: 'sales',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: true,
    has_secret: true,
    webhook_url: '',
    default_ai_agent: null,
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-27T14:00:00Z',
};

// Backend truth (models/inbox.go inboxChannelDefinitions + handlers/inboxes/index.go
// loadInboxes): webhook_url is exposed ONLY for the WhatsApp channel; the other four
// channels serialize webhook_url as an empty string. has_secret is always a JSON
// boolean and whatsapp_config is present only for channels carrying external config
// (WhatsApp). These fixtures mirror the exact JSON shape of GET /inboxes so the test
// exercises the backend contract instead of only the client-side getInboxWebhookUrl
// fallback.
const WHATSAPP_INBOX_ALL_CHANNELS: BackendCompatibleInbox = {
    uuid: '01950000-0000-7000-8000-000000000201',
    name: 'WhatsApp Support',
    channel: 'whatsapp',
    category: 'general',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: true,
    has_secret: true,
    webhook_url: `/webhooks/whatsapp/${TENANT.uuid}/01950000-0000-7000-8000-000000000201`,
    whatsapp_config: {
        phone_number_id: '700800900',
        waba_id: 'matrix-wa-waba',
        api_version: 'v22.0',
        has_access_token: true,
        has_verify_token: true,
        has_app_secret: true,
    },
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-27T14:00:00Z',
};

const EMAIL_INBOX_ALL_CHANNELS: BackendCompatibleInbox = {
    uuid: '01950000-0000-7000-8000-000000000202',
    name: 'Email Support',
    channel: 'email',
    category: 'support',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: true,
    has_secret: true,
    webhook_url: '',
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-27T14:00:00Z',
};

const LIVECHAT_INBOX_ALL_CHANNELS: BackendCompatibleInbox = {
    uuid: '01950000-0000-7000-8000-000000000203',
    name: 'Live Chat Support',
    channel: 'livechat',
    category: 'sales',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: true,
    has_secret: true,
    webhook_url: '',
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-27T14:00:00Z',
};

const META_INBOX_ALL_CHANNELS: BackendCompatibleInbox = {
    uuid: '01950000-0000-7000-8000-000000000204',
    name: 'Meta Messaging',
    channel: 'meta',
    category: 'marketing',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: true,
    has_secret: true,
    webhook_url: '',
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-27T14:00:00Z',
};

const MERCADOLIBRE_INBOX_ALL_CHANNELS: BackendCompatibleInbox = {
    uuid: '01950000-0000-7000-8000-000000000205',
    name: 'Mercado Libre Questions',
    channel: 'mercadolibre',
    category: 'commerce',
    from_address: null,
    from_name_template: null,
    reply_to_address: null,
    is_active: true,
    has_secret: true,
    webhook_url: '',
    created_at: '2026-12-27T14:00:00Z',
    updated_at: '2026-12-27T14:00:00Z',
};

const ALL_CHANNEL_INBOXES: BackendCompatibleInbox[] = [
    WHATSAPP_INBOX_ALL_CHANNELS,
    EMAIL_INBOX_ALL_CHANNELS,
    LIVECHAT_INBOX_ALL_CHANNELS,
    META_INBOX_ALL_CHANNELS,
    MERCADOLIBRE_INBOX_ALL_CHANNELS,
];

/**
 * Locates the read-only webhook URL input rendered for a given inbox row by its
 * deterministic id (`webhook-url-${inbox.uuid}`).
 */
function webhookInputFor(uuid: string): HTMLInputElement {
    const element = document.getElementById(`webhook-url-${uuid}`);
    if (!(element instanceof HTMLInputElement)) {
        throw new Error(`Missing webhook URL input for inbox ${uuid}`);
    }
    return element;
}

function makeProps(inboxes: BackendCompatibleInbox[]): InboxesTestPageProps {
    return {
        name: 'Inboxes',
        auth: { user: { name: 'Hardening Agent', email: 'hardening@example.test' } },
        active_tenant: TENANT,
        tenants: [TENANT],
        membership: { role: 'admin', availability: 'online', last_active_at: null },
        status: null,
        inboxes,
    };
}

let consoleErrorSpy: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
    vi.clearAllMocks();
    mockPageState.props = {};
    mockPageState.url = '/inboxes';
    mockPageState.flash = { revealed_webhook_secret: null };
    consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
});

afterEach(() => {
    cleanup();
    expect(consoleErrorSpy).not.toHaveBeenCalled();
    consoleErrorSpy.mockRestore();
});

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('Inboxes/Index hardening regression (UIT001)', () => {
    it('renders inboxes with backend-compatible nullable agent and config fields without console.error', () => {
        render(
            <InboxesIndex {...makeProps([WHATSAPP_INBOX_NULL_AGENT, EMAIL_INBOX_NULLABLE_FIELDS, LIVECHAT_INBOX])} />,
        );

        expect(screen.getByRole('heading', { name: 'Inboxes' })).toBeTruthy();
        expect(screen.getByText('Hardening Tenant')).toBeTruthy();

        const listSection = screen.getByRole('region', { name: 'Tenant inboxes' });
        expect(within(listSection).getByText('WhatsApp Main')).toBeTruthy();
        expect(within(listSection).getByText('Support Email')).toBeTruthy();
        expect(within(listSection).getByText('Website Live Chat')).toBeTruthy();

        // WhatsApp public config renders safely while keeping secrets masked.
        expect(within(listSection).getByText('100200300400')).toBeTruthy();
        expect(within(listSection).getByText('v21.0')).toBeTruthy();
        expect(within(listSection).getByText('Optional · Not set')).toBeTruthy();
        expect(within(listSection).getAllByText('Configured').length).toBe(2);

        // Email nullable metadata renders safe fallbacks.
        expect(within(listSection).getByText('Default')).toBeTruthy();
        expect(within(listSection).getAllByText('Not set').length).toBeGreaterThanOrEqual(3);
        expect(within(listSection).getByText('Inactive')).toBeTruthy();
        expect(within(listSection).getByText('No secret')).toBeTruthy();

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });

    it('renders empty state, active filter link state, and dismissible one-time secret banner cleanly', () => {
        mockPageState.url = '/inboxes?active=true';
        mockPageState.flash = { revealed_webhook_secret: 'whsec_one_time_regression_value' };

        render(<InboxesIndex {...makeProps([])} />);

        expect(screen.getByText('No active inboxes found')).toBeTruthy();
        expect(screen.getByRole('link', { name: 'Show all inboxes' })).toBeTruthy();
        expect(screen.getByDisplayValue('whsec_one_time_regression_value')).toBeTruthy();

        fireEvent.click(screen.getByRole('button', { name: 'Dismiss revealed webhook secret' }));
        expect(screen.queryByDisplayValue('whsec_one_time_regression_value')).toBeNull();
        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });

    it('supports existing edit, secret-rotation confirmation, delete confirmation, and channel switching flows', () => {
        render(<InboxesIndex {...makeProps([WHATSAPP_INBOX_NULL_AGENT, EMAIL_INBOX_NULLABLE_FIELDS])} />);

        const editButtons = screen.getAllByRole('button', { name: 'Edit' });
        fireEvent.click(editButtons[0]);
        expect(screen.getByText('Edit inbox: WhatsApp Main')).toBeTruthy();

        const cancelButtons = screen.getAllByRole('button', { name: 'Cancel' });
        fireEvent.click(cancelButtons[0]);
        expect(screen.getByRole('region', { name: 'Create inbox' })).toBeTruthy();
        expect(screen.getByRole('button', { name: 'Create inbox' })).toBeTruthy();

        // Switch create form channel to WhatsApp and verify WhatsApp fields render cleanly.
        fireEvent.change(screen.getByLabelText('Channel'), { target: { value: 'whatsapp' } });
        expect(screen.getByLabelText('Phone Number ID')).toBeTruthy();

        // Toggle rotate and delete inline confirmation prompts.
        const rotateButtons = screen.getAllByRole('button', { name: 'Rotate secret' });
        fireEvent.click(rotateButtons[0]);
        expect(screen.getByRole('button', { name: 'Confirm rotate' })).toBeTruthy();

        const deleteButtons = screen.getAllByRole('button', { name: 'Delete' });
        fireEvent.click(deleteButtons[0]);
        expect(screen.getByRole('button', { name: 'Confirm delete' })).toBeTruthy();

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });
});

describe('Inboxes/Index backend webhook_url contract (UIT001)', () => {
    it('supplies a webhook_url only for the WhatsApp channel across all five channels', () => {
        render(<InboxesIndex {...makeProps(ALL_CHANNEL_INBOXES)} />);

        const whatsappUrl = `/webhooks/whatsapp/${TENANT.uuid}/${WHATSAPP_INBOX_ALL_CHANNELS.uuid}`;

        // The WhatsApp inbox exposes the backend webhook_url value verbatim.
        expect(webhookInputFor(WHATSAPP_INBOX_ALL_CHANNELS.uuid).value).toBe(whatsappUrl);

        // Every non-WhatsApp channel received an empty backend webhook_url and must
        // not fabricate a URL on the client.
        for (const inbox of [
            EMAIL_INBOX_ALL_CHANNELS,
            LIVECHAT_INBOX_ALL_CHANNELS,
            META_INBOX_ALL_CHANNELS,
            MERCADOLIBRE_INBOX_ALL_CHANNELS,
        ]) {
            expect(inbox.webhook_url).toBe('');
            expect(webhookInputFor(inbox.uuid).value).toBe('');
        }

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });

    it('does not derive a WhatsApp webhook_url for non-WhatsApp channels even when a tenant uuid exists', () => {
        render(<InboxesIndex {...makeProps(ALL_CHANNEL_INBOXES)} />);

        // The client-side getInboxWebhookUrl fallback must only ever synthesize a
        // webhook path for WhatsApp; non-WhatsApp rows stay empty despite an active tenant.
        for (const inbox of [
            EMAIL_INBOX_ALL_CHANNELS,
            LIVECHAT_INBOX_ALL_CHANNELS,
            META_INBOX_ALL_CHANNELS,
            MERCADOLIBRE_INBOX_ALL_CHANNELS,
        ]) {
            const value = webhookInputFor(inbox.uuid).value;
            expect(value).not.toContain('/webhooks/');
            expect(value).toBe('');
        }

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });

    it('renders all five channels with backend-shaped props and boolean has_secret', () => {
        render(<InboxesIndex {...makeProps(ALL_CHANNEL_INBOXES)} />);

        const listSection = screen.getByRole('region', { name: 'Tenant inboxes' });

        for (const inbox of ALL_CHANNEL_INBOXES) {
            expect(within(listSection).getByText(inbox.name)).toBeTruthy();
        }

        // has_secret is a boolean on the backend; every fixture inbox has a secret.
        for (const inbox of ALL_CHANNEL_INBOXES) {
            expect(typeof inbox.has_secret).toBe('boolean');
            expect(inbox.has_secret).toBe(true);
        }

        // whatsapp_config is present only for the WhatsApp (external-config) channel.
        expect(WHATSAPP_INBOX_ALL_CHANNELS.whatsapp_config).not.toBeNull();
        for (const inbox of [
            EMAIL_INBOX_ALL_CHANNELS,
            LIVECHAT_INBOX_ALL_CHANNELS,
            META_INBOX_ALL_CHANNELS,
            MERCADOLIBRE_INBOX_ALL_CHANNELS,
        ]) {
            expect(inbox.whatsapp_config ?? null).toBeNull();
        }

        // WhatsApp public config renders; secrets stay masked as "Configured".
        expect(within(listSection).getByText('700800900')).toBeTruthy();
        expect(within(listSection).getByText('v22.0')).toBeTruthy();

        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });
});
