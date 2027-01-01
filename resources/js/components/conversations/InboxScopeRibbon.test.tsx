// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { ConversationInbox } from '@/types';

import { InboxScopeRibbon } from './InboxScopeRibbon';

afterEach(() => {
    cleanup();
});

const SAMPLE_INBOXES: ConversationInbox[] = [
    {
        uuid: 'inbox-1',
        name: 'WhatsApp Support',
        channel: 'whatsapp',
        category: 'support',
        is_active: true,
        deleted_at: null,
        open_count: 12,
    },
    {
        uuid: 'inbox-2',
        name: 'Instagram Sales',
        channel: 'meta',
        category: 'sales',
        is_active: true,
        deleted_at: null,
        open_count: 5,
    },
    {
        uuid: 'inbox-3',
        name: 'MercadoLibre Orders',
        channel: 'mercadolibre',
        category: 'support',
        is_active: true,
        deleted_at: null,
        open_count: 8,
    },
    {
        uuid: 'inbox-4',
        name: 'Live Chat Web',
        channel: 'livechat',
        category: 'support',
        is_active: true,
        deleted_at: null,
        open_count: 3,
    },
    {
        uuid: 'inbox-5',
        name: 'Billing Email',
        channel: 'email',
        category: 'billing',
        is_active: true,
        deleted_at: null,
        open_count: 0,
    },
];

function renderRibbon(props: Partial<Parameters<typeof InboxScopeRibbon>[0]> = {}) {
    const onToggleInbox = props.onToggleInbox ?? vi.fn();
    const onClearInboxes = props.onClearInboxes ?? vi.fn();

    const utils = render(
        <InboxScopeRibbon
            inboxes={SAMPLE_INBOXES}
            selectedInboxUuids={[]}
            filteredTotal={28}
            locale="en"
            onToggleInbox={onToggleInbox}
            onClearInboxes={onClearInboxes}
            {...props}
        />,
    );

    return { ...utils, onToggleInbox, onClearInboxes };
}

