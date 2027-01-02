import { useCallback, useEffect, useMemo, useState } from 'react';

import { ChatHeader, type ChatHeaderActionOption } from '@/components/conversations/ChatHeader';
import { MessageComposer, type ComposerMode } from '@/components/conversations/MessageComposer';
import { MessageTimeline } from '@/components/conversations/MessageTimeline';
import { ThreadDetailsContent } from '@/components/conversations/ThreadDetailsContent';
import { Popover, PopoverAnchor, PopoverContent } from '@/components/ui/popover';
import { Sheet, SheetContent, SheetTitle } from '@/components/ui/sheet';
import { createTranslator } from '@/i18n';
import { isBrowser } from '@/lib/realtime';
import { cn } from '@/lib/utils';
import type {
    Agent,
    AITurnTrace,
    Conversation,
    ConversationDetail as ConversationDetailRecord,
    Message,
} from '@/types';

export type DetailMode = 'overlay' | 'pinned' | 'fullscreen';

export interface ConversationDetailProps {
    conversation: ConversationDetailRecord | Conversation | null;
    messages?: Message[];
    agents?: Agent[];
    aiTurnTraces?: AITurnTrace[];
    openInNewTabHref?: string;
    locale?: string | null;
    nowMs?: number;
    mode?: DetailMode;
    isDetailsOpen?: boolean;
    defaultDetailsOpen?: boolean;
    defaultComposerMode?: ComposerMode;
    isBusy?: boolean;
    isTakingControl?: boolean;
    isReturningToAi?: boolean;
    isResolving?: boolean;
    errorMessage?: string | null;
    mobileStatusActions?: ChatHeaderActionOption[];
    composerDisabled?: boolean;
    composerDisabledReason?: string;
    outboundDisabled?: boolean;
    outboundDisabledReason?: string;
    onBack?: () => void;
    onClose?: () => void;
    onTogglePin?: () => void;
    onDetailsOpenChange?: (open: boolean) => void;
    onTakeControl?: () => void;
    onReturnToAi?: () => void;
    onResolve?: () => void;
    onAssignAgent?: (agentUuid: string | null) => void;
    onMessageCreated?: (message: Message) => void;
    className?: string;
}

const DESKTOP_MEDIA_QUERY = '(min-width: 768px)';
const PINNED_MEDIA_QUERY = '(min-width: 1440px)';

