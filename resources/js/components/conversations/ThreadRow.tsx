import { Link } from '@inertiajs/react';
import { AlertTriangle, Bot, Clock, PauseCircle, User } from 'lucide-react';

import { Avatar, AvatarFallback } from '@/components/ui/avatar';
import { Badge } from '@/components/ui/badge';
import { createTranslator, type SupportedLocale } from '@/i18n';
import {
    CHANNEL_COLOR_CLASSES,
    CHANNEL_ICONS,
    CHANNEL_LABELS,
    formatUtcTimestamp,
    getWhatsAppWindowState,
    type TypingIndicatorEntry,
    type WhatsAppWindowState,
} from '@/lib/conversation-utils';
import { cn } from '@/lib/utils';
import type { AIControlState, Conversation, ConversationStatus } from '@/types';

export interface ThreadRowProps {
    conversation: Conversation;
    href: string;
    isSelected: boolean;
    locale: SupportedLocale;
    nowMs: number;
    typingEntries?: TypingIndicatorEntry[];
    onSelect?: (conversation: Conversation) => void;
    className?: string;
}

const STATUS_I18N_KEYS: Record<ConversationStatus, 'status.open' | 'status.abandoned' | 'status.resolved'> = {
    open: 'status.open',
    abandoned: 'status.abandoned',
    resolved: 'status.resolved',
};

const AI_STATE_CLASSES: Record<AIControlState, string> = {
    ai_active: 'border-ai-border bg-ai-container text-on-ai-container',
    ai_paused: 'border-warning-border bg-warning-container text-on-warning-container',
    human: 'border-border bg-secondary text-secondary-foreground',
};

function resolveAIControlState(conversation: Conversation): AIControlState {
    if (conversation.ai_control_state) {
        return conversation.ai_control_state;
    }
    if (conversation.ai_paused) {
        return 'ai_paused';
    }
    if (conversation.assigned_agent?.kind === 'ai') {
        return 'ai_active';
    }
    return 'human';
}

function getContactInitials(name: string): string {
    const trimmed = name.trim();
    if (!trimmed) {
        return '?';
    }
    const parts = trimmed.split(/\s+/);
    if (parts.length === 1) {
        return parts[0].slice(0, 2).toUpperCase();
    }
    return `${parts[0][0] ?? ''}${parts[1][0] ?? ''}`.toUpperCase();
}

function getPreviewText(conversation: Conversation): string {
    if (conversation.subject && conversation.subject.trim().length > 0) {
        return conversation.subject.trim();
    }
    const lastPreview = conversation.channel_metadata?.last_message_preview;
    if (typeof lastPreview === 'string' && lastPreview.trim().length > 0) {
        return lastPreview.trim();
    }
    return CHANNEL_LABELS[conversation.inbox.channel];
}

function getWindowBadgeConfig(
    windowState: WhatsAppWindowState,
    t: ReturnType<typeof createTranslator>,
): { label: string; className: string; icon: 'clock' | 'alert' } | null {
    if (windowState === 'expiring') {
        return {
            label: t('conversations.window.expiring'),
            className: 'border-warning-border bg-warning-container text-on-warning-container',
            icon: 'clock',
        };
    }
    if (windowState === 'expired') {
        return {
            label: t('conversations.window.expired'),
            className: 'border-expired-border bg-expired-container text-on-expired-container',
            icon: 'alert',
        };
    }
    return null;
}

