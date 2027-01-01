import { Camera, ChevronDown, Globe, Mail, MessageCircle, ShoppingBag, X } from 'lucide-react';
import { useState } from 'react';

import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Separator } from '@/components/ui/separator';
import { createTranslator, type SupportedLocale } from '@/i18n';
import { cn } from '@/lib/utils';
import type { ConversationInbox, Inbox, InboxChannel } from '@/types';

type InboxLike = ConversationInbox | Inbox;

export interface InboxScopeRibbonProps {
    readonly inboxes: readonly InboxLike[];
    readonly selectedInboxUuids: readonly string[];
    readonly filteredTotal: number;
    readonly locale: SupportedLocale;
    readonly onToggleInbox: (uuid: string) => void;
    readonly onClearInboxes: () => void;
    readonly className?: string;
}

const CHANNEL_COLOR_CLASSES: Record<InboxChannel, string> = {
    whatsapp: 'text-channel-whatsapp',
    meta: 'text-channel-instagram',
    mercadolibre: 'text-channel-mercadolibre',
    livechat: 'text-channel-livechat',
    email: 'text-channel-email',
};

function ChannelMicroIcon({ channel, className }: { channel: InboxChannel; className?: string }) {
    const iconProps = {
        className: cn('size-4 shrink-0', CHANNEL_COLOR_CLASSES[channel], className),
        strokeWidth: 1.75,
        'aria-hidden': true as const,
    };

    switch (channel) {
        case 'whatsapp':
            return <MessageCircle {...iconProps} />;
        case 'meta':
            return <Camera {...iconProps} />;
        case 'mercadolibre':
            return <ShoppingBag {...iconProps} />;
        case 'livechat':
            return <Globe {...iconProps} />;
        case 'email':
            return <Mail {...iconProps} />;
    }
}

