import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { mockReload, mockUsePage, mockUpdateUserLocale, mockUpdatePresenceAvailability } = vi.hoisted(() => ({
    mockReload: vi.fn(),
    mockUsePage: vi.fn(),
    mockUpdateUserLocale: vi.fn(),
    mockUpdatePresenceAvailability: vi.fn(),
}));

vi.mock('@inertiajs/react', () => ({
    Head: ({ title }: { title?: string }) => (title ? <title>{title}</title> : null),
    Link: ({
        href,
        children,
        className,
        'aria-current': ariaCurrent,
        onClick,
    }: {
        href: string;
        children: ReactNode;
        className?: string;
        'aria-current'?: 'page' | undefined;
        onClick?: () => void;
    }) => (
        <a href={href} className={className} aria-current={ariaCurrent} onClick={onClick}>
            {children}
        </a>
    ),
    Form: ({
        action,
        method,
        children,
    }: {
        action: string;
        method: string;
        children: (state: { processing: boolean }) => ReactNode;
    }) => (
        <form action={action} method={method}>
            {children({ processing: false })}
        </form>
    ),
    router: {
        reload: mockReload,
    },
    usePage: mockUsePage,
}));

vi.mock('@/i18n', async (importOriginal) => {
    const actual = await importOriginal<typeof import('@/i18n')>();
    return {
        ...actual,
        updateUserLocale: mockUpdateUserLocale,
    };
});

vi.mock('@/lib/presence', () => ({
    updatePresenceAvailability: mockUpdatePresenceAvailability,
}));

vi.mock('@/components/TenantSwitcher', () => ({
    TenantSwitcher: () => <div data-testid="tenant-switcher">TenantSwitcher</div>,
}));

import { t } from '@/i18n';
import { AppLayout } from './AppLayout';

function setPage(overrides: { url?: string; props?: Record<string, unknown> } = {}) {
    mockUsePage.mockReturnValue({
        url: overrides.url ?? '/dashboard',
        props: overrides.props ?? {},
    });
}

