import { Shield, Sparkles, StickyNote } from 'lucide-react';
import { useMemo } from 'react';

import {
    AgentKindBadge,
    DeliveryStatusIndicator,
    MessageAttachments,
} from '@/components/conversations/ConversationBadges';
import { createTranslator, formatSystemEvent } from '@/i18n';
import { cn } from '@/lib/utils';
import type { AITurnTrace, Message } from '@/types';

export interface MessageTimelineProps {
    messages: Message[];
    contactName: string;
    aiTurnTraces?: AITurnTrace[];
    locale?: string | null;
    className?: string;
}

function formatMessageTime(value?: string | null): string {
    if (!value) {
        return '';
    }

    const parsed = new Date(value);
    if (Number.isNaN(parsed.getTime())) {
        return '';
    }

    return parsed.toLocaleTimeString([], {
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
    });
}

function buildTraceByMessageMap(traces: AITurnTrace[]): Map<string, AITurnTrace> {
    const map = new Map<string, AITurnTrace>();
    for (const trace of traces) {
        if (trace.response_message_uuid && !map.has(trace.response_message_uuid)) {
            map.set(trace.response_message_uuid, trace);
        }
        if (trace.trigger_message_uuid && !map.has(trace.trigger_message_uuid)) {
            map.set(trace.trigger_message_uuid, trace);
        }
    }

    return map;
}

interface SystemEventRowProps {
    message: Message;
    locale?: string | null;
}

export function SystemEventRow({ message, locale }: SystemEventRowProps) {
    const label = formatSystemEvent(locale, message.system_event, message.system_params, message.body);
    const time = formatMessageTime(message.created_at);

    return (
        <div
            data-message-uuid={message.uuid}
            data-message-kind="system_event"
            className="flex w-full items-center justify-center gap-2 rounded-lg border border-note-border bg-note-container px-3.5 py-2 text-xs text-on-note-container"
        >
            <Shield className="size-3.5 shrink-0" aria-hidden="true" />
            <span className="min-w-0 font-medium">{label}</span>
            {time ? <span className="shrink-0 tabular-nums opacity-80">• {time}</span> : null}
        </div>
    );
}

export function MessageTimeline({ messages, contactName, aiTurnTraces = [], locale, className }: MessageTimelineProps) {
    const t = useMemo(() => createTranslator(locale), [locale]);
    const traceByMessageUuid = useMemo(() => buildTraceByMessageMap(aiTurnTraces), [aiTurnTraces]);

    if (messages.length === 0) {
        return (
            <div
                role="status"
                aria-live="polite"
                className={cn(
                    'flex min-h-0 flex-1 items-center justify-center overflow-y-auto px-4 py-8 text-sm text-on-surface-subtle',
                    className,
                )}
            >
                <p>{t('conversations.empty.title')}</p>
            </div>
        );
    }

    return (
        <div
            role="log"
            aria-live="polite"
            className={cn('flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 py-4', className)}
        >
            {messages.map((message) => {
                if (message.sender_type === 'system') {
                    return <SystemEventRow key={message.uuid} message={message} locale={locale} />;
                }

                const time = formatMessageTime(message.created_at);
                const isInternalNote = message.direction === 'internal_note';
                const isInbound = message.direction === 'inbound' && !isInternalNote;
                const isAi =
                    message.direction === 'outbound' &&
                    message.sender_type === 'agent' &&
                    message.sender_agent?.kind === 'ai';

                const senderName = isInbound
                    ? contactName
                    : message.sender_agent?.display_name ||
                      (isAi ? t('ai.agentName') : t('conversations.detail.assignedAgent'));

                const matchingTrace = isAi ? (traceByMessageUuid.get(message.uuid) ?? null) : null;
                const verdict = matchingTrace?.jev_verdict?.trim() ?? '';
                const sourceCount = matchingTrace?.retrieved_chunks.length ?? 0;

                if (isInternalNote) {
                    return (
                        <div
                            key={message.uuid}
                            data-message-uuid={message.uuid}
                            data-message-kind="internal_note"
                            className="flex flex-col items-end gap-1"
                        >
                            <div className="flex items-center gap-1.5 text-xs text-on-surface-subtle">
                                <StickyNote className="size-3.5 text-on-note-container" aria-hidden="true" />
                                <span className="font-medium text-on-note-container">{senderName}</span>
                                {message.sender_agent ? <AgentKindBadge kind={message.sender_agent.kind} /> : null}
                                {time ? <span className="tabular-nums">• {time}</span> : null}
                            </div>

                            <div className="max-w-[85%] rounded-lg border border-note-border bg-note-container px-3.5 py-2.5 text-[13px] leading-relaxed text-on-note-container">
                                <p className="whitespace-pre-wrap break-words">{message.body}</p>
                                <MessageAttachments attachments={message.attachments} />
                            </div>
                        </div>
                    );
                }

                return (
                    <div
                        key={message.uuid}
                        data-message-uuid={message.uuid}
                        data-message-kind={isInbound ? 'inbound' : isAi ? 'ai_outbound' : 'human_outbound'}
                        className={cn('flex flex-col gap-1', isInbound ? 'items-start' : 'items-end')}
                    >
                        <div className="flex items-center gap-1.5 text-xs text-on-surface-subtle">
                            {isAi ? <Sparkles className="size-3.5 text-on-ai-container" aria-hidden="true" /> : null}
                            <span
                                className={cn('font-medium', isAi ? 'text-on-ai-container' : 'text-on-surface-variant')}
                            >
                                {senderName}
                            </span>
                            {!isInbound && message.sender_agent ? (
                                <AgentKindBadge kind={message.sender_agent.kind} />
                            ) : null}
                            {time ? <span className="tabular-nums">• {time}</span> : null}
                        </div>

                        <div
                            className={cn(
                                'max-w-[85%] rounded-lg px-3.5 py-2.5 text-[13px] leading-relaxed',
                                isInbound && 'bg-muted text-foreground',
                                isAi && 'border border-ai-border bg-ai-container text-on-ai-container',
                                !isInbound && !isAi && 'bg-primary text-primary-foreground',
                            )}
                        >
                            <p className="whitespace-pre-wrap break-words">{message.body}</p>
                            <MessageAttachments attachments={message.attachments} />
                        </div>

                        {!isInbound ? (
                            <div className="flex items-center gap-2">
                                <DeliveryStatusIndicator
                                    status={message.delivery_status}
                                    attempts={message.attempts}
                                    lastError={message.last_error}
                                />
                            </div>
                        ) : null}

                        {matchingTrace ? (
                            <p
                                data-trace-uuid={matchingTrace.uuid}
                                className="text-center text-xs tabular-nums text-on-surface-subtle"
                            >
                                {t('conversations.traces.ragFooter', {
                                    count: String(sourceCount),
                                    verdict: verdict || '—',
                                })}
                            </p>
                        ) : null}
                    </div>
                );
            })}
        </div>
    );
}