describe('InboxScopeRibbon', () => {
    it('renders the All inboxes trigger and filteredTotal when zero inboxes are selected', () => {
        const { container } = renderRibbon({ selectedInboxUuids: [], filteredTotal: 42 });

        expect(screen.getByRole('region', { name: 'Inbox scope' })).toBeTruthy();

        const trigger = container.querySelector('[data-slot="inbox-scope-trigger"]');
        expect(trigger).not.toBeNull();
        expect(trigger?.textContent).toContain('All inboxes');

        expect(container.querySelectorAll('[data-slot="inbox-scope-pill"]')).toHaveLength(0);
        expect(container.querySelector('[data-slot="inbox-overflow-mobile"]')).toBeNull();
        expect(container.querySelector('[data-slot="inbox-overflow-desktop"]')).toBeNull();

        const totalBadge = container.querySelector('[data-slot="inbox-filtered-total"]');
        expect(totalBadge?.textContent).toBe('42');
    });

    it('renders 1 selected pill with no overflow triggers and an accessible chevron trigger', () => {
        const { container } = renderRibbon({ selectedInboxUuids: ['inbox-1'] });

        const pills = container.querySelectorAll('[data-slot="inbox-scope-pill"]');
        expect(pills).toHaveLength(1);
        expect(pills[0]?.className).toContain('inline-flex');
        expect(pills[0]?.className).not.toContain('hidden');

        expect(container.querySelector('[data-slot="inbox-overflow-mobile"]')).toBeNull();
        expect(container.querySelector('[data-slot="inbox-overflow-desktop"]')).toBeNull();

        const trigger = container.querySelector('[data-slot="inbox-scope-trigger"]');
        expect(trigger).not.toBeNull();
        expect(trigger?.getAttribute('aria-label')).toBe('Channels and inboxes');
    });

    it('renders 2 selected pills with responsive classes and mobile overflow +1 only', () => {
        const { container } = renderRibbon({ selectedInboxUuids: ['inbox-1', 'inbox-2'] });

        const pills = container.querySelectorAll('[data-slot="inbox-scope-pill"]');
        expect(pills).toHaveLength(2);
        expect(pills[0]?.className).toContain('inline-flex');
        expect(pills[1]?.className).toContain('hidden md:inline-flex');

        const mobileOverflow = container.querySelector('[data-slot="inbox-overflow-mobile"]');
        expect(mobileOverflow?.textContent).toBe('+1');
        expect(container.querySelector('[data-slot="inbox-overflow-desktop"]')).toBeNull();
    });

    it('renders 3 selected pills with mobile overflow +2 and no desktop overflow', () => {
        const { container } = renderRibbon({
            selectedInboxUuids: ['inbox-1', 'inbox-2', 'inbox-3'],
        });

        const pills = container.querySelectorAll('[data-slot="inbox-scope-pill"]');
        expect(pills).toHaveLength(3);
        expect(pills[0]?.className).toContain('inline-flex');
        expect(pills[1]?.className).toContain('hidden md:inline-flex');
        expect(pills[2]?.className).toContain('hidden md:inline-flex');

        const mobileOverflow = container.querySelector('[data-slot="inbox-overflow-mobile"]');
        expect(mobileOverflow?.textContent).toBe('+2');
        expect(container.querySelector('[data-slot="inbox-overflow-desktop"]')).toBeNull();
    });

    it('clamps visible pills to 3 and shows mobile +3 and desktop +1 for 4 selected inboxes', () => {
        const { container } = renderRibbon({
            selectedInboxUuids: ['inbox-1', 'inbox-2', 'inbox-3', 'inbox-4'],
        });

        const pills = container.querySelectorAll('[data-slot="inbox-scope-pill"]');
        expect(pills).toHaveLength(3);
        expect(pills[0]?.className).toContain('inline-flex');
        expect(pills[1]?.className).toContain('hidden md:inline-flex');
        expect(pills[2]?.className).toContain('hidden md:inline-flex');

        const mobileOverflow = container.querySelector('[data-slot="inbox-overflow-mobile"]');
        const desktopOverflow = container.querySelector('[data-slot="inbox-overflow-desktop"]');
        expect(mobileOverflow?.textContent).toBe('+3');
        expect(desktopOverflow?.textContent).toBe('+1');
    });

    it('opens an accessible Popover with open_count values for zero selections', () => {
        renderRibbon({ selectedInboxUuids: [] });

        fireEvent.click(screen.getByRole('button', { name: /All inboxes/i }));

        const list = screen.getByRole('list', { name: 'Channels and inboxes' });
        expect(within(list).getByText('WhatsApp Support')).toBeTruthy();
        expect(within(list).getByText('12')).toBeTruthy();
        expect(within(list).getByText('Instagram Sales')).toBeTruthy();
        expect(within(list).getByText('5')).toBeTruthy();
        expect(within(list).getByText('Billing Email')).toBeTruthy();
        expect(within(list).getByText('0')).toBeTruthy();
    });

    it('opens the Popover from the single-selection trigger and shows aria-checked state', () => {
        renderRibbon({ selectedInboxUuids: ['inbox-1'] });

        fireEvent.click(screen.getByRole('button', { name: 'Channels and inboxes' }));

        const list = screen.getByRole('list', { name: 'Channels and inboxes' });
        const selectedCheckbox = within(list).getByRole('checkbox', { name: /^WhatsApp Support/i });
        const unselectedCheckbox = within(list).getByRole('checkbox', { name: /^Instagram Sales/i });

        expect(selectedCheckbox.getAttribute('aria-checked')).toBe('true');
        expect(unselectedCheckbox.getAttribute('aria-checked')).toBe('false');
    });

    it('calls onToggleInbox when removing a selected pill chip', () => {
        const onToggleInbox = vi.fn();
        renderRibbon({ selectedInboxUuids: ['inbox-1', 'inbox-2'], onToggleInbox });

        fireEvent.click(screen.getByRole('button', { name: 'Remove WhatsApp Support' }));

        expect(onToggleInbox).toHaveBeenCalledTimes(1);
        expect(onToggleInbox).toHaveBeenCalledWith('inbox-1');
    });

    it('calls onClearInboxes and closes the Popover when clicking All inboxes clear action', () => {
        const onClearInboxes = vi.fn();
        renderRibbon({ selectedInboxUuids: ['inbox-1'], onClearInboxes });

        fireEvent.click(screen.getByRole('button', { name: 'Channels and inboxes' }));
        const clearButton = document.querySelector('[data-slot="inbox-scope-clear"]');
        expect(clearButton).not.toBeNull();

        fireEvent.click(clearButton as HTMLElement);

        expect(onClearInboxes).toHaveBeenCalledTimes(1);
        expect(screen.queryByRole('list', { name: 'Channels and inboxes' })).toBeNull();
    });
});
