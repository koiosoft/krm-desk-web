import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { useConversationsRealtime, type RealtimeReloadOptions } from '@/hooks/useConversationsRealtime';
import type { Agent, Conversation, ConversationDetail, Message } from '@/types';

const realtimeMocks = vi.hoisted(() => {
    let tenantHandlers: Record<string, ((event: unknown) => void) | undefined> = {};
    let conversationHandlers: Record<string, ((event: unknown) => void) | undefined> = {};
    let presenceOptions: { onHeartbeat?: (result: { availability?: string }) => void } | undefined;
    const isBrowser = vi.fn(() => true);
    const getRealtimeConnectionStatus = vi.fn(() => 'connected' as const);
    const onRealtimeConnectionChange = vi.fn(() => () => {});
    const unsubscribeTenant = vi.fn();
    const unsubscribeConversation = vi.fn();
    const stopPresence = vi.fn();
    const subscribeTenantInboxes = vi.fn((_tenantUuid: string, handlers: Record<string, (event: unknown) => void>) => {
        tenantHandlers = handlers;
        return unsubscribeTenant;
    });
    const subscribeConversation = vi.fn(
        (_tenantUuid: string, _convUuid: string, handlers: Record<string, (event: unknown) => void>) => {
            conversationHandlers = handlers;
            return unsubscribeConversation;
        },
    );
    const startPresenceHeartbeat = vi.fn((options?: { onHeartbeat?: (result: { availability?: string }) => void }) => {
        presenceOptions = options;
        return stopPresence;
    });

    return {
        isBrowser,
        getRealtimeConnectionStatus,
        onRealtimeConnectionChange,
        subscribeTenantInboxes,
        subscribeConversation,
        startPresenceHeartbeat,
        unsubscribeTenant,
        unsubscribeConversation,
        stopPresence,
        getTenantHandlers: () => tenantHandlers,
        getConversationHandlers: () => conversationHandlers,
        getPresenceOptions: () => presenceOptions,
        resetHandlers: () => {
            tenantHandlers = {};
            conversationHandlers = {};
            presenceOptions = undefined;
        },
    };
});

vi.mock('@/lib/realtime', () => ({
    isBrowser: realtimeMocks.isBrowser,
    getRealtimeConnectionStatus: realtimeMocks.getRealtimeConnectionStatus,
    onRealtimeConnectionChange: realtimeMocks.onRealtimeConnectionChange,
    subscribeTenantInboxes: realtimeMocks.subscribeTenantInboxes,
    subscribeConversation: realtimeMocks.subscribeConversation,
}));

vi.mock('@/lib/presence', () => ({
    startPresenceHeartbeat: realtimeMocks.startPresenceHeartbeat,
}));

function makeConversation(overrides: Partial<Conversation> = {}): Conversation {
    return {
        uuid: 'conv-1',
        inbox: {
            uuid: 'inbox-1',
            name: 'Support',
            channel: 'email',
            category: 'support',
            is_active: true,
            deleted_at: null,
        },
        contact: {
            uuid: 'cust-1',
            name: 'Customer',
            email: 'c@example.com',
            phone: null,
            external_id: null,
        },
        channel_metadata: {},
        assigned_agent: null,
        status: 'open',
        interaction_type: 'email',
        subject: 'Help',
        external_thread_id: null,
        messaging_window_expires_at: null,
        last_message_at: '2026-12-31T10:00:00.000Z',
        created_at: '2026-12-31T09:00:00.000Z',
        updated_at: '2026-12-31T10:00:00.000Z',
        ...overrides,
    };
}

function makeDetail(overrides: Partial<ConversationDetail> = {}): ConversationDetail {
    return {
        ...makeConversation(),
        messages: [],
        ...overrides,
    };
}

