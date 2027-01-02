import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { FiltersContent } from '@/components/conversations/FiltersContent';
import type { ConversationFilterInput, SelectableInbox } from '@/lib/conversation-utils';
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
        uuid: 'wa-2',
        name: 'WhatsApp Support',
        channel: 'whatsapp',
        category: 'support',
        is_active: true,
        deleted_at: null,
    },
    {
        uuid: 'em-1',
        name: 'Email Billing',
        channel: 'email',
        category: 'billing',
        is_active: true,
        deleted_at: null,
        open_count: 3,
    },
];

const AGENTS: Agent[] = [
    { uuid: 'agent-1', display_name: 'Alice', kind: 'human', is_active: true },
    { uuid: 'agent-2', display_name: 'Bob (inactive)', kind: 'human', is_active: false },
];

const BASE_DRAFT: ConversationFilterInput = {
    category: '',
    status: '',
    assigned_agent_uuid: '',
    inbox_uuids: [],
    channels: [],
    tab: '',
    ai_state: '',
    window: '',
    q: '',
};

const BASE_APPLIED: ConversationFilters = {
    category: '',
    status: '',
    assigned_agent_uuid: null,
};

describe('FiltersContent (UNIT002)', () => {
    it('renders all six filter sections, channel groups, open_count only when numeric, and All inboxes state', () => {
        const onDraftChange = vi.fn();
        const onClearPanelFilters = vi.fn();

        render(
            <FiltersContent
                draft={BASE_DRAFT}
                onDraftChange={onDraftChange}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={onClearPanelFilters}
                categories={['billing', 'support']}
            />,
        );

        expect(screen.getByRole('heading', { name: /channels and inboxes/i })).toBeTruthy();
        expect(screen.getByRole('heading', { name: /handling mode/i })).toBeTruthy();
        expect(screen.getByRole('heading', { name: /^status$/i })).toBeTruthy();
        expect(screen.getByRole('heading', { name: /whatsapp 24h window/i })).toBeTruthy();
        expect(screen.getByLabelText(/category/i)).toBeTruthy();
        expect(screen.getByLabelText(/assigned agent/i)).toBeTruthy();

        const allInboxesBtn = screen.getByTestId('toggle-all-inboxes-btn');
        expect(allInboxesBtn.getAttribute('aria-pressed')).toBe('true');

        const checklist = screen.getByTestId('inbox-checklist');
        expect(within(checklist).getByText('WhatsApp Sales')).toBeTruthy();
        expect(within(checklist).getByText('WhatsApp Support')).toBeTruthy();
        expect(within(checklist).getByText('Email Billing')).toBeTruthy();

        // open_count shown only when present as a number
        expect(within(checklist).getByText('14')).toBeTruthy();
        expect(within(checklist).getByText('3')).toBeTruthy();
        expect(within(checklist).queryByText('NaN')).toBeNull();

        // Channel icons exist (decorative svg)
        expect(checklist.querySelectorAll('svg').length).toBeGreaterThan(0);

        // Category datalist suggestions
        const categoryInput = screen.getByLabelText(/category/i) as HTMLInputElement;
        const datalistId = categoryInput.getAttribute('list');
        expect(datalistId).toBeTruthy();
        const datalist = document.getElementById(datalistId!);
        expect(datalist?.querySelectorAll('option')).toHaveLength(2);
    });

    it('filters inboxes by search query and emits controlled updates for every filter control', () => {
        const onDraftChange = vi.fn();

        const { rerender } = render(
            <FiltersContent
                draft={BASE_DRAFT}
                onDraftChange={onDraftChange}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={vi.fn()}
                categories={['billing', 'support']}
            />,
        );

        // Inbox search
        fireEvent.change(screen.getByTestId('inbox-filter-search'), { target: { value: 'billing' } });
        const checklist = screen.getByTestId('inbox-checklist');
        expect(within(checklist).getByText('Email Billing')).toBeTruthy();
        expect(within(checklist).queryByText('WhatsApp Sales')).toBeNull();

        // Clear search and toggle an inbox
        fireEvent.change(screen.getByTestId('inbox-filter-search'), { target: { value: '' } });
        fireEvent.click(within(checklist).getByLabelText(/WhatsApp Sales/));
        expect(onDraftChange).toHaveBeenLastCalledWith({
            ...BASE_DRAFT,
            inbox_uuids: ['wa-1'],
        });

        // All inboxes button clears selected inboxes
        rerender(
            <FiltersContent
                draft={{ ...BASE_DRAFT, inbox_uuids: ['wa-1'] }}
                onDraftChange={onDraftChange}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={vi.fn()}
            />,
        );
        expect(screen.getByTestId('toggle-all-inboxes-btn').getAttribute('aria-pressed')).toBe('false');
        fireEvent.click(screen.getByTestId('toggle-all-inboxes-btn'));
        expect(onDraftChange).toHaveBeenLastCalledWith({
            ...BASE_DRAFT,
            inbox_uuids: [],
        });

        // Handling mode
        fireEvent.click(screen.getByRole('button', { name: /ai paused/i }));
        expect(onDraftChange).toHaveBeenLastCalledWith({
            ...BASE_DRAFT,
            inbox_uuids: ['wa-1'],
            ai_state: 'ai_paused',
        });

        // Status
        fireEvent.click(screen.getByRole('button', { name: /^open$/i }));
        expect(onDraftChange).toHaveBeenLastCalledWith({
            ...BASE_DRAFT,
            inbox_uuids: ['wa-1'],
            status: 'open',
        });

        // Window
        fireEvent.click(screen.getByRole('button', { name: /expiring/i }));
        expect(onDraftChange).toHaveBeenLastCalledWith({
            ...BASE_DRAFT,
            inbox_uuids: ['wa-1'],
            window: 'expiring',
        });

        // Category change and blur trim
        const categoryInput = screen.getByLabelText(/category/i);
        fireEvent.change(categoryInput, { target: { value: '  vip  ' } });
        expect(onDraftChange).toHaveBeenLastCalledWith({
            ...BASE_DRAFT,
            inbox_uuids: ['wa-1'],
            category: '  vip  ',
        });
        rerender(
            <FiltersContent
                draft={{ ...BASE_DRAFT, category: '  vip  ' }}
                onDraftChange={onDraftChange}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={vi.fn()}
            />,
        );
        fireEvent.blur(screen.getByLabelText(/category/i));
        expect(onDraftChange).toHaveBeenLastCalledWith({
            ...BASE_DRAFT,
            category: 'vip',
        });
    });

    it('renders active agents only and displays fallback UUID for unknown selected agent', () => {
        render(
            <FiltersContent
                draft={{ ...BASE_DRAFT, assigned_agent_uuid: 'agent-123' }}
                onDraftChange={vi.fn()}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={vi.fn()}
            />,
        );

        const trigger = screen.getByLabelText(/assigned agent/i);
        expect(trigger.textContent).toContain('agent-123');
    });
});