export function ConversationDetail({
    conversation,
    messages = [],
    agents = [],
    aiTurnTraces = [],
    openInNewTabHref,
    locale,
    nowMs,
    mode = 'overlay',
    isDetailsOpen: controlledDetailsOpen,
    defaultDetailsOpen = false,
    defaultComposerMode = 'outbound',
    isBusy = false,
    isTakingControl = false,
    isReturningToAi = false,
    isResolving = false,
    errorMessage = null,
    mobileStatusActions = [],
    composerDisabled = false,
    composerDisabledReason,
    outboundDisabled = false,
    outboundDisabledReason,
    onBack,
    onClose,
    onTogglePin,
    onDetailsOpenChange,
    onTakeControl,
    onReturnToAi,
    onResolve,
    onAssignAgent,
    onMessageCreated,
    className,
}: ConversationDetailProps) {
    const t = useMemo(() => createTranslator(locale), [locale]);

    const [isDesktop, setIsDesktop] = useState<boolean | null>(null);
    const [canPin, setCanPin] = useState<boolean>(false);
    const [uncontrolledDetailsOpen, setUncontrolledDetailsOpen] = useState<boolean>(defaultDetailsOpen);

    const isDetailsOpen = controlledDetailsOpen ?? uncontrolledDetailsOpen;

    const setDetailsOpen = useCallback(
        (next: boolean) => {
            if (controlledDetailsOpen === undefined) {
                setUncontrolledDetailsOpen(next);
            }
            onDetailsOpenChange?.(next);
        },
        [controlledDetailsOpen, onDetailsOpenChange],
    );

    const handleToggleDetails = useCallback(() => {
        setDetailsOpen(!isDetailsOpen);
    }, [isDetailsOpen, setDetailsOpen]);

    useEffect(() => {
        if (!isBrowser() || typeof window.matchMedia !== 'function') {
            return;
        }

        const desktopMql = window.matchMedia(DESKTOP_MEDIA_QUERY);
        const pinnedMql = window.matchMedia(PINNED_MEDIA_QUERY);

        const syncBreakpoints = () => {
            setIsDesktop(desktopMql.matches);
            setCanPin(pinnedMql.matches);
        };

        syncBreakpoints();

        desktopMql.addEventListener('change', syncBreakpoints);
        pinnedMql.addEventListener('change', syncBreakpoints);

        return () => {
            desktopMql.removeEventListener('change', syncBreakpoints);
            pinnedMql.removeEventListener('change', syncBreakpoints);
        };
    }, []);

    useEffect(() => {
        if (!isBrowser() || !conversation) {
            return;
        }

        const handleKeyDown = (event: KeyboardEvent) => {
            if (event.defaultPrevented || event.key !== 'Escape') {
                return;
            }
            if (isDetailsOpen) {
                event.preventDefault();
                setDetailsOpen(false);
                return;
            }
            if (onClose) {
                event.preventDefault();
                onClose();
            }
        };

        window.addEventListener('keydown', handleKeyDown);
        return () => {
            window.removeEventListener('keydown', handleKeyDown);
        };
    }, [conversation, isDetailsOpen, onClose, setDetailsOpen]);

    const effectiveMode: DetailMode = useMemo(() => {
        if (isDesktop === false) {
            return 'fullscreen';
        }
        if (mode === 'pinned' && canPin) {
            return 'pinned';
        }
        return mode === 'fullscreen' ? 'fullscreen' : 'overlay';
    }, [canPin, isDesktop, mode]);

    if (!conversation) {
        return (
            <section
                data-testid="conversation-panel-empty"
                className={cn(
                    'flex h-full min-h-0 flex-1 flex-col items-center justify-center border-l border-border bg-surface px-6 py-12 text-center',
                    className,
                )}
            >
                <h2 className="text-sm font-semibold text-foreground">
                    {t('conversations.empty.title')}
                </h2>
                <p className="mt-1 max-w-sm text-xs text-on-surface-subtle">
                    {t('conversations.empty.description')}
                </p>
            </section>
        );
    }

    const resolvedHref =
        openInNewTabHref ?? `/conversations/${encodeURIComponent(conversation.uuid)}`;
    const isPinnedLayout = effectiveMode === 'pinned';
    const isFullscreenLayout = effectiveMode === 'fullscreen';

    const panelClassName = cn(
        'flex flex-col bg-surface text-foreground',
        isPinnedLayout && 'h-full min-h-0 w-full shrink-0',
        isFullscreenLayout && 'fixed inset-0 z-40 h-dvh w-full',
        !isPinnedLayout && !isFullscreenLayout && 'h-full min-h-0 w-full',
        className,
    );

    const renderDetailsNode = (withClose: boolean) => (
        <ThreadDetailsContent
            conversation={conversation}
            agents={agents}
            aiTurnTraces={aiTurnTraces}
            locale={locale}
            isBusy={isBusy}
            onAssignAgent={onAssignAgent}
            onClose={withClose ? () => setDetailsOpen(false) : undefined}
            className="rounded-none border-0"
        />
    );

    return (
        <section
            data-testid="conversation-panel"
            data-detail-mode={effectiveMode}
            aria-label={conversation.contact.name}
            className={panelClassName}
        >
            <div className="relative shrink-0">
                <ChatHeader
                    conversation={conversation}
                    openInNewTabHref={resolvedHref}
                    locale={locale}
                    nowMs={nowMs}
                    layout={isFullscreenLayout ? 'mobile' : 'desktop'}
                    isPinned={isPinnedLayout}
                    isDetailsOpen={isDetailsOpen}
                    isBusy={isBusy}
                    isTakingControl={isTakingControl}
                    isReturningToAi={isReturningToAi}
                    isResolving={isResolving}
                    errorMessage={errorMessage}
                    mobileStatusActions={mobileStatusActions}
                    onBack={onBack ?? onClose}
                    onClosePanel={onClose}
                    onToggleDetails={handleToggleDetails}
                    onTogglePin={canPin ? onTogglePin : undefined}
                    onTakeControl={onTakeControl}
                    onReturnToAi={onReturnToAi}
                    onResolve={onResolve}
                />

                {isDesktop === true ? (
                    <Popover open={isDetailsOpen} onOpenChange={setDetailsOpen}>
                        <PopoverAnchor className="pointer-events-none absolute top-11 right-16 size-0" />
                        <PopoverContent
                            data-testid="info-traces-popover"
                            align="end"
                            side="bottom"
                            sideOffset={8}
                            className="max-h-[calc(100dvh-120px)] w-[360px] overflow-y-auto border border-border bg-surface p-0 shadow-lg"
                        >
                            {renderDetailsNode(true)}
                        </PopoverContent>
                    </Popover>
                ) : null}
            </div>

            <MessageTimeline
                messages={messages}
                contactName={conversation.contact.name}
                aiTurnTraces={aiTurnTraces}
                locale={locale}
            />

            <div className="shrink-0 border-t border-border bg-surface px-4 py-3">
                <MessageComposer
                    key={conversation.uuid}
                    conversationUuid={conversation.uuid}
                    channel={conversation.inbox.channel}
                    messaging_window_expires_at={conversation.messaging_window_expires_at}
                    locale={locale}
                    nowMs={nowMs}
                    defaultMode={defaultComposerMode}
                    disabled={composerDisabled}
                    disabledReason={composerDisabledReason}
                    outboundDisabled={outboundDisabled}
                    outboundDisabledReason={outboundDisabledReason}
                    onMessageCreated={onMessageCreated}
                />
            </div>

            {isDesktop === false ? (
                <Sheet open={isDetailsOpen} onOpenChange={setDetailsOpen}>
                    <SheetContent
                        side="bottom"
                        className="max-h-[85dvh] overflow-y-auto bg-surface p-0"
                    >
                        <SheetTitle className="sr-only">
                            {t('conversations.detail.title')}
                        </SheetTitle>
                        {renderDetailsNode(false)}
                    </SheetContent>
                </Sheet>
            ) : null}
        </section>
    );
}
