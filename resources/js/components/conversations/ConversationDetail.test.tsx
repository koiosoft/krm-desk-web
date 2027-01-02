import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { ConversationDetail } from '@/components/conversations/ConversationDetail';
import { createTranslator, formatSystemEvent } from '@/i18n';
import { WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS } from '@/lib/conversation-utils';
import type { Agent, AITurnTrace, ConversationDetail as ConversationDetailRecord, Message } from '@/types';

const NOW_ISO = '2026-06-15T12:00:00.000Z';
const NOW_MS = Date.parse(NOW_ISO);

interface MatchMediaController {
    setWidths: (width: number) => void;
    restore: () => void;
}

function installMatchMedia(initialWidth: number): MatchMediaController {
    let currentWidth = initialWidth;
    const listeners = new Map<string, Set<(event: MediaQueryListEvent) => void>>();

    const evaluateQuery = (query: string, width: number): boolean => {
        const match = query.match(/\(min-width:\s*(\d+)px\)/);
        if (!match) {
            return false;
        }
        return width >= Number(match[1]);
    };

    const originalMatchMedia = window.matchMedia;

    window.matchMedia = vi.fn((query: string): MediaQueryList => {
        const mql: MediaQueryList = {
            get matches() {
                return evaluateQuery(query, currentWidth);
            },
            media: query,
            onchange: null,
            addListener: () => {},
            removeListener: () => {},
            addEventListener: (_type: string, listener: EventListenerOrEventListenerObject) => {
                if (typeof listener !== 'function') {
                    return;
                }
                if (!listeners.has(query)) {
                    listeners.set(query, new Set());
                }
                listeners.get(query)!.add(listener as (event: MediaQueryListEvent) => void);
            },
            removeEventListener: (_type: string, listener: EventListenerOrEventListenerObject) => {
                listeners.get(query)?.delete(listener as (event: MediaQueryListEvent) => void);
            },
            dispatchEvent: () => true,
        };
        return mql;
    });

    return {
        setWidths(width: number) {
            currentWidth = width;
            act(() => {
                for (const [query, set] of listeners.entries()) {
                    const event = {
                        matches: evaluateQuery(query, currentWidth),
                        media: query,
                    } as MediaQueryListEvent;
                    for (const listener of set) {
                        listener(event);
                    }
                }
            });
        },
        restore() {
            window.matchMedia = originalMatchMedia;
        },
    };
}

function makeAgent(overrides: Partial<Agent> = {}): Agent {
    return {
        uuid: 'agent-human-1',
        kind: 'human',
        display_name: 'Carlos Ruiz',
        is_active: true,
        ...overrides,
    };
}

function makeConversation(overrides: Partial<ConversationDetailRecord> = {}): ConversationDetailRecord {
    return {
        uuid: 'conv-1',
        assigned_agent: makeAgent({
            uuid: 'agent-ai-1',
            kind: 'ai',
            display_name: 'Sofía IA',
        }),
        ai_paused: false,
        ai_control_state: 'ai_active',
        status: 'open',
        subject: 'Order inquiry',
        external_thread_id: 'wa-thread-1',
        channel_metadata: {},
        last_message_at: '2026-06-15T11:55:00.000Z',
        messaging_window_expires_at: new Date(NOW_MS + 6 * 60 * 60 * 1000).toISOString(),
        inbox: {
            uuid: 'inbox-1',
            name: 'WhatsApp Ventas',
            channel: 'whatsapp',
            category: 'ventas',
            is_active: true,
            deleted_at: null,
        },
        contact: {
            uuid: 'contact-1',
            name: 'María López',
            email: 'maria@example.com',
            phone: '+52 55 1234 5678',
            external_id: null,
        },
        messages: [],
        created_at: '2026-06-15T09:00:00.000Z',
        updated_at: '2026-06-15T11:55:00.000Z',
        ...overrides,
    };
}

