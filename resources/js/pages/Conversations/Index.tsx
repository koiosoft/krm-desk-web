import { router } from '@inertiajs/react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import type { ChatHeaderActionOption } from '@/components/conversations/ChatHeader';
import { ConversationDetail, type DetailMode } from '@/components/conversations/ConversationDetail';
import { ConversationsToolbar } from '@/components/conversations/ConversationsToolbar';
import { FiltersSheet } from '@/components/conversations/FiltersSheet';
import { FiltersSidebar } from '@/components/conversations/FiltersSidebar';
import { InboxScopeRibbon } from '@/components/conversations/InboxScopeRibbon';
import { ThreadList } from '@/components/conversations/ThreadList';
import { useConversationFilters } from '@/hooks/useConversationFilters';
import { useConversationsRealtime } from '@/hooks/useConversationsRealtime';
import { resolveLocale } from '@/i18n';
import AppLayout from '@/layouts/AppLayout';
import {
    STATUS_LABELS,
    buildConversationHref,
    formatUtcTimestamp,
    isInboxSelectableForCreation,
    isWhatsAppWindowExpired,
    type ConversationFilterInput,
    type SelectableInbox,
} from '@/lib/conversation-utils';
import { isBrowser } from '@/lib/realtime';
import { cn } from '@/lib/utils';
import {
    CONVERSATION_STATUSES,
    type Agent,
    type ConversationStatus,
    type ConversationTab,
    type ConversationsPageProps,
} from '@/types';

const DESKTOP_MEDIA_QUERY = '(min-width: 768px)';
const PINNED_MEDIA_QUERY = '(min-width: 1440px)';

function readErrorFromRecord(errors: Record<string, unknown> | undefined, field: string): string | undefined {
    const value = errors?.[field];
    return typeof value === 'string' && value.trim().length > 0 ? value : undefined;
}

