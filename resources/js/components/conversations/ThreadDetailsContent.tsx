import { useMemo } from 'react';
import { FileText, X } from 'lucide-react';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { createTranslator } from '@/i18n';
import { cn } from '@/lib/utils';
import type { Agent, AITurnTrace, Conversation, ConversationDetail } from '@/types';

const UNASSIGNED_VALUE = '__unassigned__';

export interface ThreadDetailsContentProps {
    conversation: ConversationDetail | Conversation;
    agents: Agent[];
    aiTurnTraces: AITurnTrace[];
    locale?: string | null;
    isBusy?: boolean;
    onAssignAgent?: (agentUuid: string | null) => void;
    onClose?: () => void;
    className?: string;
}

function formatWindowRemaining(expiresAt?: string | null): { label: string; expired: boolean } | null {
    if (typeof expiresAt !== 'string' || expiresAt.trim().length === 0) {
        return null;
    }

    const expiryMs = Date.parse(expiresAt);
    if (!Number.isFinite(expiryMs)) {
        return null;
    }

    const diffMs = expiryMs - Date.now();
    if (diffMs <= 0) {
        return { label: '', expired: true };
    }

    const totalMinutes = Math.floor(diffMs / 60_000);
    const hours = Math.floor(totalMinutes / 60);
    const minutes = totalMinutes % 60;

    if (hours > 0) {
        return { label: `${hours}h ${minutes}m`, expired: false };
    }
    return { label: `${Math.max(1, minutes)}m`, expired: false };
}

function formatTraceTime(iso?: string): string | null {
    if (typeof iso !== 'string' || iso.trim().length === 0) {
        return null;
    }

    const date = new Date(iso);
    if (Number.isNaN(date.getTime())) {
        return null;
    }

    const hours = String(date.getHours()).padStart(2, '0');
    const minutes = String(date.getMinutes()).padStart(2, '0');
    return `${hours}:${minutes}`;
}

function verdictPillClass(verdict: string): string {
    const normalized = verdict.toLowerCase();
    if (normalized.includes('handoff') || normalized.includes('escalat') || normalized.includes('reject')) {
        return 'border-warning-border bg-warning-container text-on-warning-container';
    }
    if (normalized.includes('approv') || normalized.includes('reply') || normalized.includes('sent')) {
        return 'border-ai-border bg-ai-container text-on-ai-container';
    }
    return 'border-border bg-secondary text-secondary-foreground';
}

