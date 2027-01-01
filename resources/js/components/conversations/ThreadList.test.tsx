// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Conversation, PaginatedData } from '@/types';

import { ThreadList } from './ThreadList';

afterEach(() => {
    cleanup();
});

vi.mock('@inertiajs/react', () => ({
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
        'aria-current'?: 'true' | undefined;
        onClick?: () => void;
    }) => (
        <a href={href} className={className} aria-current={ariaCurrent} onClick={onClick}>
            {children}
        </a>
    ),
}));

const NOW_MS = Date.parse('2026-12-31T18:00:00.000Z');

function makeConversation(overrides: Partial<Conversation> = {}): Conversation {
    const uuid = overrides.uuid ?? 'conv-uuid-1';
    return {
        uuid,
        status: 'open',
        interaction_type: 'direct_message',
        messaging_window_expires_at: null,
        subject: 'Order #1234 shipping update',
        external_thread_id: `ext-${uuid}`,
        channel_metadata: {},
        last_message_at: '2026-12-31T17:30:00.000Z',
        created_at: '2026-12-31T16:00:00.000Z',
        updated_at: '2026-12-31T17:30:00.000Z',
        inbox: {
            uuid: 'inbox-1',
            name: 'Support WA',
            channel: 'whatsapp',
            category: 'support',
            is_active: true,
            deleted_at: null,
        },
        contact: {
            uuid: `contact-${uuid}`,
            name: `Contact ${uuid}`,
            email: `${uuid}@example.com`,
            phone: '+525500000000',
            external_id: `ext-contact-${uuid}`,
        },
        assigned_agent: null,
        ai_control_state: 'human',
        ai_paused: false,
        unread_count: 0,
        ...overrides,
    };
}

function makePagination(overrides: Partial<PaginatedData<Conversation>> = {}): PaginatedData<Conversation> {
    return {
        current_page: 5,
        data: [],
        first_page_url: '/conversations?page=1',
        from: 81,
        last_page: 12,
        last_page_url: '/conversations?page=12',
        links: [],
        next_page_url: '/conversations?page=6',
        path: '/conversations',
        per_page: 20,
        prev_page_url: '/conversations?page=4',
        to: 100,
        total: 240,
        ...overrides,
    };
}