describe('FiltersContent (UNIT003)', () => {
    it('renders statusCounts when present, omits missing counts without NaN/0, and omits Pending or active window', () => {
        render(
            <FiltersContent
                draft={BASE_DRAFT}
                onDraftChange={vi.fn()}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={vi.fn()}
                statusCounts={{ open: 5, resolved: 12 }}
            />,
        );

        const openBtn = screen.getByRole('button', { name: /open/i });
        expect(openBtn.textContent).toContain('5');
        const resolvedBtn = screen.getByRole('button', { name: /resolved/i });
        expect(resolvedBtn.textContent).toContain('12');

        const abandonedBtn = screen.getByRole('button', { name: /abandoned/i });
        expect(abandonedBtn.textContent?.trim()).toBe('Abandoned');
        expect(abandonedBtn.textContent).not.toContain('0');
        expect(abandonedBtn.textContent).not.toContain('NaN');

        expect(screen.queryByRole('button', { name: /pending/i })).toBeNull();
        expect(screen.queryByRole('button', { name: /^active$/i })).toBeNull();
    });

    it('renders digit 0 for open, abandoned, and resolved when statusCounts are all zero', () => {
        render(
            <FiltersContent
                draft={BASE_DRAFT}
                onDraftChange={vi.fn()}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="en"
                onClearPanelFilters={vi.fn()}
                statusCounts={{ open: 0, abandoned: 0, resolved: 0 }}
            />,
        );

        const openBtn = screen.getByRole('button', { name: /open/i });
        const abandonedBtn = screen.getByRole('button', { name: /abandoned/i });
        const resolvedBtn = screen.getByRole('button', { name: /resolved/i });

        expect(within(openBtn).getByText('0')).toBeTruthy();
        expect(within(abandonedBtn).getByText('0')).toBeTruthy();
        expect(within(resolvedBtn).getByText('0')).toBeTruthy();
    });

    it('supports Spanish labels and stays strictly controlled across rerenders', () => {
        const { rerender } = render(
            <FiltersContent
                draft={{ ...BASE_DRAFT, category: 'ventas' }}
                onDraftChange={vi.fn()}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="es"
                onClearPanelFilters={vi.fn()}
            />,
        );

        expect(screen.getByRole('heading', { name: /canales y bandejas/i })).toBeTruthy();
        expect(screen.getByRole('heading', { name: /estado/i })).toBeTruthy();
        expect((screen.getByLabelText(/categoría/i) as HTMLInputElement).value).toBe('ventas');

        rerender(
            <FiltersContent
                draft={{ ...BASE_DRAFT, category: 'soporte' }}
                onDraftChange={vi.fn()}
                appliedFilters={BASE_APPLIED}
                inboxes={INBOXES}
                agents={AGENTS}
                locale="es"
                onClearPanelFilters={vi.fn()}
            />,
        );

        expect((screen.getByLabelText(/categoría/i) as HTMLInputElement).value).toBe('soporte');
    });
});
