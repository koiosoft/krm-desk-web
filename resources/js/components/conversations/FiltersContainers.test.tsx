import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { FiltersSheet } from '@/components/conversations/FiltersSheet';
import { FiltersSidebar } from '@/components/conversations/FiltersSidebar';
import { InboxScopeRibbon } from '@/components/conversations/InboxScopeRibbon';
import type { SelectableInbox } from '@/lib/conversation-utils';
import type { Agent, ConversationFilters } from '@/types';

afterEach(() => {
    cleanup();
});

const INBOXES: SelectableInbox[] = [
    {
        uuid: 'wa-1',
        name: 'WhatsApp Sales',
        channel: 'whatsapp',
        category: 'sales',
        is_active: true,
        deleted_at: null,
        open_count: 14,
    },
    {
        uuid: 'em-1',
        name: 'Email Support',
        channel: 'email',
        category: 'support',
        is_active: true,
        deleted_at: null,
        open_count: 3,
    },
];

const AGENTS: Agent[] = [{ uuid: 'agent-1', display_name: 'Alice', kind: 'human', is_active: true }];

const BASE_APPLIED: ConversationFilters = {
    category: 'billing',
    status: 'open',
    assigned_agent_uuid: null,
    tab: 'mine',
    q: 'refund',
};

describe('FiltersSidebar (UNIT004)', () => {
    it('renders nothing when closed and renders accessible landmark with Apply and Escape close when open', () => {
        const onClose = vi.fn();
        const onApply = vi.fn();
        const onClearPanelFilters = vi.fn();

        const { rerender } = render(
            <FiltersSidebar
                open={false}
                onClose={onClose}
                onApply={onApply}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={onClearPanelFilters}
                matchingCount={18}
            />,
        );

        expect(screen.queryByTestId('filters-sidebar')).toBeNull();

        rerender(
            <FiltersSidebar
                open
                onClose={onClose}
                onApply={onApply}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={onClearPanelFilters}
                matchingCount={18}
            />,
        );

        expect(screen.getByRole('complementary', { name: 'Filters' })).toBeTruthy();
        expect(screen.getByTestId('drawer-footer-count').textContent).toBe('18 matching');

        // Edit category draft without applying yet
        fireEvent.change(screen.getByLabelText(/category/i), { target: { value: 'sales' } });
        expect(onApply).not.toHaveBeenCalled();

        // Explicit Apply sends updated draft
        fireEvent.click(screen.getByRole('button', { name: 'Apply filters' }));
        expect(onApply).toHaveBeenCalledTimes(1);
        expect(onApply).toHaveBeenLastCalledWith(
            expect.objectContaining({
                category: 'sales',
                tab: 'mine',
                q: 'refund',
            }),
        );

        // Escape calls onClose
        fireEvent.keyDown(window, { key: 'Escape' });
        expect(onClose).toHaveBeenCalledTimes(1);

        // Clear all resets draft while preserving tab and q and invokes onClearPanelFilters
        fireEvent.click(screen.getByTestId('clear-all-filters-btn'));
        expect(onClearPanelFilters).toHaveBeenCalledTimes(1);
        expect((screen.getByLabelText(/category/i) as HTMLInputElement).value).toBe('');
    });
});

describe('FiltersSheet (UNIT004 & UNIT005)', () => {
    it('syncs draft on appliedFilters change and reopening, and updates mobile CTA labels by draft state', () => {
        const onOpenChange = vi.fn();
        const onConfirm = vi.fn();
        const onClearPanelFilters = vi.fn();

        const { rerender } = render(
            <FiltersSheet
                open
                onOpenChange={onOpenChange}
                onConfirm={onConfirm}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={onClearPanelFilters}
                matchingCount={9}
            />,
        );

        // Unchanged draft with matchingCount
        const cta = screen.getByTestId('sheet-apply-btn');
        expect(cta.textContent).toBe('Show 9 threads');

        // Unchanged draft without matchingCount
        rerender(
            <FiltersSheet
                open
                onOpenChange={onOpenChange}
                onConfirm={onConfirm}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={onClearPanelFilters}
            />,
        );
        expect(screen.getByTestId('sheet-apply-btn').textContent).toBe('Show threads');

        // Normalized-equivalent draft (whitespace around category) stays unchanged semantically
        fireEvent.change(screen.getByLabelText(/category/i), { target: { value: '  billing  ' } });
        expect(screen.getByTestId('sheet-apply-btn').textContent).toBe('Show threads');

        // Confirming an unchanged draft is a no-op (closes sheet without calling onConfirm)
        fireEvent.click(screen.getByTestId('sheet-apply-btn'));
        expect(onConfirm).toHaveBeenCalledTimes(0);
        expect(onOpenChange).toHaveBeenLastCalledWith(false);
        onOpenChange.mockClear();

        // Pending draft switches CTA to Apply filters
        fireEvent.change(screen.getByLabelText(/category/i), { target: { value: 'vip' } });
        expect(screen.getByTestId('sheet-apply-btn').textContent).toBe('Apply filters');

        // Confirm invokes onConfirm and closes sheet
        fireEvent.click(screen.getByTestId('sheet-apply-btn'));
        expect(onConfirm).toHaveBeenCalledTimes(1);
        expect(onConfirm).toHaveBeenLastCalledWith(
            expect.objectContaining({
                category: 'vip',
                tab: 'mine',
                q: 'refund',
            }),
        );
        expect(onOpenChange).toHaveBeenLastCalledWith(false);

        // appliedFilters identity change resyncs draft
        rerender(
            <FiltersSheet
                open
                onOpenChange={onOpenChange}
                onConfirm={onConfirm}
                appliedFilters={{ ...BASE_APPLIED, category: 'support' }}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={onClearPanelFilters}
                matchingCount={4}
            />,
        );
        expect((screen.getByLabelText(/category/i) as HTMLInputElement).value).toBe('support');
        expect(screen.getByTestId('sheet-apply-btn').textContent).toBe('Show 4 threads');
    });
});

describe('FiltersSidebar + InboxScopeRibbon ID isolation (UNIT006)', () => {
    it('keeps all DOM IDs unique and never uses inbox-scope-* IDs inside the panel', () => {
        render(
            <div>
                <InboxScopeRibbon
                    inboxes={INBOXES}
                    selectedInboxUuids={['wa-1']}
                    filteredTotal={14}
                    locale="en"
                    onToggleInbox={vi.fn()}
                    onClearInboxes={vi.fn()}
                />
                <FiltersSidebar
                    open
                    onClose={vi.fn()}
                    onApply={vi.fn()}
                    appliedFilters={BASE_APPLIED}
                    inboxes={INBOXES}
                    agents={AGENTS}
                    locale="en"
                    onClearPanelFilters={vi.fn()}
                />
            </div>,
        );

        const allWithIds = Array.from(document.querySelectorAll('[id]'));
        const ids = allWithIds.map((el) => el.id);
        const uniqueIds = new Set(ids);
        expect(ids.length).toBe(uniqueIds.size);

        const sidebar = screen.getByTestId('filters-sidebar');
        const sidebarIds = Array.from(sidebar.querySelectorAll('[id]')).map((el) => el.id);
        expect(sidebarIds.some((id) => id.startsWith('inbox-scope-'))).toBe(false);
    });
});