describe('AppLayout (UNIT004)', () => {
    beforeEach(() => {
        vi.clearAllMocks();
        setPage();
    });

    afterEach(() => {
        cleanup();
    });

    it('falls back safely when shared props are missing', () => {
        setPage({ url: '/dashboard', props: {} });

        render(
            <AppLayout>
                <div>Page body</div>
            </AppLayout>,
        );

        expect(screen.getByText('KRM Desk')).toBeTruthy();
        expect(screen.getByText('Page body')).toBeTruthy();

        const availabilityButton = screen.getByRole('button', { name: t('es', 'availability.label') });
        expect(availabilityButton.textContent).toContain(t('es', 'availability.offline'));

        const localeButton = screen.getByRole('button', { name: t('es', 'locale.label') });
        expect(localeButton.textContent).toContain('es');
    });

    it('falls back to default locale (es) and availability (offline) for invalid values', () => {
        setPage({
            url: '/inboxes',
            props: {
                locale: 'fr',
                membership: { availability: 'busy' },
                supported_locales: ['invalid'],
            },
        });

        render(
            <AppLayout>
                <div>Content</div>
            </AppLayout>,
        );

        expect(screen.getByRole('button', { name: t('es', 'locale.label') }).textContent).toContain('es');
        expect(screen.getByRole('button', { name: t('es', 'availability.label') }).textContent).toContain(
            t('es', 'availability.offline'),
        );
    });

    it('prefers controlled availability prop over membership availability', () => {
        setPage({
            url: '/conversations',
            props: {
                locale: 'en',
                membership: { availability: 'offline' },
            },
        });

        render(
            <AppLayout availability="online" connectionStatus="connected">
                <div>Inbox view</div>
            </AppLayout>,
        );

        expect(screen.getByRole('button', { name: t('en', 'availability.label') }).textContent).toContain(
            t('en', 'availability.online'),
        );
    });

    it('applies fullHeight layout classes when fullHeight is true', () => {
        const { container } = render(
            <AppLayout fullHeight>
                <div>Split pane</div>
            </AppLayout>,
        );

        const root = container.firstElementChild as HTMLElement;
        expect(root.className).toContain('flex');
        expect(root.className).toContain('h-dvh');
        expect(root.className).toContain('flex-col');
        expect(root.className).toContain('overflow-hidden');

        const main = screen.getByRole('main');
        expect(main.className).toContain('flex');
        expect(main.className).toContain('min-h-0');
        expect(main.className).toContain('flex-1');
        expect(main.className).toContain('flex-col');
        expect(main.className).toContain('overflow-hidden');
    });

    it('applies standard scrolling layout classes by default', () => {
        const { container } = render(
            <AppLayout>
                <div>Standard page</div>
            </AppLayout>,
        );

        const root = container.firstElementChild as HTMLElement;
        expect(root.className).toContain('min-h-screen');
        expect(root.className).not.toContain('h-dvh');
        expect(root.className).not.toContain('overflow-hidden');

        const main = screen.getByRole('main');
        expect(main.className).toContain('mx-auto');
        expect(main.className).toContain('w-full');
        expect(main.className).toContain('max-w-7xl');
    });

    it('renders responsive navbar classes, localized labels, and accessible controls', () => {
        setPage({
            url: '/conversations/123',
            props: {
                locale: 'en',
                active_tenant: { uuid: 't-1', name: 'Acme Support', logo_url: null },
                auth: { user: { name: 'Jane Agent' } },
                membership: { availability: 'away' },
            },
        });

        render(
            <AppLayout title="Conversations">
                <div>Body</div>
            </AppLayout>,
        );

        expect(screen.getByRole('button', { name: t('en', 'nav.openMenu') }).className).toContain('md:hidden');
        const primaryNav = screen.getByRole('navigation', { name: t('en', 'nav.primary') });
        expect(primaryNav.className).toContain('hidden');
        expect(primaryNav.className).toContain('md:flex');

        const activeLink = screen.getByRole('link', { name: t('en', 'nav.conversations') });
        expect(activeLink.getAttribute('aria-current')).toBe('page');

        expect(screen.getByRole('link', { name: t('en', 'nav.dashboard') }).getAttribute('aria-current')).toBeNull();
        expect(screen.getByRole('button', { name: t('en', 'nav.logout') })).toBeTruthy();

        const switcherWrapper = screen.getByTestId('tenant-switcher').parentElement;
        expect(switcherWrapper?.className).toContain('hidden');
        expect(switcherWrapper?.className).toContain('sm:block');
        expect(screen.getByText('Jane Agent')).toBeTruthy();
    });

    it('renders TenantSwitcher inside the mobile navigation drawer', async () => {
        const user = userEvent.setup();
        setPage({
            url: '/dashboard',
            props: {
                locale: 'en',
                active_tenant: { uuid: 't-1', name: 'Acme Support', logo_url: null },
                tenants: [
                    { uuid: 't-1', name: 'Acme Support', logo_url: null },
                    { uuid: 't-2', name: 'Beta Ops', logo_url: null },
                ],
            },
        });

        render(
            <AppLayout>
                <div>Body</div>
            </AppLayout>,
        );

        await user.click(screen.getByRole('button', { name: t('en', 'nav.openMenu') }));

        const dialog = await screen.findByRole('dialog');
        expect(dialog.querySelector('[data-testid="tenant-switcher"]')).toBeTruthy();
    });
});

