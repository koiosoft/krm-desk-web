// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { TypingIndicatorEntry } from '@/lib/conversation-utils';
import type { Conversation, InboxChannel } from '@/types';

import { ThreadRow } from './ThreadRow';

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
    return {
        uuid: 'conv-uuid-1',
        status: 'open',
        interaction_type: 'direct_message',
        messaging_window_expires_at: null,
        subject: 'Order #1234 shipping update',
        external_thread_id: 'ext-1',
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
            uuid: 'contact-1',
            name: 'Ana García',
            email: 'ana@example.com',
            phone: '+525512345678',
            external_id: null,
        },
        assigned_agent: {
            uuid: 'agent-1',
            display_name: 'Carlos Ruiz',
            kind: 'human',
            is_active: true,
        },
        unread_count: 3,
        ai_control_state: 'human',
        ...overrides,
    };
}

function renderRow(props: Partial<Parameters<typeof ThreadRow>[0]> = {}) {
    const conversation = props.conversation ?? makeConversation();
    return render(
        <ul>
            <ThreadRow
                conversation={conversation}
                href={props.href ?? `/conversations/${conversation.uuid}?tab=open&q=shipping`}
                isSelected={props.isSelected ?? false}
                locale={props.locale ?? 'en'}
                nowMs={props.nowMs ?? NOW_MS}
                typingEntries={props.typingEntries}
                onSelect={props.onSelect}
            />
        </ul>,
    );
}

