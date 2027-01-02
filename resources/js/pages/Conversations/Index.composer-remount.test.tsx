/**
 * UIT001 — composer remount isolation across conversation switches.
 *
 * Verifies the production change in resources/js/pages/Conversations/Index.tsx
 * (the single <MessageComposer> render carries `key={liveSelectedConversation.uuid}`):
 *
 *  1. Entering unsent composer state (draft text, internal-note mode, selected
 *     attachment) in conversation A and then switching to conversation B must
 *     remount the composer: the previous conversation's local state must not leak.
 *     MessageComposer's `useEffect` on `conversationUuid` clears error/file/mode
 *     but NOT `draft` — only the uuid key forces the unmount/remount that resets it.
 *  2. A live refresh of the SAME conversation (new prop object, same uuid, e.g. a
 *     realtime message append) must NOT remount the composer: the unsent draft
 *     survives.
 *  3. Switching back to A must not resurrect A's old draft.
 *
 * Conversation switches are simulated the way Inertia performs them: the same
 * page component instance is re-rendered with fresh server props
 * (`selected_conversation`), which Index.tsx syncs into `liveSelectedConversation`.
 *
 * Fully offline: @inertiajs/react, the realtime/presence libs and global fetch
 * are mocked; no network, no Echo/WebSocket.
 */
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type {
    Contact,
    Conversation,
    ConversationDetail,
    ConversationInbox,
    ConversationsPageProps,
    Message,
    PaginatedData,
    TenantSummary,
} from '@/types';

vi.mock('@inertiajs/react', async () => {
    const React = await import('react');
    return {
        Link: ({ href, children }: { href?: string; children?: ReactNode }) =>
            React.createElement('a', { href }, children),
        router: {
            get: vi.fn(),
            post: vi.fn(),
            reload: vi.fn(),
            visit: vi.fn(),
        },
        useForm: (initial: Record<string, unknown>) => ({
            data: initial,
            errors: {},
            processing: false,
            hasErrors: false,
            setData: vi.fn(),
            post: vi.fn(),
            transform: vi.fn(),
            clearErrors: vi.fn(),
            reset: vi.fn(),
        }),
        usePage: () => ({ props: {}, url: '/conversations' }),
    };
});

// The layout shell (nav / tenant switcher / branding) is irrelevant to composer
// isolation; render children directly.
vi.mock('@/layouts/AppLayout', async () => {
    const React = await import('react');
    return {
        default: ({ children }: { children?: ReactNode }) => React.createElement('div', null, children),
    };
});

vi.mock('@/lib/realtime', () => ({
    getRealtimeConnectionStatus: () => 'connected',
    getRealtimeSocketId: () => null,
    isBrowser: () => true,
    onRealtimeConnectionChange: () => () => {},
    readCsrfHeaders: () => ({}),
    subscribeConversation: () => () => {},
    subscribeTenantInboxes: () => () => {},
}));

vi.mock('@/lib/presence', () => ({
    startPresenceHeartbeat: () => () => {},
}));

import ConversationsIndex from '@/pages/Conversations/Index';

// ---------------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------------

const TENANT: TenantSummary = {
    uuid: 'tenant-uuid-1',
    name: 'Test Tenant',
    slug: 'test-tenant',
    brand_primary: '#101010',
    brand_accent: '#202020',
    logo_url: null,
};

const INBOX: ConversationInbox = {
    uuid: 'inbox-uuid-1',
    name: 'Support Live Chat',
    channel: 'livechat',
    category: 'support',
    is_active: true,
    deleted_at: null,
};

function makeContact(suffix: string, name: string): Contact {
    return {
        uuid: `contact-uuid-${suffix}`,
        name,
        email: `${suffix}@example.test`,
        phone: null,
        external_id: null,
    };
}

function makeConversation(suffix: string, contactName: string): Conversation {
    return {
        uuid: `conversation-uuid-${suffix}`,
        status: 'open',
        subject: null,
        external_thread_id: null,
        channel_metadata: {},
        last_message_at: '2026-12-25T10:00:00Z',
        created_at: '2026-12-25T09:00:00Z',
        updated_at: '2026-12-25T10:00:00Z',
        inbox: INBOX,
        contact: makeContact(suffix, contactName),
        assigned_agent: null,
    };
}

