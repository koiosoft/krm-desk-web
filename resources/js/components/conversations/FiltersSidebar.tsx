import { Filter, X } from 'lucide-react';
import { useEffect, useState } from 'react';

import { FiltersContent, type FiltersContentProps } from '@/components/conversations/FiltersContent';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { createTranslator } from '@/i18n';
import type { ConversationFilterInput } from '@/lib/conversation-utils';
import { isBrowser } from '@/lib/realtime';
import type { ConversationFilters } from '@/types';

export interface FiltersSidebarProps extends Omit<FiltersContentProps, 'draft' | 'onDraftChange'> {
    open: boolean;
    onClose: () => void;
    onApply: (next: ConversationFilterInput) => void;
}

function toDraft(appliedFilters: ConversationFilters): ConversationFilterInput {
    return {
        category: appliedFilters.category ?? '',
        status: appliedFilters.status ?? '',
        assigned_agent_uuid: appliedFilters.assigned_agent_uuid ?? '',
        inbox_uuids: [...(appliedFilters.inbox_uuids ?? [])],
        channels: [...(appliedFilters.channels ?? [])],
        tab: appliedFilters.tab ?? '',
        ai_state: appliedFilters.ai_state ?? '',
        window: appliedFilters.window ?? '',
        q: appliedFilters.q ?? '',
    };
}

function countActivePanelFilters(draft: ConversationFilterInput): number {
    let count = 0;
    if ((draft.inbox_uuids?.length ?? 0) > 0) count += 1;
    if ((draft.channels?.length ?? 0) > 0) count += 1;
    if (draft.ai_state) count += 1;
    if (draft.status) count += 1;
    if (draft.window) count += 1;
    if (draft.category.trim().length > 0) count += 1;
    if ((draft.assigned_agent_uuid ?? '').trim().length > 0) count += 1;
    return count;
}

export function FiltersSidebar({
    open,
    onClose,
    onApply,
    appliedFilters,
    inboxes,
    agents,
    locale,
    onClearPanelFilters,
    statusCounts,
    matchingCount,
    ribbonVisibleCount,
    categories,
}: FiltersSidebarProps) {
    const t = createTranslator(locale);
    const [draft, setDraft] = useState<ConversationFilterInput>(() => toDraft(appliedFilters));

    useEffect(() => {
        setDraft(toDraft(appliedFilters));
    }, [appliedFilters, open]);

    useEffect(() => {
        if (!open || !isBrowser()) {
            return;
        }

        const handleKeyDown = (event: KeyboardEvent) => {
            if (event.key === 'Escape' && !event.defaultPrevented) {
                onClose();
            }
        };

        window.addEventListener('keydown', handleKeyDown);
        return () => {
            window.removeEventListener('keydown', handleKeyDown);
        };
    }, [open, onClose]);

    if (!open) {
        return null;
    }

    const activePanelCount = countActivePanelFilters(draft);

    const handleClearAll = () => {
        setDraft((prev) => ({
            ...prev,
            inbox_uuids: [],
            channels: [],
            ai_state: '',
            status: '',
            window: '',
            category: '',
            assigned_agent_uuid: '',
            tab: prev.tab,
            q: prev.q,
        }));
        onClearPanelFilters();
    };

    const handleApply = () => {
        onApply(draft);
    };

    return (
        <aside
            className="flex h-full w-[290px] shrink-0 flex-col border-r border-border bg-surface"
            aria-label={t('conversations.filters.title')}
            data-testid="filters-sidebar"
        >
            <header className="flex shrink-0 items-center justify-between gap-2 border-b border-border px-4 py-3">
                <div className="flex min-w-0 items-center gap-2">
                    <Filter className="size-4 shrink-0 text-on-surface-subtle" strokeWidth={1.75} aria-hidden="true" />
                    <h2 className="truncate text-sm font-semibold text-foreground">
                        {t('conversations.filters.title')}
                    </h2>
                    {activePanelCount > 0 && (
                        <Badge variant="secondary" className="shrink-0 tabular-nums" data-testid="advanced-filter-pill">
                            {activePanelCount}
                        </Badge>
                    )}
                </div>

                <div className="flex shrink-0 items-center gap-1">
                    <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        className="h-7 px-2 text-xs"
                        data-testid="clear-all-filters-btn"
                        onClick={handleClearAll}
                    >
                        {t('conversations.filters.clearAll')}
                    </Button>
                    <Button
                        type="button"
                        variant="ghost"
                        size="icon"
                        className="size-7"
                        aria-label={t('conversations.filters.close')}
                        data-testid="close-filters-drawer"
                        onClick={onClose}
                    >
                        <X className="size-4" strokeWidth={1.75} aria-hidden="true" />
                    </Button>
                </div>
            </header>

            <div className="min-h-0 flex-1 overflow-y-auto">
                <FiltersContent
                    draft={draft}
                    onDraftChange={setDraft}
                    appliedFilters={appliedFilters}
                    inboxes={inboxes}
                    agents={agents}
                    locale={locale}
                    onClearPanelFilters={handleClearAll}
                    statusCounts={statusCounts}
                    matchingCount={matchingCount}
                    ribbonVisibleCount={ribbonVisibleCount}
                    categories={categories}
                />
            </div>

            <footer className="flex shrink-0 items-center justify-between gap-3 border-t border-border px-4 py-3">
                {typeof matchingCount === 'number' && Number.isFinite(matchingCount) && (
                    <span
                        className="truncate text-xs text-on-surface-subtle tabular-nums"
                        data-testid="drawer-footer-count"
                    >
                        {t('conversations.filters.matchingCount', { count: String(matchingCount) })}
                    </span>
                )}
                <Button type="button" size="sm" className="ml-auto shrink-0" onClick={handleApply}>
                    {t('conversations.filters.apply')}
                </Button>
            </footer>
        </aside>
    );
}