function makeMessage(overrides: Partial<Message> = {}): Message {
    return {
        uuid: 'msg-1',
        direction: 'inbound',
        sender_type: 'contact',
        sender_agent: null,
        body: 'Default message body',
        channel_metadata: {},
        system_event: undefined,
        system_params: undefined,
        delivery_status: 'sent',
        attempts: 1,
        last_error: null,
        external_message_id: null,
        attachments: [],
        created_at: '2026-06-15T11:50:00.000Z',
        updated_at: '2026-06-15T11:50:00.000Z',
        ...overrides,
    };
}

function makeTrace(overrides: Partial<AITurnTrace> = {}): AITurnTrace {
    return {
        uuid: 'trace-1',
        trigger_message_uuid: 'msg-in-1',
        response_message_uuid: 'msg-ai-1',
        outcome: 'replied',
        jev_verdict: 'APPROVE',
        reason: 'Answered from knowledge base.',
        total_latency_ms: 420,
        total_tokens: 310,
        retrieved_chunks: [
            {
                item_uuid: 'kb-1',
                item_title: 'Shipping Policy',
                chunk_index: 0,
                collection_uuid: 'col-1',
                source: 'kb',
                score: 0.91,
            },
        ],
        created_at: '2026-06-15T11:52:00.000Z',
        ...overrides,
    };
}

const SYSTEM_EVENT_CODES = [
    'inactivity_abandoned',
    'reopen_human_to_bot',
    'human_takeover',
    'return_to_ai',
    'agent_assigned',
    'jev_handoff',
    'media_policy_handoff',
    'ai_fallback_handoff',
] as const;