describe('useConversationsRealtime reload scheduling (UNIT007)', () => {
    beforeEach(() => {
        realtimeMocks.resetHandlers();
        realtimeMocks.isBrowser.mockReturnValue(true);
        vi.clearAllMocks();
    });

    it('fires first reload immediately, coalesces bursts via onFinish, recovers from sync throw, and skips queued reload after unmount', () => {
        const calls: RealtimeReloadOptions[] = [];
        const reload = vi.fn((opts: RealtimeReloadOptions) => {
            calls.push(opts);
        });
        const conversations = [makeConversation()];
        const selectedConversation = makeDetail();
        const filters = { category: '', status: '' as const };

        const { result, unmount } = renderHook(() =>
            useConversationsRealtime({
                activeTenantUuid: 'tenant-1',
                selectedConversationUuid: 'conv-1',
                conversations,
                selectedConversation,
                filters,
                reload,
            }),
        );

        const stableCallback = result.current.handleComposerMessageCreated;

        act(() => {
            realtimeMocks.getTenantHandlers().onConversationCreated?.({ conversation_uuid: 'conv-new-1' });
            realtimeMocks.getTenantHandlers().onConversationCreated?.({ conversation_uuid: 'conv-new-2' });
            realtimeMocks.getTenantHandlers().onConversationCreated?.({ conversation_uuid: 'conv-new-3' });
        });

        expect(reload).toHaveBeenCalledTimes(1);
        expect(calls[0].only).toEqual(['conversations', 'tab_counts', 'status_counts', 'filtered_total', 'inboxes']);

        act(() => {
            calls[0].onFinish?.();
        });
        expect(reload).toHaveBeenCalledTimes(2);

        // Unmount before second reload finishes: should not trigger another reload
        act(() => {
            realtimeMocks.getTenantHandlers().onConversationCreated?.({ conversation_uuid: 'conv-new-4' });
        });
        unmount();
        act(() => {
            calls[1].onFinish?.();
        });
        expect(reload).toHaveBeenCalledTimes(2);
        expect(typeof stableCallback).toBe('function');
    });

    it('recovers cleanly when reload throws synchronously', () => {
        const reload = vi
            .fn()
            .mockImplementationOnce(() => {
                throw new Error('sync failure');
            })
            .mockImplementationOnce(() => {});
        const conversations = [makeConversation()];
        const selectedConversation = makeDetail();
        const filters = { category: '', status: '' as const };

        const { result, rerender } = renderHook(
            ({ selectedUuid }) =>
                useConversationsRealtime({
                    activeTenantUuid: 'tenant-1',
                    selectedConversationUuid: selectedUuid,
                    conversations,
                    selectedConversation,
                    filters,
                    reload,
                }),
            { initialProps: { selectedUuid: 'conv-1' } },
        );

        const cb1 = result.current.handleComposerMessageCreated;
        rerender({ selectedUuid: 'conv-2' });
        expect(result.current.handleComposerMessageCreated).toBe(cb1);

        act(() => {
            realtimeMocks.getTenantHandlers().onConversationCreated?.({ conversation_uuid: 'conv-x' });
        });
        expect(reload).toHaveBeenCalledTimes(1);

        act(() => {
            realtimeMocks.getTenantHandlers().onConversationCreated?.({ conversation_uuid: 'conv-y' });
        });
        expect(reload).toHaveBeenCalledTimes(2);

        const composerMsg: Message = {
            uuid: 'msg-local',
            direction: 'outbound',
            sender_type: 'agent',
            sender_agent: null,
            body: 'Hi',
            delivery_status: 'pending',
            external_message_id: null,
            channel_metadata: {},
            attempts: 0,
            last_error: null,
            created_at: '2026-12-31T10:05:00.000Z',
            updated_at: '2026-12-31T10:05:00.000Z',
        };
        act(() => {
            result.current.handleComposerMessageCreated(composerMsg);
        });
    });
});