function makeInboundMessage(suffix: string, body: string): Message {
    return {
        uuid: `message-uuid-${suffix}`,
        direction: 'inbound',
        sender_type: 'contact',
        sender_agent: null,
        body,
        delivery_status: 'sent',
        external_message_id: null,
        channel_metadata: {},
        attempts: 0,
        last_error: null,
        created_at: '2026-12-25T10:00:00Z',
        updated_at: '2026-12-25T10:00:00Z',
    };
}

function makeDetail(conversation: Conversation): ConversationDetail {
    return {
        ...conversation,
        messages: [makeInboundMessage(`${conversation.uuid}-1`, 'Hello from the contact')],
    };
}

function paginate(data: Conversation[]): PaginatedData<Conversation> {
    return {
        current_page: 1,
        data,
        first_page_url: '/conversations?page=1',
        from: data.length > 0 ? 1 : null,
        last_page: 1,
        last_page_url: '/conversations?page=1',
        links: [],
        next_page_url: null,
        path: '/conversations',
        per_page: 25,
        prev_page_url: null,
        to: data.length > 0 ? data.length : null,
        total: data.length,
    };
}

const CONVERSATION_A = makeConversation('a', 'Alice Anderson');
const CONVERSATION_B = makeConversation('b', 'Bob Brown');
const DETAIL_A = makeDetail(CONVERSATION_A);
const DETAIL_B = makeDetail(CONVERSATION_B);

type IndexProps = ConversationsPageProps & {
    inboxes: ConversationInbox[];
    agents: [];
    contacts: Contact[];
    can_simulate_inbound: boolean;
};