export function InboxScopeRibbon({
    inboxes,
    selectedInboxUuids,
    filteredTotal,
    locale,
    onToggleInbox,
    onClearInboxes,
    className,
}: InboxScopeRibbonProps) {
    const [open, setOpen] = useState(false);
    const t = createTranslator(locale);

    const selectedSet = new Set(selectedInboxUuids);
    const selectedInboxes = inboxes.filter((inbox) => selectedSet.has(inbox.uuid));
    const visiblePills = selectedInboxes.slice(0, 3);
    const totalSelected = selectedInboxes.length;
    const mobileOverflow = Math.max(0, totalSelected - 1);
    const desktopOverflow = Math.max(0, totalSelected - 3);

    const handleClear = () => {
        onClearInboxes();
        setOpen(false);
    };

    return (
        <div
            data-slot="inbox-scope-ribbon"
            role="region"
            aria-label={t('conversations.filters.inboxScope')}
            className={cn(
                'flex min-w-0 items-center justify-between gap-2 border-b border-border bg-surface px-3 py-2',
                className,
            )}
        >
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
                <Popover open={open} onOpenChange={setOpen}>
                    {totalSelected === 0 ? (
                        <PopoverTrigger asChild>
                            <Button
                                type="button"
                                variant="secondary"
                                size="sm"
                                className="h-7 gap-1.5 rounded-full px-2.5 text-xs font-medium"
                                data-slot="inbox-scope-trigger"
                            >
                                <span>{t('conversations.filters.allInboxes')}</span>
                                <ChevronDown className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                            </Button>
                        </PopoverTrigger>
                    ) : (
                        <>
                            {visiblePills.map((inbox, index) => (
                                <span
                                    key={inbox.uuid}
                                    data-slot="inbox-scope-pill"
                                    className={cn(
                                        'max-w-44 items-center gap-1.5 rounded-full border border-border bg-secondary px-2.5 py-1 text-xs font-medium text-secondary-foreground',
                                        index === 0 ? 'inline-flex' : 'hidden md:inline-flex',
                                    )}
                                >
                                    <ChannelMicroIcon channel={inbox.channel} />
                                    <span className="min-w-0 truncate">{inbox.name}</span>
                                    <button
                                        type="button"
                                        onClick={() => onToggleInbox(inbox.uuid)}
                                        aria-label={t('conversations.filters.removeInbox', { inbox: inbox.name })}
                                        className="inline-flex shrink-0 items-center justify-center rounded-full text-on-surface-variant transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                                    >
                                        <X className="size-4" strokeWidth={1.75} aria-hidden="true" />
                                    </button>
                                </span>
                            ))}

                            {mobileOverflow > 0 ? (
                                <PopoverTrigger asChild>
                                    <Button
                                        type="button"
                                        variant="outline"
                                        size="sm"
                                        data-slot="inbox-overflow-mobile"
                                        className="h-7 gap-1 rounded-full px-2.5 text-xs font-medium tabular-nums md:hidden"
                                    >
                                        <span>+{mobileOverflow}</span>
                                        <ChevronDown
                                            className="size-4 shrink-0"
                                            strokeWidth={1.75}
                                            aria-hidden="true"
                                        />
                                    </Button>
                                </PopoverTrigger>
                            ) : null}

                            {desktopOverflow > 0 ? (
                                <PopoverTrigger asChild>
                                    <Button
                                        type="button"
                                        variant="outline"
                                        size="sm"
                                        data-slot="inbox-overflow-desktop"
                                        className="hidden h-7 gap-1 rounded-full px-2.5 text-xs font-medium tabular-nums md:inline-flex"
                                    >
                                        <span>+{desktopOverflow}</span>
                                        <ChevronDown
                                            className="size-4 shrink-0"
                                            strokeWidth={1.75}
                                            aria-hidden="true"
                                        />
                                    </Button>
                                </PopoverTrigger>
                            ) : (
                                <PopoverTrigger asChild>
                                    <Button
                                        type="button"
                                        variant="ghost"
                                        size="sm"
                                        aria-label={t('conversations.filters.channelsAndInboxes')}
                                        data-slot="inbox-scope-trigger"
                                        className={cn(
                                            'h-7 rounded-full px-2 text-xs font-medium text-on-surface-variant',
                                            mobileOverflow > 0 ? 'hidden md:inline-flex' : 'inline-flex',
                                        )}
                                    >
                                        <ChevronDown
                                            className="size-4 shrink-0"
                                            strokeWidth={1.75}
                                            aria-hidden="true"
                                        />
                                    </Button>
                                </PopoverTrigger>
                            )}
                        </>
                    )}

                    <PopoverContent align="start" className="w-72 p-0">
                        <div className="flex items-center justify-between gap-2 px-3 py-2.5">
                            <span className="text-xs font-semibold text-foreground">
                                {t('conversations.filters.channelsAndInboxes')}
                            </span>
                            {totalSelected > 0 ? (
                                <Button
                                    type="button"
                                    variant="ghost"
                                    size="sm"
                                    onClick={handleClear}
                                    data-slot="inbox-scope-clear"
                                    className="h-auto px-1.5 py-0.5 text-xs font-medium text-primary hover:text-primary"
                                >
                                    {t('conversations.filters.allInboxes')}
                                </Button>
                            ) : null}
                        </div>

                        <Separator />

                        <ul
                            className="max-h-64 divide-y divide-border overflow-y-auto"
                            aria-label={t('conversations.filters.channelsAndInboxes')}
                        >
                            {inboxes.map((inbox) => {
                                const isSelected = selectedSet.has(inbox.uuid);
                                const openCount = 'open_count' in inbox ? inbox.open_count : undefined;
                                const checkboxId = `inbox-scope-${inbox.uuid}`;

                                return (
                                    <li
                                        key={inbox.uuid}
                                        className="flex min-w-0 items-center gap-2 px-3 py-2 transition-colors hover:bg-accent"
                                    >
                                        <Checkbox
                                            id={checkboxId}
                                            checked={isSelected}
                                            onCheckedChange={() => onToggleInbox(inbox.uuid)}
                                            className="shrink-0"
                                        />
                                        <label
                                            htmlFor={checkboxId}
                                            className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left text-sm"
                                        >
                                            <ChannelMicroIcon channel={inbox.channel} />
                                            <span className="min-w-0 flex-1 truncate text-foreground">
                                                {inbox.name}
                                            </span>
                                            {typeof openCount === 'number' ? (
                                                <span className="shrink-0 text-xs font-medium text-on-surface-variant tabular-nums">
                                                    {openCount}
                                                </span>
                                            ) : null}
                                        </label>

                                        {isSelected ? (
                                            <button
                                                type="button"
                                                onClick={() => onToggleInbox(inbox.uuid)}
                                                aria-label={t('conversations.filters.removeInbox', {
                                                    inbox: inbox.name,
                                                })}
                                                className="inline-flex shrink-0 items-center justify-center rounded p-0.5 text-on-surface-variant transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                                            >
                                                <X className="size-4" strokeWidth={1.75} aria-hidden="true" />
                                            </button>
                                        ) : null}
                                    </li>
                                );
                            })}
                        </ul>

                        <Separator />

                        <div className="p-2">
                            <Button
                                type="button"
                                variant="ghost"
                                size="sm"
                                onClick={handleClear}
                                className="w-full justify-start text-xs font-medium"
                            >
                                {t('conversations.filters.allInboxes')}
                            </Button>
                        </div>
                    </PopoverContent>
                </Popover>
            </div>

            <span
                data-slot="inbox-filtered-total"
                className="shrink-0 rounded-full bg-muted px-2 py-0.5 text-xs font-medium text-muted-foreground tabular-nums"
            >
                {filteredTotal}
            </span>
        </div>
    );
}