describe('useConversationsRealtime timers (UNIT008)', () => {
    beforeEach(() => {
        vi.useFakeTimers();
        vi.setSystemTime(new Date('2026-12-31T12:00:00.000Z'));
        realtimeMocks.resetHandlers();
        realtimeMocks.isBrowser.mockReturnValue(true);
    });

    afterEach(() => {
        vi.useRealTimers();
    });

    it('creates no interval for empty typing, expires active typing after 1s ticks, and cleans up on unmount', () => {
        const setIntervalSpy = vi.spyOn(window, 'setInterval');
        const clearIntervalSpy = vi.spyOn(window, 'clearInterval');
        const conversations = [makeConversation()];
        const selectedConversation = makeDetail();
        const filters = { category: '', status: '' as const };
        const reload = vi.fn();

        const { result, unmount } = renderHook(() =>
            useConversationsRealtime({
                activeTenantUuid: 'tenant-1',
                selectedConversationUuid: 'conv-1',
                conversations,
                selectedConversation,
                filters,
                reload,
            }),
        );

        expect(setIntervalSpy).not.toHaveBeenCalled();

        act(() => {
            realtimeMocks.getConversationHandlers().onTyping?.({
                conversation_uuid: 'conv-1',
                agent_uuid: 'agent-1',
                agent_kind: 'human',
                is_typing: true,
            });
        });

        expect(Object.keys(result.current.typingIndicators)).toEqual(['agent-1']);
        expect(setIntervalSpy).toHaveBeenCalledWith(expect.any(Function), 1_000);

        const typingBeforeExpiry = result.current.typingIndicators;
        act(() => {
            vi.advanceTimersByTime(1_000);
        });
        expect(result.current.typingIndicators).toBe(typingBeforeExpiry);

        act(() => {
            vi.advanceTimersByTime(4_000);
        });
        expect(result.current.typingIndicators).toEqual({});
        expect(clearIntervalSpy).toHaveBeenCalled();

        unmount();
    });

    it('skips timer access when isBrowser() is false', () => {
        realtimeMocks.isBrowser.mockReturnValue(false);
        const setTimeoutSpy = vi.spyOn(window, 'setTimeout');
        const setIntervalSpy = vi.spyOn(window, 'setInterval');

        const conversations = [makeConversation()];
        const selectedConversation = makeDetail({
            inbox: {
                uuid: 'inbox-wa',
                name: 'WA',
                channel: 'whatsapp',
                category: 'support',
                is_active: true,
                deleted_at: null,
            },
            messaging_window_expires_at: '2026-12-31T12:01:00.000Z',
        });
        const filters = { category: '', status: '' as const };
        const reload = vi.fn();

        renderHook(() =>
            useConversationsRealtime({
                activeTenantUuid: 'tenant-1',
                selectedConversationUuid: 'conv-1',
                conversations,
                selectedConversation,
                filters,
                reload,
            }),
        );

        expect(setTimeoutSpy).not.toHaveBeenCalled();
        expect(setIntervalSpy).not.toHaveBeenCalled();
    });

    it('schedules WhatsApp window one-shot timer with 2_147_483_647 cap and clears on unmount', () => {
        const setTimeoutSpy = vi.spyOn(window, 'setTimeout');
        const clearTimeoutSpy = vi.spyOn(window, 'clearTimeout');

        const conversations = [makeConversation()];
        const selectedConversation = makeDetail({
            inbox: {
                uuid: 'inbox-wa',
                name: 'WA',
                channel: 'whatsapp',
                category: 'support',
                is_active: true,
                deleted_at: null,
            },
            messaging_window_expires_at: '2026-12-31T12:00:10.000Z',
        });
        const filters = { category: '', status: '' as const };
        const reload = vi.fn();

        const { result, unmount } = renderHook(() =>
            useConversationsRealtime({
                activeTenantUuid: 'tenant-1',
                selectedConversationUuid: 'conv-1',
                conversations,
                selectedConversation,
                filters,
                reload,
            }),
        );

        expect(setTimeoutSpy).toHaveBeenCalledWith(expect.any(Function), 10_050);
        const initialNow = result.current.nowMs;

        act(() => {
            vi.advanceTimersByTime(10_050);
        });
        expect(result.current.nowMs).toBe(initialNow + 10_050);
        unmount();
        expect(clearTimeoutSpy).toHaveBeenCalled();

        setTimeoutSpy.mockClear();
        const farFuture = new Date(Date.now() + 3_000_000_000).toISOString();
        const farFutureConversation = makeDetail({
            inbox: {
                uuid: 'inbox-wa',
                name: 'WA',
                channel: 'whatsapp',
                category: 'support',
                is_active: true,
                deleted_at: null,
            },
            messaging_window_expires_at: farFuture,
        });
        const { unmount: unmountCap } = renderHook(() =>
            useConversationsRealtime({
                activeTenantUuid: 'tenant-1',
                selectedConversationUuid: 'conv-1',
                conversations,
                selectedConversation: farFutureConversation,
                filters,
                reload,
            }),
        );
        expect(setTimeoutSpy).toHaveBeenCalledWith(expect.any(Function), 2_147_483_647);
        unmountCap();
    });
});

