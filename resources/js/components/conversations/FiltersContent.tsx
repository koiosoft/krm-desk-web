import { Clock, Layers, Search, Tag, User } from 'lucide-react';
import { useId, useMemo, useState } from 'react';

import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Separator } from '@/components/ui/separator';
import { createTranslator, type TranslationKey } from '@/i18n';
import {
    CHANNEL_COLOR_CLASSES,
    CHANNEL_ICONS,
    CHANNEL_LABELS,
    STATUS_LABELS,
    type ConversationFilterInput,
    type SelectableInbox,
} from '@/lib/conversation-utils';
import { cn } from '@/lib/utils';
import {
    INBOX_CHANNELS,
    type AIControlState,
    type Agent,
    type ConversationFilters,
    type ConversationStatus,
    type ConversationWindowFilter,
    type InboxChannel,
} from '@/types';

const ALL_AGENTS_VALUE = '__all__';

const HANDLING_MODE_OPTIONS: ReadonlyArray<{
    value: AIControlState | '';
    labelKey: TranslationKey;
    activeClass: string;
}> = [
    {
        value: '',
        labelKey: 'conversations.tabs.all',
        activeClass: 'border-primary bg-primary text-primary-foreground',
    },
    {
        value: 'ai_active',
        labelKey: 'ai.agentName',
        activeClass: 'border-ai-border bg-ai-container text-on-ai-container',
    },
    {
        value: 'ai_paused',
        labelKey: 'ai.ai_paused',
        activeClass: 'border-warning-border bg-warning-container text-on-warning-container',
    },
    {
        value: 'human',
        labelKey: 'ai.human',
        activeClass: 'border-border-strong bg-secondary text-secondary-foreground',
    },
];

const STATUS_OPTIONS: ReadonlyArray<{
    value: ConversationStatus;
    labelKey: TranslationKey;
}> = [
    { value: 'open', labelKey: 'status.open' },
    { value: 'abandoned', labelKey: 'status.abandoned' },
    { value: 'resolved', labelKey: 'status.resolved' },
];

const WINDOW_OPTIONS: ReadonlyArray<{
    value: ConversationWindowFilter | '';
    labelKey: TranslationKey;
    activeClass: string;
}> = [
    {
        value: '',
        labelKey: 'conversations.window.any',
        activeClass: 'border-primary bg-primary text-primary-foreground',
    },
    {
        value: 'expiring',
        labelKey: 'conversations.window.expiringShort',
        activeClass: 'border-warning-border bg-warning-container text-on-warning-container',
    },
    {
        value: 'expired',
        labelKey: 'conversations.window.expiredShort',
        activeClass: 'border-expired-border bg-expired-container text-on-expired-container',
    },
];

export interface FiltersContentProps {
    draft: ConversationFilterInput;
    onDraftChange: (next: ConversationFilterInput) => void;
    appliedFilters: ConversationFilters;
    inboxes: SelectableInbox[];
    agents: Agent[];
    locale: string;
    onClearPanelFilters: () => void;
    statusCounts?: Partial<Record<ConversationStatus, number>>;
    matchingCount?: number;
    ribbonVisibleCount?: number;
    categories?: readonly string[];
}

function getInboxOpenCount(inbox: SelectableInbox): number | undefined {
    if ('open_count' in inbox && typeof inbox.open_count === 'number' && Number.isFinite(inbox.open_count)) {
        return inbox.open_count;
    }
    return undefined;
}

