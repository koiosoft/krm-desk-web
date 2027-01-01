import type { ConnectionStatus } from 'laravel-echo';
import { Filter, Search, WifiOff, X } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { createTranslator, type SupportedLocale } from '@/i18n';
import { cn } from '@/lib/utils';
import type { ConversationTab, ConversationTabCounts } from '@/types/conversation';

const SEARCH_DEBOUNCE_MS = 300;

const QUEUE_TABS: readonly {
    key: ConversationTab;
    labelKey:
        | 'conversations.tabs.open'
        | 'conversations.tabs.unassigned'
        | 'conversations.tabs.mine'
        | 'conversations.tabs.closed';
}[] = [
    { key: 'open', labelKey: 'conversations.tabs.open' },
    { key: 'unassigned', labelKey: 'conversations.tabs.unassigned' },
    { key: 'mine', labelKey: 'conversations.tabs.mine' },
    { key: 'closed', labelKey: 'conversations.tabs.closed' },
];

type WarningConnectionStatus = 'disconnected' | 'reconnecting' | 'failed';

function isWarningConnectionStatus(status?: ConnectionStatus): status is WarningConnectionStatus {
    return status === 'disconnected' || status === 'reconnecting' || status === 'failed';
}

export interface ConversationsToolbarProps {
    activeTab?: ConversationTab | '';
    tabCounts?: ConversationTabCounts;
    searchQuery: string;
    activeFilterCount: number;
    connectionStatus?: ConnectionStatus;
    locale: SupportedLocale;
    onTabChange: (tab: ConversationTab) => void;
    onSearchChange: (query: string) => void;
    onToggleFilters?: () => void;
    onClearFilters?: () => void;
    className?: string;
}

