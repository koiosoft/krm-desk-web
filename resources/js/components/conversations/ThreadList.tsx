import { Link } from '@inertiajs/react';
import { ChevronLeft, ChevronRight, Inbox } from 'lucide-react';

import { ThreadRow } from '@/components/conversations/ThreadRow';
import { Button, buttonVariants } from '@/components/ui/button';
import { createTranslator, type SupportedLocale } from '@/i18n';
import type { TypingIndicatorEntry } from '@/lib/conversation-utils';
import { cn } from '@/lib/utils';
import type { Conversation, PaginatedData } from '@/types';

export interface ThreadListProps {
    readonly conversations: readonly Conversation[];
    pagination: PaginatedData<Conversation>;
    selectedConversationUuid: string | null;
    typingIndicators: Record<string, TypingIndicatorEntry>;
    hasActiveFilters: boolean;
    nowMs: number;
    locale: SupportedLocale;
    buildHref: (uuid: string | null) => string;
    buildPageHref: (page: number) => string;
    onClearFilters: () => void;
    className?: string;
}

export function ThreadList({
    conversations,
    pagination,
    selectedConversationUuid,
    typingIndicators,
    hasActiveFilters,
    nowMs,
    locale,
    buildHref,
    buildPageHref,
    onClearFilters,
    className,
}: ThreadListProps) {
    const t = createTranslator(locale);
    const lastPage = Math.max(1, pagination.last_page);
    const currentPage = Math.min(lastPage, Math.max(1, pagination.current_page));
    const hasPrevious = currentPage > 1;
    const hasNext = currentPage < lastPage;
    const activeTypers = Object.values(typingIndicators);

    return (
        <section
            aria-label="Conversation list"
            className={cn('@container flex min-h-0 flex-1 flex-col bg-surface', className)}
        >
            <div className="min-h-0 flex-1 overflow-y-auto">
                {conversations.length === 0 ? (
                    <div className="flex h-full flex-col items-center justify-center gap-3 px-6 py-12 text-center">
                        <div className="flex size-10 items-center justify-center rounded-full bg-muted text-muted-foreground">
                            <Inbox className="size-4" strokeWidth={1.75} aria-hidden="true" />
                        </div>
                        <div className="flex max-w-xs flex-col gap-1">
                            <p className="text-sm font-medium text-foreground">{t('conversations.empty.title')}</p>
                            <p className="text-xs text-on-surface-variant">{t('conversations.empty.description')}</p>
                        </div>
                        {hasActiveFilters && (
                            <Button type="button" variant="outline" size="sm" onClick={onClearFilters} className="mt-1">
                                {t('conversations.filters.clear')}
                            </Button>
                        )}
                    </div>
                ) : (
                    <ul className="divide-y divide-border" role="list">
                        {conversations.map((conversation) => {
                            const isSelected = selectedConversationUuid === conversation.uuid;
                            return (
                                <ThreadRow
                                    key={conversation.uuid}
                                    conversation={conversation}
                                    href={buildHref(conversation.uuid)}
                                    isSelected={isSelected}
                                    locale={locale}
                                    nowMs={nowMs}
                                    typingEntries={isSelected && activeTypers.length > 0 ? activeTypers : undefined}
                                />
                            );
                        })}
                    </ul>
                )}
            </div>

            <nav
                aria-label="Conversation pagination"
                className="flex shrink-0 items-center justify-between gap-2 border-t border-border bg-surface px-4 py-2.5"
            >
                <span className="text-xs font-medium text-on-surface-variant tabular-nums">
                    {t('conversations.pagination.page', {
                        current: String(currentPage),
                        last: String(lastPage),
                    })}
                </span>

                <div className="flex items-center gap-1.5">
                    {hasPrevious ? (
                        <Link
                            href={buildPageHref(currentPage - 1)}
                            preserveScroll
                            preserveState
                            className={cn(buttonVariants({ variant: 'outline', size: 'sm' }), 'h-7 gap-1 px-2 text-xs')}
                        >
                            <ChevronLeft className="size-4" strokeWidth={1.75} aria-hidden="true" />
                            <span>{t('conversations.pagination.previous')}</span>
                        </Link>
                    ) : (
                        <span
                            aria-disabled="true"
                            className={cn(
                                buttonVariants({ variant: 'outline', size: 'sm' }),
                                'pointer-events-none h-7 gap-1 px-2 text-xs opacity-50',
                            )}
                        >
                            <ChevronLeft className="size-4" strokeWidth={1.75} aria-hidden="true" />
                            <span>{t('conversations.pagination.previous')}</span>
                        </span>
                    )}

                    {hasNext ? (
                        <Link
                            href={buildPageHref(currentPage + 1)}
                            preserveScroll
                            preserveState
                            className={cn(buttonVariants({ variant: 'outline', size: 'sm' }), 'h-7 gap-1 px-2 text-xs')}
                        >
                            <span>{t('conversations.pagination.next')}</span>
                            <ChevronRight className="size-4" strokeWidth={1.75} aria-hidden="true" />
                        </Link>
                    ) : (
                        <span
                            aria-disabled="true"
                            className={cn(
                                buttonVariants({ variant: 'outline', size: 'sm' }),
                                'pointer-events-none h-7 gap-1 px-2 text-xs opacity-50',
                            )}
                        >
                            <span>{t('conversations.pagination.next')}</span>
                            <ChevronRight className="size-4" strokeWidth={1.75} aria-hidden="true" />
                        </span>
                    )}
                </div>
            </nav>
        </section>
    );
}
