import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { ThreadDetailsContent } from '@/components/conversations/ThreadDetailsContent';
import { createTranslator } from '@/i18n';
import type { Agent, AITurnTrace, ConversationDetail } from '@/types';

function makeAgent(overrides: Partial<Agent> = {}): Agent {
    return {
        uuid: 'agent-1',
        kind: 'human',
        display_name: 'Carlos Ruiz',
        is_active: true,
        ...overrides,
    };
}

function makeConversation(overrides: Partial<ConversationDetail> = {}): ConversationDetail {
    return {
        uuid: 'conv-1',
        assigned_agent: makeAgent({ uuid: 'agent-1', display_name: 'Carlos Ruiz' }),
        ai_paused: false,
        ai_control_state: 'human',
        status: 'open',
        subject: 'Billing',
        external_thread_id: 'ext-1',
        channel_metadata: {},
        last_message_at: '2026-06-15T11:55:00.000Z',
        messaging_window_expires_at: new Date(Date.now() + 2 * 60 * 60 * 1000).toISOString(),
        inbox: {
            uuid: 'inbox-1',
            name: 'Support WA',
            channel: 'whatsapp',
            category: 'soporte',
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

function makeTrace(overrides: Partial<AITurnTrace> = {}): AITurnTrace {
    return {
        uuid: 'trace-1',
        trigger_message_uuid: 'msg-in-1',
        response_message_uuid: 'msg-ai-1',
        outcome: 'replied',
        jev_verdict: 'APPROVE',
        reason: 'Clear match found in KB.',
        total_latency_ms: 250,
        total_tokens: 180,
        retrieved_chunks: [
            {
                item_uuid: 'kb-1',
                item_title: '  Returns Policy  ',
                chunk_index: 0,
                collection_uuid: 'col-1',
                source: 'kb',
                score: 0.92,
            },
            {
                item_uuid: 'kb-2',
                item_title: '   ',
                chunk_index: 1,
                collection_uuid: 'col-1',
                source: 'kb',
                score: 0.78,
            },
        ],
        created_at: '2026-06-15T11:50:00.000Z',
        ...overrides,
    };
}

describe('ThreadDetailsContent', () => {
    afterEach(() => {
        cleanup();
    });

    if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
        Element.prototype.scrollIntoView = vi.fn();
    }

    it('renders metadata, read-only category, uncategorized fallback, and close button', () => {
        const t = createTranslator('en');
        const onClose = vi.fn();

        const { rerender } = render(
            <ThreadDetailsContent
                conversation={makeConversation()}
                agents={[]}
                aiTurnTraces={[]}
                locale="en"
                onClose={onClose}
            />,
        );

        expect(screen.getByTestId('thread-details-content')).toBeTruthy();
        expect(screen.getByText(t('conversations.detail.title'))).toBeTruthy();
        expect(screen.getByText('soporte')).toBeTruthy();
        expect(screen.getByText(t('conversations.traces.empty'))).toBeTruthy();

        fireEvent.click(screen.getByRole('button', { name: t('conversations.detail.close') }));
        expect(onClose).toHaveBeenCalledTimes(1);

        rerender(
            <ThreadDetailsContent
                conversation={makeConversation({
                    inbox: {
                        uuid: 'inbox-1',
                        name: 'Support WA',
                        channel: 'whatsapp',
                        category: '   ',
                        is_active: true,
                        deleted_at: null,
                    },
                    messaging_window_expires_at: new Date(Date.now() - 60_000).toISOString(),
                })}
                agents={[]}
                aiTurnTraces={[]}
                locale="en"
            />,
        );

        expect(screen.getByText(t('conversations.detail.uncategorized'))).toBeTruthy();
        expect(screen.getByText(t('conversations.detail.windowExpired'))).toBeTruthy();
    });

    it('filters assignment options to active humans, preserves out-of-list assignment, and invokes callback payloads', () => {
        const t = createTranslator('en');
        const onAssignAgent = vi.fn();

        const activeHuman = makeAgent({
            uuid: 'human-active',
            display_name: 'Ana Active',
            kind: 'human',
            is_active: true,
        });
        const inactiveHuman = makeAgent({
            uuid: 'human-inactive',
            display_name: 'Bob Inactive',
            kind: 'human',
            is_active: false,
        });
        const aiAgent = makeAgent({ uuid: 'ai-agent', display_name: 'Sofía IA', kind: 'ai', is_active: true });
        const outOfListCurrent = makeAgent({
            uuid: 'legacy-agent',
            display_name: 'Legacy Agent',
            kind: 'human',
            is_active: false,
        });

        render(
            <ThreadDetailsContent
                conversation={makeConversation({
                    assigned_agent: outOfListCurrent,
                })}
                agents={[activeHuman, inactiveHuman, aiAgent]}
                aiTurnTraces={[]}
                locale="en"
                onAssignAgent={onAssignAgent}
            />,
        );

        const trigger = screen.getByRole('combobox');
        fireEvent.click(trigger);

        const options = screen.getAllByRole('option').map((el) => el.textContent);
        expect(options).toContain(t('conversations.detail.unassigned'));
        expect(options).toContain('Legacy Agent');
        expect(options).toContain('Ana Active');
        expect(options).not.toContain('Bob Inactive');
        expect(options).not.toContain('Sofía IA');

        fireEvent.click(screen.getByRole('option', { name: 'Ana Active' }));
        expect(onAssignAgent).toHaveBeenCalledWith('human-active');

        fireEvent.click(trigger);
        fireEvent.click(screen.getByRole('option', { name: t('conversations.detail.unassigned') }));
        expect(onAssignAgent).toHaveBeenCalledWith(null);
    });

    it('renders verdicts, reasons, finite metrics only, trimmed and missing item_title fallbacks', () => {
        const t = createTranslator('en');
        const traces: AITurnTrace[] = [
            makeTrace({
                uuid: 'trace-finite',
                jev_verdict: 'APPROVE',
                reason: 'Answered cleanly.',
                total_latency_ms: 312,
                total_tokens: 450,
            }),
            makeTrace({
                uuid: 'trace-nonfinite',
                jev_verdict: null,
                outcome: 'handoff',
                reason: 'Escalated to human.',
                total_latency_ms: Number.NaN,
                total_tokens: Number.POSITIVE_INFINITY,
                retrieved_chunks: [],
            }),
        ];

        render(
            <ThreadDetailsContent conversation={makeConversation()} agents={[]} aiTurnTraces={traces} locale="en" />,
        );

        expect(screen.getByText('APPROVE')).toBeTruthy();
        expect(screen.getByText('Answered cleanly.')).toBeTruthy();
        expect(screen.getByText('312ms · 450 tok')).toBeTruthy();
        expect(screen.getByText('Returns Policy')).toBeTruthy();
        expect(screen.getByText(t('conversations.traces.untitledSource'))).toBeTruthy();

        expect(screen.getByText('handoff')).toBeTruthy();
        expect(screen.getByText('Escalated to human.')).toBeTruthy();
        expect(screen.queryByText(/NaN|Infinity/)).toBeNull();
    });
});