function makeProps(selected: ConversationDetail | null): IndexProps {
    return {
        name: 'Conversations',
        auth: { user: { name: 'Agent Smith', email: 'agent@example.test' } },
        active_tenant: TENANT,
        tenants: [TENANT],
        membership: { role: 'agent', availability: 'online', last_active_at: null },
        status: null,
        conversations: paginate([CONVERSATION_A, CONVERSATION_B]),
        selected_conversation: selected,
        filters: { category: '', status: '', assigned_agent_uuid: '' },
        inboxes: [INBOX],
        agents: [],
        contacts: [CONVERSATION_A.contact, CONVERSATION_B.contact],
        can_simulate_inbound: false,
    };
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function getComposer(): HTMLElement {
    return screen.getByRole('region', { name: 'Message composer' });
}

function getDraftTextarea(composer: HTMLElement): HTMLTextAreaElement {
    return within(composer).getByRole('textbox') as HTMLTextAreaElement;
}

function typeDraft(composer: HTMLElement, text: string): void {
    fireEvent.change(getDraftTextarea(composer), { target: { value: text } });
}

/** Offline fetch stub: typing-indicator POSTs must never hit the network. */
function stubFetch(): void {
    vi.stubGlobal(
        'fetch',
        vi.fn(async () => ({
            ok: true,
            status: 200,
            redirected: false,
            headers: { get: () => 'application/json' },
            json: async () => ({}),
        })),
    );
}

beforeEach(() => {
    vi.useFakeTimers();
    stubFetch();
});

afterEach(() => {
    vi.clearAllTimers();
    vi.useRealTimers();
    cleanup();
    vi.unstubAllGlobals();
});

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('Conversations/Index composer isolation (UIT001)', () => {
    it('remounts the composer when switching conversations, dropping unsent local state', () => {
        const { rerender } = render(<ConversationsIndex {...makeProps(DETAIL_A)} />);

        const composerA = getComposer();
        typeDraft(composerA, 'unsent draft for conversation A');
        expect(getDraftTextarea(composerA).value).toBe('unsent draft for conversation A');

        // Dirty more local state: internal-note mode + a selected attachment.
        fireEvent.click(within(composerA).getByRole('button', { name: /internal note|nota interna/i }));
        expect(composerA.getAttribute('data-composer-mode')).toBe('internal_note');

        const file = new File(['attachment body'], 'draft-attachment.txt', { type: 'text/plain' });
        fireEvent.change(within(composerA).getByLabelText('Attach optional file'), {
            target: { files: [file] },
        });
        expect(composerA.querySelector('[data-selected-attachment]')).not.toBeNull();

        // Inertia-style navigation to conversation B: same page component,
        // fresh server props.
        rerender(<ConversationsIndex {...makeProps(DETAIL_B)} />);

        const composerB = getComposer();
        // The uuid key must force a real unmount/remount, not an in-place update.
        expect(composerB).not.toBe(composerA);
        expect(composerA.isConnected).toBe(false);

        // No local state from A leaks into B's composer.
        expect(getDraftTextarea(composerB).value).toBe('');
        expect(composerB.getAttribute('data-composer-mode')).toBe('outbound');
        expect(composerB.querySelector('[data-selected-attachment]')).toBeNull();
        expect((within(composerB).getByRole('button', { name: /send reply/i }) as HTMLButtonElement).disabled).toBe(
            true,
        );
    });

    it('does not remount the composer on a live refresh of the same conversation (draft survives)', () => {
        const { rerender } = render(<ConversationsIndex {...makeProps(DETAIL_A)} />);

        const composerBefore = getComposer();
        typeDraft(composerBefore, 'draft that must survive a realtime refresh');

        // Realtime update of the SAME conversation: new prop object identity,
        // same uuid, appended message — exactly what a live refresh produces.
        const refreshedDetailA: ConversationDetail = {
            ...DETAIL_A,
            updated_at: '2026-12-25T10:05:00Z',
            messages: [...DETAIL_A.messages, makeInboundMessage('a-2', 'A new realtime message')],
        };
        rerender(<ConversationsIndex {...makeProps(refreshedDetailA)} />);

        const composerAfter = getComposer();
        // Same DOM node => React kept the instance (key unchanged).
        expect(composerAfter).toBe(composerBefore);
        expect(getDraftTextarea(composerAfter).value).toBe('draft that must survive a realtime refresh');
    });

    it('does not resurrect the old draft when switching back to the first conversation', () => {
        const { rerender } = render(<ConversationsIndex {...makeProps(DETAIL_A)} />);
        typeDraft(getComposer(), 'draft that must be gone after leaving A');

        rerender(<ConversationsIndex {...makeProps(DETAIL_B)} />);
        expect(getDraftTextarea(getComposer()).value).toBe('');

        // Return to A with a fresh prop object (same uuid).
        rerender(<ConversationsIndex {...makeProps({ ...DETAIL_A })} />);
        const composerBackOnA = getComposer();
        expect(getDraftTextarea(composerBackOnA).value).toBe('');
        expect(composerBackOnA.getAttribute('data-composer-mode')).toBe('outbound');
    });

    it('keeps composer identity across trace changes, control reconciliation, and same-thread reloads', () => {
        const { rerender } = render(<ConversationsIndex {...makeProps(DETAIL_A)} />);
        const initialComposer = getComposer();
        typeDraft(initialComposer, 'survives metadata and trace updates');

        // Trace change + control reconciliation on the same conversation.
        const updatedDetail: ConversationDetail = {
            ...DETAIL_A,
            ai_paused: true,
            ai_control_state: 'human',
            ai_pause_reason: 'manual_takeover',
        };
        rerender(
            <ConversationsIndex
                {...makeProps(updatedDetail)}
                ai_turn_traces={[
                    {
                        uuid: 'trace-uuid-1',
                        outcome: 'replied',
                        retrieved_chunks: [],
                        total_latency_ms: 120,
                        created_at: '2026-12-25T10:02:00Z',
                    },
                ]}
            />,
        );

        expect(getComposer()).toBe(initialComposer);
        expect(getDraftTextarea(getComposer()).value).toBe('survives metadata and trace updates');

        // Same-thread reload with appended message.
        const reloadedDetail: ConversationDetail = {
            ...updatedDetail,
            updated_at: '2026-12-25T10:06:00Z',
            messages: [...DETAIL_A.messages, makeInboundMessage('a-reload-1', 'Reloaded message')],
        };
        rerender(<ConversationsIndex {...makeProps(reloadedDetail)} />);

        expect(getComposer()).toBe(initialComposer);
        expect(getDraftTextarea(getComposer()).value).toBe('survives metadata and trace updates');
    });
});