describe('AppLayout locale and availability updates (INT001)', () => {
    beforeEach(() => {
        vi.clearAllMocks();
    });

    afterEach(() => {
        cleanup();
    });

    it('reloads only locale prop when POST /locale confirmation succeeds', async () => {
        const user = userEvent.setup();
        setPage({
            url: '/dashboard',
            props: {
                locale: 'es',
                supported_locales: ['es', 'en'],
            },
        });
        mockUpdateUserLocale.mockResolvedValue({ locale: 'en' });

        render(
            <AppLayout>
                <div>Dashboard</div>
            </AppLayout>,
        );

        await user.click(screen.getByRole('button', { name: t('es', 'locale.label') }));
        await user.click(screen.getByRole('menuitem', { name: t('es', 'locale.en') }));

        await waitFor(() => {
            expect(mockUpdateUserLocale).toHaveBeenCalledWith('en');
            expect(mockReload).toHaveBeenCalledWith({ only: ['locale'] });
        });
        expect(screen.queryByRole('alert')).toBeNull();
    });

    it('shows translated locale error alert and does not reload when locale update fails', async () => {
        const user = userEvent.setup();
        setPage({
            url: '/dashboard',
            props: {
                locale: 'en',
                supported_locales: ['es', 'en'],
            },
        });
        mockUpdateUserLocale.mockRejectedValue(new Error('Network error'));

        render(
            <AppLayout>
                <div>Dashboard</div>
            </AppLayout>,
        );

        await user.click(screen.getByRole('button', { name: t('en', 'locale.label') }));
        await user.click(screen.getByRole('menuitem', { name: t('en', 'locale.es') }));

        await waitFor(() => {
            expect(screen.getByRole('alert').textContent).toContain(t('en', 'locale.error'));
        });
        expect(mockReload).not.toHaveBeenCalled();
        expect(screen.getByRole('button', { name: t('en', 'locale.label') }).textContent).toContain('en');
    });

    it('invokes controlled onAvailabilityChange only after availability update succeeds', async () => {
        const user = userEvent.setup();
        const onAvailabilityChange = vi.fn();
        setPage({
            url: '/dashboard',
            props: {
                locale: 'en',
                membership: { availability: 'offline' },
            },
        });
        mockUpdatePresenceAvailability.mockResolvedValue({
            availability: 'online',
            last_active_at: '2026-12-31T21:00:00Z',
        });

        render(
            <AppLayout availability="offline" onAvailabilityChange={onAvailabilityChange}>
                <div>Dashboard</div>
            </AppLayout>,
        );

        await user.click(screen.getByRole('button', { name: t('en', 'availability.label') }));
        await user.click(screen.getByRole('menuitem', { name: t('en', 'availability.online') }));

        await waitFor(() => {
            expect(mockUpdatePresenceAvailability).toHaveBeenCalledWith('online');
            expect(onAvailabilityChange).toHaveBeenCalledWith('online');
        });
    });

    it('preserves confirmed availability state when availability update fails', async () => {
        const user = userEvent.setup();
        const onAvailabilityChange = vi.fn();
        setPage({
            url: '/dashboard',
            props: {
                locale: 'en',
                membership: { availability: 'away' },
            },
        });
        mockUpdatePresenceAvailability.mockResolvedValue(null);

        render(
            <AppLayout availability="away" onAvailabilityChange={onAvailabilityChange}>
                <div>Dashboard</div>
            </AppLayout>,
        );

        await user.click(screen.getByRole('button', { name: t('en', 'availability.label') }));
        await user.click(screen.getByRole('menuitem', { name: t('en', 'availability.online') }));

        await waitFor(() => {
            expect(mockUpdatePresenceAvailability).toHaveBeenCalledWith('online');
        });
        expect(onAvailabilityChange).not.toHaveBeenCalled();
        expect(screen.getByRole('button', { name: t('en', 'availability.label') }).textContent).toContain(
            t('en', 'availability.away'),
        );
    });

    it('updates local availability in uncontrolled mode after confirmation and preserves previous state on failure', async () => {
        const user = userEvent.setup();
        setPage({
            url: '/dashboard',
            props: {
                locale: 'en',
                membership: { availability: 'offline' },
            },
        });
        mockUpdatePresenceAvailability.mockResolvedValueOnce({
            availability: 'online',
            last_active_at: '2026-12-31T21:00:00Z',
        });

        render(
            <AppLayout>
                <div>Dashboard</div>
            </AppLayout>,
        );

        expect(screen.getByRole('button', { name: t('en', 'availability.label') }).textContent).toContain(
            t('en', 'availability.offline'),
        );

        await user.click(screen.getByRole('button', { name: t('en', 'availability.label') }));
        await user.click(screen.getByRole('menuitem', { name: t('en', 'availability.online') }));

        await waitFor(() => {
            expect(mockUpdatePresenceAvailability).toHaveBeenCalledWith('online');
            expect(screen.getByRole('button', { name: t('en', 'availability.label') }).textContent).toContain(
                t('en', 'availability.online'),
            );
        });

        mockUpdatePresenceAvailability.mockResolvedValueOnce(null);

        await user.click(screen.getByRole('button', { name: t('en', 'availability.label') }));
        await user.click(screen.getByRole('menuitem', { name: t('en', 'availability.away') }));

        await waitFor(() => {
            expect(mockUpdatePresenceAvailability).toHaveBeenCalledWith('away');
        });
        expect(screen.getByRole('button', { name: t('en', 'availability.label') }).textContent).toContain(
            t('en', 'availability.online'),
        );
    });
});
