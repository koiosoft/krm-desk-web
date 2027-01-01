import { router } from '@inertiajs/react';
import { useCallback, useEffect, useMemo, useState } from 'react';

import {
    buildConversationHref,
    buildFilterQueryParams,
    buildPageHref as buildConversationPageHref,
} from '@/lib/conversation-utils';
import type { ConversationFilters } from '@/types';

export interface UseConversationFiltersOptions {
    filters: ConversationFilters;
    selectedConversationUuid: string | null;
    visit?: (
        url: string,
        data?: Record<string, string>,
        options?: { preserveState?: boolean; preserveScroll?: boolean; replace?: boolean },
    ) => void;
}

export interface UseConversationFiltersResult {
    normalizedFilters: ConversationFilters;
    hasActiveFilters: boolean;
    applyFilters: (next: ConversationFilters) => void;
    clearFilters: () => void;
    clearPanelFilters: () => void;
    buildHref: (conversationUuid: string | null, overrideFilters?: ConversationFilters) => string;
    buildPageHref: (page: number) => string;
}

const DEFAULT_VISIT_OPTIONS = {
    preserveState: true,
    preserveScroll: true,
    replace: true,
} as const;

function normalizeFilters(filters: ConversationFilters): ConversationFilters {
    const normalized: ConversationFilters = {
        category: filters.category.trim(),
        status: filters.status,
        assigned_agent_uuid: (filters.assigned_agent_uuid ?? '').trim() || null,
    };

    if (filters.inbox_uuids && filters.inbox_uuids.length > 0) {
        normalized.inbox_uuids = filters.inbox_uuids;
    }

    if (filters.channels && filters.channels.length > 0) {
        normalized.channels = filters.channels;
    }

    if (filters.tab) {
        normalized.tab = filters.tab;
    }

    if (filters.ai_state) {
        normalized.ai_state = filters.ai_state;
    }

    if (filters.window) {
        normalized.window = filters.window;
    }

    if (filters.q !== undefined) {
        const trimmedQ = filters.q.trim();
        if (trimmedQ.length > 0) {
            normalized.q = trimmedQ;
        }
    }

    return normalized;
}

function hasActiveConversationFilters(filters: ConversationFilters): boolean {
    return Boolean(
        filters.category.trim() ||
        filters.status ||
        (filters.assigned_agent_uuid ?? '').trim() ||
        (filters.inbox_uuids && filters.inbox_uuids.length > 0) ||
        (filters.channels && filters.channels.length > 0) ||
        filters.tab ||
        filters.ai_state ||
        filters.window ||
        (filters.q ?? '').trim(),
    );
}

export function useConversationFilters({
    filters,
    selectedConversationUuid,
    visit,
}: UseConversationFiltersOptions): UseConversationFiltersResult {
    const [normalizedFilters, setNormalizedFilters] = useState<ConversationFilters>(() => normalizeFilters(filters));

    useEffect(() => {
        setNormalizedFilters(normalizeFilters(filters));
    }, [filters]);

    const hasActiveFilters = useMemo(() => hasActiveConversationFilters(normalizedFilters), [normalizedFilters]);

    const navigate = useCallback(
        (
            url: string,
            params: Record<string, string>,
            options: NonNullable<Parameters<NonNullable<UseConversationFiltersOptions['visit']>>[2]>,
        ) => {
            if (visit) {
                visit(url, params, options);
            } else {
                router.get(url, params, options);
            }
        },
        [visit],
    );
    const targetUrl = selectedConversationUuid
        ? `/conversations/${encodeURIComponent(selectedConversationUuid)}`
        : '/conversations';

    const applyFilters = useCallback(
        (next: ConversationFilters) => {
            const normalizedNext = normalizeFilters(next);
            setNormalizedFilters(normalizedNext);
            navigate(targetUrl, buildFilterQueryParams(normalizedNext), DEFAULT_VISIT_OPTIONS);
        },
        [navigate, targetUrl],
    );

    const clearFilters = useCallback(() => {
        const cleared: ConversationFilters = {
            category: '',
            status: '',
            assigned_agent_uuid: null,
        };
        setNormalizedFilters(cleared);
        navigate(targetUrl, {}, DEFAULT_VISIT_OPTIONS);
    }, [navigate, targetUrl]);

    const clearPanelFilters = useCallback(() => {
        const cleared = normalizeFilters({
            category: '',
            status: '',
            assigned_agent_uuid: null,
            tab: normalizedFilters.tab,
            q: normalizedFilters.q,
        });
        setNormalizedFilters(cleared);
        navigate(targetUrl, buildFilterQueryParams(cleared), DEFAULT_VISIT_OPTIONS);
    }, [navigate, normalizedFilters.q, normalizedFilters.tab, targetUrl]);

    const buildHref = useCallback(
        (conversationUuid: string | null, overrideFilters?: ConversationFilters) =>
            buildConversationHref(conversationUuid, overrideFilters ?? normalizedFilters),
        [normalizedFilters],
    );

    const buildPageHref = useCallback(
        (page: number) => buildConversationPageHref(page, normalizedFilters),
        [normalizedFilters],
    );

    return {
        normalizedFilters,
        hasActiveFilters,
        applyFilters,
        clearFilters,
        clearPanelFilters,
        buildHref,
        buildPageHref,
    };
}
