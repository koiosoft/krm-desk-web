import type { ConversationFilterInput } from '@/lib/conversation-utils';
import type { ConversationFilters } from '@/types';

export function toDraft(appliedFilters: ConversationFilters): ConversationFilterInput {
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

export function isSameFilterSemantics(draft: ConversationFilterInput, appliedFilters: ConversationFilters): boolean {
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

export function countActivePanelFilters(draft: ConversationFilterInput): number {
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