describe('ThreadList', () => {
    it('renders landmarks, container-query class, rows, and selection metadata', () => {
        const conversations = [makeConversation({ uuid: 'conv-1' }), makeConversation({ uuid: 'conv-2' })];

        render(
            <ThreadList
                conversations={conversations}
                pagination={makePagination({ data: conversations })}
                selectedConversationUuid="conv-2"
                typingIndicators={{}}
                hasActiveFilters={false}
                nowMs={NOW_MS}
                locale="en"
                buildHref={(uuid) => (uuid ? `/conversations?selected=${uuid}` : '/conversations')}
                buildPageHref={(page) => `/conversations?status=open&page=${page}`}
                onClearFilters={vi.fn()}
            />,
        );

        const listLandmark = screen.getByRole('region', { name: 'Conversation list' });
        expect(listLandmark.className).toContain('@container');

        const paginationLandmark = screen.getByRole('navigation', { name: 'Conversation pagination' });
        expect(paginationLandmark).toBeDefined();

        const selectedLink = screen.getByRole('link', { name: /Contact conv-2/i });
        expect(selectedLink.getAttribute('aria-current')).toBe('true');

        const unselectedLink = screen.getByRole('link', { name: /Contact conv-1/i });
        expect(unselectedLink.getAttribute('aria-current')).toBeNull();
    });

    it('renders Page 5 of 12 indicator and filter-preserving Previous/Next links', () => {
        render(
            <ThreadList
                conversations={[makeConversation({ uuid: 'conv-1' })]}
                pagination={makePagination({ current_page: 5, last_page: 12 })}
                selectedConversationUuid={null}
                typingIndicators={{}}
                hasActiveFilters={true}
                nowMs={NOW_MS}
                locale="en"
                buildHref={(uuid) => (uuid ? `/conversations?selected=${uuid}` : '/conversations')}
                buildPageHref={(page) => `/conversations?status=open&tab=mine&page=${page}`}
                onClearFilters={vi.fn()}
            />,
        );

        expect(screen.getByText('Page 5 of 12')).toBeDefined();

        const prevLink = screen.getByRole('link', { name: /Previous/i });
        expect(prevLink.getAttribute('href')).toBe('/conversations?status=open&tab=mine&page=4');

        const nextLink = screen.getByRole('link', { name: /Next/i });
        expect(nextLink.getAttribute('href')).toBe('/conversations?status=open&tab=mine&page=6');
    });

    it('disables Previous on first page and Next on last page', () => {
        const { rerender } = render(
            <ThreadList
                conversations={[makeConversation({ uuid: 'conv-1' })]}
                pagination={makePagination({ current_page: 1, last_page: 3 })}
                selectedConversationUuid={null}
                typingIndicators={{}}
                hasActiveFilters={false}
                nowMs={NOW_MS}
                locale="en"
                buildHref={() => '/conversations'}
                buildPageHref={(page) => `/conversations?page=${page}`}
                onClearFilters={vi.fn()}
            />,
        );

        expect(screen.queryByRole('link', { name: /Previous/i })).toBeNull();
        expect(screen.getByRole('link', { name: /Next/i }).getAttribute('href')).toBe('/conversations?page=2');

        rerender(
            <ThreadList
                conversations={[makeConversation({ uuid: 'conv-1' })]}
                pagination={makePagination({ current_page: 3, last_page: 3 })}
                selectedConversationUuid={null}
                typingIndicators={{}}
                hasActiveFilters={false}
                nowMs={NOW_MS}
                locale="en"
                buildHref={() => '/conversations'}
                buildPageHref={(page) => `/conversations?page=${page}`}
                onClearFilters={vi.fn()}
            />,
        );

        expect(screen.getByRole('link', { name: /Previous/i }).getAttribute('href')).toBe('/conversations?page=2');
        expect(screen.queryByRole('link', { name: /Next/i })).toBeNull();
    });

    it('renders empty state with clear filters action connected to onClearFilters', () => {
        const onClearFilters = vi.fn();

        render(
            <ThreadList
                conversations={[]}
                pagination={makePagination({ current_page: 1, last_page: 1, total: 0 })}
                selectedConversationUuid={null}
                typingIndicators={{}}
                hasActiveFilters={true}
                nowMs={NOW_MS}
                locale="en"
                buildHref={() => '/conversations'}
                buildPageHref={(page) => `/conversations?page=${page}`}
                onClearFilters={onClearFilters}
            />,
        );

        expect(screen.getByText('No conversations match the current filters')).toBeDefined();

        const resetButton = screen.getByRole('button', { name: /Clear filters/i });
        fireEvent.click(resetButton);
        expect(onClearFilters).toHaveBeenCalledTimes(1);
    });

    it('omits clear filters button when empty state has no active filters', () => {
        render(
            <ThreadList
                conversations={[]}
                pagination={makePagination({ current_page: 1, last_page: 1, total: 0 })}
                selectedConversationUuid={null}
                typingIndicators={{}}
                hasActiveFilters={false}
                nowMs={NOW_MS}
                locale="en"
                buildHref={() => '/conversations'}
                buildPageHref={(page) => `/conversations?page=${page}`}
                onClearFilters={vi.fn()}
            />,
        );

        expect(screen.getByText('No conversations match the current filters')).toBeDefined();
        expect(screen.queryByRole('button', { name: /Clear filters/i })).toBeNull();
    });

    it('forwards active typing indicators keyed by agent_uuid to the selected row only', () => {
        const conversations = [makeConversation({ uuid: 'conv-1' }), makeConversation({ uuid: 'conv-2' })];

        render(
            <ThreadList
                conversations={conversations}
                pagination={makePagination({ data: conversations })}
                selectedConversationUuid="conv-2"
                typingIndicators={{
                    'agent-1': {
                        agentUuid: 'agent-1',
                        agentKind: 'human',
                        displayName: 'Maria Lopez',
                        expiresAt: NOW_MS + 5000,
                    },
                }}
                hasActiveFilters={false}
                nowMs={NOW_MS}
                locale="en"
                buildHref={(uuid) => (uuid ? `/conversations?selected=${uuid}` : '/conversations')}
                buildPageHref={(page) => `/conversations?page=${page}`}
                onClearFilters={vi.fn()}
            />,
        );

        const selectedLink = screen.getByRole('link', { name: /Contact conv-2/i });
        expect(selectedLink.textContent).toContain('Maria Lopez');
        const unselectedLink = screen.getByRole('link', { name: /Contact conv-1/i });
        expect(unselectedLink.textContent).not.toContain('Maria Lopez');
    });
});
