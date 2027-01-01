import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import type { ConnectionStatus } from 'laravel-echo';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createTranslator } from '@/i18n';
import type { ConversationTab, ConversationTabCounts } from '@/types/conversation';
import { ConversationsToolbar, type ConversationsToolbarProps } from './ConversationsToolbar';

const t = createTranslator('en');

const defaultTabCounts: ConversationTabCounts = {
    open: 12,
    unassigned: 4,
    mine: 7,
    closed: 23,
};

function renderToolbar(overrides: Partial<ConversationsToolbarProps> = {}) {
    const props: ConversationsToolbarProps = {
        activeTab: 'open',
        tabCounts: defaultTabCounts,
        searchQuery: '',
        activeFilterCount: 0,
        connectionStatus: 'connected',
        locale: 'en',
        onTabChange: vi.fn(),
        onSearchChange: vi.fn(),
        onToggleFilters: vi.fn(),
        onClearFilters: vi.fn(),
        ...overrides,
    };

    return {
        ...render(<ConversationsToolbar {...props} />),
        props,
    };
}

describe('ConversationsToolbar', () => {
    beforeEach(() => {
        vi.useFakeTimers();
    });

    afterEach(() => {
        cleanup();
        vi.useRealTimers();
    });

    it('renders queue tabs with supplied counts, marks active tab, and invokes onTabChange', () => {
        const onTabChange = vi.fn();
        renderToolbar({ activeTab: 'unassigned', tabCounts: defaultTabCounts, onTabChange });

        const openTab = screen.getByRole('tab', { name: new RegExp(t('conversations.tabs.open')) });
        const unassignedTab = screen.getByRole('tab', {
            name: new RegExp(t('conversations.tabs.unassigned')),
        });
        const mineTab = screen.getByRole('tab', { name: new RegExp(t('conversations.tabs.mine')) });
        const closedTab = screen.getByRole('tab', { name: new RegExp(t('conversations.tabs.closed')) });

        expect(openTab.getAttribute('aria-selected')).toBe('false');
        expect(unassignedTab.getAttribute('aria-selected')).toBe('true');
        expect(mineTab.getAttribute('aria-selected')).toBe('false');
        expect(closedTab.getAttribute('aria-selected')).toBe('false');

        expect(openTab.textContent).toContain('12');
        expect(unassignedTab.textContent).toContain('4');
        expect(mineTab.textContent).toContain('7');
        expect(closedTab.textContent).toContain('23');

        const tabs: ConversationTab[] = ['open', 'unassigned', 'mine', 'closed'];
        for (const tabKey of tabs) {
            const tabEl = screen.getByRole('tab', {
                name: new RegExp(t(`conversations.tabs.${tabKey}`)),
            });
            fireEvent.click(tabEl);
        }

        expect(onTabChange).toHaveBeenCalledTimes(4);
        expect(onTabChange.mock.calls.map(([arg]) => arg)).toEqual(tabs);
    });

    it('falls back to 0 for missing tab counts', () => {
        renderToolbar({ tabCounts: undefined });

        const tabs: ConversationTab[] = ['open', 'unassigned', 'mine', 'closed'];
        for (const tabKey of tabs) {
            const tabEl = screen.getByRole('tab', {
                name: new RegExp(t(`conversations.tabs.${tabKey}`)),
            });
            expect(tabEl.textContent).toContain('0');
        }
    });

    it('displays the activeFilterCount badge and clear-filters button when activeFilterCount > 0', () => {
        const onToggleFilters = vi.fn();
        const onClearFilters = vi.fn();

        const { rerender } = render(
            <ConversationsToolbar
                activeTab="open"
                tabCounts={defaultTabCounts}
                searchQuery=""
                activeFilterCount={0}
                locale="en"
                onTabChange={vi.fn()}
                onSearchChange={vi.fn()}
                onToggleFilters={onToggleFilters}
                onClearFilters={onClearFilters}
            />,
        );

        const openFiltersBtn = screen.getByRole('button', { name: t('conversations.filters.open') });
        expect(openFiltersBtn).toBeTruthy();
        expect(openFiltersBtn.textContent).not.toContain('3');
        expect(screen.queryByRole('button', { name: t('conversations.filters.clear') })).toBeNull();

        rerender(
            <ConversationsToolbar
                activeTab="open"
                tabCounts={defaultTabCounts}
                searchQuery=""
                activeFilterCount={3}
                locale="en"
                onTabChange={vi.fn()}
                onSearchChange={vi.fn()}
                onToggleFilters={onToggleFilters}
                onClearFilters={onClearFilters}
            />,
        );

        const activeFiltersBtn = screen.getByRole('button', {
            name: t('conversations.filters.activeCount', { count: '3' }),
        });
        expect(activeFiltersBtn.textContent).toContain('3');

        fireEvent.click(activeFiltersBtn);
        expect(onToggleFilters).toHaveBeenCalledTimes(1);

        const clearFiltersBtn = screen.getByRole('button', { name: t('conversations.filters.clear') });
        fireEvent.click(clearFiltersBtn);
        expect(onClearFilters).toHaveBeenCalledTimes(1);
    });

    it('debounces search input changes with a 300ms delay', () => {
        const onSearchChange = vi.fn();
        renderToolbar({ onSearchChange });

        const input = screen.getByRole('searchbox', {
            name: t('conversations.filters.searchPlaceholder'),
        });

        fireEvent.change(input, { target: { value: 'invoice' } });
        expect(onSearchChange).not.toHaveBeenCalled();

        act(() => {
            vi.advanceTimersByTime(299);
        });
        expect(onSearchChange).not.toHaveBeenCalled();

        act(() => {
            vi.advanceTimersByTime(1);
        });
        expect(onSearchChange).toHaveBeenCalledTimes(1);
        expect(onSearchChange).toHaveBeenCalledWith('invoice');
    });

    it('submits search immediately on Enter and cancels pending debounce', () => {
        const onSearchChange = vi.fn();
        renderToolbar({ onSearchChange });

        const input = screen.getByRole('searchbox', {
            name: t('conversations.filters.searchPlaceholder'),
        });

        fireEvent.change(input, { target: { value: 'urgent' } });
        fireEvent.keyDown(input, { key: 'Enter' });

        expect(onSearchChange).toHaveBeenCalledTimes(1);
        expect(onSearchChange).toHaveBeenCalledWith('urgent');

        act(() => {
            vi.advanceTimersByTime(500);
        });
        expect(onSearchChange).toHaveBeenCalledTimes(1);
    });

    it('clears search immediately and cancels pending debounce', () => {
        const onSearchChange = vi.fn();
        renderToolbar({ searchQuery: 'initial', onSearchChange });

        const input = screen.getByRole('searchbox', {
            name: t('conversations.filters.searchPlaceholder'),
        }) as HTMLInputElement;

        fireEvent.change(input, { target: { value: 'updated' } });
        expect(onSearchChange).not.toHaveBeenCalled();

        const clearSearchBtn = screen.getByRole('button', {
            name: t('conversations.filters.clearSearch'),
        });
        fireEvent.click(clearSearchBtn);

        expect(input.value).toBe('');
        expect(onSearchChange).toHaveBeenCalledTimes(1);
        expect(onSearchChange).toHaveBeenCalledWith('');

        act(() => {
            vi.advanceTimersByTime(500);
        });
        expect(onSearchChange).toHaveBeenCalledTimes(1);
    });

    it('cancels pending search debounce when clearing filters from empty searchQuery', () => {
        const onSearchChange = vi.fn();
        const onClearFilters = vi.fn();
        renderToolbar({
            searchQuery: '',
            activeFilterCount: 2,
            onSearchChange,
            onClearFilters,
        });

        const input = screen.getByRole('searchbox', {
            name: t('conversations.filters.searchPlaceholder'),
        });

        fireEvent.change(input, { target: { value: 'pending-filter-clear' } });

        const clearSearchBtn = screen.getByRole('button', {
            name: t('conversations.filters.clearSearch'),
        });
        const clearFiltersBtn = screen.getByRole('button', {
            name: t('conversations.filters.clear'),
        });
        expect(clearSearchBtn.getAttribute('aria-label')).not.toBe(clearFiltersBtn.getAttribute('aria-label'));

        fireEvent.click(clearFiltersBtn);
        expect(onClearFilters).toHaveBeenCalledTimes(1);

        act(() => {
            vi.advanceTimersByTime(500);
        });
        expect(onSearchChange).not.toHaveBeenCalled();
    });

    it('cancels pending search debounce when switching tabs', () => {
        const onSearchChange = vi.fn();
        const onTabChange = vi.fn();
        renderToolbar({ onSearchChange, onTabChange });

        const input = screen.getByRole('searchbox', {
            name: t('conversations.filters.searchPlaceholder'),
        });

        fireEvent.change(input, { target: { value: 'pending-query' } });
        const mineTab = screen.getByRole('tab', { name: new RegExp(t('conversations.tabs.mine')) });
        fireEvent.click(mineTab);

        expect(onTabChange).toHaveBeenCalledWith('mine');

        act(() => {
            vi.advanceTimersByTime(500);
        });
        expect(onSearchChange).not.toHaveBeenCalled();
    });

    it('cancels pending search debounce on unmount', () => {
        const onSearchChange = vi.fn();
        const { unmount } = renderToolbar({ onSearchChange });

        const input = screen.getByRole('searchbox', {
            name: t('conversations.filters.searchPlaceholder'),
        });

        fireEvent.change(input, { target: { value: 'unmount-query' } });
        unmount();

        act(() => {
            vi.advanceTimersByTime(500);
        });
        expect(onSearchChange).not.toHaveBeenCalled();
    });

    describe('connection status warning banner', () => {
        const warningCases: { status: ConnectionStatus; messageKey: Parameters<typeof t>[0] }[] = [
            { status: 'disconnected', messageKey: 'conversations.reconnect.disconnected' },
            { status: 'reconnecting', messageKey: 'conversations.reconnect.reconnecting' },
            { status: 'failed', messageKey: 'conversations.reconnect.failed' },
        ];

        it.each(warningCases)('shows warning banner for "$status"', ({ status, messageKey }) => {
            renderToolbar({ connectionStatus: status });

            const banner = screen.getByRole('status');
            expect(banner.getAttribute('aria-live')).toBe('polite');
            expect(banner.textContent).toContain(t(messageKey));
        });

        const hiddenCases: (ConnectionStatus | undefined)[] = [undefined, 'connecting', 'connected'];

        it.each(hiddenCases)('hides warning banner for %s', (status) => {
            renderToolbar({ connectionStatus: status });

            expect(screen.queryByRole('status')).toBeNull();
        });
    });

    it('applies responsive layout with Filters before Search and horizontally scrollable tablist', () => {
        renderToolbar({ activeFilterCount: 2 });

        const searchInput = screen.getByRole('searchbox', {
            name: t('conversations.filters.searchPlaceholder'),
        });
        const filterBtn = screen.getByRole('button', {
            name: t('conversations.filters.activeCount', { count: '2' }),
        });

        // Filters button must precede the Search input in DOM order (mobile-first ordering).
        expect(filterBtn.compareDocumentPosition(searchInput) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(
            Node.DOCUMENT_POSITION_FOLLOWING,
        );

        const searchContainer = searchInput.parentElement;
        expect(searchContainer?.classList.contains('min-w-0')).toBe(true);
        expect(searchContainer?.classList.contains('order-2')).toBe(true);
        expect(searchContainer?.classList.contains('flex-1')).toBe(true);
        expect(searchContainer?.classList.contains('md:order-3')).toBe(true);

        const toolbarRow = searchContainer?.parentElement;
        expect(toolbarRow?.classList.contains('flex')).toBe(true);
        expect(toolbarRow?.classList.contains('flex-wrap')).toBe(true);
        expect(toolbarRow?.classList.contains('items-center')).toBe(true);
        expect(toolbarRow?.classList.contains('md:flex-nowrap')).toBe(true);
        expect(toolbarRow?.classList.contains('md:justify-between')).toBe(true);

        expect(filterBtn.classList.contains('shrink-0')).toBe(true);
        const filterLabel = filterBtn.querySelector('span');
        expect(filterLabel?.classList.contains('hidden')).toBe(true);
        expect(filterLabel?.classList.contains('sm:inline')).toBe(true);

        const clearFiltersBtn = screen.getByRole('button', {
            name: t('conversations.filters.clear'),
        });
        expect(clearFiltersBtn.classList.contains('hidden')).toBe(true);
        expect(clearFiltersBtn.classList.contains('sm:inline-flex')).toBe(true);

        const tablist = screen.getByRole('tablist', { name: t('conversations.tabs.label') });
        expect(tablist.classList.contains('flex')).toBe(true);
        expect(tablist.classList.contains('overflow-x-auto')).toBe(true);

        const openTab = screen.getByRole('tab', { name: new RegExp(t('conversations.tabs.open')) });
        expect(openTab.classList.contains('shrink-0')).toBe(true);
        expect(openTab.classList.contains('whitespace-nowrap')).toBe(true);
    });
});