export function ThreadDetailsContent({
    conversation,
    agents,
    aiTurnTraces,
    locale,
    isBusy = false,
    onAssignAgent,
    onClose,
    className,
}: ThreadDetailsContentProps) {
    const t = useMemo(() => createTranslator(locale), [locale]);

    const selectableAgents = useMemo(() => {
        const activeHumans = agents.filter((agent) => agent.kind === 'human' && agent.is_active);
        const current = conversation.assigned_agent;
        if (current && !activeHumans.some((agent) => agent.uuid === current.uuid)) {
            return [current, ...activeHumans];
        }
        return activeHumans;
    }, [agents, conversation.assigned_agent]);

    const selectedAgentValue = conversation.assigned_agent?.uuid ?? UNASSIGNED_VALUE;
    const categoryValue = conversation.inbox.category.trim() || t('conversations.detail.uncategorized');
    const windowState = useMemo(
        () => formatWindowRemaining(conversation.messaging_window_expires_at),
        [conversation.messaging_window_expires_at],
    );

    const handleAgentChange = (value: string) => {
        if (!onAssignAgent) {
            return;
        }
        onAssignAgent(value === UNASSIGNED_VALUE ? null : value);
    };

    return (
        <div
            data-testid="thread-details-content"
            className={cn(
                'flex flex-col gap-4 rounded-[8px] border border-border bg-surface p-4 text-foreground',
                className,
            )}
        >
            <div className="flex items-center justify-between gap-2">
                <h2 className="min-w-0 truncate text-sm font-semibold text-foreground">
                    {t('conversations.detail.title')}
                </h2>
                {onClose ? (
                    <Button
                        type="button"
                        variant="ghost"
                        size="icon"
                        className="size-7 shrink-0 text-on-surface-variant hover:text-foreground"
                        aria-label={t('conversations.detail.close')}
                        onClick={onClose}
                    >
                        <X className="size-4" aria-hidden="true" />
                    </Button>
                ) : null}
            </div>

            {windowState ? (
                <div className="flex items-center">
                    <Badge
                        variant="outline"
                        className={cn(
                            'rounded-md border px-2 py-0.5 text-xs font-medium tabular-nums',
                            windowState.expired
                                ? 'border-expired-border bg-expired-container text-on-expired-container'
                                : 'border-warning-border bg-warning-container text-on-warning-container',
                        )}
                    >
                        {windowState.expired
                            ? t('conversations.detail.windowExpired')
                            : t('conversations.detail.window', { remaining: windowState.label })}
                    </Badge>
                </div>
            ) : null}

            <div className="flex flex-col gap-2">
                <p className="text-[11px] font-semibold tracking-wider text-on-surface-subtle uppercase">
                    {t('conversations.detail.assignmentSection')}
                </p>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <div className="flex min-w-0 flex-col gap-1">
                        <span className="text-xs text-on-surface-variant">
                            {t('conversations.detail.assignedAgent')}
                        </span>
                        <Select value={selectedAgentValue} onValueChange={handleAgentChange} disabled={isBusy}>
                            <SelectTrigger size="sm" className="w-full min-w-0">
                                <SelectValue placeholder={t('conversations.detail.unassigned')} />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value={UNASSIGNED_VALUE}>{t('conversations.detail.unassigned')}</SelectItem>
                                {selectableAgents.map((agent) => (
                                    <SelectItem key={agent.uuid} value={agent.uuid}>
                                        {agent.display_name}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    </div>

                    <div className="flex min-w-0 flex-col gap-1">
                        <span className="text-xs text-on-surface-variant">{t('conversations.detail.category')}</span>
                        <div className="flex h-8 min-w-0 items-center rounded-md border border-border bg-muted/40 px-2.5 text-xs font-medium text-foreground">
                            <span className="truncate">{categoryValue}</span>
                        </div>
                    </div>
                </div>
            </div>

            <div className="flex flex-col gap-2">
                <p className="text-[11px] font-semibold tracking-wider text-on-surface-subtle uppercase">
                    {t('conversations.traces.title')}
                </p>

                {aiTurnTraces.length === 0 ? (
                    <p className="rounded-[6px] border border-border bg-muted/30 px-3 py-2 text-xs text-on-surface-variant">
                        {t('conversations.traces.empty')}
                    </p>
                ) : (
                    <div className="flex flex-col gap-2">
                        {aiTurnTraces.map((trace) => {
                            const verdictLabel = trace.jev_verdict?.trim() || trace.outcome;
                            const traceTime = formatTraceTime(trace.created_at);
                            const metrics: string[] = [];

                            if (typeof trace.total_latency_ms === 'number' && Number.isFinite(trace.total_latency_ms)) {
                                metrics.push(`${trace.total_latency_ms}ms`);
                            }
                            if (typeof trace.total_tokens === 'number' && Number.isFinite(trace.total_tokens)) {
                                metrics.push(`${trace.total_tokens} tok`);
                            }

                            return (
                                <article
                                    key={trace.uuid}
                                    className="flex flex-col gap-1.5 rounded-[6px] border border-border bg-surface p-2.5"
                                >
                                    <div className="flex items-center justify-between gap-2">
                                        <span
                                            className={cn(
                                                'inline-flex items-center rounded-full border px-2 py-0.5 text-[11px] font-medium',
                                                verdictPillClass(verdictLabel),
                                            )}
                                        >
                                            {verdictLabel}
                                        </span>
                                        {traceTime ? (
                                            <span className="shrink-0 text-[11px] text-on-surface-subtle tabular-nums">
                                                {traceTime}
                                            </span>
                                        ) : null}
                                    </div>

                                    {trace.reason ? (
                                        <p className="text-[13px] leading-snug text-foreground">{trace.reason}</p>
                                    ) : null}

                                    {metrics.length > 0 ? (
                                        <p className="text-[11px] text-on-surface-subtle tabular-nums">
                                            {metrics.join(' · ')}
                                        </p>
                                    ) : null}

                                    {trace.retrieved_chunks.length > 0 ? (
                                        <div className="flex flex-wrap gap-1.5 pt-0.5">
                                            {trace.retrieved_chunks.map((chunk) => {
                                                const trimmedTitle =
                                                    typeof chunk.item_title === 'string' ? chunk.item_title.trim() : '';
                                                const label =
                                                    trimmedTitle.length > 0
                                                        ? trimmedTitle
                                                        : t('conversations.traces.untitledSource');

                                                return (
                                                    <span
                                                        key={`${trace.uuid}-${chunk.item_uuid}-${chunk.chunk_index}`}
                                                        className="inline-flex max-w-full items-center gap-1 rounded border border-border bg-muted/40 px-1.5 py-0.5 text-[11px] text-on-surface-variant"
                                                    >
                                                        <FileText
                                                            className="size-3 shrink-0 text-on-surface-subtle"
                                                            aria-hidden="true"
                                                        />
                                                        <span className="truncate">{label}</span>
                                                    </span>
                                                );
                                            })}
                                        </div>
                                    ) : null}
                                </article>
                            );
                        })}
                    </div>
                )}
            </div>
        </div>
    );
}
