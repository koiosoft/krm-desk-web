import { Filter, X } from 'lucide-react';
import { useEffect, useState } from 'react';

import { FiltersContent, type FiltersContentProps } from '@/components/conversations/FiltersContent';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { createTranslator } from '@/i18n';
import type { ConversationFilterInput } from '@/lib/conversation-utils';
import type { ConversationFilters } from '@/types';

export interface FiltersSheetProps extends Omit<FiltersContentProps, 'draft' | 'onDraftChange'> {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    onConfirm: (next: ConversationFilterInput) => void;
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

function normalizeList(values: readonly string[] | undefined): string[] {
    if (!values || values.length === 0) {
        return [];
    }
    return Array.from(new Set(values.map((value) => value.trim()).filter((value) => value.length > 0))).sort();
}

function areStringListsEqual(a: string[], b: string[]): boolean {
    if (a.length !== b.length) {
        return false;
    }
    for (let i = 0; i < a.length; i += 1) {
        if (a[i] !== b[i]) {
            return false;
        }
    }
    return true;
}

function isSameFilterSemantics(draft: ConversationFilterInput, appliedFilters: ConversationFilters): boolean {
    if (draft.category.trim() !== (appliedFilters.category ?? '').trim()) {
        return false;
    }
    if ((draft.status ?? '') !== (appliedFilters.status ?? '')) {
        return false;
    }
    if ((draft.assigned_agent_uuid ?? '').trim() !== (appliedFilters.assigned_agent_uuid ?? '').trim()) {
        return false;
    }
    if ((draft.tab ?? '') !== (appliedFilters.tab ?? '')) {
        return false;
    }
    if ((draft.ai_state ?? '') !== (appliedFilters.ai_state ?? '')) {
        return false;
    }
    if ((draft.window ?? '') !== (appliedFilters.window ?? '')) {
        return false;
    }
    if ((draft.q ?? '').trim() !== (appliedFilters.q ?? '').trim()) {
        return false;
    }
    if (!areStringListsEqual(normalizeList(draft.inbox_uuids), normalizeList(appliedFilters.inbox_uuids))) {
        return false;
    }
    if (!areStringListsEqual(normalizeList(draft.channels), normalizeList(appliedFilters.channels))) {
        return false;
    }
    return true;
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
