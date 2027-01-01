import { act, renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import { useConversationFilters } from '@/hooks/useConversationFilters';
import type { ConversationFilters } from '@/types';

describe('useConversationFilters (UNIT006)', () => {
    it('normalizes filters, derives hasActiveFilters, and resynchronizes on prop rerender', () => {
        const visit = vi.fn();
        const initial: ConversationFilters = {
            category: '  support  ',
            status: '',
            assigned_agent_uuid: '   ',
            q: '  refund  ',
        };

        const { result, rerender } = renderHook(
            ({ filters, selectedConversationUuid }) =>
                useConversationFilters({ filters, selectedConversationUuid, visit }),
            {
                initialProps: {
                    filters: initial,
                    selectedConversationUuid: null as string | null,
                },
            },
        );

        expect(result.current.normalizedFilters).toEqual({
            category: 'support',
            status: '',
            assigned_agent_uuid: null,
            q: 'refund',
        });
        expect(result.current.hasActiveFilters).toBe(true);

        rerender({
            filters: { category: '  ', status: '', assigned_agent_uuid: null },
            selectedConversationUuid: 'conv-1',
        });

        expect(result.current.normalizedFilters).toEqual({
            category: '',
            status: '',
            assigned_agent_uuid: null,
        });
        expect(result.current.hasActiveFilters).toBe(false);
    });

    it('calls visit with exact URL, data, and options on applyFilters and clearFilters', () => {
        const visit = vi.fn();
        const initialFilters: ConversationFilters = {
            category: 'sales',
            status: 'open',
            assigned_agent_uuid: 'agent-1',
        };
        const { result } = renderHook(() =>
            useConversationFilters({
                filters: initialFilters,
                selectedConversationUuid: 'conv/42',
                visit,
            }),
        );

        act(() => {
            result.current.applyFilters({
                category: ' billing ',
                status: 'resolved',
                assigned_agent_uuid: '  ',
                inbox_uuids: ['in-1', 'in-2'],
                q: ' invoice ',
            });
        });

        expect(visit).toHaveBeenCalledTimes(1);
        expect(visit).toHaveBeenLastCalledWith(
            '/conversations/conv%2F42',
            {
                category: 'billing',
                status: 'resolved',
                inbox_uuids: 'in-1,in-2',
                q: 'invoice',
            },
            {
                preserveState: true,
                preserveScroll: true,
                replace: true,
            },
        );

        act(() => {
            result.current.clearFilters();
        });

        expect(visit).toHaveBeenCalledTimes(2);
        expect(visit).toHaveBeenLastCalledWith(
            '/conversations/conv%2F42',
            {},
            {
                preserveState: true,
                preserveScroll: true,
                replace: true,
            },
        );
    });

    it('buildHref returns formatted URL without triggering navigation', () => {
        const visit = vi.fn();
        const initialFilters: ConversationFilters = {
            category: 'support',
            status: 'open',
            assigned_agent_uuid: null,
        };
        const { result } = renderHook(() =>
            useConversationFilters({
                filters: initialFilters,
                selectedConversationUuid: null,
                visit,
            }),
        );

        expect(result.current.buildHref('conv-9')).toBe('/conversations/conv-9?category=support&status=open');
        expect(
            result.current.buildHref(null, {
                category: '',
                status: 'abandoned',
                channels: ['whatsapp'],
                assigned_agent_uuid: null,
            }),
        ).toBe('/conversations?status=abandoned&channels=whatsapp');
        expect(visit).not.toHaveBeenCalled();
    });

    it('clearPanelFilters removes all seven panel fields, preserves tab and q, normalizes canonically, and navigates once', () => {
        const visit = vi.fn();
        const initialFilters: ConversationFilters = {
            category: '  sales  ',
            status: 'open',
            assigned_agent_uuid: '  agent-1  ',
            inbox_uuids: ['in-1', 'in-2'],
            channels: ['whatsapp', 'email'],
            ai_state: 'ai_active',
            window: 'expiring',
            tab: 'mine',
            q: '  urgent refund  ',
        };
        const { result } = renderHook(() =>
            useConversationFilters({
                filters: initialFilters,
                selectedConversationUuid: 'conv/42',
                visit,
            }),
        );

        act(() => {
            result.current.clearPanelFilters();
        });

        expect(result.current.normalizedFilters).toEqual({
            category: '',
            status: '',
            assigned_agent_uuid: null,
            tab: 'mine',
            q: 'urgent refund',
        });
        expect(result.current.hasActiveFilters).toBe(true);
        expect(visit).toHaveBeenCalledTimes(1);
        expect(visit).toHaveBeenLastCalledWith(
            '/conversations/conv%2F42',
            {
                tab: 'mine',
                q: 'urgent refund',
            },
            {
                preserveState: true,
                preserveScroll: true,
                replace: true,
            },
        );
    });
});