describe('ConversationDetail', () => {
    let media: MatchMediaController;

    beforeEach(() => {
        media = installMatchMedia(1280);
    });

    afterEach(() => {
        cleanup();
        media.restore();
        vi.restoreAllMocks();
    });

    describe('UNIT001: layout, modes, header actions, deep-link, Escape, and single details body', () => {
        it('renders empty state when conversation is null', () => {
            const t = createTranslator('en');
            render(<ConversationDetail conversation={null} locale="en" />);

            const empty = screen.getByTestId('conversation-panel-empty');
            expect(empty).toBeTruthy();
            expect(within(empty).getByText(t('conversations.empty.title'))).toBeTruthy();
            expect(within(empty).getByText(t('conversations.empty.description'))).toBeTruthy();
            expect(screen.queryByTestId('conversation-panel')).toBeNull();
        });

        it('renders overlay mode by default and enforces pinned eligibility at >=1440px', () => {
            const onTogglePin = vi.fn();
            const t = createTranslator('en');
            const { rerender } = render(
                <ConversationDetail
                    conversation={makeConversation()}
                    locale="en"
                    mode="pinned"
                    onTogglePin={onTogglePin}
                />,
            );

            // At 1280px, pinned is not eligible so it falls back to overlay and hides pin button.
            expect(screen.getByTestId('conversation-panel').getAttribute('data-detail-mode')).toBe('overlay');
            expect(screen.queryByRole('button', { name: t('conversations.info.pin') })).toBeNull();

            // At 1440px, pinned is eligible and pin button invokes callback.
            media.setWidths(1440);
            rerender(
                <ConversationDetail
                    conversation={makeConversation()}
                    locale="en"
                    mode="pinned"
                    onTogglePin={onTogglePin}
                />,
            );

            expect(screen.getByTestId('conversation-panel').getAttribute('data-detail-mode')).toBe('pinned');
            const pinBtn = screen.getByRole('button', { name: t('conversations.info.pin') });
            fireEvent.click(pinBtn);
            expect(onTogglePin).toHaveBeenCalledTimes(1);
        });

        it('renders Mobile fullscreen layout and invokes onBack', () => {
            media.setWidths(390);
            const onBack = vi.fn();
            const t = createTranslator('en');

            render(<ConversationDetail conversation={makeConversation()} locale="en" mode="pinned" onBack={onBack} />);

            expect(screen.getByTestId('conversation-panel').getAttribute('data-detail-mode')).toBe('fullscreen');
            fireEvent.click(screen.getByRole('button', { name: t('common.back') }));
            expect(onBack).toHaveBeenCalledTimes(1);
        });

        it('wires header actions according to ai_control_state and invokes callbacks', () => {
            const onTakeControl = vi.fn();
            const onReturnToAi = vi.fn();
            const onResolve = vi.fn();
            const onClose = vi.fn();
            const t = createTranslator('en');

            const { rerender } = render(
                <ConversationDetail
                    conversation={makeConversation({ ai_control_state: 'ai_active', status: 'open' })}
                    locale="en"
                    onTakeControl={onTakeControl}
                    onReturnToAi={onReturnToAi}
                    onResolve={onResolve}
                    onClose={onClose}
                />,
            );

            expect(screen.getByRole('button', { name: t('conversations.actions.takeControl') })).toBeTruthy();
            expect(screen.queryByTestId('return-to-ai-btn')).toBeNull();
            expect(screen.getByTestId('resolve-btn')).toBeTruthy();

            fireEvent.click(screen.getByRole('button', { name: t('conversations.actions.takeControl') }));
            fireEvent.click(screen.getByTestId('resolve-btn'));
            fireEvent.click(screen.getByTestId('close-panel-btn'));

            expect(onTakeControl).toHaveBeenCalledTimes(1);
            expect(onResolve).toHaveBeenCalledTimes(1);
            expect(onClose).toHaveBeenCalledTimes(1);

            rerender(
                <ConversationDetail
                    conversation={makeConversation({
                        ai_control_state: 'human',
                        status: 'resolved',
                        assigned_agent: makeAgent(),
                    })}
                    locale="en"
                    onTakeControl={onTakeControl}
                    onReturnToAi={onReturnToAi}
                    onResolve={onResolve}
                    onClose={onClose}
                />,
            );

            expect(screen.queryByRole('button', { name: t('conversations.actions.takeControl') })).toBeNull();
            expect(screen.getByTestId('return-to-ai-btn')).toBeTruthy();
            expect(screen.queryByTestId('resolve-btn')).toBeNull();

            fireEvent.click(screen.getByTestId('return-to-ai-btn'));
            expect(onReturnToAi).toHaveBeenCalledTimes(1);
        });

        it('renders Desktop deep-link anchor with expected href, target, and rel attributes', () => {
            const t = createTranslator('en');
            render(
                <ConversationDetail
                    conversation={makeConversation({ uuid: 'conv/with space' })}
                    openInNewTabHref="/conversations/conv-custom?status=open"
                    locale="en"
                />,
            );

            const link = screen.getByRole('link', { name: t('conversations.actions.openInNewTab') });
            expect(link.getAttribute('href')).toBe('/conversations/conv-custom?status=open');
            expect(link.getAttribute('target')).toBe('_blank');
            expect(link.getAttribute('rel')).toBe('noopener noreferrer');
        });

        it('closes details first on Escape, then closes panel on second Escape', () => {
            const onClose = vi.fn();
            const onDetailsOpenChange = vi.fn();

            const { rerender } = render(
                <ConversationDetail
                    conversation={makeConversation()}
                    locale="en"
                    isDetailsOpen
                    onClose={onClose}
                    onDetailsOpenChange={onDetailsOpenChange}
                />,
            );

            expect(screen.getAllByTestId('thread-details-content')).toHaveLength(1);

            fireEvent.keyDown(window, { key: 'Escape' });
            expect(onDetailsOpenChange).toHaveBeenCalledWith(false);
            expect(onClose).not.toHaveBeenCalled();

            rerender(
                <ConversationDetail
                    conversation={makeConversation()}
                    locale="en"
                    isDetailsOpen={false}
                    onClose={onClose}
                    onDetailsOpenChange={onDetailsOpenChange}
                />,
            );

            fireEvent.keyDown(window, { key: 'Escape' });
            expect(onClose).toHaveBeenCalledTimes(1);
        });

        it('mounts only a single ThreadDetailsContent body across desktop/mobile breakpoint changes', () => {
            render(<ConversationDetail conversation={makeConversation()} locale="en" isDetailsOpen />);

            expect(screen.getAllByTestId('thread-details-content')).toHaveLength(1);
            expect(screen.getByTestId('info-traces-popover')).toBeTruthy();

            media.setWidths(390);
            expect(screen.getAllByTestId('thread-details-content')).toHaveLength(1);
            expect(screen.queryByTestId('info-traces-popover')).toBeNull();

            media.setWidths(1280);
            expect(screen.getAllByTestId('thread-details-content')).toHaveLength(1);
            expect(screen.getByTestId('info-traces-popover')).toBeTruthy();
        });
    });

    describe('UNIT002: message timeline, attachments, delivery, system events, and trace footers', () => {
        it('renders customer, human, AI, internal note, attachment, and delivery indicators', () => {
            const humanAgent = makeAgent({ uuid: 'agent-human-1', display_name: 'Ana Gómez', kind: 'human' });
            const aiAgent = makeAgent({ uuid: 'agent-ai-1', display_name: 'Sofía IA', kind: 'ai' });

            const messages: Message[] = [
                makeMessage({
                    uuid: 'msg-in',
                    direction: 'inbound',
                    sender_type: 'contact',
                    body: 'Customer hello',
                    attachments: [
                        {
                            uuid: 'att-1',
                            message_uuid: 'msg-in',
                            mime_type: 'application/pdf',
                            original_filename: 'invoice.pdf',
                            size_bytes: 2048,
                            status: 'ready',
                            url: '/attachments/att-1',
                            created_at: '2026-06-15T11:50:00.000Z',
                            updated_at: '2026-06-15T11:50:00.000Z',
                        } as NonNullable<Message['attachments']>[number],
                    ],
                }),
                makeMessage({
                    uuid: 'msg-human',
                    direction: 'outbound',
                    sender_type: 'agent',
                    sender_agent: humanAgent,
                    body: 'Human reply here',
                    delivery_status: 'failed',
                    attempts: 3,
                    last_error: 'Timeout',
                }),
                makeMessage({
                    uuid: 'msg-ai-linked',
                    direction: 'outbound',
                    sender_type: 'agent',
                    sender_agent: aiAgent,
                    body: 'AI linked reply',
                    delivery_status: 'sent',
                }),
                makeMessage({
                    uuid: 'msg-ai-unlinked',
                    direction: 'outbound',
                    sender_type: 'agent',
                    sender_agent: aiAgent,
                    body: 'AI unlinked reply',
                    delivery_status: 'pending',
                }),
                makeMessage({
                    uuid: 'msg-note',
                    direction: 'internal_note',
                    sender_type: 'agent',
                    sender_agent: humanAgent,
                    body: 'Private teammate note',
                }),
            ];

            const trace = makeTrace({
                uuid: 'trace-linked',
                response_message_uuid: 'msg-ai-linked',
                jev_verdict: 'APPROVE',
                retrieved_chunks: [
                    {
                        item_uuid: 'kb-1',
                        item_title: 'FAQ',
                        chunk_index: 0,
                        collection_uuid: 'col-1',
                        source: 'kb',
                        score: 0.9,
                    },
                ],
            });

            render(
                <ConversationDetail
                    conversation={makeConversation()}
                    messages={messages}
                    aiTurnTraces={[trace]}
                    locale="en"
                />,
            );

            expect(screen.getByText('Customer hello')).toBeTruthy();
            expect(screen.getByText('invoice.pdf')).toBeTruthy();
            expect(screen.getByText('Human reply here')).toBeTruthy();
            expect(screen.getByText('Failed')).toBeTruthy();
            expect(screen.getByText('AI linked reply')).toBeTruthy();
            expect(screen.getByText('AI unlinked reply')).toBeTruthy();
            expect(screen.getByText('Queued')).toBeTruthy();
            expect(screen.getByText('Private teammate note')).toBeTruthy();

            // Linked AI message has trace footer; unlinked AI message does not.
            const linkedNode = document.querySelector('[data-message-uuid="msg-ai-linked"]')!;
            const unlinkedNode = document.querySelector('[data-message-uuid="msg-ai-unlinked"]')!;
            expect(linkedNode.querySelector('[data-trace-uuid="trace-linked"]')).toBeTruthy();
            expect(unlinkedNode.querySelector('[data-trace-uuid]')).toBeNull();
        });

        it.each(['es', 'en'] as const)('renders every known system-event code in %s locale', (locale) => {
            const params = { agent_name: 'Carlos Ruiz', reason: 'policy_violation' };
            const messages = SYSTEM_EVENT_CODES.map((code, index) =>
                makeMessage({
                    uuid: `sys-${index}`,
                    sender_type: 'system',
                    direction: 'inbound',
                    system_event: code,
                    system_params: params,
                    body: `fallback-${code}`,
                }),
            );

            render(<ConversationDetail conversation={makeConversation()} messages={messages} locale={locale} />);

            for (const code of SYSTEM_EVENT_CODES) {
                const expected = formatSystemEvent(locale, code, params, `fallback-${code}`);
                expect(screen.getByText(expected)).toBeTruthy();
            }
        });

        it('handles unknown system-event codes, missing params, and whitelisted interpolation', () => {
            const messages: Message[] = [
                makeMessage({
                    uuid: 'sys-unknown',
                    sender_type: 'system',
                    system_event: 'not_a_real_event',
                    system_params: { agent_name: 'Ignored' },
                    body: 'Fallback body text',
                }),
                makeMessage({
                    uuid: 'sys-missing-params',
                    sender_type: 'system',
                    system_event: 'agent_assigned',
                    system_params: undefined,
                    body: 'Fallback missing params',
                }),
                makeMessage({
                    uuid: 'sys-whitelist',
                    sender_type: 'system',
                    system_event: 'jev_handoff',
                    system_params: {
                        agent_name: 'Carlos',
                        reason: 'needs_human',
                        secret: 'SHOULD_NOT_APPEAR',
                    },
                    body: 'Fallback whitelist',
                }),
            ];

            render(<ConversationDetail conversation={makeConversation()} messages={messages} locale="en" />);

            expect(screen.getByText('Fallback body text')).toBeTruthy();
            expect(
                screen.getByText(formatSystemEvent('en', 'agent_assigned', null, 'Fallback missing params')),
            ).toBeTruthy();
            const whitelistLabel = formatSystemEvent(
                'en',
                'jev_handoff',
                { agent_name: 'Carlos', reason: 'needs_human', secret: 'SHOULD_NOT_APPEAR' },
                'Fallback whitelist',
            );
            expect(screen.getByText(whitelistLabel)).toBeTruthy();
            expect(screen.queryByText(/SHOULD_NOT_APPEAR/)).toBeNull();
        });
    });

    describe('UNIT004: MessageComposer window states, outbound blocking, toggle, and draft/mode preservation', () => {
        it('renders active, expiring, exact threshold, and expired WhatsApp window states', () => {
            const { rerender } = render(
                <ConversationDetail
                    conversation={makeConversation({
                        messaging_window_expires_at: new Date(
                            NOW_MS + WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS + 60_000,
                        ).toISOString(),
                    })}
                    nowMs={NOW_MS}
                    locale="en"
                />,
            );

            const composer = screen.getByRole('region', { name: 'Message composer' });
            expect(composer.getAttribute('data-window-state')).toBe('active');
            expect(within(composer).queryByRole('status')).toBeNull();

            // Exact threshold (=== WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS) is active; 1ms below is expiring.
            rerender(
                <ConversationDetail
                    conversation={makeConversation({
                        messaging_window_expires_at: new Date(
                            NOW_MS + WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS,
                        ).toISOString(),
                    })}
                    nowMs={NOW_MS}
                    locale="en"
                />,
            );
            expect(composer.getAttribute('data-window-state')).toBe('active');
            expect(composer.querySelector('[data-window-banner="expiring"]')).toBeNull();

            // Expiring (10m remaining).
            rerender(
                <ConversationDetail
                    conversation={makeConversation({
                        messaging_window_expires_at: new Date(NOW_MS + 10 * 60_000).toISOString(),
                    })}
                    nowMs={NOW_MS}
                    locale="en"
                />,
            );
            expect(composer.getAttribute('data-window-state')).toBe('expiring');
            expect(within(composer).getByText(/10m/)).toBeTruthy();

            // Expired.
            rerender(
                <ConversationDetail
                    conversation={makeConversation({
                        messaging_window_expires_at: new Date(NOW_MS - 1_000).toISOString(),
                    })}
                    nowMs={NOW_MS}
                    locale="en"
                />,
            );
            expect(composer.getAttribute('data-window-state')).toBe('expired');
            expect(composer.querySelector('[data-window-banner="expired"]')).toBeTruthy();
        });

        it('enforces outboundDisabled, supports Reply/Internal note toggle, and preserves draft and mode across window changes', () => {
            const { rerender } = render(
                <ConversationDetail
                    conversation={makeConversation({
                        messaging_window_expires_at: new Date(NOW_MS + 6 * 60 * 60_000).toISOString(),
                    })}
                    nowMs={NOW_MS}
                    locale="en"
                />,
            );

            const composer = screen.getByRole('region', { name: 'Message composer' });
            const replyBtn = within(composer).getByRole('button', { name: 'Reply' }) as HTMLButtonElement;
            const noteBtn = within(composer).getByRole('button', { name: /internal note/i });
            const textarea = within(composer).getByRole('textbox') as HTMLTextAreaElement;

            expect(replyBtn.getAttribute('aria-pressed')).toBe('true');
            fireEvent.click(noteBtn);
            expect(noteBtn.getAttribute('aria-pressed')).toBe('true');
            expect(composer.getAttribute('data-composer-mode')).toBe('internal_note');

            fireEvent.change(textarea, { target: { value: 'Preserved internal draft' } });
            expect(textarea.value).toBe('Preserved internal draft');

            // Update window state while keeping same conversation UUID.
            rerender(
                <ConversationDetail
                    conversation={makeConversation({
                        messaging_window_expires_at: new Date(NOW_MS + 30 * 60_000).toISOString(),
                    })}
                    nowMs={NOW_MS}
                    locale="en"
                />,
            );

            expect(composer.getAttribute('data-window-state')).toBe('expiring');
            expect(composer.getAttribute('data-composer-mode')).toBe('internal_note');
            expect(textarea.value).toBe('Preserved internal draft');

            // Block outbound replies: Reply button disabled and mode stays internal_note.
            rerender(
                <ConversationDetail
                    conversation={makeConversation({
                        messaging_window_expires_at: new Date(NOW_MS - 60_000).toISOString(),
                    })}
                    nowMs={NOW_MS}
                    outboundDisabled
                    outboundDisabledReason="24h window closed"
                    locale="en"
                />,
            );

            expect(replyBtn.disabled).toBe(true);
            expect(composer.getAttribute('data-composer-mode')).toBe('internal_note');
            expect(textarea.value).toBe('Preserved internal draft');
            expect(within(composer).getByText('24h window closed')).toBeTruthy();
        });
    });

    it('renders a localized status message when messages array is empty', () => {
        render(
            <ConversationDetail
                conversation={makeConversation()}
                messages={[]}
                agents={[]}
                nowMs={NOW_MS}
                locale="en"
            />,
        );

        const status = screen.getByRole('status');
        expect(status.textContent?.trim().length).toBeGreaterThan(0);
    });
});
