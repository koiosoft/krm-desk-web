import { Filter, X } from 'lucide-react';
import { useEffect, useState } from 'react';

import { countActivePanelFilters, isSameFilterSemantics, toDraft } from '@/components/conversations/filter-helpers';
import { FiltersContent, type FiltersContentProps } from '@/components/conversations/FiltersContent';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { createTranslator } from '@/i18n';
import type { ConversationFilterInput } from '@/lib/conversation-utils';

export interface FiltersSheetProps extends Omit<FiltersContentProps, 'draft' | 'onDraftChange'> {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    onConfirm: (next: ConversationFilterInput) => void;
}

export function FiltersSheet({
    open,
    onOpenChange,
    onConfirm,
    appliedFilters,
    inboxes,
    agents,
    locale,
    onClearPanelFilters,
    statusCounts,
    matchingCount,
    ribbonVisibleCount,
    categories,
}: FiltersSheetProps) {
    const t = createTranslator(locale);
    const [draft, setDraft] = useState<ConversationFilterInput>(() => toDraft(appliedFilters));

    useEffect(() => {
        setDraft(toDraft(appliedFilters));
    }, [appliedFilters, open]);

    const activePanelCount = countActivePanelFilters(draft);
    const matchesApplied = isSameFilterSemantics(draft, appliedFilters);

    const confirmLabel = matchesApplied
        ? typeof matchingCount === 'number' && Number.isFinite(matchingCount)
            ? t('conversations.filters.showCountThreads', { count: String(matchingCount) })
            : t('conversations.filters.showThreads')
        : t('conversations.filters.apply');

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

    const handleConfirm = () => {
        if (!matchesApplied) {
            onConfirm(draft);
        }
        onOpenChange(false);
    };

    return (
        <Sheet open={open} onOpenChange={onOpenChange}>
            <SheetContent
                side="bottom"
                className="flex h-[85dvh] max-h-[85dvh] flex-col gap-0 rounded-t-xl border-t border-border bg-surface p-0 [&>[data-slot=sheet-close]]:hidden"
                data-testid="filters-sheet"
            >
                <div className="flex shrink-0 justify-center pt-2.5 pb-1" aria-hidden="true">
                    <div className="h-1 w-9 rounded-full bg-border-strong" />
                </div>

                <SheetHeader className="shrink-0 flex-row items-center justify-between gap-2 border-b border-border px-4 py-3">
                    <div className="flex min-w-0 items-center gap-2">
                        <Filter
                            className="size-4 shrink-0 text-on-surface-subtle"
                            strokeWidth={1.75}
                            aria-hidden="true"
                        />
                        <SheetTitle className="truncate text-sm font-semibold text-foreground">
                            {t('conversations.filters.title')}
                        </SheetTitle>
                        <SheetDescription className="sr-only">
                            {t('conversations.filters.searchAndFilters')}
                        </SheetDescription>
                        {activePanelCount > 0 && (
                            <Badge
                                variant="secondary"
                                className="shrink-0 tabular-nums"
                                data-testid="advanced-filter-pill"
                            >
                                {activePanelCount}
                            </Badge>
                        )}
                    </div>

                    <Button
                        type="button"
                        variant="ghost"
                        size="icon"
                        className="size-7 shrink-0"
                        aria-label={t('conversations.filters.close')}
                        data-testid="close-filters-sheet"
                        onClick={() => onOpenChange(false)}
                    >
                        <X className="size-4" strokeWidth={1.75} aria-hidden="true" />
                    </Button>
                </SheetHeader>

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

                <SheetFooter className="mt-0 shrink-0 flex-row items-center justify-between gap-3 border-t border-border bg-surface px-4 pt-3 pb-[max(1rem,env(safe-area-inset-bottom))]">
                    <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        className="shrink-0"
                        data-testid="sheet-clear-all"
                        onClick={handleClearAll}
                    >
                        {t('conversations.filters.clearAll')}
                    </Button>
                    <Button
                        type="button"
                        size="sm"
                        className="flex-1 tabular-nums"
                        data-testid="sheet-apply-btn"
                        onClick={handleConfirm}
                    >
                        {confirmLabel}
                    </Button>
                </SheetFooter>
            </SheetContent>
        </Sheet>
    );
}
