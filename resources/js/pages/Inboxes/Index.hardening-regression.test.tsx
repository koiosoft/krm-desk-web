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