describe('useConversationsRealtime subscription lifecycle & reducer integration (INT001)', () => {
    beforeEach(() => {
        realtimeMocks.resetHandlers();
        realtimeMocks.isBrowser.mockReturnValue(true);
        vi.clearAllMocks();
    });

    it('keeps tenant subscription alive across thread changes, cleans up and ignores late callbacks, and uses refreshed agents/filters without remounting', () => {
        const agentOne: Agent = {
            uuid: 'agent-1',
            kind: 'human',
            display_name: 'Alice',
            is_active: true,
        };
        const agentTwo: Agent = {
            uuid: 'agent-2',
            kind: 'human',
            display_name: 'Bob',
            is_active: true,
        };
        const conv1 = makeConversation({ uuid: 'conv-1', status: 'open' });
        const conv2 = makeConversation({ uuid: 'conv-2', status: 'open' });
        const conversations = [conv1, conv2];
        const detail1 = makeDetail({ uuid: 'conv-1', messages: [] });
        const detail2 = makeDetail({ uuid: 'conv-2', messages: [] });
        const reload = vi.fn();

        const { result, rerender, unmount } = renderHook(
            ({
                selectedUuid,
                selected,
                agents,
                filters,
            }: {
                selectedUuid: string;
                selected: ConversationDetail;
                agents: Agent[];
                filters: { category: string; status: '' | 'open' | 'resolved' };
            }) =>
                useConversationsRealtime({
                    activeTenantUuid: 'tenant-1',
                    selectedConversationUuid: selectedUuid,
                    conversations,
                    selectedConversation: selected,
                    filters,
                    agents,
                    initialAvailability: 'online',
                    reload,
                }),
            {
                initialProps: {
                    selectedUuid: 'conv-1',
                    selected: detail1,
                    agents: [agentOne],
                    filters: { category: '', status: 'open' },
                },
            },
        );

        expect(realtimeMocks.subscribeTenantInboxes).toHaveBeenCalledTimes(1);
        expect(realtimeMocks.startPresenceHeartbeat).toHaveBeenCalledTimes(1);
        expect(realtimeMocks.subscribeConversation).toHaveBeenCalledTimes(1);
        expect(realtimeMocks.subscribeConversation).toHaveBeenLastCalledWith('tenant-1', 'conv-1', expect.any(Object));

        const oldConvHandlers = realtimeMocks.getConversationHandlers();
        const presenceBefore = realtimeMocks.getPresenceOptions();

        // Presence heartbeat updates availability through the real reducer.
        act(() => {
            presenceBefore?.onHeartbeat?.({ availability: 'away' });
        });
        expect(result.current.liveAvailability).toBe('away');

        // Switching selected thread must NOT tear down tenant subscription or presence heartbeat.
        rerender({
            selectedUuid: 'conv-2',
            selected: detail2,
            agents: [agentOne],
            filters: { category: '', status: 'open' },
        });
        expect(realtimeMocks.subscribeTenantInboxes).toHaveBeenCalledTimes(1);
        expect(realtimeMocks.unsubscribeTenant).not.toHaveBeenCalled();
        expect(realtimeMocks.startPresenceHeartbeat).toHaveBeenCalledTimes(1);
        expect(realtimeMocks.stopPresence).not.toHaveBeenCalled();
        expect(realtimeMocks.unsubscribeConversation).toHaveBeenCalledTimes(1);
        expect(realtimeMocks.subscribeConversation).toHaveBeenCalledTimes(2);
        expect(realtimeMocks.subscribeConversation).toHaveBeenLastCalledWith('tenant-1', 'conv-2', expect.any(Object));

        // Late callback on the unsubscribed conv-1 handlers must be ignored.
        act(() => {
            oldConvHandlers.onTyping?.({
                conversation_uuid: 'conv-1',
                agent_uuid: 'agent-1',
                agent_kind: 'human',
                is_typing: true,
            });
            oldConvHandlers.onMessageReceived?.({
                conversation_uuid: 'conv-1',
                message_uuid: 'late-msg-1',
                direction: 'inbound',
                sender_type: 'contact',
                body: 'Should be ignored',
                created_at: '2026-12-31T12:00:00.000Z',
            });
        });
        expect(result.current.typingIndicators).toEqual({});
        expect(result.current.liveSelectedConversation?.messages).toEqual([]);

        // Refreshing agents and filters must NOT remount tenant or conversation subscriptions.
        rerender({
            selectedUuid: 'conv-2',
            selected: detail2,
            agents: [agentOne, agentTwo],
            filters: { category: '', status: 'resolved' },
        });
        expect(realtimeMocks.subscribeTenantInboxes).toHaveBeenCalledTimes(1);
        expect(realtimeMocks.subscribeConversation).toHaveBeenCalledTimes(2);

        // Fresh agent catalog is resolved when an assignment arrives.
        act(() => {
            realtimeMocks.getTenantHandlers().onConversationAssigned?.({
                conversation_uuid: 'conv-2',
                agent_uuid: 'agent-2',
                agent_kind: 'human',
                assigned_at: '2026-12-31T12:01:00.000Z',
            });
        });
        expect(result.current.liveConversations.find((c) => c.uuid === 'conv-2')?.assigned_agent).toEqual(agentTwo);

        // Fresh filter status is used when an unseen conversation updates: 'open' does not match 'resolved'.
        act(() => {
            realtimeMocks.getTenantHandlers().onConversationUpdated?.({
                conversation_uuid: 'conv-unseen-open',
                status: 'open',
            });
        });
        expect(reload).not.toHaveBeenCalled();

        // Matching 'resolved' status DOES trigger reload using refreshed filtersRef.
        act(() => {
            realtimeMocks.getTenantHandlers().onConversationUpdated?.({
                conversation_uuid: 'conv-unseen-resolved',
                status: 'resolved',
            });
        });
        expect(reload).toHaveBeenCalledTimes(1);

        // After unmount, late tenant/presence callbacks are ignored.
        const lateTenantHandlers = realtimeMocks.getTenantHandlers();
        unmount();
        expect(realtimeMocks.unsubscribeTenant).toHaveBeenCalledTimes(1);
        expect(realtimeMocks.stopPresence).toHaveBeenCalledTimes(1);
        expect(realtimeMocks.unsubscribeConversation).toHaveBeenCalledTimes(2);

        act(() => {
            lateTenantHandlers.onConversationCreated?.({ conversation_uuid: 'conv-after-unmount' });
            presenceBefore?.onHeartbeat?.({ availability: 'offline' });
        });
        expect(reload).toHaveBeenCalledTimes(1);
    });
});

