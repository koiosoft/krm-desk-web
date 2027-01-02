import {
    AlertCircle,
    ArrowLeft,
    Check,
    ExternalLink,
    Info,
    MoreHorizontal,
    Pin,
    PinOff,
    Sparkles,
    User,
    UserCheck,
    X,
} from 'lucide-react';
import { useMemo } from 'react';

import { AgentKindBadge } from '@/components/conversations/ConversationBadges';
import { Avatar, AvatarFallback } from '@/components/ui/avatar';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { createTranslator } from '@/i18n';
import {
    CHANNEL_COLOR_CLASSES,
    CHANNEL_ICONS,
    CHANNEL_LABELS,
    getWhatsAppWindowState,
    STATUS_LABELS,
    type WhatsAppWindowState,
} from '@/lib/conversation-utils';
import { cn } from '@/lib/utils';
import type { AIControlState, Conversation, ConversationStatus } from '@/types';

export type ChatHeaderLayout = 'desktop' | 'mobile';

export interface ChatHeaderActionOption {
    id: string;
    label: string;
    status: ConversationStatus;
    onSelect: (status: ConversationStatus) => void;
    disabled?: boolean;
}

export interface ChatHeaderProps {
    conversation: Conversation;
    /** Fully built filter-preserving URL for opening the conversation in a separate tab. */
    openInNewTabHref: string;
    locale?: string | null;
    nowMs?: number;
    windowState?: WhatsAppWindowState;
    windowRemainingLabel?: string | null;
    layout?: ChatHeaderLayout;
    isPinned?: boolean;
    isDetailsOpen?: boolean;
    isBusy?: boolean;
    isTakingControl?: boolean;
    isReturningToAi?: boolean;
    isResolving?: boolean;
    errorMessage?: string | null;
    /** Supported status-transition actions for the mobile overflow menu. Empty array omits the menu. */
    mobileStatusActions?: ChatHeaderActionOption[];
    onBack?: () => void;
    onClosePanel?: () => void;
    onToggleDetails?: () => void;
    onTogglePin?: () => void;
    onTakeControl?: () => void;
    onReturnToAi?: () => void;
    onResolve?: () => void;
    className?: string;
}

function getContactInitials(name: string): string {
    const parts = name.trim().split(/\s+/).filter(Boolean);
    if (parts.length === 0) {
        return '?';
    }
    if (parts.length === 1) {
        return parts[0].slice(0, 2).toUpperCase();
    }
    return `${parts[0][0] ?? ''}${parts[parts.length - 1][0] ?? ''}`.toUpperCase();
}