describe('ThreadRow', () => {
    it('renders the compact three-line structure with @container variants, unread badge, and tabular-nums timestamp', () => {
        renderRow({ isSelected: true });

        const row = screen.getByTestId('thread-row');
        expect(row.className).toContain('@container');
        expect(row.getAttribute('data-conversation-uuid')).toBe('conv-uuid-1');

        const link = screen.getByRole('link');
        expect(link.getAttribute('href')).toBe('/conversations/conv-uuid-1?tab=open&q=shipping');
        expect(link.getAttribute('aria-current')).toBe('true');

        expect(screen.getByText('Ana García')).toBeTruthy();
        expect(screen.getByText('Order #1234 shipping update')).toBeTruthy();
        expect(screen.getByText('Support WA')).toBeTruthy();

        const timeEl = row.querySelector('time');
        expect(timeEl).toBeTruthy();
        expect(timeEl?.className).toContain('tabular-nums');

        const unread = screen.getByTestId('unread-badge');
        expect(unread.textContent).toBe('3');
        expect(unread.className).toContain('bg-unread-badge');
        expect(unread.className).toContain('text-on-unread-badge');
        expect(unread.className).toContain('tabular-nums');

        const statusBadge = screen.getByTestId('status-badge');
        expect(statusBadge.className).toContain('@xs:inline-flex');
    });

    it('omits aria-current when not selected and renders assigned agent name with emerald presence dot', () => {
        renderRow({ isSelected: false, conversation: makeConversation({ unread_count: 0 }) });

        const link = screen.getByRole('link');
        expect(link.getAttribute('aria-current')).toBeNull();
        expect(screen.queryByTestId('unread-badge')).toBeNull();
        expect(screen.getByText('Carlos Ruiz')).toBeTruthy();
        expect(screen.getByTestId('thread-row').querySelector('.bg-emerald-dot')).toBeTruthy();
    });

    it('renders live typing indicator instead of preview when typingEntries are provided', () => {
        const typingEntries: TypingIndicatorEntry[] = [
            {
                agentUuid: 'agent-2',
                agentKind: 'ai',
                displayName: 'Sofía IA',
                expiresAt: NOW_MS + 4000,
            },
        ];

        renderRow({ typingEntries });

        const typing = screen.getByTestId('typing-indicator');
        expect(typing.textContent).toContain('Sofía IA');
        expect(typing.querySelector('.bg-emerald-dot')).toBeTruthy();
        expect(screen.queryByText('Order #1234 shipping update')).toBeNull();
    });

    it('renders real status labels Open, Abandoned, and Resolved and never renders Pending', () => {
        const statuses: Array<{ status: Conversation['status']; label: string }> = [
            { status: 'open', label: 'Open' },
            { status: 'abandoned', label: 'Abandoned' },
            { status: 'resolved', label: 'Resolved' },
        ];

        for (const { status, label } of statuses) {
            const { unmount } = renderRow({ conversation: makeConversation({ status }) });
            expect(screen.getByTestId('status-badge').textContent).toBe(label);
            expect(screen.queryByText('Pending')).toBeNull();
            unmount();
        }
    });

    it('renders localized AI mode labels with semantic --ai-* and warning tokens', () => {
        const { unmount: unmountActive } = renderRow({
            conversation: makeConversation({ ai_control_state: 'ai_active' }),
        });
        const activeBadge = screen.getByTestId('ai-mode-badge');
        expect(activeBadge.textContent).toContain('Sofía IA');
        expect(activeBadge.className).toContain('bg-ai-container');
        expect(activeBadge.className).toContain('text-on-ai-container');
        unmountActive();

        const { unmount: unmountPaused } = renderRow({
            conversation: makeConversation({ ai_control_state: 'ai_paused' }),
        });
        const pausedBadge = screen.getByTestId('ai-mode-badge');
        expect(pausedBadge.textContent).toContain('AI paused');
        expect(pausedBadge.className).toContain('bg-warning-container');
        unmountPaused();

        renderRow({ conversation: makeConversation({ ai_control_state: 'human' }) });
        const humanBadge = screen.getByTestId('ai-mode-badge');
        expect(humanBadge.textContent).toContain('Human');
    });

    it('uses the typed channel token classes including meta -> text-channel-instagram', () => {
        const expected: Array<{ channel: InboxChannel; tokenClass: string }> = [
            { channel: 'whatsapp', tokenClass: 'text-channel-whatsapp' },
            { channel: 'meta', tokenClass: 'text-channel-instagram' },
            { channel: 'mercadolibre', tokenClass: 'text-channel-mercadolibre' },
            { channel: 'livechat', tokenClass: 'text-channel-livechat' },
            { channel: 'email', tokenClass: 'text-channel-email' },
        ];

        for (const { channel, tokenClass } of expected) {
            const { unmount } = renderRow({
                conversation: makeConversation({
                    inbox: {
                        uuid: `inbox-${channel}`,
                        name: `Inbox ${channel}`,
                        channel,
                        category: 'support',
                        is_active: true,
                        deleted_at: null,
                    },
                }),
            });
            const iconContainer = screen.getByTestId('channel-micro-icon');
            expect(iconContainer.getAttribute('data-channel-icon')).toBe(channel);
            const svg = iconContainer.querySelector('svg');
            expect(svg?.getAttribute('class')).toContain(tokenClass);
            unmount();
        }
    });

    it('renders WhatsApp 24-hour window badge states using getWhatsAppWindowState tokens', () => {
        // Active (> 4h remaining) -> no warning/expired badge
        const { unmount: unmountActive } = renderRow({
            conversation: makeConversation({
                messaging_window_expires_at: '2027-01-01T02:00:00.000Z',
            }),
        });
        expect(screen.getByTestId('thread-row').getAttribute('data-window-state')).toBe('active');
        expect(screen.queryByTestId('whatsapp-window-badge')).toBeNull();
        unmountActive();

        // Expiring (< 4h remaining) -> warning tokens
        const { unmount: unmountExpiring } = renderRow({
            conversation: makeConversation({
                messaging_window_expires_at: '2026-12-31T20:00:00.000Z',
            }),
        });
        const expiringBadge = screen.getByTestId('whatsapp-window-badge');
        expect(expiringBadge.getAttribute('data-window-state')).toBe('expiring');
        expect(expiringBadge.className).toContain('bg-warning-container');
        expect(expiringBadge.className).toContain('border-warning-border');
        unmountExpiring();

        // Expired -> expired tokens
        renderRow({
            conversation: makeConversation({
                messaging_window_expires_at: '2026-12-31T17:00:00.000Z',
            }),
        });
        const expiredBadge = screen.getByTestId('whatsapp-window-badge');
        expect(expiredBadge.getAttribute('data-window-state')).toBe('expired');
        expect(expiredBadge.className).toContain('bg-expired-container');
        expect(expiredBadge.className).toContain('border-expired-border');
    });

    it('does not render whatsapp-window-badge for non-WhatsApp channels even when messaging_window_expires_at is expiring or expired', () => {
        const nonWhatsAppChannels: InboxChannel[] = ['email', 'meta', 'mercadolibre', 'livechat'];
        const timestamps = [
            '2026-12-31T20:00:00.000Z', // expiring (< 4h remaining)
            '2026-12-31T17:00:00.000Z', // expired
        ];

        for (const channel of nonWhatsAppChannels) {
            for (const messaging_window_expires_at of timestamps) {
                const { unmount } = renderRow({
                    conversation: makeConversation({
                        messaging_window_expires_at,
                        inbox: {
                            uuid: `inbox-${channel}`,
                            name: `Inbox ${channel}`,
                            channel,
                            category: 'support',
                            is_active: true,
                            deleted_at: null,
                        },
                    }),
                });
                expect(screen.queryByTestId('whatsapp-window-badge')).toBeNull();
                unmount();
            }
        }
    });
});