export function ConversationsToolbar({
    activeTab = 'open',
    tabCounts,
    searchQuery,
    activeFilterCount,
    connectionStatus,
    locale,
    onTabChange,
    onSearchChange,
    onToggleFilters,
    onClearFilters,
    className,
}: ConversationsToolbarProps) {
    const t = useMemo(() => createTranslator(locale), [locale]);
    const [draftQuery, setDraftQuery] = useState<string>(searchQuery);
    const debounceTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    const lastCommittedRef = useRef<string>(searchQuery);

    const cancelPendingSearch = useCallback(() => {
        if (debounceTimerRef.current !== null) {
            clearTimeout(debounceTimerRef.current);
            debounceTimerRef.current = null;
        }
    }, []);

    useEffect(() => {
        cancelPendingSearch();
        lastCommittedRef.current = searchQuery;
        setDraftQuery(searchQuery);
    }, [searchQuery, cancelPendingSearch]);

    useEffect(() => {
        return () => {
            cancelPendingSearch();
        };
    }, [cancelPendingSearch]);

    const commitSearch = useCallback(
        (value: string) => {
            cancelPendingSearch();
            lastCommittedRef.current = value;
            onSearchChange(value);
        },
        [cancelPendingSearch, onSearchChange],
    );

    const handleSearchInputChange = (event: React.ChangeEvent<HTMLInputElement>) => {
        const nextValue = event.target.value;
        setDraftQuery(nextValue);
        cancelPendingSearch();

        debounceTimerRef.current = setTimeout(() => {
            debounceTimerRef.current = null;
            if (nextValue !== lastCommittedRef.current) {
                lastCommittedRef.current = nextValue;
                onSearchChange(nextValue);
            }
        }, SEARCH_DEBOUNCE_MS);
    };

    const handleSearchKeyDown = (event: React.KeyboardEvent<HTMLInputElement>) => {
        if (event.key === 'Enter') {
            event.preventDefault();
            commitSearch(draftQuery);
        }
    };

    const handleClearSearch = () => {
        setDraftQuery('');
        commitSearch('');
    };

    const handleClearFilters = () => {
        cancelPendingSearch();
        onClearFilters?.();
    };

    const handleTabSelect = (tab: ConversationTab) => {
        cancelPendingSearch();
        onTabChange(tab);
    };

    const showWarningBanner = isWarningConnectionStatus(connectionStatus);
    const warningMessage =
        connectionStatus === 'disconnected'
            ? t('conversations.reconnect.disconnected')
            : connectionStatus === 'reconnecting'
              ? t('conversations.reconnect.reconnecting')
              : connectionStatus === 'failed'
                ? t('conversations.reconnect.failed')
                : null;

    const effectiveActiveTab: ConversationTab | '' = activeTab ?? '';

    return (
        <div className={cn('flex flex-col border-b border-border bg-surface', className)}>
            {showWarningBanner && warningMessage ? (
                <div
                    role="status"
                    aria-live="polite"
                    className="flex items-center gap-2 border-b border-warning-border bg-warning-container px-3 py-2 text-xs font-medium text-on-warning-container"
                >
                    <WifiOff className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                    <span className="min-w-0 flex-1 truncate">{warningMessage}</span>
                </div>
            ) : null}

            <div className="flex flex-col gap-2 px-3 py-2 sm:px-4 sm:py-3 md:flex-row md:items-center md:justify-between">
                {/* Filters and horizontally scrollable queue tabs */}
                <div className="flex min-w-0 items-center gap-2 md:order-1 md:flex-1">
                    {onToggleFilters ? (
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={onToggleFilters}
                            aria-label={
                                activeFilterCount > 0
                                    ? t('conversations.filters.activeCount', {
                                          count: String(activeFilterCount),
                                      })
                                    : t('conversations.filters.open')
                            }
                            className="h-9 shrink-0 gap-1.5 px-2.5 text-xs font-medium"
                        >
                            <Filter className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            <span className="hidden sm:inline">{t('conversations.filters.title')}</span>
                            {activeFilterCount > 0 ? (
                                <Badge
                                    variant="secondary"
                                    className="h-5 min-w-5 justify-center px-1.5 text-[11px] font-semibold tabular-nums"
                                >
                                    {activeFilterCount}
                                </Badge>
                            ) : null}
                        </Button>
                    ) : null}

                    {onClearFilters && activeFilterCount > 0 ? (
                        <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            onClick={handleClearFilters}
                            aria-label={t('conversations.filters.clear')}
                            className="hidden h-9 shrink-0 px-2 text-xs text-on-surface-variant hover:text-foreground sm:inline-flex"
                        >
                            <X className="size-4" strokeWidth={1.75} aria-hidden="true" />
                        </Button>
                    ) : null}

                    <div
                        role="tablist"
                        aria-label={t('conversations.tabs.label')}
                        className="-mx-1 flex min-w-0 flex-1 items-center gap-1 overflow-x-auto px-1 pb-0.5 md:mx-0 md:px-0 md:pb-0"
                    >
                        {QUEUE_TABS.map(({ key, labelKey }) => {
                            const isActive = effectiveActiveTab === key;
                            const count = tabCounts?.[key] ?? 0;

                            return (
                                <button
                                    key={key}
                                    type="button"
                                    role="tab"
                                    aria-selected={isActive}
                                    onClick={() => handleTabSelect(key)}
                                    className={cn(
                                        'inline-flex h-8 shrink-0 items-center gap-1.5 rounded-md border px-2.5 text-xs font-medium whitespace-nowrap transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none',
                                        isActive
                                            ? 'border-border bg-secondary text-secondary-foreground'
                                            : 'border-transparent bg-transparent text-on-surface-variant hover:bg-muted hover:text-foreground',
                                    )}
                                >
                                    <span>{t(labelKey)}</span>
                                    <span
                                        className={cn(
                                            'inline-flex min-w-4 items-center justify-center rounded-sm px-1 text-[11px] font-semibold tabular-nums',
                                            isActive
                                                ? 'bg-background text-foreground'
                                                : 'bg-muted text-muted-foreground',
                                        )}
                                    >
                                        {count}
                                    </span>
                                </button>
                            );
                        })}
                    </div>
                </div>

                {/* Search input */}
                <div className="relative w-full min-w-0 md:order-2 md:w-64 md:shrink-0 lg:w-72">
                    <Search
                        className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-on-surface-subtle"
                        strokeWidth={1.75}
                        aria-hidden="true"
                    />
                    <Input
                        type="search"
                        value={draftQuery}
                        onChange={handleSearchInputChange}
                        onKeyDown={handleSearchKeyDown}
                        placeholder={t('conversations.filters.searchPlaceholder')}
                        aria-label={t('conversations.filters.searchPlaceholder')}
                        className="h-9 bg-background pr-8 pl-8 text-sm"
                    />
                    {draftQuery.length > 0 ? (
                        <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            onClick={handleClearSearch}
                            aria-label={t('conversations.filters.clearSearch')}
                            className="absolute top-1/2 right-1 size-7 -translate-y-1/2 text-on-surface-subtle hover:text-foreground"
                        >
                            <X className="size-4" strokeWidth={1.75} aria-hidden="true" />
                        </Button>
                    ) : null}
                </div>
            </div>
        </div>
    );
}