export default function ConversationsIndex({
    active_tenant: activeTenant,
    membership,
    locale: localeProp,
    conversations,
    selected_conversation: selectedConversationProp,
    filters,
    filtered_total: filteredTotal,
    tab_counts: tabCounts,
    status_counts: statusCounts,
    status: flashStatus,
    inboxes: inboxesProp,
    agents: agentsProp,
    ai_turn_traces,
}: ConversationsPageProps) {
    const activeTenantUuid = activeTenant?.uuid ?? null;
    const selectedConversationUuid = selectedConversationProp?.uuid ?? null;
    const resolvedLocale = resolveLocale(localeProp);

    const {
        normalizedFilters,
        hasActiveFilters,
        applyFilters: applyConversationFilters,
        clearFilters: clearConversationFilters,
        clearPanelFilters,
        buildHref,
        buildPageHref,
    } = useConversationFilters({
        filters,
        selectedConversationUuid,
    });

    const {
        liveConversations,
        liveSelectedConversation,
        typingIndicators,
        connectionStatus,
        liveAvailability,
        setAvailability,
        nowMs,
        handleComposerMessageCreated,
    } = useConversationsRealtime({
        activeTenantUuid,
        selectedConversationUuid,
        conversations: conversations.data,
        selectedConversation: selectedConversationProp,
        filters: normalizedFilters,
        agents: agentsProp,
        initialAvailability: membership?.availability ?? 'offline',
    });

    const [isFiltersOpen, setIsFiltersOpen] = useState(false);
    const [isDesktop, setIsDesktop] = useState<boolean | null>(null);
    const [canPin, setCanPin] = useState(false);
    const [isPinned, setIsPinned] = useState(false);

    useEffect(() => {
        if (!isBrowser() || typeof window.matchMedia !== 'function') {
            setIsDesktop(false);
            setCanPin(false);
            return;
        }

        const desktopMql = window.matchMedia(DESKTOP_MEDIA_QUERY);
        const pinnedMql = window.matchMedia(PINNED_MEDIA_QUERY);

        const sync = () => {
            setIsDesktop(desktopMql.matches);
            setCanPin(pinnedMql.matches);
        };

        sync();
        desktopMql.addEventListener('change', sync);
        pinnedMql.addEventListener('change', sync);

        return () => {
            desktopMql.removeEventListener('change', sync);
            pinnedMql.removeEventListener('change', sync);
        };
    }, []);

    // Operational action & status transition state.
    const [updatingStatusTarget, setUpdatingStatusTarget] = useState<ConversationStatus | null>(null);
    const [isTakingControl, setIsTakingControl] = useState(false);
    const [isReturningToAi, setIsReturningToAi] = useState(false);
    const [isAssigningAgent, setIsAssigningAgent] = useState(false);
    const [statusActionError, setStatusActionError] = useState<string | null>(null);
    const isActionInFlight = isTakingControl || isReturningToAi || isAssigningAgent || updatingStatusTarget !== null;

    const readAckRef = useRef<{ lastMarkedUuid: string | null; inFlightUuid: string | null }>({
        lastMarkedUuid: null,
        inFlightUuid: null,
    });
    const activeSelectedUuidRef = useRef<string | null>(null);

    const activeConversationUuid = liveSelectedConversation?.uuid ?? null;
    const activeUnreadCount = liveSelectedConversation?.unread_count ?? 0;

    useEffect(() => {
        const previousUuid = activeSelectedUuidRef.current;
        activeSelectedUuidRef.current = activeConversationUuid;

        if (previousUuid !== activeConversationUuid) {
            readAckRef.current.lastMarkedUuid = null;
            readAckRef.current.inFlightUuid = null;
        }

        if (!activeConversationUuid) {
            return;
        }

        if (activeUnreadCount === 0) {
            if (readAckRef.current.lastMarkedUuid === activeConversationUuid) {
                readAckRef.current.lastMarkedUuid = null;
            }
            return;
        }

        if (activeUnreadCount <= 0) {
            return;
        }

        if (
            readAckRef.current.lastMarkedUuid === activeConversationUuid ||
            readAckRef.current.inFlightUuid === activeConversationUuid
        ) {
            return;
        }

        const requestUuid = activeConversationUuid;
        readAckRef.current.lastMarkedUuid = requestUuid;
        readAckRef.current.inFlightUuid = requestUuid;

        router.post(
            `/conversations/${encodeURIComponent(requestUuid)}/read`,
            {},
            {
                preserveState: true,
                preserveScroll: true,
                onError: (errors) => {
                    if (activeSelectedUuidRef.current !== requestUuid) {
                        return;
                    }
                    setStatusActionError(
                        readErrorFromRecord(errors, 'conversation') ?? 'Unable to mark this conversation as read.',
                    );
                },
                onFinish: () => {
                    if (readAckRef.current.inFlightUuid === requestUuid) {
                        readAckRef.current.inFlightUuid = null;
                    }
                },
            },
        );
    }, [activeConversationUuid, activeUnreadCount]);

    useEffect(() => {
        setStatusActionError(null);
    }, [selectedConversationUuid]);

    // Build derived catalogs from optional server props plus loaded conversations.
    const knownAgents = useMemo(() => {
        const byUuid = new Map<string, Agent>();
        for (const agent of agentsProp ?? []) {
            byUuid.set(agent.uuid, agent);
        }
        for (const conv of liveConversations) {
            if (conv.assigned_agent) {
                byUuid.set(conv.assigned_agent.uuid, conv.assigned_agent);
            }
        }
        if (liveSelectedConversation) {
            if (liveSelectedConversation.assigned_agent) {
                byUuid.set(liveSelectedConversation.assigned_agent.uuid, liveSelectedConversation.assigned_agent);
            }
            for (const msg of liveSelectedConversation.messages) {
                if (msg.sender_agent) {
                    byUuid.set(msg.sender_agent.uuid, msg.sender_agent);
                }
            }
        }
        return Array.from(byUuid.values()).sort((a, b) => a.display_name.localeCompare(b.display_name));
    }, [agentsProp, liveConversations, liveSelectedConversation]);

    const availableInboxes = useMemo(() => {
        const byUuid = new Map<string, SelectableInbox>();
        for (const inbox of inboxesProp ?? []) {
            if (isInboxSelectableForCreation(inbox)) {
                byUuid.set(inbox.uuid, inbox);
            }
        }
        for (const conv of liveConversations) {
            if (isInboxSelectableForCreation(conv.inbox)) {
                byUuid.set(conv.inbox.uuid, conv.inbox);
            }
        }
        if (liveSelectedConversation && isInboxSelectableForCreation(liveSelectedConversation.inbox)) {
            byUuid.set(liveSelectedConversation.inbox.uuid, liveSelectedConversation.inbox);
        }
        return Array.from(byUuid.values()).sort((a, b) => a.name.localeCompare(b.name));
    }, [inboxesProp, liveConversations, liveSelectedConversation]);

    const discoveredCategories = useMemo(() => {
        const categories = new Set<string>();
        for (const inbox of inboxesProp ?? []) {
            if (inbox.category.trim().length > 0) {
                categories.add(inbox.category.trim());
            }
        }
        for (const conv of liveConversations) {
            if (conv.inbox.category.trim().length > 0) {
                categories.add(conv.inbox.category.trim());
            }
        }
        if (liveSelectedConversation && liveSelectedConversation.inbox.category.trim().length > 0) {
            categories.add(liveSelectedConversation.inbox.category.trim());
        }
        if (normalizedFilters.category.trim().length > 0) {
            categories.add(normalizedFilters.category.trim());
        }
        return Array.from(categories).sort((a, b) => a.localeCompare(b));
    }, [inboxesProp, liveConversations, liveSelectedConversation, normalizedFilters.category]);

    const clearFilters = useCallback(() => {
        clearConversationFilters();
    }, [clearConversationFilters]);

    const handleApplyPanelFilters = useCallback(
        (next: ConversationFilterInput) => {
            applyConversationFilters({
                ...next,
                assigned_agent_uuid: next.assigned_agent_uuid ?? null,
            });
        },
        [applyConversationFilters],
    );

    const handleToggleInbox = useCallback(
        (inboxUuid: string) => {
            const current = normalizedFilters.inbox_uuids ?? [];
            const next = current.includes(inboxUuid)
                ? current.filter((uuid) => uuid !== inboxUuid)
                : [...current, inboxUuid];
            applyConversationFilters({
                ...normalizedFilters,
                inbox_uuids: next.length > 0 ? next : undefined,
            });
        },
        [applyConversationFilters, normalizedFilters],
    );

    const handleClearInboxes = useCallback(() => {
        applyConversationFilters({
            ...normalizedFilters,
            inbox_uuids: undefined,
        });
    }, [applyConversationFilters, normalizedFilters]);

    const handleTabChange = useCallback(
        (tab: ConversationTab) => {
            applyConversationFilters({
                ...normalizedFilters,
                tab,
            });
        },
        [applyConversationFilters, normalizedFilters],
    );

    const handleSearchChange = useCallback(
        (q: string) => {
            const trimmed = q.trim();
            applyConversationFilters({
                ...normalizedFilters,
                q: trimmed.length > 0 ? trimmed : undefined,
            });
        },
        [applyConversationFilters, normalizedFilters],
    );

    const handleCloseDetail = useCallback(() => {
        const href = buildConversationHref(null, normalizedFilters);
        router.get(href, {}, { preserveState: true, preserveScroll: true });
    }, [normalizedFilters]);

    const handleTogglePin = useCallback(() => {
        if (!canPin) {
            return;
        }
        setIsPinned((prev) => !prev);
    }, [canPin]);

    const handleTakeControl = useCallback(() => {
        if (!liveSelectedConversation || isActionInFlight) {
            return;
        }

        const targetUuid = liveSelectedConversation.uuid;
        setStatusActionError(null);

        router.post(
            `/conversations/${encodeURIComponent(targetUuid)}/take-control`,
            {},
            {
                preserveState: true,
                preserveScroll: true,
                onStart: () => setIsTakingControl(true),
                onError: (errors) => {
                    if (activeSelectedUuidRef.current !== targetUuid) {
                        return;
                    }
                    setStatusActionError(
                        readErrorFromRecord(errors, 'conversation') ??
                            readErrorFromRecord(errors, 'agent_uuid') ??
                            readErrorFromRecord(errors, 'status') ??
                            'Unable to take control of this conversation.',
                    );
                },
                onFinish: () => setIsTakingControl(false),
            },
        );
    }, [isActionInFlight, liveSelectedConversation]);

    const handleReturnToAi = useCallback(() => {
        if (!liveSelectedConversation || isActionInFlight) {
            return;
        }

        const targetUuid = liveSelectedConversation.uuid;
        setStatusActionError(null);

        router.post(
            `/conversations/${encodeURIComponent(targetUuid)}/return-to-ai`,
            {},
            {
                preserveState: true,
                preserveScroll: true,
                onStart: () => setIsReturningToAi(true),
                onError: (errors) => {
                    if (activeSelectedUuidRef.current !== targetUuid) {
                        return;
                    }
                    setStatusActionError(
                        readErrorFromRecord(errors, 'conversation') ??
                            readErrorFromRecord(errors, 'agent_uuid') ??
                            readErrorFromRecord(errors, 'status') ??
                            'Unable to return this conversation to AI.',
                    );
                },
                onFinish: () => setIsReturningToAi(false),
            },
        );
    }, [isActionInFlight, liveSelectedConversation]);

    const handleAssignAgent = useCallback(
        (agentUuid: string | null) => {
            if (!liveSelectedConversation || isActionInFlight) {
                return;
            }

            const targetUuid = liveSelectedConversation.uuid;
            setStatusActionError(null);

            router.post(
                `/conversations/${encodeURIComponent(targetUuid)}/assign`,
                { agent_uuid: agentUuid },
                {
                    preserveState: true,
                    preserveScroll: true,
                    onStart: () => setIsAssigningAgent(true),
                    onError: (errors) => {
                        if (activeSelectedUuidRef.current !== targetUuid) {
                            return;
                        }
                        setStatusActionError(
                            readErrorFromRecord(errors, 'agent_uuid') ??
                                readErrorFromRecord(errors, 'conversation') ??
                                'Unable to assign agent to this conversation.',
                        );
                    },
                    onFinish: () => setIsAssigningAgent(false),
                },
            );
        },
        [isActionInFlight, liveSelectedConversation],
    );

    const handleStatusTransition = useCallback(
        (nextStatus: ConversationStatus) => {
            if (!liveSelectedConversation || isActionInFlight) {
                return;
            }

            if (liveSelectedConversation.status === nextStatus) {
                return;
            }

            const targetUuid = liveSelectedConversation.uuid;
            setStatusActionError(null);

            router.post(
                `/conversations/${encodeURIComponent(targetUuid)}/status`,
                { status: nextStatus },
                {
                    preserveState: true,
                    preserveScroll: true,
                    onStart: () => setUpdatingStatusTarget(nextStatus),
                    onError: (errors) => {
                        if (activeSelectedUuidRef.current !== targetUuid) {
                            return;
                        }
                        setStatusActionError(
                            readErrorFromRecord(errors, 'status') ??
                                readErrorFromRecord(errors, 'agent_uuid') ??
                                readErrorFromRecord(errors, 'conversation') ??
                                'Unable to update conversation status.',
                        );
                    },
                    onFinish: () => setUpdatingStatusTarget(null),
                },
            );
        },
        [isActionInFlight, liveSelectedConversation],
    );

    const handleResolve = useCallback(() => {
        handleStatusTransition('resolved');
    }, [handleStatusTransition]);

    const mobileStatusActions = useMemo<ChatHeaderActionOption[]>(() => {
        if (!liveSelectedConversation) {
            return [];
        }
        return CONVERSATION_STATUSES.map((status) => ({
            id: status,
            label: STATUS_LABELS[status] ?? status,
            status,
            disabled: isActionInFlight || liveSelectedConversation.status === status,
            onSelect: handleStatusTransition,
        }));
    }, [handleStatusTransition, isActionInFlight, liveSelectedConversation]);

    const hasSelectedConversation = liveSelectedConversation !== null;
    const detailMode: DetailMode = isDesktop === false ? 'fullscreen' : canPin && isPinned ? 'pinned' : 'overlay';

    const openInNewTabHref = useMemo(() => {
        if (!liveSelectedConversation) {
            return undefined;
        }
        return buildConversationHref(liveSelectedConversation.uuid, normalizedFilters);
    }, [liveSelectedConversation, normalizedFilters]);

    const activeFilterCount =
        Number(Boolean(normalizedFilters.channels?.length)) +
        Number(normalizedFilters.status !== '') +
        Number(normalizedFilters.category.trim() !== '') +
        Number((normalizedFilters.assigned_agent_uuid ?? '').trim() !== '') +
        Number(Boolean(normalizedFilters.ai_state)) +
        Number(Boolean(normalizedFilters.window));

    const pageTitle = liveSelectedConversation
        ? `${liveSelectedConversation.contact.name} · Conversations`
        : activeTenant
          ? `Conversations · ${activeTenant.name}`
          : 'Conversations';

    const isWhatsappExpired = isWhatsAppWindowExpired(liveSelectedConversation, nowMs);
    const whatsappWindowExpiredAtLabel = formatUtcTimestamp(liveSelectedConversation?.messaging_window_expires_at);
    const whatsappExpiredReason = whatsappWindowExpiredAtLabel
        ? `WhatsApp 24-hour messaging window expired (${whatsappWindowExpiredAtLabel}). Outbound replies are blocked; internal notes remain available.`
        : 'WhatsApp 24-hour messaging window has expired. Outbound replies are blocked; internal notes remain available.';

    const showThreadList = !(detailMode === 'fullscreen' && hasSelectedConversation);

    return (
        <AppLayout
            title={pageTitle}
            fullHeight
            availability={liveAvailability}
            connectionStatus={connectionStatus}
            onAvailabilityChange={setAvailability}
        >
            <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
                <InboxScopeRibbon
                    inboxes={inboxesProp ?? []}
                    selectedInboxUuids={normalizedFilters.inbox_uuids ?? []}
                    filteredTotal={filteredTotal ?? conversations.total}
                    locale={resolvedLocale}
                    onToggleInbox={handleToggleInbox}
                    onClearInboxes={handleClearInboxes}
                    className="shrink-0"
                />

                <ConversationsToolbar
                    activeTab={normalizedFilters.tab ?? 'open'}
                    tabCounts={tabCounts}
                    searchQuery={normalizedFilters.q ?? ''}
                    activeFilterCount={activeFilterCount}
                    connectionStatus={connectionStatus}
                    locale={resolvedLocale}
                    onTabChange={handleTabChange}
                    onSearchChange={handleSearchChange}
                    onToggleFilters={() => setIsFiltersOpen((prev) => !prev)}
                    onClearFilters={clearFilters}
                    className="shrink-0"
                />

                {typeof flashStatus === 'string' && flashStatus.length > 0 ? (
                    <div
                        role="status"
                        className="shrink-0 border-b border-border bg-muted px-4 py-2 text-sm text-foreground"
                    >
                        {flashStatus}
                    </div>
                ) : null}

                <div className="relative flex min-h-0 flex-1 overflow-hidden">
                    {isDesktop === true ? (
                        <FiltersSidebar
                            open={isFiltersOpen}
                            onClose={() => setIsFiltersOpen(false)}
                            onApply={handleApplyPanelFilters}
                            appliedFilters={normalizedFilters}
                            inboxes={availableInboxes}
                            agents={knownAgents}
                            locale={resolvedLocale}
                            onClearPanelFilters={clearPanelFilters}
                            statusCounts={statusCounts}
                            matchingCount={filteredTotal}
                            ribbonVisibleCount={3}
                            categories={discoveredCategories}
                        />
                    ) : isDesktop === false ? (
                        <FiltersSheet
                            open={isFiltersOpen}
                            onOpenChange={setIsFiltersOpen}
                            onConfirm={handleApplyPanelFilters}
                            appliedFilters={normalizedFilters}
                            inboxes={availableInboxes}
                            agents={knownAgents}
                            locale={resolvedLocale}
                            onClearPanelFilters={clearPanelFilters}
                            statusCounts={statusCounts}
                            matchingCount={filteredTotal}
                            ribbonVisibleCount={1}
                            categories={discoveredCategories}
                        />
                    ) : null}

                    {showThreadList ? (
                        <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden border-r border-border bg-surface">
                            <ThreadList
                                conversations={liveConversations}
                                pagination={conversations}
                                selectedConversationUuid={liveSelectedConversation?.uuid ?? null}
                                typingIndicators={typingIndicators}
                                hasActiveFilters={hasActiveFilters}
                                nowMs={nowMs}
                                locale={resolvedLocale}
                                buildHref={buildHref}
                                buildPageHref={buildPageHref}
                                onClearFilters={clearFilters}
                            />
                        </div>
                    ) : null}

                    {hasSelectedConversation && liveSelectedConversation ? (
                        <div
                            className={cn(
                                'flex min-h-0 flex-col overflow-hidden bg-background',
                                detailMode === 'fullscreen' && 'min-w-0 flex-1',
                                detailMode === 'pinned' &&
                                    'w-[clamp(360px,32vw,480px)] shrink-0 border-l border-border',
                                detailMode === 'overlay' &&
                                    'pointer-events-auto absolute inset-y-0 right-0 z-20 w-[min(620px,100%)] border-l border-border shadow-xl',
                            )}
                        >
                            <ConversationDetail
                                key={liveSelectedConversation.uuid}
                                conversation={liveSelectedConversation}
                                messages={liveSelectedConversation.messages}
                                agents={knownAgents}
                                aiTurnTraces={ai_turn_traces ?? []}
                                openInNewTabHref={openInNewTabHref}
                                locale={resolvedLocale}
                                nowMs={nowMs}
                                mode={detailMode}
                                isBusy={isActionInFlight}
                                isTakingControl={isTakingControl}
                                isReturningToAi={isReturningToAi}
                                isResolving={updatingStatusTarget === 'resolved'}
                                errorMessage={statusActionError}
                                mobileStatusActions={mobileStatusActions}
                                outboundDisabled={isWhatsappExpired}
                                outboundDisabledReason={isWhatsappExpired ? whatsappExpiredReason : undefined}
                                onBack={handleCloseDetail}
                                onClose={handleCloseDetail}
                                onTogglePin={canPin ? handleTogglePin : undefined}
                                onTakeControl={handleTakeControl}
                                onReturnToAi={handleReturnToAi}
                                onResolve={handleResolve}
                                onAssignAgent={handleAssignAgent}
                                onMessageCreated={handleComposerMessageCreated}
                                className="min-h-0 flex-1"
                            />
                        </div>
                    ) : null}
                </div>
            </div>
        </AppLayout>
    );
}