describe('useConversationsRealtime reload triggers & resync (INT002)', () => {
    beforeEach(() => {
        realtimeMocks.resetHandlers();
        realtimeMocks.isBrowser.mockReturnValue(true);
        vi.clearAllMocks();
    });

    it('reloads only expected props for each trigger, coalesces bursts, and resyncs state on rerender without typing or availability leakage', () => {
        const reloadCalls: RealtimeReloadOptions[] = [];
        const reload = vi.fn((opts: RealtimeReloadOptions) => {
            reloadCalls.push(opts);
        });

        const initialConv = makeConversation({ uuid: 'conv-1', status: 'open' });
        const initialDetail = makeDetail({ uuid: 'conv-1', messages: [] });

        const { result, rerender } = renderHook(
            ({
                tenantUuid,
                conversations,
                selected,
                initialAvailability,
            }: {
                tenantUuid: string;
                conversations: Conversation[];
                selected: ConversationDetail;
                initialAvailability: string;
            }) =>
                useConversationsRealtime({
                    activeTenantUuid: tenantUuid,
                    selectedConversationUuid: selected.uuid,
                    conversations,
                    selectedConversation: selected,
                    filters: { category: '', status: '' },
                    initialAvailability,
                    reload,
                }),
            {
                initialProps: {
                    tenantUuid: 'tenant-1',
                    conversations: [initialConv],
                    selected: initialDetail,
                    initialAvailability: 'online',
                },
            },
        );

        const expectedOnly = ['conversations', 'tab_counts', 'status_counts', 'filtered_total', 'inboxes'];

        // Trigger 1: onConversationCreated (unseen)
        act(() => {
            realtimeMocks.getTenantHandlers().onConversationCreated?.({ conversation_uuid: 'conv-new-1' });
        });
        expect(reload).toHaveBeenCalledTimes(1);
        expect(reloadCalls[0].only).toEqual(expectedOnly);

        // Post-commit burst while first reload is in flight (covers triggers 2 & 3 too).
        act(() => {
            realtimeMocks.getTenantHandlers().onConversationUpdated?.({
                conversation_uuid: 'conv-new-2',
                status: 'open',
            });
            realtimeMocks.getTenantHandlers().onMessageReceived?.({
                conversation_uuid: 'conv-new-3',
                message_uuid: 'msg-unseen-3',
                direction: 'inbound',
                sender_type: 'contact',
                body: 'Hello',
                created_at: '2026-12-31T12:00:00.000Z',
            });
        });
        // Single-flight: still only 1 reload in flight.
        expect(reload).toHaveBeenCalledTimes(1);

        // Record active typing and availability update prior to completing reload.
        act(() => {
            realtimeMocks.getConversationHandlers().onTyping?.({
                conversation_uuid: 'conv-1',
                agent_uuid: 'agent-1',
                agent_kind: 'human',
                is_typing: true,
            });
            realtimeMocks.getTenantHandlers().onAvailabilityUpdated?.({ availability: 'away' });
        });
        expect(Object.keys(result.current.typingIndicators)).toEqual(['agent-1']);
        expect(result.current.liveAvailability).toBe('away');

        // Finish first reload -> coalesced follow-up reload fires with the exact same `only` list.
        act(() => {
            reloadCalls[0].onFinish?.();
        });
        expect(reload).toHaveBeenCalledTimes(2);
        expect(reloadCalls[1].only).toEqual(expectedOnly);

        // Finish second reload.
        act(() => {
            reloadCalls[1].onFinish?.();
        });

        // Rerender with refreshed Inertia props on a new tenant to verify coordinated resync
        // and no typing or availability leakage across tenants.
        const refreshedConv = makeConversation({ uuid: 'conv-2', status: 'open', subject: 'Refreshed' });
        const refreshedDetail = makeDetail({ uuid: 'conv-2', subject: 'Refreshed', messages: [] });
        rerender({
            tenantUuid: 'tenant-2',
            conversations: [refreshedConv],
            selected: refreshedDetail,
            initialAvailability: 'online',
        });

        expect(result.current.liveConversations).toEqual([refreshedConv]);
        expect(result.current.liveSelectedConversation).toEqual(refreshedDetail);
        expect(result.current.typingIndicators).toEqual({});
        expect(result.current.liveAvailability).toBe('online');

        // Verify trigger 2 (onConversationUpdated) and trigger 3 (onMessageReceived) individually fire expected `only`.
        act(() => {
            realtimeMocks.getTenantHandlers().onConversationUpdated?.({
                conversation_uuid: 'conv-unseen-update',
                status: 'open',
            });
        });
        expect(reload).toHaveBeenCalledTimes(3);
        expect(reloadCalls[2].only).toEqual(expectedOnly);
        act(() => {
            reloadCalls[2].onFinish?.();
        });

        act(() => {
            realtimeMocks.getTenantHandlers().onMessageReceived?.({
                conversation_uuid: 'conv-unseen-msg',
                message_uuid: 'msg-unseen',
                direction: 'inbound',
                sender_type: 'contact',
                body: 'New thread message',
                created_at: '2026-12-31T12:05:00.000Z',
            });
        });
        expect(reload).toHaveBeenCalledTimes(4);
        expect(reloadCalls[3].only).toEqual(expectedOnly);
        act(() => {
            reloadCalls[3].onFinish?.();
        });
    });
});