function resolveAiControlState(conversation: Conversation): AIControlState {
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

export function ChatHeader({
    conversation,
    openInNewTabHref,
    locale,
    nowMs,
    windowState: windowStateProp,
    windowRemainingLabel,
    layout = 'desktop',
    isPinned = false,
    isDetailsOpen = false,
    isBusy = false,
    isTakingControl = false,
    isReturningToAi = false,
    isResolving = false,
    errorMessage = null,
    mobileStatusActions = [],
    onBack,
    onClosePanel,
    onToggleDetails,
    onTogglePin,
    onTakeControl,
    onReturnToAi,
    onResolve,
    className,
}: ChatHeaderProps) {
    const t = useMemo(() => createTranslator(locale), [locale]);
    const aiState = resolveAiControlState(conversation);
    const channel = conversation.inbox.channel;
    const ChannelIcon = CHANNEL_ICONS[channel];
    const channelLabel = CHANNEL_LABELS[channel];
    const channelColorClass = CHANNEL_COLOR_CLASSES[channel];

    const resolvedWindowState = useMemo(() => {
        if (windowStateProp) {
            return windowStateProp;
        }
        if (nowMs === undefined) {
            return null;
        }
        return getWhatsAppWindowState(conversation, nowMs);
    }, [conversation, nowMs, windowStateProp]);

    const statusLabel = useMemo(() => {
        switch (conversation.status) {
            case 'open':
                return t('status.open');
            case 'abandoned':
                return t('status.abandoned');
            case 'resolved':
                return t('status.resolved');
            default:
                return STATUS_LABELS.open;
        }
    }, [conversation.status, t]);

    const handlerLabel = useMemo(() => {
        const modeLabel =
            aiState === 'ai_active'
                ? t('ai.ai_active')
                : aiState === 'ai_paused'
                  ? t('ai.ai_paused')
                  : t('ai.human');
        const agentName = conversation.assigned_agent?.display_name;
        return agentName ? `${modeLabel} • ${agentName}` : modeLabel;
    }, [aiState, conversation.assigned_agent?.display_name, t]);

    const showTakeControl = Boolean(onTakeControl) && (aiState === 'ai_active' || aiState === 'ai_paused');
    const showReturnToAi = Boolean(onReturnToAi) && (aiState === 'human' || aiState === 'ai_paused');
    const showResolve = Boolean(onResolve) && conversation.status !== 'resolved';
    const anyActionBusy = isBusy || isTakingControl || isReturningToAi || isResolving;

    const handlerPillClasses = cn(
        'inline-flex max-w-full min-w-0 items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-medium',
        aiState === 'ai_active'
            ? 'border-ai-border bg-ai-container text-on-ai-container'
            : aiState === 'ai_paused'
              ? 'border-warning-border bg-warning-container text-on-warning-container'
              : 'border-border bg-secondary text-secondary-foreground',
    );

    const windowBadge =
        resolvedWindowState === 'expired' ? (
            <Badge
                variant="outline"
                data-window-state="expired"
                className="border-expired-border bg-expired-container text-on-expired-container text-[11px] font-medium tabular-nums"
            >
                {t('conversations.window.expiredShort')}
            </Badge>
        ) : resolvedWindowState === 'expiring' ? (
            <Badge
                variant="outline"
                data-window-state="expiring"
                className="border-warning-border bg-warning-container text-on-warning-container text-[11px] font-medium tabular-nums"
            >
                {windowRemainingLabel ?? t('conversations.window.expiringShort')}
            </Badge>
        ) : resolvedWindowState === 'active' ? (
            <Badge
                variant="outline"
                data-window-state="active"
                className="border-border bg-muted text-muted-foreground text-[11px] font-medium tabular-nums"
            >
                {windowRemainingLabel ?? t('conversations.window.active')}
            </Badge>
        ) : null;

    const statusBadge = (
        <Badge
            variant={conversation.status === 'open' ? 'secondary' : 'outline'}
            data-conversation-status={conversation.status}
            className="text-[11px] font-medium"
        >
            {statusLabel}
        </Badge>
    );

    const errorBanner = errorMessage ? (
        <div
            role="alert"
            className="flex items-center gap-2 rounded-md border border-expired-border bg-expired-container px-2.5 py-1.5 text-xs text-on-expired-container"
        >
            <AlertCircle className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
            <span className="min-w-0 flex-1">{errorMessage}</span>
        </div>
    ) : null;

    if (layout === 'mobile') {
        return (
            <header
                className={cn(
                    'flex shrink-0 flex-col gap-2 border-b border-border bg-surface px-3 py-2.5',
                    className,
                )}
            >
                <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-1 items-center gap-2">
                        {onBack ? (
                            <Button
                                type="button"
                                variant="ghost"
                                size="icon"
                                className="size-8 shrink-0"
                                onClick={onBack}
                                aria-label={t('common.back')}
                            >
                                <ArrowLeft className="size-4" strokeWidth={1.75} aria-hidden="true" />
                            </Button>
                        ) : null}

                        <div className="relative shrink-0">
                            <Avatar className="size-9">
                                <AvatarFallback className="text-xs font-semibold">
                                    {getContactInitials(conversation.contact.name)}
                                </AvatarFallback>
                            </Avatar>
                            <span
                                aria-hidden="true"
                                className="absolute -right-0.5 -bottom-0.5 flex size-4 items-center justify-center rounded-full border border-surface bg-surface"
                            >
                                <ChannelIcon className={cn('size-3', channelColorClass)} strokeWidth={1.75} />
                            </span>
                        </div>

                        <div className="flex min-w-0 flex-1 flex-col">
                            <span className="truncate text-sm font-semibold text-foreground">
                                {conversation.contact.name}
                            </span>
                            <div className="flex min-w-0 items-center gap-1.5 text-xs text-on-surface-subtle">
                                <span className="truncate">{conversation.inbox.name}</span>
                                <span aria-hidden="true">•</span>
                                <span className="shrink-0">{channelLabel}</span>
                            </div>
                        </div>
                    </div>

                    <div className="flex shrink-0 items-center gap-1">
                        {onToggleDetails ? (
                            <Button
                                type="button"
                                variant={isDetailsOpen ? 'secondary' : 'ghost'}
                                size="icon"
                                data-testid="info-traces-btn"
                                aria-pressed={isDetailsOpen}
                                aria-label={t('conversations.info.title')}
                                className="size-8 shrink-0"
                                onClick={onToggleDetails}
                            >
                                <Info className="size-4" strokeWidth={1.75} aria-hidden="true" />
                            </Button>
                        ) : null}

                        {mobileStatusActions.length > 0 ? (
                            <DropdownMenu>
                                <DropdownMenuTrigger asChild>
                                    <Button
                                        type="button"
                                        variant="ghost"
                                        size="icon"
                                        aria-label={t('conversations.actions.more')}
                                        className="size-8 shrink-0"
                                        disabled={anyActionBusy}
                                    >
                                        <MoreHorizontal className="size-4" strokeWidth={1.75} aria-hidden="true" />
                                    </Button>
                                </DropdownMenuTrigger>
                                <DropdownMenuContent align="end">
                                    {mobileStatusActions.map((action) => (
                                        <DropdownMenuItem
                                            key={action.id}
                                            disabled={anyActionBusy || action.disabled}
                                            onSelect={() => action.onSelect(action.status)}
                                        >
                                            {action.label}
                                        </DropdownMenuItem>
                                    ))}
                                </DropdownMenuContent>
                            </DropdownMenu>
                        ) : null}
                    </div>
                </div>

                <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-2">
                    <div className="flex min-w-0 items-center gap-1.5">
                        <span data-testid="mobile-handler-pill" className={handlerPillClasses}>
                            {aiState === 'ai_active' ? (
                                <Sparkles className="size-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            ) : (
                                <User className="size-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            )}
                            <span data-testid="mobile-handler-label" className="truncate">
                                {handlerLabel}
                            </span>
                        </span>
                        {conversation.assigned_agent ? (
                            <AgentKindBadge kind={conversation.assigned_agent.kind} className="shrink-0" />
                        ) : null}
                        {statusBadge}
                        {windowBadge}
                    </div>

                    <div className="flex shrink-0 items-center gap-1.5">
                        {showTakeControl ? (
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                className="h-7 gap-1 rounded-md px-2.5 text-xs"
                                disabled={anyActionBusy}
                                onClick={onTakeControl}
                            >
                                <UserCheck className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                                <span>{t('conversations.actions.takeControl')}</span>
                            </Button>
                        ) : null}

                        {showReturnToAi ? (
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                data-testid="mobile-return-ai-btn"
                                className="h-7 gap-1 rounded-full border-ai-border bg-ai-container/40 px-2.5 text-xs text-on-ai-container hover:bg-ai-container"
                                disabled={anyActionBusy}
                                onClick={onReturnToAi}
                            >
                                <Sparkles className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                                <span data-testid="mobile-return-ai-label">{t('conversations.actions.returnToAi')}</span>
                            </Button>
                        ) : null}

                        {showResolve ? (
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                data-testid="mobile-resolve-btn"
                                className="h-7 gap-1 rounded-full border-border px-2.5 text-xs text-foreground"
                                disabled={anyActionBusy}
                                onClick={onResolve}
                            >
                                <Check className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                                <span>{t('conversations.actions.resolve')}</span>
                            </Button>
                        ) : null}
                    </div>
                </div>

                {errorBanner}
            </header>
        );
    }

    return (
        <header
            className={cn(
                'flex shrink-0 flex-col gap-2 border-b border-border bg-surface px-4 py-2.5',
                className,
            )}
        >
            <div className="flex items-center justify-between gap-3">
                <div className="flex min-w-0 flex-1 items-center gap-2.5">
                    <div className="relative shrink-0">
                        <Avatar className="size-9">
                            <AvatarFallback className="text-xs font-semibold">
                                {getContactInitials(conversation.contact.name)}
                            </AvatarFallback>
                        </Avatar>
                        <span
                            aria-hidden="true"
                            className="absolute right-0 bottom-0 size-2.5 rounded-full border-2 border-surface bg-emerald-dot"
                        />
                    </div>

                    <div className="flex min-w-0 flex-1 items-center gap-2">
                        <h2 className="truncate text-sm font-semibold text-foreground">
                            {conversation.contact.name}
                        </h2>
                        <span data-testid="panel-handler-pill" className={handlerPillClasses}>
                            {aiState === 'ai_active' ? (
                                <Sparkles className="size-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            ) : (
                                <User className="size-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            )}
                            <span data-testid="panel-handler-label" className="truncate">
                                {handlerLabel}
                            </span>
                        </span>
                    </div>
                </div>

                <div className="flex shrink-0 items-center gap-1">
                    {onToggleDetails ? (
                        <Button
                            type="button"
                            variant={isDetailsOpen ? 'secondary' : 'ghost'}
                            size="icon"
                            data-testid="info-traces-btn"
                            aria-pressed={isDetailsOpen}
                            aria-label={t('conversations.info.title')}
                            title={t('conversations.info.title')}
                            className="size-7 shrink-0"
                            onClick={onToggleDetails}
                        >
                            <Info className="size-4" strokeWidth={1.75} aria-hidden="true" />
                        </Button>
                    ) : null}

                    {onTogglePin ? (
                        <Button
                            type="button"
                            variant={isPinned ? 'secondary' : 'ghost'}
                            size="icon"
                            aria-pressed={isPinned}
                            aria-label={t('conversations.info.pin')}
                            title={t('conversations.info.pin')}
                            className="hidden size-7 shrink-0 min-[1440px]:inline-flex"
                            onClick={onTogglePin}
                        >
                            {isPinned ? (
                                <PinOff className="size-4" strokeWidth={1.75} aria-hidden="true" />
                            ) : (
                                <Pin className="size-4" strokeWidth={1.75} aria-hidden="true" />
                            )}
                        </Button>
                    ) : null}

                    <Button
                        asChild
                        variant="ghost"
                        size="icon"
                        className="hidden size-7 shrink-0 md:inline-flex"
                    >
                        <a
                            href={openInNewTabHref}
                            target="_blank"
                            rel="noopener noreferrer"
                            aria-label={t('conversations.actions.openInNewTab')}
                            title={t('conversations.actions.openInNewTab')}
                        >
                            <ExternalLink className="size-4" strokeWidth={1.75} aria-hidden="true" />
                        </a>
                    </Button>

                    {onClosePanel ? (
                        <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            data-testid="close-panel-btn"
                            aria-label={t('conversations.info.closePanel')}
                            title={t('conversations.info.closePanel')}
                            className="size-7 shrink-0"
                            onClick={onClosePanel}
                        >
                            <X className="size-4" strokeWidth={1.75} aria-hidden="true" />
                        </Button>
                    ) : null}
                </div>
            </div>

            <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-xs text-on-surface-variant">
                    <span className="inline-flex min-w-0 items-center gap-1">
                        <ChannelIcon className={cn('size-4 shrink-0', channelColorClass)} strokeWidth={1.75} aria-hidden="true" />
                        <span className="truncate">{conversation.inbox.name}</span>
                        <span className="shrink-0 text-on-surface-subtle">({channelLabel})</span>
                    </span>
                    {conversation.contact.phone ? (
                        <>
                            <span aria-hidden="true" className="text-on-surface-subtle">•</span>
                            <span className="shrink-0 tabular-nums text-on-surface-subtle">
                                {conversation.contact.phone}
                            </span>
                        </>
                    ) : null}
                    {conversation.assigned_agent ? (
                        <AgentKindBadge kind={conversation.assigned_agent.kind} className="shrink-0" />
                    ) : null}
                    {statusBadge}
                    {windowBadge}
                </div>

                <div className="flex shrink-0 items-center gap-1.5">
                    {showTakeControl ? (
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            className="h-7 gap-1 rounded-md px-2.5 text-xs"
                            disabled={anyActionBusy}
                            onClick={onTakeControl}
                        >
                            <UserCheck className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            <span>{t('conversations.actions.takeControl')}</span>
                        </Button>
                    ) : null}

                    {showReturnToAi ? (
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            data-testid="return-to-ai-btn"
                            className="h-7 gap-1 rounded-md border-ai-border bg-ai-container/40 px-2.5 text-xs text-on-ai-container hover:bg-ai-container"
                            disabled={anyActionBusy}
                            onClick={onReturnToAi}
                        >
                            <Sparkles className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            <span data-testid="return-to-ai-label">{t('conversations.actions.returnToAi')}</span>
                        </Button>
                    ) : null}

                    {showResolve ? (
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            data-testid="resolve-btn"
                            className="h-7 gap-1 rounded-md border-border px-2.5 text-xs text-foreground"
                            disabled={anyActionBusy}
                            onClick={onResolve}
                        >
                            <Check className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            <span>{t('conversations.actions.resolve')}</span>
                        </Button>
                    ) : null}
                </div>
            </div>

            {errorBanner}
        </header>
    );
}