export function FiltersContent({
    draft,
    onDraftChange,
    appliedFilters,
    inboxes,
    agents,
    locale,
    onClearPanelFilters,
    statusCounts,
    matchingCount,
    ribbonVisibleCount,
    categories,
}: FiltersContentProps) {
    const t = createTranslator(locale);
    const idPrefix = useId();
    const inboxSearchId = `${idPrefix}-inbox-search`;
    const categoryInputId = `${idPrefix}-category`;
    const categoryListId = `${idPrefix}-category-list`;
    const agentSelectId = `${idPrefix}-agent`;

    const [inboxQuery, setInboxQuery] = useState('');

    const selectedInboxUuids = draft.inbox_uuids ?? [];
    const selectedInboxSet = useMemo(() => new Set(selectedInboxUuids), [selectedInboxUuids]);
    const allInboxesSelected = inboxes.length > 0 && selectedInboxUuids.length === 0;

    const normalizedQuery = inboxQuery.trim().toLowerCase();

    const groupedInboxes = useMemo(() => {
        const groups = new Map<InboxChannel, SelectableInbox[]>();
        for (const channel of INBOX_CHANNELS) {
            groups.set(channel, []);
        }

        for (const inbox of inboxes) {
            if (normalizedQuery.length > 0) {
                const label = CHANNEL_LABELS[inbox.channel] ?? inbox.channel;
                const haystack = `${inbox.name} ${label} ${inbox.channel}`.toLowerCase();
                if (!haystack.includes(normalizedQuery)) {
                    continue;
                }
            }
            const bucket = groups.get(inbox.channel) ?? [];
            bucket.push(inbox);
            groups.set(inbox.channel, bucket);
        }

        return INBOX_CHANNELS.map((channel) => ({
            channel,
            items: groups.get(channel) ?? [],
        })).filter((group) => group.items.length > 0);
    }, [inboxes, normalizedQuery]);

    const activeAgents = useMemo(() => agents.filter((agent) => agent.is_active), [agents]);

    const selectedAgentUuid = (draft.assigned_agent_uuid ?? '').trim();
    const hasUnknownSelectedAgent =
        selectedAgentUuid.length > 0 && !activeAgents.some((agent) => agent.uuid === selectedAgentUuid);

    const hasActivePanelFilters =
        selectedInboxUuids.length > 0 ||
        Boolean(draft.ai_state) ||
        Boolean(draft.status) ||
        Boolean(draft.window) ||
        draft.category.trim().length > 0 ||
        selectedAgentUuid.length > 0 ||
        (appliedFilters.inbox_uuids?.length ?? 0) > 0;

    const handleToggleAllInboxes = () => {
        if (selectedInboxUuids.length === 0) {
            onDraftChange({ ...draft, inbox_uuids: [] });
            return;
        }
        onDraftChange({ ...draft, inbox_uuids: [] });
    };

    const handleToggleInbox = (inboxUuid: string, checked: boolean) => {
        const next = new Set(selectedInboxUuids);
        if (checked) {
            next.add(inboxUuid);
        } else {
            next.delete(inboxUuid);
        }
        onDraftChange({ ...draft, inbox_uuids: Array.from(next) });
    };

    const showRibbonSummary =
        selectedInboxUuids.length > 0 && typeof ribbonVisibleCount === 'number' && typeof matchingCount === 'number';

    return (
        <div className="flex flex-col gap-4 p-4">
            {/* 1. Channels & Inboxes */}
            <section className="flex flex-col gap-2.5" aria-labelledby={`${idPrefix}-channels-heading`}>
                <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-1.5">
                        <Layers
                            className="size-4 shrink-0 text-on-surface-subtle"
                            strokeWidth={1.75}
                            aria-hidden="true"
                        />
                        <h3
                            id={`${idPrefix}-channels-heading`}
                            className="truncate text-xs font-semibold tracking-wide text-on-surface-variant uppercase"
                        >
                            {t('conversations.filters.channelsAndInboxes')}
                        </h3>
                    </div>
                    <Button
                        type="button"
                        variant={allInboxesSelected ? 'secondary' : 'ghost'}
                        size="sm"
                        className="h-7 shrink-0 px-2 text-xs"
                        data-testid="toggle-all-inboxes-btn"
                        aria-pressed={allInboxesSelected}
                        onClick={handleToggleAllInboxes}
                    >
                        {t('conversations.filters.allInboxes')}
                    </Button>
                </div>

                {showRibbonSummary && (
                    <p className="text-xs text-on-surface-subtle tabular-nums">
                        {selectedInboxUuids.length} / {ribbonVisibleCount} · {matchingCount}
                    </p>
                )}

                <div className="relative">
                    <Label htmlFor={inboxSearchId} className="sr-only">
                        {t('conversations.filters.inboxPlaceholder')}
                    </Label>
                    <Search
                        className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-on-surface-subtle"
                        strokeWidth={1.75}
                        aria-hidden="true"
                    />
                    <Input
                        id={inboxSearchId}
                        type="search"
                        value={inboxQuery}
                        onChange={(event) => setInboxQuery(event.target.value)}
                        placeholder={t('conversations.filters.inboxPlaceholder')}
                        className="h-8 pl-8 text-xs"
                        data-testid="inbox-filter-search"
                    />
                </div>

                <div className="flex max-h-56 flex-col gap-3 overflow-y-auto pr-1" data-testid="inbox-checklist">
                    {groupedInboxes.map(({ channel, items }) => {
                        const ChannelIcon = CHANNEL_ICONS[channel];
                        const channelColor = CHANNEL_COLOR_CLASSES[channel];
                        const channelLabel = CHANNEL_LABELS[channel];

                        return (
                            <div key={channel} className="flex flex-col gap-1.5">
                                <div className="flex items-center gap-1.5">
                                    <ChannelIcon
                                        className={cn('size-4 shrink-0', channelColor)}
                                        strokeWidth={1.75}
                                        aria-hidden="true"
                                    />
                                    <span className="truncate text-xs font-medium text-on-surface-subtle">
                                        {channelLabel}
                                    </span>
                                </div>
                                <ul className="flex flex-col gap-1 pl-1">
                                    {items.map((inbox) => {
                                        const checkboxId = `filters-inbox-${inbox.uuid}`;
                                        const isChecked = selectedInboxSet.has(inbox.uuid);
                                        const openCount = getInboxOpenCount(inbox);

                                        return (
                                            <li key={inbox.uuid}>
                                                <label
                                                    htmlFor={checkboxId}
                                                    className="flex cursor-pointer items-center justify-between gap-2 rounded-md px-1.5 py-1 text-xs hover:bg-muted/60"
                                                >
                                                    <span className="flex min-w-0 items-center gap-2">
                                                        <Checkbox
                                                            id={checkboxId}
                                                            checked={isChecked}
                                                            onCheckedChange={(checked) =>
                                                                handleToggleInbox(inbox.uuid, checked === true)
                                                            }
                                                        />
                                                        <span className="truncate text-foreground">{inbox.name}</span>
                                                    </span>
                                                    {typeof openCount === 'number' && (
                                                        <span className="shrink-0 text-xs text-on-surface-subtle tabular-nums">
                                                            {openCount}
                                                        </span>
                                                    )}
                                                </label>
                                            </li>
                                        );
                                    })}
                                </ul>
                            </div>
                        );
                    })}
                </div>
            </section>

            <Separator />

            {/* 2. Handling Mode */}
            <section className="flex flex-col gap-2" aria-labelledby={`${idPrefix}-handling-mode-heading`}>
                <h3
                    id={`${idPrefix}-handling-mode-heading`}
                    className="text-xs font-semibold tracking-wide text-on-surface-variant uppercase"
                >
                    {t('ai.handlingMode')}
                </h3>
                <div className="flex flex-wrap gap-1.5">
                    {HANDLING_MODE_OPTIONS.map((option) => {
                        const isSelected = (draft.ai_state ?? '') === option.value;
                        return (
                            <button
                                key={option.value || 'all'}
                                type="button"
                                aria-pressed={isSelected}
                                onClick={() => onDraftChange({ ...draft, ai_state: option.value })}
                                className={cn(
                                    'rounded-md border px-2.5 py-1 text-xs font-medium transition-colors',
                                    isSelected
                                        ? option.activeClass
                                        : 'border-border bg-background text-foreground hover:bg-muted',
                                )}
                            >
                                {t(option.labelKey)}
                            </button>
                        );
                    })}
                </div>
            </section>

            <Separator />

            {/* 3. Status */}
            <section className="flex flex-col gap-2" aria-labelledby={`${idPrefix}-status-heading`}>
                <h3
                    id={`${idPrefix}-status-heading`}
                    className="text-xs font-semibold tracking-wide text-on-surface-variant uppercase"
                >
                    {t('conversations.filters.status')}
                </h3>
                <div className="flex flex-wrap gap-1.5">
                    {STATUS_OPTIONS.map((option) => {
                        const isSelected = draft.status === option.value;
                        const count = statusCounts?.[option.value];
                        const label = STATUS_LABELS[option.value] ? t(option.labelKey) : option.value;

                        return (
                            <button
                                key={option.value}
                                type="button"
                                aria-pressed={isSelected}
                                onClick={() =>
                                    onDraftChange({
                                        ...draft,
                                        status: isSelected ? '' : option.value,
                                    })
                                }
                                className={cn(
                                    'flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs font-medium transition-colors',
                                    isSelected
                                        ? 'border-primary bg-primary text-primary-foreground'
                                        : 'border-border bg-background text-foreground hover:bg-muted',
                                )}
                            >
                                <span>{label}</span>
                                {typeof count === 'number' && Number.isFinite(count) && (
                                    <span className="tabular-nums opacity-80">{count}</span>
                                )}
                            </button>
                        );
                    })}
                </div>
            </section>

            <Separator />

            {/* 4. WhatsApp 24h Window */}
            <section className="flex flex-col gap-2" aria-labelledby={`${idPrefix}-window-heading`}>
                <div className="flex items-center gap-1.5">
                    <Clock className="size-4 shrink-0 text-on-surface-subtle" strokeWidth={1.75} aria-hidden="true" />
                    <h3
                        id={`${idPrefix}-window-heading`}
                        className="truncate text-xs font-semibold tracking-wide text-on-surface-variant uppercase"
                    >
                        {t('conversations.window.title')}
                    </h3>
                </div>
                <div className="flex flex-wrap gap-1.5">
                    {WINDOW_OPTIONS.map((option) => {
                        const isSelected = (draft.window ?? '') === option.value;
                        return (
                            <button
                                key={option.value || 'any'}
                                type="button"
                                aria-pressed={isSelected}
                                onClick={() => onDraftChange({ ...draft, window: option.value })}
                                className={cn(
                                    'rounded-md border px-2.5 py-1 text-xs font-medium transition-colors',
                                    isSelected
                                        ? option.activeClass
                                        : 'border-border bg-background text-foreground hover:bg-muted',
                                )}
                            >
                                {t(option.labelKey)}
                            </button>
                        );
                    })}
                </div>
            </section>

            <Separator />

            {/* 5. Category */}
            <section className="flex flex-col gap-2">
                <div className="flex items-center gap-1.5">
                    <Tag className="size-4 shrink-0 text-on-surface-subtle" strokeWidth={1.75} aria-hidden="true" />
                    <Label
                        htmlFor={categoryInputId}
                        className="text-xs font-semibold tracking-wide text-on-surface-variant uppercase"
                    >
                        {t('conversations.filters.category')}
                    </Label>
                </div>
                <Input
                    id={categoryInputId}
                    type="text"
                    list={categories && categories.length > 0 ? categoryListId : undefined}
                    value={draft.category}
                    onChange={(event) => onDraftChange({ ...draft, category: event.target.value })}
                    onBlur={(event) => {
                        const trimmed = event.target.value.trim();
                        if (trimmed !== draft.category) {
                            onDraftChange({ ...draft, category: trimmed });
                        }
                    }}
                    placeholder={t('conversations.filters.allCategories')}
                    className="h-8 text-xs"
                />
                {categories && categories.length > 0 && (
                    <datalist id={categoryListId}>
                        {categories.map((category) => (
                            <option key={category} value={category} />
                        ))}
                    </datalist>
                )}
            </section>

            <Separator />

            {/* 6. Assigned Agent */}
            <section className="flex flex-col gap-2">
                <div className="flex items-center gap-1.5">
                    <User className="size-4 shrink-0 text-on-surface-subtle" strokeWidth={1.75} aria-hidden="true" />
                    <Label
                        htmlFor={agentSelectId}
                        className="text-xs font-semibold tracking-wide text-on-surface-variant uppercase"
                    >
                        {t('conversations.filters.assignedAgent')}
                    </Label>
                </div>
                <Select
                    value={selectedAgentUuid || ALL_AGENTS_VALUE}
                    onValueChange={(value) =>
                        onDraftChange({
                            ...draft,
                            assigned_agent_uuid: value === ALL_AGENTS_VALUE ? '' : value,
                        })
                    }
                >
                    <SelectTrigger id={agentSelectId} className="h-8 w-full text-xs">
                        <SelectValue placeholder={t('conversations.filters.allAgents')} />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value={ALL_AGENTS_VALUE}>{t('conversations.filters.allAgents')}</SelectItem>
                        {hasUnknownSelectedAgent && (
                            <SelectItem value={selectedAgentUuid}>{selectedAgentUuid}</SelectItem>
                        )}
                        {activeAgents.map((agent) => (
                            <SelectItem key={agent.uuid} value={agent.uuid}>
                                {agent.display_name}
                            </SelectItem>
                        ))}
                    </SelectContent>
                </Select>
            </section>

            {hasActivePanelFilters && (
                <>
                    <Separator />
                    <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        className="w-full justify-center text-xs"
                        onClick={onClearPanelFilters}
                    >
                        {t('conversations.filters.clear')}
                    </Button>
                </>
            )}
        </div>
    );
}
