/**
 * UIT002 — Inboxes/Index additive locale and inbox-count props tests.
 *
 * Renders resources/js/pages/Inboxes/Index.tsx with additive locale,
 * supported_locales, and inbox count props (open_count, unread_count,
 * open_conversations_count, including 0). Asserts clean rendering without
 * console errors using local test types and narrow casts without `any`.
 */
import { cleanup, render, screen } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Inbox, InboxFlashData, PageProps, TenantSummary } from '@/types';

const { mockPageState } = vi.hoisted(() => ({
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
            post: vi.fn(),
            delete: vi.fn(),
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
                    if (typeof keyOrValues === 'object' && keyOrValues !== null) {
                        setDataState(keyOrValues);
                        return;
                    }
                    setDataState((prev) => ({ ...prev, [keyOrValues]: value }));
                },
                post: vi.fn(),
                put: vi.fn(),
                transform: vi.fn(),
                clearErrors: vi.fn(),
                setError: vi.fn(),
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
// Local additive test types (no `any`)
// ---------------------------------------------------------------------------

type AdditiveInbox = Inbox & {
    open_count?: number;
    unread_count?: number;
    open_conversations_count?: number;
};

interface AdditiveInboxesPageProps extends PageProps {
    locale?: string;
    supported_locales?: string[];
    inboxes?: AdditiveInbox[];
}

// ---------------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------------

const TENANT: TenantSummary = {
    uuid: '01950000-0000-7000-8000-000000000010',
    name: 'Locale Tenant',
    slug: 'locale-tenant',
    brand_primary: '#0f172a',
    brand_accent: '#38bdf8',
    logo_url: null,
};

const INBOX_WITH_ZERO_COUNT: AdditiveInbox = {
    uuid: '01950000-0000-7000-8000-000000000110',
    name: 'Email General',
    channel: 'email',
    category: 'support',
    from_address: 'support@example.test',
    from_name_template: '',
    reply_to_address: '',
    is_active: true,
    has_secret: false,
    webhook_url: `/webhooks/email/${TENANT.uuid}/01950000-0000-7000-8000-000000000110`,
    open_count: 0,
    unread_count: 0,
    open_conversations_count: 0,
    created_at: '2026-12-30T10:00:00Z',
    updated_at: '2026-12-30T10:00:00Z',
};

const INBOX_WITH_COUNTS: AdditiveInbox = {
    uuid: '01950000-0000-7000-8000-000000000111',
    name: 'WhatsApp Sales',
    channel: 'whatsapp',
    category: 'sales',
    from_address: '',
    from_name_template: '',
    reply_to_address: '',
    is_active: true,
    has_secret: true,
    webhook_url: `/webhooks/whatsapp/${TENANT.uuid}/01950000-0000-7000-8000-000000000111`,
    whatsapp_config: {
        phone_number_id: '15559876543',
        waba_id: '100200300400500',
        api_version: 'v21.0',
        has_access_token: true,
        has_verify_token: true,
        has_app_secret: true,
    },
    open_count: 7,
    unread_count: 2,
    open_conversations_count: 7,
    created_at: '2026-12-30T10:00:00Z',
    updated_at: '2026-12-30T10:00:00Z',
};

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('Inboxes/Index additive props', () => {
    let consoleErrorSpy: ReturnType<typeof vi.spyOn>;

    beforeEach(() => {
        consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    });

    afterEach(() => {
        cleanup();
        consoleErrorSpy.mockRestore();
        vi.clearAllMocks();
    });

    it('renders cleanly with additive locale and inbox count props without console errors', () => {
        const props: AdditiveInboxesPageProps = {
            name: 'Inboxes',
            auth: { user: { name: 'Admin User', email: 'admin@example.test' } },
            active_tenant: TENANT,
            tenants: [TENANT],
            membership: { role: 'owner', availability: 'online', last_active_at: null },
            status: null,
            locale: 'es',
            supported_locales: ['en', 'es'],
            inboxes: [INBOX_WITH_ZERO_COUNT, INBOX_WITH_COUNTS],
        };

        render(<InboxesIndex {...(props as unknown as PageProps & { inboxes: Inbox[] })} />);

        expect(screen.getByText('Email General')).toBeTruthy();
        expect(screen.getByText('WhatsApp Sales')).toBeTruthy();
        expect(consoleErrorSpy).not.toHaveBeenCalled();
    });
});