export function ThreadRow({
    conversation,
    href,
    isSelected,
    locale,
    nowMs,
    typingEntries = [],
    onSelect,
    className,
}: ThreadRowProps) {
    const t = createTranslator(locale);
    const channel = conversation.inbox.channel;
    const ChannelIcon = CHANNEL_ICONS[channel];
    const channelColorClass = CHANNEL_COLOR_CLASSES[channel];
    const aiState = resolveAIControlState(conversation);
    const aiLabel =
        aiState === 'ai_active' ? t('ai.agentName') : aiState === 'ai_paused' ? t('ai.ai_paused') : t('ai.human');
    const statusLabel = t(STATUS_I18N_KEYS[conversation.status]);
    const windowState = getWhatsAppWindowState(conversation, nowMs);
    const windowBadge = getWindowBadgeConfig(windowState, t);
    const unreadCount = conversation.unread_count ?? 0;
    const timestamp = formatUtcTimestamp(conversation.last_message_at ?? conversation.created_at);
    const contactName = conversation.contact.name || conversation.contact.email || conversation.contact.phone || '—';
    const previewText = getPreviewText(conversation);
    const isTyping = typingEntries.length > 0;
    const typingLabel = isTyping ? typingEntries.map((entry) => entry.displayName).join(', ') : '';
    const assignedName = conversation.assigned_agent?.display_name ?? t('conversations.row.unassigned');

    return (
        <li
            data-testid="thread-row"
            data-conversation-uuid={conversation.uuid}
            data-status={conversation.status}
            data-ai-state={aiState}
            data-channel={channel}
            data-window-state={windowState}
            className={cn('@container border-b border-border last:border-b-0', className)}
        >
            <Link
                href={href}
                aria-current={isSelected ? 'true' : undefined}
                onClick={() => onSelect?.(conversation)}
                className={cn(
                    'flex w-full min-w-0 items-start gap-3 px-3 py-3 text-left transition-colors hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none focus-visible:ring-inset',
                    isSelected ? 'bg-accent/70 text-accent-foreground' : 'bg-surface text-foreground',
                )}
            >
                {/* Avatar + channel micro-icon badge */}
                <div className="relative shrink-0">
                    <Avatar className="size-9 border border-border">
                        <AvatarFallback className="bg-muted text-xs font-medium text-muted-foreground">
                            {getContactInitials(contactName)}
                        </AvatarFallback>
                    </Avatar>
                    <span
                        data-testid="channel-micro-icon"
                        data-channel-icon={channel}
                        title={CHANNEL_LABELS[channel]}
                        className="absolute -right-0.5 -bottom-0.5 flex size-4 items-center justify-center rounded-full border border-surface bg-surface"
                    >
                        <ChannelIcon
                            className={cn('size-4', channelColorClass)}
                            strokeWidth={1.75}
                            aria-hidden="true"
                        />
                    </span>
                </div>

                {/* Compact 3-line structure with @container progressive degradation */}
                <div className="flex min-w-0 flex-1 flex-col gap-1">
                    {/* Line 1: contact, timestamp, unread badge */}
                    <div className="flex min-w-0 items-center justify-between gap-2">
                        <span className="truncate text-sm font-semibold text-foreground">{contactName}</span>
                        <div className="flex shrink-0 items-center gap-1.5">
                            {timestamp ? (
                                <time
                                    dateTime={conversation.last_message_at ?? conversation.created_at}
                                    className="text-[11px] font-medium text-on-surface-subtle tabular-nums"
                                >
                                    {timestamp}
                                </time>
                            ) : null}
                            {unreadCount > 0 ? (
                                <span
                                    data-testid="unread-badge"
                                    aria-label={t('conversations.row.unread', { count: String(unreadCount) })}
                                    className="inline-flex min-w-5 items-center justify-center rounded-full bg-unread-badge px-1.5 py-0.5 text-[10px] leading-none font-semibold text-on-unread-badge tabular-nums"
                                >
                                    {unreadCount}
                                </span>
                            ) : null}
                        </div>
                    </div>

                    {/* Line 2: truncated preview or live typing indicator */}
                    <div className="flex min-w-0 items-center justify-between gap-2">
                        {isTyping ? (
                            <p
                                data-testid="typing-indicator"
                                className="flex min-w-0 items-center gap-1.5 truncate text-xs font-medium text-on-ai-container"
                            >
                                <span className="size-1.5 shrink-0 rounded-full bg-emerald-dot" aria-hidden="true" />
                                <span className="truncate">{typingLabel}…</span>
                            </p>
                        ) : (
                            <p className="truncate text-xs text-on-surface-variant">{previewText}</p>
                        )}

                        <span className="hidden shrink-0 items-center gap-1 text-[11px] text-on-surface-subtle @sm:inline-flex">
                            {conversation.assigned_agent ? (
                                <span className="size-1.5 shrink-0 rounded-full bg-emerald-dot" aria-hidden="true" />
                            ) : null}
                            <span className="max-w-[110px] truncate">{assignedName}</span>
                        </span>
                    </div>

                    {/* Line 3: AI mode, inbox, status, and WhatsApp 24h window indicator */}
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                        <Badge
                            variant="outline"
                            data-testid="ai-mode-badge"
                            data-ai-mode={aiState}
                            className={cn('gap-1 px-1.5 py-0 text-[10px] font-medium', AI_STATE_CLASSES[aiState])}
                        >
                            {aiState === 'ai_active' ? (
                                <Bot className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            ) : aiState === 'ai_paused' ? (
                                <PauseCircle className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            ) : (
                                <User className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            )}
                            <span>{aiLabel}</span>
                        </Badge>

                        <span className="truncate text-[11px] text-on-surface-subtle">{conversation.inbox.name}</span>

                        <Badge
                            variant="outline"
                            data-testid="status-badge"
                            className="hidden border-border px-1.5 py-0 text-[10px] font-medium text-on-surface-variant @xs:inline-flex"
                        >
                            {statusLabel}
                        </Badge>

                        {windowBadge ? (
                            <Badge
                                variant="outline"
                                data-testid="whatsapp-window-badge"
                                data-window-state={windowState}
                                className={cn('gap-1 px-1.5 py-0 text-[10px] font-medium', windowBadge.className)}
                            >
                                {windowBadge.icon === 'clock' ? (
                                    <Clock className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                                ) : (
                                    <AlertTriangle className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                                )}
                                <span className="truncate">{windowBadge.label}</span>
                            </Badge>
                        ) : null}
                    </div>
                </div>
            </Link>
        </li>
    );
}
