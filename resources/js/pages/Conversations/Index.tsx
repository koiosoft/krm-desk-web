import { Link, router, useForm } from '@inertiajs/react';
import {
    AlertCircle,
    Archive,
    ArrowLeft,
    Bot,
    Check,
    CheckCheck,
    Clock,
    Download,
    FileText,
    Filter,
    FlaskConical,
    Inbox as InboxIcon,
    Loader2,
    Lock,
    Mail,
    MessageCircle,
    MessageSquare,
    Paperclip,
    Plus,
    Radio,
    RotateCcw,
    Send,
    Share2,
    ShoppingBag,
    User,
    UserCheck,
    X,
    type LucideIcon,
} from 'lucide-react';
import type { ConnectionStatus } from 'laravel-echo';
import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react';

import { MessageComposer } from '@/components/conversations/MessageComposer';
import { Avatar, AvatarFallback } from '@/components/ui/avatar';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import AppLayout from '@/layouts/AppLayout';
import { getTenantInitials } from '@/lib/brand';
import { startPresenceHeartbeat } from '@/lib/presence';
import {
    getRealtimeConnectionStatus,
    getRealtimeSocketId,
    isBrowser,
    onRealtimeConnectionChange,
    readCsrfHeaders,
    subscribeConversation,
    subscribeTenantInboxes,
} from '@/lib/realtime';
import { cn } from '@/lib/utils';
import {
    CONVERSATION_STATUSES,
    type Agent,
    type AgentKind,
    type Attachment,
    type AttachmentUpdatedEvent,
    type AvailabilityUpdatedEvent,
    type Contact,
    type Conversation,
    type ConversationAssignedEvent,
    type ConversationCreatedEvent,
    type ConversationDetail,
    type ConversationInbox,
    type ConversationStatus,
    type ConversationTypingEvent,
    type ConversationUpdatedEvent,
    type ConversationsPageProps,
    type Inbox,
    type InboxChannel,
    type InboxUpdatedEvent,
    type InternalNoteEvent,
    type Message,
    type MessageDeliveryStatus,
    type MessageReceivedEvent,
    type MessageSentEvent,
} from '@/types';

interface ConversationsIndexPageProps extends ConversationsPageProps {
    inboxes?: Array<ConversationInbox | Inbox>;
    agents?: Agent[];
    contacts?: Contact[];
    can_simulate_inbound?: boolean;
}

type SelectableInbox = ConversationInbox | Inbox;

interface CreateConversationFormData {
    inbox_uuid: string;
    contact_mode: 'new' | 'existing';
    contact_uuid: string;
    contact_name: string;
    contact_email: string;
    contact_phone: string;
    assigned_agent_uuid: string;
    subject: string;
}

interface TypingIndicatorEntry {
    agentUuid: string;
    agentKind: AgentKind;
    displayName: string;
    expiresAt: number;
}

const CHANNEL_LABELS: Record<InboxChannel, string> = {
    email: 'Email',
    livechat: 'Live Chat',
    whatsapp: 'WhatsApp',
    meta: 'Meta',
    mercadolibre: 'Mercado Libre',
};

const CHANNEL_ICONS: Record<InboxChannel, LucideIcon> = {
    email: Mail,
    livechat: MessageSquare,
    whatsapp: MessageCircle,
    meta: Share2,
    mercadolibre: ShoppingBag,
};

const STATUS_LABELS: Record<ConversationStatus, string> = {
    open: 'Open',
    resolved: 'Resolved',
    abandoned: 'Abandoned',
};

const DELIVERY_STATUS_LABELS: Record<MessageDeliveryStatus, string> = {
    pending: 'Queued',
    processing: 'Sending',
    sent: 'Sent',
    failed: 'Failed',
};

const SELECT_CLASS_NAME =
    'h-9 w-full min-w-0 rounded-md border border-input bg-background px-3 py-1 text-base text-foreground shadow-xs transition-[color,box-shadow] outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-destructive/20 md:text-sm dark:bg-input/30 dark:aria-invalid:ring-destructive/40';

const TEXTAREA_CLASS_NAME =
    'min-h-20 w-full min-w-0 resize-y rounded-md border border-input bg-background px-3 py-2 text-sm text-foreground shadow-xs transition-[color,box-shadow] outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-destructive/20 dark:bg-input/30 dark:aria-invalid:ring-destructive/40';

const CUSTOM_AGENT_FILTER_SENTINEL = '__custom__';
const MANUAL_INBOX_SENTINEL = '__manual__';
const MANUAL_CONTACT_SENTINEL = '__manual__';
const TYPING_EXPIRY_MS = 4_500;

const UTC_TIMESTAMP_FORMATTER = new Intl.DateTimeFormat('en-US', {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
    timeZone: 'UTC',
});

const INITIAL_CREATE_FORM: CreateConversationFormData = {
    inbox_uuid: '',
    contact_mode: 'new',
    contact_uuid: '',
    contact_name: '',
    contact_email: '',
    contact_phone: '',
    assigned_agent_uuid: '',
    subject: '',
};

function formatUtcTimestamp(isoValue: string | null | undefined): string {
    if (!isoValue) {
        return '';
    }

    const parsed = new Date(isoValue);
    if (Number.isNaN(parsed.getTime())) {
        return '';
    }

    return `${UTC_TIMESTAMP_FORMATTER.format(parsed)} UTC`;
}

function isInboxSelectableForCreation(inbox: SelectableInbox): boolean {
    const deletedAt = 'deleted_at' in inbox ? inbox.deleted_at : null;
    return inbox.is_active === true && deletedAt === null;
}

function trimToUndefined(value: string): string | undefined {
    const trimmed = value.trim();
    return trimmed.length > 0 ? trimmed : undefined;
}

function buildFilterQueryParams(filters: {
    category: string;
    status: ConversationStatus | '';
    assigned_agent_uuid: string;
}): Record<string, string> {
    const params: Record<string, string> = {};

    const category = filters.category.trim();
    if (category.length > 0) {
        params.category = category;
    }

    if (filters.status) {
        params.status = filters.status;
    }

    const assignedAgentUuid = filters.assigned_agent_uuid.trim();
    if (assignedAgentUuid.length > 0) {
        params.assigned_agent_uuid = assignedAgentUuid;
    }

    return params;
}

function buildConversationHref(
    conversationUuid: string | null,
    filters: { category: string; status: ConversationStatus | ''; assigned_agent_uuid: string | null },
): string {
    const basePath = conversationUuid ? `/conversations/${encodeURIComponent(conversationUuid)}` : '/conversations';
    const search = new URLSearchParams(
        buildFilterQueryParams({
            category: filters.category,
            status: filters.status,
            assigned_agent_uuid: filters.assigned_agent_uuid ?? '',
        }),
    );
    const queryString = search.toString();

    return queryString.length > 0 ? `${basePath}?${queryString}` : basePath;
}

function compareIsoTimestampsAsc(left: string, right: string): number {
    const leftMs = Date.parse(left);
    const rightMs = Date.parse(right);
    if (!Number.isNaN(leftMs) && !Number.isNaN(rightMs) && leftMs !== rightMs) {
        return leftMs - rightMs;
    }

    return left.localeCompare(right);
}

function upsertThreadMessage(messages: Message[], incoming: Message): Message[] {
    const existingIndex = messages.findIndex((item) => item.uuid === incoming.uuid);
    if (existingIndex === -1) {
        return [...messages, incoming].sort((a, b) => {
            const timeCmp = compareIsoTimestampsAsc(a.created_at, b.created_at);
            return timeCmp !== 0 ? timeCmp : a.uuid.localeCompare(b.uuid);
        });
    }

    const current = messages[existingIndex];
    const merged: Message = {
        ...current,
        ...incoming,
        sender_agent: incoming.sender_agent ?? current.sender_agent,
        external_message_id: incoming.external_message_id ?? current.external_message_id,
        last_error: incoming.last_error !== undefined ? incoming.last_error : current.last_error,
        attachments: incoming.attachments !== undefined ? incoming.attachments : current.attachments,
    };

    const next = [...messages];
    next[existingIndex] = merged;
    return next;
}

function formatAttachmentBytes(sizeBytes: number): string {
    if (!Number.isFinite(sizeBytes) || sizeBytes <= 0) {
        return '0 B';
    }
    if (sizeBytes < 1024) {
        return `${sizeBytes} B`;
    }
    const kib = sizeBytes / 1024;
    if (kib < 1024) {
        return `${kib.toFixed(1)} KB`;
    }
    return `${(kib / 1024).toFixed(1)} MB`;
}

function buildAttachmentUrl(attachmentUuid: string): string {
    return `/attachments/${encodeURIComponent(attachmentUuid)}`;
}

function isWhatsAppWindowExpired(conversation: Conversation | null, nowMs: number): boolean {
    if (!conversation || conversation.inbox.channel !== 'whatsapp') {
        return false;
    }

    if (!conversation.messaging_window_expires_at) {
        return true;
    }

    const expiresMs = Date.parse(conversation.messaging_window_expires_at);
    if (Number.isNaN(expiresMs)) {
        return true;
    }

    return expiresMs <= nowMs;
}

function upsertAttachmentOnMessage(attachments: Attachment[] | undefined, event: AttachmentUpdatedEvent): Attachment[] {
    const existingList = attachments ?? [];
    const existingIndex = existingList.findIndex((att) => att.uuid === event.attachment_uuid);
    const updatedAttachment: Attachment = {
        uuid: event.attachment_uuid,
        original_filename: event.original_filename,
        mime_type: event.mime_type,
        size_bytes: event.size_bytes,
        external_media_id: event.external_media_id ?? null,
        status: event.status,
        created_at: existingIndex >= 0 ? existingList[existingIndex].created_at : event.updated_at,
        updated_at: event.updated_at,
    };

    if (existingIndex === -1) {
        return [...existingList, updatedAttachment];
    }

    const next = [...existingList];
    next[existingIndex] = updatedAttachment;
    return next;
}

function sortConversationsByRecency(items: Conversation[]): Conversation[] {
    return [...items].sort((a, b) => {
        const aTime = a.last_message_at ?? a.created_at;
        const bTime = b.last_message_at ?? b.created_at;
        const cmp = compareIsoTimestampsAsc(bTime, aTime);
        return cmp !== 0 ? cmp : b.uuid.localeCompare(a.uuid);
    });
}

function resolveAgentSummary(
    agentsByUuid: ReadonlyMap<string, Agent>,
    agentUuid: string | undefined,
    agentKind: AgentKind | undefined,
): Agent | null {
    if (!agentUuid) {
        return null;
    }

    const known = agentsByUuid.get(agentUuid);
    if (known) {
        return {
            ...known,
            kind: agentKind ?? known.kind,
        };
    }

    const resolvedKind: AgentKind = agentKind === 'ai' ? 'ai' : 'human';
    return {
        uuid: agentUuid,
        kind: resolvedKind,
        display_name: resolvedKind === 'ai' ? 'AI Agent' : 'Agent',
        is_active: true,
    };
}

function readErrorFromRecord(errors: Record<string, unknown> | undefined, field: string): string | undefined {
    const value = errors?.[field];
    return typeof value === 'string' && value.trim().length > 0 ? value : undefined;
}

function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === 'object' && value !== null && !Array.isArray(value);
}

async function parseJsonSafe(response: Response): Promise<unknown> {
    const contentType = response.headers.get('content-type') ?? '';
    if (!contentType.includes('application/json')) {
        return null;
    }

    try {
        return await response.json();
    } catch {
        return null;
    }
}

function extractSimulateErrorMessage(payload: unknown, fallback: string): string {
    if (!isRecord(payload)) {
        return fallback;
    }

    const errors = payload.errors;
    if (isRecord(errors)) {
        for (const value of Object.values(errors)) {
            if (typeof value === 'string' && value.trim().length > 0) {
                return value;
            }
            if (Array.isArray(value)) {
                const first = value.find((item): item is string => typeof item === 'string' && item.trim().length > 0);
                if (first) {
                    return first;
                }
            }
        }
    }

    if (typeof payload.message === 'string' && payload.message.trim().length > 0) {
        return payload.message;
    }

    return fallback;
}

function getStatusBadgeVariant(status: ConversationStatus): 'default' | 'secondary' | 'outline' {
    switch (status) {
        case 'open':
            return 'default';
        case 'resolved':
            return 'secondary';
        case 'abandoned':
            return 'outline';
    }
}

function getConnectionDotClass(status: ConnectionStatus): string {
    switch (status) {
        case 'connected':
            return 'bg-primary';
        case 'connecting':
        case 'reconnecting':
            return 'bg-accent';
        default:
            return 'bg-muted-foreground';
    }
}

function getAvailabilityDotClass(availability: string): string {
    switch (availability.toLowerCase()) {
        case 'online':
            return 'bg-primary';
        case 'away':
        case 'busy':
            return 'bg-accent';
        default:
            return 'bg-muted-foreground';
    }
}

function AgentKindBadge({ kind, className }: { kind: AgentKind; className?: string }) {
    const isAi = kind === 'ai';

    return (
        <Badge
            variant={isAi ? 'secondary' : 'outline'}
            data-agent-kind={kind}
            className={cn('gap-1 px-1.5 py-0 text-[10px] font-medium uppercase', className)}
        >
            {isAi ? <Bot className="size-2.5" aria-hidden="true" /> : <User className="size-2.5" aria-hidden="true" />}
            <span>{isAi ? 'AI' : 'Human'}</span>
        </Badge>
    );
}

function DeliveryStatusIndicator({
    status,
    attempts,
    lastError,
}: {
    status: MessageDeliveryStatus;
    attempts: number;
    lastError: string | null;
}) {
    const label = DELIVERY_STATUS_LABELS[status] ?? status;

    return (
        <span
            data-delivery-status={status}
            title={lastError ? `${label}: ${lastError}` : `${label} (${attempts} attempt${attempts === 1 ? '' : 's'})`}
            className={cn(
                'inline-flex items-center gap-1 text-[11px] font-medium',
                status === 'failed' ? 'text-destructive' : 'text-muted-foreground',
            )}
        >
            {status === 'pending' ? <Clock className="size-3" aria-hidden="true" /> : null}
            {status === 'processing' ? <Loader2 className="size-3 animate-spin" aria-hidden="true" /> : null}
            {status === 'sent' ? <CheckCheck className="size-3 text-primary" aria-hidden="true" /> : null}
            {status === 'failed' ? <AlertCircle className="size-3 text-destructive" aria-hidden="true" /> : null}
            <span>{label}</span>
        </span>
    );
}

function InboxHistoryBadges({ inbox }: { inbox: ConversationInbox }) {
    if (inbox.deleted_at !== null) {
        return (
            <Badge variant="outline" className="gap-1 border-border bg-muted/60 text-[10px] text-muted-foreground">
                <Archive className="size-2.5" aria-hidden="true" />
                <span>Archived inbox</span>
            </Badge>
        );
    }

    if (!inbox.is_active) {
        return (
            <Badge variant="outline" className="text-[10px] text-muted-foreground">
                Inactive inbox
            </Badge>
        );
    }

    return null;
}

function MessageAttachments({ attachments }: { attachments?: Attachment[] }) {
    if (!attachments || attachments.length === 0) {
        return null;
    }

    return (
        <div className="flex flex-col gap-2 pt-1" aria-label="Message attachments">
            {attachments.map((attachment) => {
                const sizeLabel = formatAttachmentBytes(attachment.size_bytes);
                const displayName = attachment.original_filename || 'attachment';

                if (attachment.status === 'pending') {
                    return (
                        <div
                            key={attachment.uuid}
                            data-attachment-uuid={attachment.uuid}
                            data-attachment-status="pending"
                            className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-background/80 px-3 py-2 text-xs"
                        >
                            <div className="flex min-w-0 items-center gap-2">
                                <Loader2
                                    className="size-3.5 shrink-0 animate-spin text-muted-foreground"
                                    aria-hidden="true"
                                />
                                <span className="truncate font-medium text-foreground">{displayName}</span>
                                <span className="shrink-0 text-muted-foreground">{sizeLabel}</span>
                            </div>
                            <Badge variant="outline" className="text-[10px]">
                                Pending
                            </Badge>
                        </div>
                    );
                }

                if (attachment.status === 'failed') {
                    return (
                        <div
                            key={attachment.uuid}
                            data-attachment-uuid={attachment.uuid}
                            data-attachment-status="failed"
                            className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs"
                        >
                            <div className="flex min-w-0 items-center gap-2">
                                <AlertCircle className="size-3.5 shrink-0 text-destructive" aria-hidden="true" />
                                <span className="truncate font-medium text-foreground">{displayName}</span>
                                {attachment.size_bytes > 0 ? (
                                    <span className="shrink-0 text-muted-foreground">{sizeLabel}</span>
                                ) : null}
                            </div>
                            <Badge variant="outline" className="border-destructive/40 text-[10px] text-destructive">
                                Failed
                            </Badge>
                        </div>
                    );
                }

                const attachmentUrl = buildAttachmentUrl(attachment.uuid);
                const mime = attachment.mime_type.toLowerCase();
                const isImage = mime.startsWith('image/');
                const isAudio = mime.startsWith('audio/') || mime === 'application/ogg';
                const isVideo = mime.startsWith('video/');

                return (
                    <div
                        key={attachment.uuid}
                        data-attachment-uuid={attachment.uuid}
                        data-attachment-status="ready"
                        className="flex flex-col gap-2 rounded-lg border border-border bg-background/80 p-2.5 text-xs"
                    >
                        {isImage ? (
                            <a
                                href={attachmentUrl}
                                target="_blank"
                                rel="noopener noreferrer"
                                className="block overflow-hidden rounded-md border border-border bg-muted/30"
                            >
                                <img
                                    src={attachmentUrl}
                                    alt={displayName}
                                    loading="lazy"
                                    className="max-h-64 w-auto max-w-full object-contain"
                                />
                            </a>
                        ) : null}

                        {isAudio ? (
                            <audio controls preload="metadata" src={attachmentUrl} className="w-full max-w-xs" />
                        ) : null}

                        {isVideo ? (
                            <video
                                controls
                                preload="metadata"
                                src={attachmentUrl}
                                className="max-h-64 w-full rounded-md border border-border bg-muted/30"
                            />
                        ) : null}

                        <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex min-w-0 items-center gap-2">
                                {isImage || isAudio || isVideo ? (
                                    <Paperclip className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                                ) : (
                                    <FileText className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                                )}
                                <span className="truncate font-medium text-foreground">{displayName}</span>
                                <span className="shrink-0 text-muted-foreground">{sizeLabel}</span>
                                <Badge variant="outline" className="text-[10px]">
                                    Ready
                                </Badge>
                            </div>

                            <a
                                href={attachmentUrl}
                                download={displayName}
                                target="_blank"
                                rel="noopener noreferrer"
                                className="inline-flex shrink-0 items-center gap-1 font-medium text-primary hover:underline"
                            >
                                <Download className="size-3" aria-hidden="true" />
                                <span>Download</span>
                            </a>
                        </div>
                    </div>
                );
            })}
        </div>
    );
}

export default function ConversationsIndex({
    active_tenant: activeTenant,
    membership,
    conversations,
    selected_conversation: selectedConversationProp,
    filters,
    status: flashStatus,
    inboxes: inboxesProp,
    agents: agentsProp,
    contacts: contactsProp,
    can_simulate_inbound: canSimulateInboundProp,
}: ConversationsIndexPageProps) {
    const activeTenantUuid = activeTenant?.uuid ?? null;
    const selectedConversationUuid = selectedConversationProp?.uuid ?? null;
    const canSimulateInbound = canSimulateInboundProp === true;

    const [liveConversations, setLiveConversations] = useState<Conversation[]>(conversations.data);
    const [liveSelectedConversation, setLiveSelectedConversation] = useState<ConversationDetail | null>(
        selectedConversationProp,
    );
    const [liveAvailability, setLiveAvailability] = useState<string>(membership?.availability ?? 'offline');
    const [connectionStatus, setConnectionStatus] = useState<ConnectionStatus>(() => getRealtimeConnectionStatus());
    const [typingAgents, setTypingAgents] = useState<Record<string, TypingIndicatorEntry>>({});
    const [nowMs, setNowMs] = useState<number>(() => Date.now());

    // Filters state (preserved across thread switches).
    const [filterCategory, setFilterCategory] = useState(filters.category ?? '');
    const [filterStatus, setFilterStatus] = useState<ConversationStatus | ''>(filters.status ?? '');
    const [filterAgentUuid, setFilterAgentUuid] = useState(filters.assigned_agent_uuid ?? '');
    const [isCustomAgentFilter, setIsCustomAgentFilter] = useState(false);

    // Manual conversation creation state.
    const [isCreateOpen, setIsCreateOpen] = useState(false);
    const [isManualInboxInput, setIsManualInboxInput] = useState(false);
    const [isManualContactInput, setIsManualContactInput] = useState(false);
    const [isCustomCreateAgentInput, setIsCustomCreateAgentInput] = useState(false);
    const createForm = useForm<CreateConversationFormData>(INITIAL_CREATE_FORM);

    // Status transition state.
    const [updatingStatusTarget, setUpdatingStatusTarget] = useState<ConversationStatus | null>(null);
    const [statusActionError, setStatusActionError] = useState<string | null>(null);

    // Local/testing simulate-inbound panel state.
    const [isSimulateOpen, setIsSimulateOpen] = useState(false);
    const [simulateBody, setSimulateBody] = useState('');
    const [simulateExternalId, setSimulateExternalId] = useState('');
    const [isSimulating, setIsSimulating] = useState(false);
    const [simulateError, setSimulateError] = useState<string | null>(null);
    const [simulateNotice, setSimulateNotice] = useState<string | null>(null);

    // Sync server props when Inertia visits or reloads update them.
    useEffect(() => {
        setLiveConversations(conversations.data);
    }, [conversations]);

    useEffect(() => {
        setLiveSelectedConversation(selectedConversationProp);
        setTypingAgents({});
        setStatusActionError(null);
        setSimulateError(null);
        setSimulateNotice(null);
        setNowMs(Date.now());
    }, [selectedConversationProp]);

    // Schedule an automatic state refresh if an active WhatsApp 24h window expires while open.
    useEffect(() => {
        if (!liveSelectedConversation || liveSelectedConversation.inbox.channel !== 'whatsapp') {
            return;
        }

        const expiresAt = liveSelectedConversation.messaging_window_expires_at;
        if (!expiresAt) {
            return;
        }

        const expiresMs = Date.parse(expiresAt);
        const currentNow = Date.now();
        if (Number.isNaN(expiresMs) || expiresMs <= currentNow) {
            return;
        }

        const delayMs = Math.min(expiresMs - currentNow + 50, 2_147_483_647);
        const timer = window.setTimeout(() => {
            setNowMs(Date.now());
        }, delayMs);

        return () => window.clearTimeout(timer);
    }, [liveSelectedConversation]);

    useEffect(() => {
        setLiveAvailability(membership?.availability ?? 'offline');
    }, [membership?.availability]);

    useEffect(() => {
        setFilterCategory(filters.category ?? '');
        setFilterStatus(filters.status ?? '');
        setFilterAgentUuid(filters.assigned_agent_uuid ?? '');
    }, [filters.category, filters.status, filters.assigned_agent_uuid]);

    // Build derived catalogs from optional server props plus loaded conversations.
    const knownAgents = useMemo(() => {
        const byUuid = new Map<string, Agent>();
        for (const agent of agentsProp ?? []) {
            byUuid.set(agent.uuid, agent);
        }
        for (const conv of liveConversations) {
            if (conv.assigned_agent) {
                byUuid.set(conv.assigned_agent.uuid, conv.assigned_agent);
            }
        }
        if (liveSelectedConversation) {
            if (liveSelectedConversation.assigned_agent) {
                byUuid.set(liveSelectedConversation.assigned_agent.uuid, liveSelectedConversation.assigned_agent);
            }
            for (const msg of liveSelectedConversation.messages) {
                if (msg.sender_agent) {
                    byUuid.set(msg.sender_agent.uuid, msg.sender_agent);
                }
            }
        }
        return Array.from(byUuid.values()).sort((a, b) => a.display_name.localeCompare(b.display_name));
    }, [agentsProp, liveConversations, liveSelectedConversation]);

    const knownAgentsMap = useMemo(() => {
        const map = new Map<string, Agent>();
        for (const agent of knownAgents) {
            map.set(agent.uuid, agent);
        }
        return map;
    }, [knownAgents]);

    const activeAgentsForAssignment = useMemo(() => knownAgents.filter((agent) => agent.is_active), [knownAgents]);

    const availableInboxesForCreation = useMemo(() => {
        const byUuid = new Map<string, SelectableInbox>();
        for (const inbox of inboxesProp ?? []) {
            if (isInboxSelectableForCreation(inbox)) {
                byUuid.set(inbox.uuid, inbox);
            }
        }
        for (const conv of liveConversations) {
            if (isInboxSelectableForCreation(conv.inbox)) {
                byUuid.set(conv.inbox.uuid, conv.inbox);
            }
        }
        if (liveSelectedConversation && isInboxSelectableForCreation(liveSelectedConversation.inbox)) {
            byUuid.set(liveSelectedConversation.inbox.uuid, liveSelectedConversation.inbox);
        }
        return Array.from(byUuid.values()).sort((a, b) => a.name.localeCompare(b.name));
    }, [inboxesProp, liveConversations, liveSelectedConversation]);

    const knownContacts = useMemo(() => {
        const byUuid = new Map<string, Contact>();
        for (const contact of contactsProp ?? []) {
            byUuid.set(contact.uuid, contact);
        }
        for (const conv of liveConversations) {
            byUuid.set(conv.contact.uuid, conv.contact);
        }
        if (liveSelectedConversation) {
            byUuid.set(liveSelectedConversation.contact.uuid, liveSelectedConversation.contact);
        }
        return Array.from(byUuid.values()).sort((a, b) => a.name.localeCompare(b.name));
    }, [contactsProp, liveConversations, liveSelectedConversation]);

    const discoveredCategories = useMemo(() => {
        const categories = new Set<string>();
        for (const inbox of inboxesProp ?? []) {
            if (inbox.category.trim().length > 0) {
                categories.add(inbox.category.trim());
            }
        }
        for (const conv of liveConversations) {
            if (conv.inbox.category.trim().length > 0) {
                categories.add(conv.inbox.category.trim());
            }
        }
        if (liveSelectedConversation && liveSelectedConversation.inbox.category.trim().length > 0) {
            categories.add(liveSelectedConversation.inbox.category.trim());
        }
        if (filters.category.trim().length > 0) {
            categories.add(filters.category.trim());
        }
        return Array.from(categories).sort((a, b) => a.localeCompare(b));
    }, [inboxesProp, liveConversations, liveSelectedConversation, filters.category]);

    // Refs allow the tenant subscription to stay mounted across thread switches without stale closures.
    const knownAgentsRef = useRef(knownAgentsMap);
    const liveConversationsRef = useRef(liveConversations);
    const selectedUuidRef = useRef(selectedConversationUuid);
    const filtersRef = useRef(filters);

    useEffect(() => {
        knownAgentsRef.current = knownAgentsMap;
        liveConversationsRef.current = liveConversations;
        selectedUuidRef.current = selectedConversationUuid;
        filtersRef.current = filters;
    }, [knownAgentsMap, liveConversations, selectedConversationUuid, filters]);

    // Realtime connection status & socket presence lifecycle (mounted per active tenant).
    useEffect(() => {
        if (!activeTenantUuid) {
            return;
        }

        const unsubscribeStatus = onRealtimeConnectionChange((nextStatus) => {
            setConnectionStatus(nextStatus);
        });
        setConnectionStatus(getRealtimeConnectionStatus());

        const stopPresence = startPresenceHeartbeat({
            onHeartbeat: (result) => {
                if (result.availability) {
                    setLiveAvailability(result.availability);
                }
            },
        });

        return () => {
            stopPresence();
            unsubscribeStatus();
        };
    }, [activeTenantUuid]);

    // Tenant-wide Reverb subscription: stays mounted while switching threads!
    useEffect(() => {
        if (!activeTenantUuid) {
            return;
        }

        return subscribeTenantInboxes(activeTenantUuid, {
            onInboxUpdated: (event: InboxUpdatedEvent) => {
                setLiveConversations((current) =>
                    current.map((conv) => {
                        if (conv.inbox.uuid !== event.inbox_uuid) {
                            return conv;
                        }
                        return {
                            ...conv,
                            inbox: {
                                ...conv.inbox,
                                name: event.name ?? conv.inbox.name,
                                category: event.category ?? conv.inbox.category,
                                is_active: event.is_active ?? conv.inbox.is_active,
                                deleted_at:
                                    event.action === 'deleted'
                                        ? (conv.inbox.deleted_at ?? event.updated_at)
                                        : conv.inbox.deleted_at,
                            },
                        };
                    }),
                );

                setLiveSelectedConversation((current) => {
                    if (!current || current.inbox.uuid !== event.inbox_uuid) {
                        return current;
                    }
                    return {
                        ...current,
                        inbox: {
                            ...current.inbox,
                            name: event.name ?? current.inbox.name,
                            category: event.category ?? current.inbox.category,
                            is_active: event.is_active ?? current.inbox.is_active,
                            deleted_at:
                                event.action === 'deleted'
                                    ? (current.inbox.deleted_at ?? event.updated_at)
                                    : current.inbox.deleted_at,
                        },
                    };
                });
            },
            onConversationCreated: (event: ConversationCreatedEvent) => {
                const alreadyExists = liveConversationsRef.current.some(
                    (conv) => conv.uuid === event.conversation_uuid,
                );
                if (!alreadyExists) {
                    router.reload({ only: ['conversations'] });
                }
            },
            onConversationUpdated: (event: ConversationUpdatedEvent) => {
                const matchesExisting = liveConversationsRef.current.some(
                    (conv) => conv.uuid === event.conversation_uuid,
                );
                if (!matchesExisting) {
                    if (filtersRef.current.status === event.status || !filtersRef.current.status) {
                        router.reload({ only: ['conversations'] });
                    }
                    return;
                }

                setLiveConversations((current) =>
                    current.map((conv) => {
                        if (conv.uuid !== event.conversation_uuid) {
                            return conv;
                        }
                        return {
                            ...conv,
                            status: event.status,
                            interaction_type: event.interaction_type ?? conv.interaction_type,
                            messaging_window_expires_at:
                                event.messaging_window_expires_at !== undefined
                                    ? event.messaging_window_expires_at
                                    : conv.messaging_window_expires_at,
                            subject: event.subject !== undefined ? event.subject : conv.subject,
                            updated_at: event.updated_at,
                        };
                    }),
                );
            },
            onConversationAssigned: (event: ConversationAssignedEvent) => {
                const nextAgent = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                setLiveConversations((current) =>
                    current.map((conv) => {
                        if (conv.uuid !== event.conversation_uuid) {
                            return conv;
                        }
                        return {
                            ...conv,
                            assigned_agent: nextAgent,
                        };
                    }),
                );
            },
            onMessageReceived: (event: MessageReceivedEvent) => {
                const inList = liveConversationsRef.current.some((conv) => conv.uuid === event.conversation_uuid);
                if (!inList) {
                    router.reload({ only: ['conversations'] });
                    return;
                }

                setLiveConversations((current) =>
                    sortConversationsByRecency(
                        current.map((conv) =>
                            conv.uuid === event.conversation_uuid
                                ? {
                                      ...conv,
                                      last_message_at: event.created_at,
                                      updated_at: event.created_at,
                                      interaction_type: event.interaction_type ?? conv.interaction_type,
                                      messaging_window_expires_at:
                                          event.messaging_window_expires_at !== undefined
                                              ? event.messaging_window_expires_at
                                              : conv.messaging_window_expires_at,
                                  }
                                : conv,
                        ),
                    ),
                );
            },
            onMessageSent: (event: MessageSentEvent) => {
                if (event.direction !== 'outbound') {
                    return;
                }

                setLiveConversations((current) =>
                    sortConversationsByRecency(
                        current.map((conv) =>
                            conv.uuid === event.conversation_uuid
                                ? {
                                      ...conv,
                                      last_message_at: event.created_at,
                                      updated_at: event.created_at,
                                      interaction_type: event.interaction_type ?? conv.interaction_type,
                                      messaging_window_expires_at:
                                          event.messaging_window_expires_at !== undefined
                                              ? event.messaging_window_expires_at
                                              : conv.messaging_window_expires_at,
                                  }
                                : conv,
                        ),
                    ),
                );
            },
            onAvailabilityUpdated: (event: AvailabilityUpdatedEvent) => {
                if (event.availability) {
                    setLiveAvailability(event.availability);
                }
            },
        });
    }, [activeTenantUuid]);

    // Selected conversation Reverb subscription: scoped to the active thread only.
    useEffect(() => {
        if (!activeTenantUuid || !selectedConversationUuid) {
            return;
        }

        return subscribeConversation(activeTenantUuid, selectedConversationUuid, {
            onConversationUpdated: (event: ConversationUpdatedEvent) => {
                setLiveSelectedConversation((current) => {
                    if (!current || current.uuid !== event.conversation_uuid) {
                        return current;
                    }
                    return {
                        ...current,
                        status: event.status,
                        interaction_type: event.interaction_type ?? current.interaction_type,
                        messaging_window_expires_at:
                            event.messaging_window_expires_at !== undefined
                                ? event.messaging_window_expires_at
                                : current.messaging_window_expires_at,
                        subject: event.subject !== undefined ? event.subject : current.subject,
                        updated_at: event.updated_at,
                    };
                });
            },
            onConversationAssigned: (event: ConversationAssignedEvent) => {
                const nextAgent = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                setLiveSelectedConversation((current) => {
                    if (!current || current.uuid !== event.conversation_uuid) {
                        return current;
                    }
                    return {
                        ...current,
                        assigned_agent: nextAgent,
                    };
                });
            },
            onMessageReceived: (event: MessageReceivedEvent) => {
                const incomingMessage: Message = {
                    uuid: event.message_uuid,
                    direction: event.direction,
                    sender_type: event.sender_type,
                    sender_agent: null,
                    body: event.body,
                    delivery_status: 'sent',
                    external_message_id: event.external_message_id ?? null,
                    channel_metadata: {},
                    attempts: 0,
                    last_error: null,
                    attachments: event.attachments,
                    created_at: event.created_at,
                    updated_at: event.created_at,
                };

                setLiveSelectedConversation((current) => {
                    if (!current || current.uuid !== event.conversation_uuid) {
                        return current;
                    }
                    return {
                        ...current,
                        last_message_at: event.created_at,
                        interaction_type: event.interaction_type ?? current.interaction_type,
                        messaging_window_expires_at:
                            event.messaging_window_expires_at !== undefined
                                ? event.messaging_window_expires_at
                                : current.messaging_window_expires_at,
                        messages: upsertThreadMessage(current.messages, incomingMessage),
                    };
                });
            },
            onMessageSent: (event: MessageSentEvent) => {
                const senderAgent = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                const incomingMessage: Message = {
                    uuid: event.message_uuid,
                    direction: event.direction,
                    sender_type: event.sender_type,
                    sender_agent: senderAgent,
                    body: event.body,
                    delivery_status: event.delivery_status,
                    external_message_id: event.external_message_id ?? null,
                    channel_metadata: {},
                    attempts: 0,
                    last_error: null,
                    attachments: event.attachments,
                    created_at: event.created_at,
                    updated_at: event.created_at,
                };

                setLiveSelectedConversation((current) => {
                    if (!current || current.uuid !== event.conversation_uuid) {
                        return current;
                    }
                    return {
                        ...current,
                        last_message_at: event.direction === 'outbound' ? event.created_at : current.last_message_at,
                        interaction_type: event.interaction_type ?? current.interaction_type,
                        messaging_window_expires_at:
                            event.messaging_window_expires_at !== undefined
                                ? event.messaging_window_expires_at
                                : current.messaging_window_expires_at,
                        messages: upsertThreadMessage(current.messages, incomingMessage),
                    };
                });
            },
            onInternalNoteCreated: (event: InternalNoteEvent) => {
                const senderAgent = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                const noteMessage: Message = {
                    uuid: event.message_uuid,
                    direction: 'internal_note',
                    sender_type: event.sender_type,
                    sender_agent: senderAgent,
                    body: event.body,
                    delivery_status: 'sent',
                    external_message_id: null,
                    channel_metadata: {},
                    attempts: 0,
                    last_error: null,
                    attachments: event.attachments,
                    created_at: event.created_at,
                    updated_at: event.created_at,
                };

                setLiveSelectedConversation((current) => {
                    if (!current || current.uuid !== event.conversation_uuid) {
                        return current;
                    }
                    return {
                        ...current,
                        messages: upsertThreadMessage(current.messages, noteMessage),
                    };
                });
            },
            onAttachmentUpdated: (event: AttachmentUpdatedEvent) => {
                setLiveSelectedConversation((current) => {
                    if (!current || current.uuid !== event.conversation_uuid) {
                        return current;
                    }

                    let matched = false;
                    const updatedMessages = current.messages.map((msg) => {
                        if (msg.uuid !== event.message_uuid) {
                            return msg;
                        }
                        matched = true;
                        return {
                            ...msg,
                            attachments: upsertAttachmentOnMessage(msg.attachments, event),
                        };
                    });

                    return matched ? { ...current, messages: updatedMessages } : current;
                });
            },
            onTyping: (event: ConversationTypingEvent) => {
                if (event.conversation_uuid !== selectedUuidRef.current) {
                    return;
                }

                setTypingAgents((current) => {
                    if (!event.is_typing) {
                        if (!(event.agent_uuid in current)) {
                            return current;
                        }
                        const next = { ...current };
                        delete next[event.agent_uuid];
                        return next;
                    }

                    const resolved = resolveAgentSummary(knownAgentsRef.current, event.agent_uuid, event.agent_kind);
                    return {
                        ...current,
                        [event.agent_uuid]: {
                            agentUuid: event.agent_uuid,
                            agentKind: event.agent_kind,
                            displayName: resolved?.display_name ?? (event.agent_kind === 'ai' ? 'AI Agent' : 'Agent'),
                            expiresAt: Date.now() + TYPING_EXPIRY_MS,
                        },
                    };
                });
            },
        });
    }, [activeTenantUuid, selectedConversationUuid]);

    // Expire stale typing indicators automatically.
    useEffect(() => {
        const entries = Object.values(typingAgents);
        if (entries.length === 0) {
            return;
        }

        const timer = window.setInterval(() => {
            const now = Date.now();
            setTypingAgents((current) => {
                let changed = false;
                const next: Record<string, TypingIndicatorEntry> = {};
                for (const [uuid, entry] of Object.entries(current)) {
                    if (entry.expiresAt > now) {
                        next[uuid] = entry;
                    } else {
                        changed = true;
                    }
                }
                return changed ? next : current;
            });
        }, 1_000);

        return () => window.clearInterval(timer);
    }, [typingAgents]);

    const handleComposerMessageCreated = useCallback((createdMessage: Message) => {
        setLiveSelectedConversation((current) => {
            if (!current) {
                return current;
            }
            return {
                ...current,
                last_message_at:
                    createdMessage.direction === 'outbound' ? createdMessage.created_at : current.last_message_at,
                messages: upsertThreadMessage(current.messages, createdMessage),
            };
        });

        if (createdMessage.direction === 'outbound' && selectedUuidRef.current) {
            const targetUuid = selectedUuidRef.current;
            setLiveConversations((current) =>
                sortConversationsByRecency(
                    current.map((conv) =>
                        conv.uuid === targetUuid
                            ? {
                                  ...conv,
                                  last_message_at: createdMessage.created_at,
                                  updated_at: createdMessage.created_at,
                              }
                            : conv,
                    ),
                ),
            );
        }
    }, []);

    function applyFilters(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();

        const targetPath = selectedConversationUuid
            ? `/conversations/${encodeURIComponent(selectedConversationUuid)}`
            : '/conversations';

        router.get(
            targetPath,
            buildFilterQueryParams({
                category: filterCategory,
                status: filterStatus,
                assigned_agent_uuid: filterAgentUuid,
            }),
            {
                preserveState: true,
                preserveScroll: true,
                replace: true,
            },
        );
    }

    function clearFilters() {
        setFilterCategory('');
        setFilterStatus('');
        setFilterAgentUuid('');
        setIsCustomAgentFilter(false);

        const targetPath = selectedConversationUuid
            ? `/conversations/${encodeURIComponent(selectedConversationUuid)}`
            : '/conversations';

        router.get(
            targetPath,
            {},
            {
                preserveState: true,
                preserveScroll: true,
                replace: true,
            },
        );
    }

    function openCreatePanel() {
        createForm.clearErrors();
        const firstActiveInbox = availableInboxesForCreation[0]?.uuid ?? '';
        setIsManualInboxInput(availableInboxesForCreation.length === 0);
        setIsManualContactInput(false);
        setIsCustomCreateAgentInput(false);
        createForm.setData({
            ...INITIAL_CREATE_FORM,
            inbox_uuid: firstActiveInbox,
        });
        setIsCreateOpen(true);
    }

    function handleCreateSubmit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        createForm.clearErrors();

        const payload: Record<string, unknown> = {
            inbox_uuid: createForm.data.inbox_uuid.trim(),
        };

        if (createForm.data.contact_mode === 'existing') {
            payload.contact_uuid = trimToUndefined(createForm.data.contact_uuid);
        } else {
            const contactPayload: Record<string, string> = {
                name: createForm.data.contact_name.trim(),
            };
            const email = trimToUndefined(createForm.data.contact_email);
            const phone = trimToUndefined(createForm.data.contact_phone);
            if (email) {
                contactPayload.email = email;
            }
            if (phone) {
                contactPayload.phone = phone;
            }
            payload.contact = contactPayload;
        }

        const assignedAgentUuid = trimToUndefined(createForm.data.assigned_agent_uuid);
        if (assignedAgentUuid) {
            payload.assigned_agent_uuid = assignedAgentUuid;
        }

        const subject = trimToUndefined(createForm.data.subject);
        if (subject) {
            payload.subject = subject;
        }

        createForm.transform(() => payload as unknown as CreateConversationFormData);
        createForm.post('/conversations', {
            preserveState: true,
            preserveScroll: true,
            onSuccess: () => {
                setIsCreateOpen(false);
                createForm.setData(INITIAL_CREATE_FORM);
            },
        });
    }

    function handleStatusTransition(nextStatus: ConversationStatus) {
        if (!liveSelectedConversation || updatingStatusTarget !== null) {
            return;
        }

        if (liveSelectedConversation.status === nextStatus) {
            return;
        }

        const targetUuid = liveSelectedConversation.uuid;
        setStatusActionError(null);

        router.post(
            `/conversations/${encodeURIComponent(targetUuid)}/status`,
            { status: nextStatus },
            {
                preserveState: true,
                preserveScroll: true,
                onStart: () => setUpdatingStatusTarget(nextStatus),
                onError: (errors) => {
                    setStatusActionError(
                        readErrorFromRecord(errors, 'status') ?? 'Unable to update conversation status.',
                    );
                },
                onFinish: () => setUpdatingStatusTarget(null),
            },
        );
    }

    async function handleSimulateInboundSubmit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        if (!canSimulateInbound || !liveSelectedConversation || isSimulating) {
            return;
        }

        const trimmedBody = simulateBody.trim();
        if (trimmedBody.length === 0) {
            setSimulateError('Please enter a simulated inbound message body.');
            return;
        }

        if (!isBrowser() || typeof fetch !== 'function') {
            return;
        }

        const targetUuid = liveSelectedConversation.uuid;
        setIsSimulating(true);
        setSimulateError(null);
        setSimulateNotice(null);

        try {
            const headers = readCsrfHeaders({
                'Content-Type': 'application/json',
            });
            const socketId = getRealtimeSocketId();
            if (typeof socketId === 'string' && socketId.trim().length > 0) {
                headers['X-Socket-ID'] = socketId.trim();
            }

            const payload: Record<string, string> = {
                body: trimmedBody,
            };
            const externalId = simulateExternalId.trim();
            if (externalId.length > 0) {
                payload.external_message_id = externalId;
            }

            const response = await fetch(`/conversations/${encodeURIComponent(targetUuid)}/simulate-inbound`, {
                method: 'POST',
                credentials: 'same-origin',
                headers,
                body: JSON.stringify(payload),
            });

            if (response.redirected || response.status === 401 || response.status === 419) {
                setSimulateError('Session or CSRF token expired. Refresh the page and retry.');
                return;
            }

            if (response.status === 404) {
                setSimulateError('Inbound simulation is disabled in this environment.');
                return;
            }

            const jsonPayload = await parseJsonSafe(response);
            if (!response.ok) {
                setSimulateError(
                    extractSimulateErrorMessage(jsonPayload, `Failed to queue simulated message (${response.status}).`),
                );
                return;
            }

            setSimulateBody('');
            setSimulateExternalId('');
            setSimulateNotice('Simulated inbound message queued. It will appear via realtime when processed.');
        } catch {
            setSimulateError('Network error while queueing simulated inbound message.');
        } finally {
            setIsSimulating(false);
        }
    }

    const hasActiveFilters = Boolean(
        filters.category.trim() || filters.status || (filters.assigned_agent_uuid ?? '').trim(),
    );
    const hasSelectedConversation = liveSelectedConversation !== null;
    const activeTypers = Object.values(typingAgents);

    const createErrors = createForm.errors as Record<string, string | undefined>;
    const inboxUuidError = readErrorFromRecord(createErrors, 'inbox_uuid');
    const contactUuidError = readErrorFromRecord(createErrors, 'contact_uuid');
    const contactNameError = readErrorFromRecord(createErrors, 'contact.name');
    const contactEmailError = readErrorFromRecord(createErrors, 'contact.email');
    const contactPhoneError = readErrorFromRecord(createErrors, 'contact.phone');
    const createAgentError = readErrorFromRecord(createErrors, 'assigned_agent_uuid');
    const subjectError = readErrorFromRecord(createErrors, 'subject');

    const agentSelectValue = isCustomAgentFilter
        ? CUSTOM_AGENT_FILTER_SENTINEL
        : filterAgentUuid && !knownAgents.some((agent) => agent.uuid === filterAgentUuid)
          ? CUSTOM_AGENT_FILTER_SENTINEL
          : filterAgentUuid;

    const pageTitle = liveSelectedConversation
        ? `${liveSelectedConversation.contact.name} · Conversations`
        : activeTenant
          ? `Conversations · ${activeTenant.name}`
          : 'Conversations';

    const tenantName = activeTenant?.name ?? 'Active workspace';
    const SelectedChannelIcon = liveSelectedConversation
        ? (CHANNEL_ICONS[liveSelectedConversation.inbox.channel] ?? InboxIcon)
        : InboxIcon;
    const isWhatsappExpired = isWhatsAppWindowExpired(liveSelectedConversation, nowMs);
    const whatsappWindowExpiredAtLabel = formatUtcTimestamp(liveSelectedConversation?.messaging_window_expires_at);
    const whatsappExpiredReason = whatsappWindowExpiredAtLabel
        ? `WhatsApp 24-hour messaging window expired (${whatsappWindowExpiredAtLabel}). Outbound replies are blocked; internal notes remain available.`
        : 'WhatsApp 24-hour messaging window has expired. Outbound replies are blocked; internal notes remain available.';

    return (
        <AppLayout title={pageTitle}>
            <div className="flex flex-col gap-5">
                <section className="flex flex-col justify-between gap-4 sm:flex-row sm:items-end">
                    <div className="flex flex-col gap-1">
                        <p className="text-xs font-medium tracking-wide text-muted-foreground uppercase">Inbox</p>
                        <h1 className="text-2xl font-semibold tracking-tight text-foreground">Conversations</h1>
                        <p className="text-sm text-muted-foreground">
                            Monitor and reply to customer threads in{' '}
                            <span className="font-medium text-foreground">{tenantName}</span>.
                        </p>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                        <Badge variant="outline" className="gap-1.5" data-connection-status={connectionStatus}>
                            <span
                                className={cn('size-2 rounded-full', getConnectionDotClass(connectionStatus))}
                                aria-hidden="true"
                            />
                            <Radio className="size-3 text-muted-foreground" aria-hidden="true" />
                            <span className="capitalize">{connectionStatus}</span>
                        </Badge>

                        <Badge
                            variant="outline"
                            className="gap-1.5 capitalize"
                            data-presence-availability={liveAvailability}
                        >
                            <span
                                className={cn('size-2 rounded-full', getAvailabilityDotClass(liveAvailability))}
                                aria-hidden="true"
                            />
                            <span>{liveAvailability}</span>
                        </Badge>

                        <Button
                            type="button"
                            size="sm"
                            variant={isCreateOpen ? 'outline' : 'default'}
                            onClick={() => {
                                if (isCreateOpen) {
                                    setIsCreateOpen(false);
                                } else {
                                    openCreatePanel();
                                }
                            }}
                            className="gap-1.5"
                        >
                            {isCreateOpen ? (
                                <>
                                    <X className="size-3.5" aria-hidden="true" />
                                    <span>Close form</span>
                                </>
                            ) : (
                                <>
                                    <Plus className="size-3.5" aria-hidden="true" />
                                    <span>New conversation</span>
                                </>
                            )}
                        </Button>
                    </div>
                </section>

                {typeof flashStatus === 'string' && flashStatus.length > 0 ? (
                    <div
                        role="status"
                        className="rounded-lg border border-border bg-muted px-4 py-3 text-sm text-foreground"
                    >
                        {flashStatus}
                    </div>
                ) : null}

                {isCreateOpen ? (
                    <Card aria-label="Create manual test conversation">
                        <CardHeader className="border-b border-border">
                            <div className="flex items-start justify-between gap-4">
                                <div className="flex flex-col gap-1">
                                    <CardTitle className="text-base">New manual test conversation</CardTitle>
                                    <CardDescription>
                                        Create an open conversation on an active inbox and resolve or create the contact
                                        by email or phone.
                                    </CardDescription>
                                </div>
                                <Button
                                    type="button"
                                    variant="ghost"
                                    size="icon-sm"
                                    aria-label="Close new conversation form"
                                    onClick={() => setIsCreateOpen(false)}
                                >
                                    <X className="size-4" aria-hidden="true" />
                                </Button>
                            </div>
                        </CardHeader>

                        <CardContent>
                            <form onSubmit={handleCreateSubmit} className="flex flex-col gap-4" noValidate>
                                <div className="grid gap-4 md:grid-cols-2">
                                    <div className="flex flex-col gap-1.5">
                                        <div className="flex items-center justify-between gap-2">
                                            <Label htmlFor="create-inbox-uuid">Active inbox</Label>
                                            {availableInboxesForCreation.length > 0 ? (
                                                <button
                                                    type="button"
                                                    onClick={() => setIsManualInboxInput((prev) => !prev)}
                                                    className="text-xs font-medium text-primary hover:underline"
                                                >
                                                    {isManualInboxInput ? 'Select from list' : 'Enter UUID manually'}
                                                </button>
                                            ) : null}
                                        </div>

                                        {!isManualInboxInput && availableInboxesForCreation.length > 0 ? (
                                            <select
                                                id="create-inbox-uuid"
                                                name="inbox_uuid"
                                                value={createForm.data.inbox_uuid}
                                                onChange={(e) => {
                                                    if (e.target.value === MANUAL_INBOX_SENTINEL) {
                                                        setIsManualInboxInput(true);
                                                        createForm.setData('inbox_uuid', '');
                                                        return;
                                                    }
                                                    createForm.setData('inbox_uuid', e.target.value);
                                                }}
                                                aria-invalid={Boolean(inboxUuidError)}
                                                className={SELECT_CLASS_NAME}
                                            >
                                                <option value="">Select an active inbox</option>
                                                {availableInboxesForCreation.map((inbox) => (
                                                    <option key={inbox.uuid} value={inbox.uuid}>
                                                        {inbox.name} ({CHANNEL_LABELS[inbox.channel] ?? inbox.channel} ·{' '}
                                                        {inbox.category})
                                                    </option>
                                                ))}
                                                <option value={MANUAL_INBOX_SENTINEL}>
                                                    Enter inbox UUID manually...
                                                </option>
                                            </select>
                                        ) : (
                                            <div className="flex flex-col gap-1.5">
                                                <Input
                                                    id="create-inbox-uuid"
                                                    name="inbox_uuid"
                                                    value={createForm.data.inbox_uuid}
                                                    onChange={(e) => createForm.setData('inbox_uuid', e.target.value)}
                                                    placeholder="Active inbox UUID"
                                                    aria-invalid={Boolean(inboxUuidError)}
                                                />
                                                {availableInboxesForCreation.length === 0 ? (
                                                    <p className="text-xs text-muted-foreground">
                                                        No active non-deleted inboxes were found in loaded threads.{' '}
                                                        <Link href="/inboxes" className="text-primary hover:underline">
                                                            Manage inboxes
                                                        </Link>{' '}
                                                        or paste an active inbox UUID.
                                                    </p>
                                                ) : null}
                                            </div>
                                        )}

                                        {inboxUuidError ? (
                                            <p role="alert" className="text-xs text-destructive">
                                                {inboxUuidError}
                                            </p>
                                        ) : null}
                                    </div>

                                    <div className="flex flex-col gap-1.5">
                                        <Label htmlFor="create-subject">Subject (optional)</Label>
                                        <Input
                                            id="create-subject"
                                            name="subject"
                                            maxLength={255}
                                            value={createForm.data.subject}
                                            onChange={(e) => createForm.setData('subject', e.target.value)}
                                            placeholder="Order #1042 follow-up"
                                            aria-invalid={Boolean(subjectError)}
                                        />
                                        {subjectError ? (
                                            <p role="alert" className="text-xs text-destructive">
                                                {subjectError}
                                            </p>
                                        ) : null}
                                    </div>
                                </div>

                                <div className="flex flex-col gap-3 rounded-lg border border-border bg-muted/30 p-3">
                                    <div className="flex flex-wrap items-center justify-between gap-2">
                                        <span className="text-xs font-medium text-foreground">Contact</span>
                                        <div
                                            className="flex items-center gap-1.5"
                                            role="group"
                                            aria-label="Contact mode"
                                        >
                                            <Button
                                                type="button"
                                                size="xs"
                                                variant={createForm.data.contact_mode === 'new' ? 'default' : 'outline'}
                                                onClick={() => createForm.setData('contact_mode', 'new')}
                                            >
                                                New / resolve contact
                                            </Button>
                                            <Button
                                                type="button"
                                                size="xs"
                                                variant={
                                                    createForm.data.contact_mode === 'existing' ? 'default' : 'outline'
                                                }
                                                onClick={() => {
                                                    createForm.setData('contact_mode', 'existing');
                                                    setIsManualContactInput(knownContacts.length === 0);
                                                }}
                                            >
                                                Existing contact
                                            </Button>
                                        </div>
                                    </div>

                                    {createForm.data.contact_mode === 'new' ? (
                                        <div className="grid gap-3 sm:grid-cols-3">
                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="create-contact-name">Contact name</Label>
                                                <Input
                                                    id="create-contact-name"
                                                    name="contact.name"
                                                    required
                                                    maxLength={255}
                                                    value={createForm.data.contact_name}
                                                    onChange={(e) => createForm.setData('contact_name', e.target.value)}
                                                    placeholder="Carla Customer"
                                                    aria-invalid={Boolean(contactNameError)}
                                                />
                                                {contactNameError ? (
                                                    <p role="alert" className="text-xs text-destructive">
                                                        {contactNameError}
                                                    </p>
                                                ) : null}
                                            </div>

                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="create-contact-email">Email (optional)</Label>
                                                <Input
                                                    id="create-contact-email"
                                                    name="contact.email"
                                                    type="email"
                                                    maxLength={255}
                                                    value={createForm.data.contact_email}
                                                    onChange={(e) =>
                                                        createForm.setData('contact_email', e.target.value)
                                                    }
                                                    placeholder="carla@example.com"
                                                    aria-invalid={Boolean(contactEmailError)}
                                                />
                                                {contactEmailError ? (
                                                    <p role="alert" className="text-xs text-destructive">
                                                        {contactEmailError}
                                                    </p>
                                                ) : null}
                                            </div>

                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="create-contact-phone">Phone (optional)</Label>
                                                <Input
                                                    id="create-contact-phone"
                                                    name="contact.phone"
                                                    maxLength={50}
                                                    value={createForm.data.contact_phone}
                                                    onChange={(e) =>
                                                        createForm.setData('contact_phone', e.target.value)
                                                    }
                                                    placeholder="+5215550001111"
                                                    aria-invalid={Boolean(contactPhoneError)}
                                                />
                                                {contactPhoneError ? (
                                                    <p role="alert" className="text-xs text-destructive">
                                                        {contactPhoneError}
                                                    </p>
                                                ) : null}
                                            </div>
                                        </div>
                                    ) : (
                                        <div className="flex flex-col gap-1.5">
                                            <div className="flex items-center justify-between gap-2">
                                                <Label htmlFor="create-contact-uuid">Contact</Label>
                                                {knownContacts.length > 0 ? (
                                                    <button
                                                        type="button"
                                                        onClick={() => setIsManualContactInput((prev) => !prev)}
                                                        className="text-xs font-medium text-primary hover:underline"
                                                    >
                                                        {isManualContactInput
                                                            ? 'Select from known contacts'
                                                            : 'Enter contact UUID manually'}
                                                    </button>
                                                ) : null}
                                            </div>

                                            {!isManualContactInput && knownContacts.length > 0 ? (
                                                <select
                                                    id="create-contact-uuid"
                                                    name="contact_uuid"
                                                    value={createForm.data.contact_uuid}
                                                    onChange={(e) => {
                                                        if (e.target.value === MANUAL_CONTACT_SENTINEL) {
                                                            setIsManualContactInput(true);
                                                            createForm.setData('contact_uuid', '');
                                                            return;
                                                        }
                                                        createForm.setData('contact_uuid', e.target.value);
                                                    }}
                                                    aria-invalid={Boolean(contactUuidError)}
                                                    className={SELECT_CLASS_NAME}
                                                >
                                                    <option value="">Select a contact</option>
                                                    {knownContacts.map((contact) => (
                                                        <option key={contact.uuid} value={contact.uuid}>
                                                            {contact.name}
                                                            {contact.email ? ` (${contact.email})` : ''}
                                                        </option>
                                                    ))}
                                                    <option value={MANUAL_CONTACT_SENTINEL}>
                                                        Enter contact UUID manually...
                                                    </option>
                                                </select>
                                            ) : (
                                                <Input
                                                    id="create-contact-uuid"
                                                    name="contact_uuid"
                                                    value={createForm.data.contact_uuid}
                                                    onChange={(e) => createForm.setData('contact_uuid', e.target.value)}
                                                    placeholder="Existing contact UUID"
                                                    aria-invalid={Boolean(contactUuidError)}
                                                />
                                            )}

                                            {contactUuidError ? (
                                                <p role="alert" className="text-xs text-destructive">
                                                    {contactUuidError}
                                                </p>
                                            ) : null}
                                        </div>
                                    )}
                                </div>

                                <div className="flex flex-col gap-1.5">
                                    <div className="flex items-center justify-between gap-2">
                                        <Label htmlFor="create-assigned-agent">Assign agent (optional)</Label>
                                        {activeAgentsForAssignment.length > 0 ? (
                                            <button
                                                type="button"
                                                onClick={() => {
                                                    setIsCustomCreateAgentInput((prev) => !prev);
                                                    createForm.setData('assigned_agent_uuid', '');
                                                }}
                                                className="text-xs font-medium text-primary hover:underline"
                                            >
                                                {isCustomCreateAgentInput
                                                    ? 'Select from active agents'
                                                    : 'Enter agent UUID manually'}
                                            </button>
                                        ) : null}
                                    </div>

                                    {!isCustomCreateAgentInput && activeAgentsForAssignment.length > 0 ? (
                                        <select
                                            id="create-assigned-agent"
                                            name="assigned_agent_uuid"
                                            value={createForm.data.assigned_agent_uuid}
                                            onChange={(e) => createForm.setData('assigned_agent_uuid', e.target.value)}
                                            aria-invalid={Boolean(createAgentError)}
                                            className={SELECT_CLASS_NAME}
                                        >
                                            <option value="">Unassigned</option>
                                            {activeAgentsForAssignment.map((agent) => (
                                                <option key={agent.uuid} value={agent.uuid}>
                                                    {agent.display_name} ({agent.kind})
                                                </option>
                                            ))}
                                        </select>
                                    ) : (
                                        <Input
                                            id="create-assigned-agent"
                                            name="assigned_agent_uuid"
                                            value={createForm.data.assigned_agent_uuid}
                                            onChange={(e) => createForm.setData('assigned_agent_uuid', e.target.value)}
                                            placeholder="Optional active agent UUID"
                                            aria-invalid={Boolean(createAgentError)}
                                        />
                                    )}

                                    {createAgentError ? (
                                        <p role="alert" className="text-xs text-destructive">
                                            {createAgentError}
                                        </p>
                                    ) : null}
                                </div>

                                <div className="flex items-center justify-end gap-2">
                                    <Button
                                        type="button"
                                        variant="outline"
                                        onClick={() => setIsCreateOpen(false)}
                                        disabled={createForm.processing}
                                    >
                                        Cancel
                                    </Button>
                                    <Button type="submit" disabled={createForm.processing} className="gap-1.5">
                                        {createForm.processing ? (
                                            <>
                                                <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
                                                <span>Creating...</span>
                                            </>
                                        ) : (
                                            <>
                                                <Plus className="size-3.5" aria-hidden="true" />
                                                <span>Create conversation</span>
                                            </>
                                        )}
                                    </Button>
                                </div>
                            </form>
                        </CardContent>
                    </Card>
                ) : null}

                {/* Unified responsive split-pane: both panes stay mounted; below lg shows list OR full-screen thread */}
                <div className="grid gap-6 lg:grid-cols-12 lg:items-start">
                    <aside
                        aria-label="Conversation list"
                        className={cn(
                            'flex-col gap-4 lg:col-span-5 xl:col-span-4',
                            hasSelectedConversation ? 'hidden lg:flex' : 'flex',
                        )}
                    >
                        <Card className="py-4">
                            <CardHeader className="border-b border-border pb-3">
                                <div className="flex items-center justify-between gap-2">
                                    <CardTitle className="flex items-center gap-2 text-sm">
                                        <Filter className="size-3.5 text-muted-foreground" aria-hidden="true" />
                                        <span>Filters</span>
                                    </CardTitle>
                                    {hasActiveFilters ? (
                                        <Button
                                            type="button"
                                            variant="ghost"
                                            size="xs"
                                            onClick={clearFilters}
                                            className="gap-1 text-muted-foreground"
                                        >
                                            <RotateCcw className="size-3" aria-hidden="true" />
                                            <span>Reset</span>
                                        </Button>
                                    ) : null}
                                </div>
                            </CardHeader>

                            <CardContent>
                                <form onSubmit={applyFilters} className="flex flex-col gap-3">
                                    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-1 xl:grid-cols-2">
                                        <div className="flex flex-col gap-1">
                                            <Label htmlFor="filter-category" className="text-xs">
                                                Category
                                            </Label>
                                            <Input
                                                id="filter-category"
                                                name="category"
                                                list="conversation-filter-categories"
                                                value={filterCategory}
                                                onChange={(e) => setFilterCategory(e.target.value)}
                                                placeholder="All categories"
                                                className="h-8 text-xs"
                                            />
                                            <datalist id="conversation-filter-categories">
                                                {discoveredCategories.map((category) => (
                                                    <option key={category} value={category} />
                                                ))}
                                            </datalist>
                                        </div>

                                        <div className="flex flex-col gap-1">
                                            <Label htmlFor="filter-status" className="text-xs">
                                                Status
                                            </Label>
                                            <select
                                                id="filter-status"
                                                name="status"
                                                value={filterStatus}
                                                onChange={(e) =>
                                                    setFilterStatus(e.target.value as ConversationStatus | '')
                                                }
                                                className={cn(SELECT_CLASS_NAME, 'h-8 text-xs')}
                                            >
                                                <option value="">All statuses</option>
                                                {CONVERSATION_STATUSES.map((statusOption) => (
                                                    <option key={statusOption} value={statusOption}>
                                                        {STATUS_LABELS[statusOption]}
                                                    </option>
                                                ))}
                                            </select>
                                        </div>
                                    </div>

                                    <div className="flex flex-col gap-1">
                                        <Label htmlFor="filter-assigned-agent" className="text-xs">
                                            Assigned agent (optional)
                                        </Label>
                                        <select
                                            id="filter-assigned-agent"
                                            value={agentSelectValue}
                                            onChange={(e) => {
                                                const nextValue = e.target.value;
                                                if (nextValue === CUSTOM_AGENT_FILTER_SENTINEL) {
                                                    setIsCustomAgentFilter(true);
                                                    return;
                                                }
                                                setIsCustomAgentFilter(false);
                                                setFilterAgentUuid(nextValue);
                                            }}
                                            className={cn(SELECT_CLASS_NAME, 'h-8 text-xs')}
                                        >
                                            <option value="">All agents</option>
                                            {knownAgents.map((agent) => (
                                                <option key={agent.uuid} value={agent.uuid}>
                                                    {agent.display_name} ({agent.kind})
                                                </option>
                                            ))}
                                            <option value={CUSTOM_AGENT_FILTER_SENTINEL}>
                                                Filter by agent UUID...
                                            </option>
                                        </select>

                                        {agentSelectValue === CUSTOM_AGENT_FILTER_SENTINEL ? (
                                            <Input
                                                id="filter-assigned-agent-uuid"
                                                name="assigned_agent_uuid"
                                                aria-label="Assigned agent UUID"
                                                value={filterAgentUuid}
                                                onChange={(e) => setFilterAgentUuid(e.target.value)}
                                                placeholder="Enter agent UUID"
                                                className="mt-1.5 h-8 font-mono text-xs"
                                            />
                                        ) : null}
                                    </div>

                                    <div className="flex items-center justify-end gap-2">
                                        <Button type="submit" size="xs" variant="secondary">
                                            Apply filters
                                        </Button>
                                    </div>
                                </form>
                            </CardContent>
                        </Card>

                        <Card className="py-4">
                            <CardHeader className="border-b border-border pb-3">
                                <div className="flex items-center justify-between gap-2">
                                    <CardTitle className="text-sm">Threads</CardTitle>
                                    <span className="text-xs text-muted-foreground">{conversations.total} total</span>
                                </div>
                            </CardHeader>

                            <CardContent className="px-3">
                                {liveConversations.length === 0 ? (
                                    <div className="flex flex-col items-center justify-center gap-3 py-8 text-center">
                                        <div className="flex size-10 items-center justify-center rounded-full bg-muted text-muted-foreground">
                                            <MessageSquare className="size-5" aria-hidden="true" />
                                        </div>
                                        <div className="flex flex-col gap-1">
                                            <p className="text-sm font-medium text-foreground">
                                                {hasActiveFilters
                                                    ? 'No conversations match the current filters'
                                                    : 'No conversations yet'}
                                            </p>
                                            <p className="text-xs text-muted-foreground">
                                                {hasActiveFilters
                                                    ? 'Adjust or reset filters to view other threads.'
                                                    : 'Create a manual test conversation or wait for an inbound webhook.'}
                                            </p>
                                        </div>
                                        {hasActiveFilters ? (
                                            <Button type="button" variant="outline" size="xs" onClick={clearFilters}>
                                                Clear filters
                                            </Button>
                                        ) : null}
                                    </div>
                                ) : (
                                    <ul className="flex flex-col gap-2" aria-label="Conversations">
                                        {liveConversations.map((conv) => {
                                            const isSelected = conv.uuid === liveSelectedConversation?.uuid;
                                            const ChannelIcon = CHANNEL_ICONS[conv.inbox.channel] ?? InboxIcon;
                                            const activityTimestamp = formatUtcTimestamp(
                                                conv.last_message_at ?? conv.created_at,
                                            );

                                            return (
                                                <li key={conv.uuid}>
                                                    <Link
                                                        href={buildConversationHref(conv.uuid, filters)}
                                                        preserveState
                                                        preserveScroll
                                                        aria-current={isSelected ? 'true' : undefined}
                                                        className={cn(
                                                            'flex flex-col gap-2 rounded-lg border p-3 text-left transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring',
                                                            isSelected
                                                                ? 'border-primary bg-primary/5 ring-1 ring-primary/30'
                                                                : 'border-border bg-card hover:bg-muted/50',
                                                        )}
                                                    >
                                                        <div className="flex items-start justify-between gap-2">
                                                            <div className="flex min-w-0 items-center gap-2.5">
                                                                <Avatar size="sm">
                                                                    <AvatarFallback className="bg-primary/15 text-[10px] font-semibold text-primary">
                                                                        {getTenantInitials(conv.contact.name)}
                                                                    </AvatarFallback>
                                                                </Avatar>
                                                                <div className="flex min-w-0 flex-col">
                                                                    <span className="truncate text-sm font-medium text-foreground">
                                                                        {conv.contact.name}
                                                                    </span>
                                                                    <span className="truncate text-xs text-muted-foreground">
                                                                        {conv.subject ?? 'No subject'}
                                                                    </span>
                                                                </div>
                                                            </div>

                                                            {activityTimestamp ? (
                                                                <span className="shrink-0 text-[11px] text-muted-foreground">
                                                                    {activityTimestamp}
                                                                </span>
                                                            ) : null}
                                                        </div>

                                                        <div className="flex flex-wrap items-center justify-between gap-1.5">
                                                            <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                                                                <span className="inline-flex items-center gap-1 truncate">
                                                                    <ChannelIcon
                                                                        className="size-3 shrink-0"
                                                                        aria-hidden="true"
                                                                    />
                                                                    <span className="truncate">{conv.inbox.name}</span>
                                                                </span>
                                                                <span aria-hidden="true">·</span>
                                                                <span className="capitalize">
                                                                    {conv.inbox.category}
                                                                </span>
                                                                <InboxHistoryBadges inbox={conv.inbox} />
                                                            </div>

                                                            <Badge
                                                                variant={getStatusBadgeVariant(conv.status)}
                                                                className="text-[10px] capitalize"
                                                            >
                                                                {conv.status}
                                                            </Badge>
                                                        </div>

                                                        <div className="flex items-center justify-between gap-2 text-xs">
                                                            {conv.assigned_agent ? (
                                                                <span className="inline-flex min-w-0 items-center gap-1.5 text-muted-foreground">
                                                                    <UserCheck
                                                                        className="size-3 shrink-0"
                                                                        aria-hidden="true"
                                                                    />
                                                                    <span className="truncate text-foreground">
                                                                        {conv.assigned_agent.display_name}
                                                                    </span>
                                                                    <AgentKindBadge kind={conv.assigned_agent.kind} />
                                                                </span>
                                                            ) : (
                                                                <span className="text-muted-foreground">
                                                                    Unassigned
                                                                </span>
                                                            )}
                                                        </div>
                                                    </Link>
                                                </li>
                                            );
                                        })}
                                    </ul>
                                )}

                                {conversations.last_page > 1 ? (
                                    <nav
                                        aria-label="Conversation pagination"
                                        className="mt-4 flex items-center justify-between gap-2 border-t border-border pt-3 text-xs"
                                    >
                                        <span className="text-muted-foreground">
                                            Page {conversations.current_page} of {conversations.last_page}
                                        </span>
                                        <div className="flex items-center gap-1.5">
                                            {conversations.prev_page_url ? (
                                                <Button asChild variant="outline" size="xs">
                                                    <Link
                                                        href={conversations.prev_page_url}
                                                        preserveState
                                                        preserveScroll
                                                    >
                                                        Previous
                                                    </Link>
                                                </Button>
                                            ) : (
                                                <Button type="button" variant="outline" size="xs" disabled>
                                                    Previous
                                                </Button>
                                            )}

                                            {conversations.next_page_url ? (
                                                <Button asChild variant="outline" size="xs">
                                                    <Link
                                                        href={conversations.next_page_url}
                                                        preserveState
                                                        preserveScroll
                                                    >
                                                        Next
                                                    </Link>
                                                </Button>
                                            ) : (
                                                <Button type="button" variant="outline" size="xs" disabled>
                                                    Next
                                                </Button>
                                            )}
                                        </div>
                                    </nav>
                                ) : null}
                            </CardContent>
                        </Card>
                    </aside>

                    <section
                        aria-label="Conversation thread"
                        className={cn(
                            'flex-col gap-4 lg:col-span-7 xl:col-span-8',
                            hasSelectedConversation ? 'flex' : 'hidden lg:flex',
                        )}
                    >
                        {!liveSelectedConversation ? (
                            <Card>
                                <CardContent className="flex flex-col items-center justify-center gap-3 py-16 text-center">
                                    <div className="flex size-12 items-center justify-center rounded-full bg-muted text-muted-foreground">
                                        <MessageSquare className="size-6" aria-hidden="true" />
                                    </div>
                                    <div className="flex max-w-sm flex-col gap-1">
                                        <h2 className="text-base font-semibold text-foreground">
                                            Select a conversation
                                        </h2>
                                        <p className="text-sm text-muted-foreground">
                                            Choose a thread from the list to view message history, internal notes, and
                                            realtime updates, or create a manual test conversation.
                                        </p>
                                    </div>
                                    <Button type="button" size="sm" onClick={openCreatePanel} className="gap-1.5">
                                        <Plus className="size-3.5" aria-hidden="true" />
                                        <span>New conversation</span>
                                    </Button>
                                </CardContent>
                            </Card>
                        ) : (
                            <>
                                <Card className="py-4">
                                    <CardHeader className="border-b border-border pb-4">
                                        <div className="flex flex-col gap-3">
                                            <div className="flex items-center justify-between gap-2 lg:hidden">
                                                <Button asChild variant="outline" size="sm" className="gap-1.5">
                                                    <Link href="/conversations" preserveState preserveScroll>
                                                        <ArrowLeft className="size-3.5" aria-hidden="true" />
                                                        <span>Back to conversations</span>
                                                    </Link>
                                                </Button>
                                            </div>

                                            <div className="flex flex-col justify-between gap-4 sm:flex-row sm:items-start">
                                                <div className="flex min-w-0 items-start gap-3">
                                                    <Avatar size="lg">
                                                        <AvatarFallback className="bg-primary text-xs font-semibold text-primary-foreground">
                                                            {getTenantInitials(liveSelectedConversation.contact.name)}
                                                        </AvatarFallback>
                                                    </Avatar>

                                                    <div className="flex min-w-0 flex-col gap-1">
                                                        <div className="flex flex-wrap items-center gap-2">
                                                            <CardTitle className="truncate text-lg">
                                                                {liveSelectedConversation.contact.name}
                                                            </CardTitle>
                                                            <Badge
                                                                variant={getStatusBadgeVariant(
                                                                    liveSelectedConversation.status,
                                                                )}
                                                                className="capitalize"
                                                            >
                                                                {liveSelectedConversation.status}
                                                            </Badge>
                                                        </div>

                                                        {liveSelectedConversation.subject ? (
                                                            <CardDescription className="text-sm text-foreground">
                                                                {liveSelectedConversation.subject}
                                                            </CardDescription>
                                                        ) : null}

                                                        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                                                            <span className="inline-flex items-center gap-1">
                                                                <SelectedChannelIcon
                                                                    className="size-3.5"
                                                                    aria-hidden="true"
                                                                />
                                                                <span>{liveSelectedConversation.inbox.name}</span>
                                                            </span>
                                                            <span aria-hidden="true">·</span>
                                                            <span className="capitalize">
                                                                {liveSelectedConversation.inbox.category}
                                                            </span>
                                                            <InboxHistoryBadges
                                                                inbox={liveSelectedConversation.inbox}
                                                            />
                                                            {liveSelectedConversation.contact.email ? (
                                                                <>
                                                                    <span aria-hidden="true">·</span>
                                                                    <span>
                                                                        {liveSelectedConversation.contact.email}
                                                                    </span>
                                                                </>
                                                            ) : null}
                                                            {liveSelectedConversation.contact.phone ? (
                                                                <>
                                                                    <span aria-hidden="true">·</span>
                                                                    <span>
                                                                        {liveSelectedConversation.contact.phone}
                                                                    </span>
                                                                </>
                                                            ) : null}
                                                        </div>

                                                        <div className="flex flex-wrap items-center gap-2 pt-0.5 text-xs">
                                                            {liveSelectedConversation.assigned_agent ? (
                                                                <span className="inline-flex items-center gap-1.5 text-muted-foreground">
                                                                    <span>Assigned to</span>
                                                                    <span className="font-medium text-foreground">
                                                                        {
                                                                            liveSelectedConversation.assigned_agent
                                                                                .display_name
                                                                        }
                                                                    </span>
                                                                    <AgentKindBadge
                                                                        kind={
                                                                            liveSelectedConversation.assigned_agent.kind
                                                                        }
                                                                    />
                                                                </span>
                                                            ) : (
                                                                <span className="text-muted-foreground">
                                                                    Unassigned
                                                                </span>
                                                            )}
                                                        </div>
                                                    </div>
                                                </div>

                                                <div
                                                    role="group"
                                                    aria-label="Conversation status controls"
                                                    className="flex flex-wrap items-center gap-1.5"
                                                >
                                                    {CONVERSATION_STATUSES.map((statusOption) => {
                                                        const isCurrent =
                                                            liveSelectedConversation.status === statusOption;
                                                        const isUpdating = updatingStatusTarget === statusOption;

                                                        return (
                                                            <Button
                                                                key={statusOption}
                                                                type="button"
                                                                size="xs"
                                                                variant={isCurrent ? 'default' : 'outline'}
                                                                disabled={isCurrent || updatingStatusTarget !== null}
                                                                aria-pressed={isCurrent}
                                                                onClick={() => handleStatusTransition(statusOption)}
                                                                className="gap-1 capitalize"
                                                            >
                                                                {isUpdating ? (
                                                                    <Loader2
                                                                        className="size-3 animate-spin"
                                                                        aria-hidden="true"
                                                                    />
                                                                ) : isCurrent ? (
                                                                    <Check className="size-3" aria-hidden="true" />
                                                                ) : null}
                                                                <span>{STATUS_LABELS[statusOption]}</span>
                                                            </Button>
                                                        );
                                                    })}
                                                </div>
                                            </div>

                                            {statusActionError ? (
                                                <div
                                                    role="alert"
                                                    className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
                                                >
                                                    {statusActionError}
                                                </div>
                                            ) : null}
                                        </div>
                                    </CardHeader>

                                    <CardContent className="flex flex-col gap-3">
                                        {liveSelectedConversation.messages.length === 0 ? (
                                            <div className="flex flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-border py-10 text-center">
                                                <p className="text-sm font-medium text-foreground">No messages yet</p>
                                                <p className="text-xs text-muted-foreground">
                                                    Send a reply or add an internal note below to start this thread.
                                                </p>
                                            </div>
                                        ) : (
                                            <ol
                                                aria-label="Thread messages"
                                                className="flex max-h-[32rem] flex-col gap-3 overflow-y-auto pr-1"
                                            >
                                                {liveSelectedConversation.messages.map((message) => {
                                                    const isInternalNote = message.direction === 'internal_note';
                                                    const isInbound = message.direction === 'inbound';
                                                    const isSystem = message.sender_type === 'system';
                                                    const timestamp = formatUtcTimestamp(message.created_at);

                                                    if (isSystem) {
                                                        return (
                                                            <li
                                                                key={message.uuid}
                                                                data-message-direction={message.direction}
                                                                className="flex justify-center"
                                                            >
                                                                <div className="rounded-full border border-border bg-muted px-3 py-1 text-xs text-muted-foreground">
                                                                    <span>{message.body}</span>
                                                                    {timestamp ? (
                                                                        <span className="ml-2 opacity-75">
                                                                            {timestamp}
                                                                        </span>
                                                                    ) : null}
                                                                </div>
                                                            </li>
                                                        );
                                                    }

                                                    if (isInternalNote) {
                                                        return (
                                                            <li
                                                                key={message.uuid}
                                                                data-message-direction="internal_note"
                                                                className="flex flex-col gap-1.5 rounded-xl border border-accent/60 bg-muted/70 p-3 text-foreground"
                                                            >
                                                                <div className="flex flex-wrap items-center justify-between gap-2">
                                                                    <div className="flex flex-wrap items-center gap-1.5 text-xs">
                                                                        <Badge variant="secondary" className="gap-1">
                                                                            <Lock
                                                                                className="size-2.5"
                                                                                aria-hidden="true"
                                                                            />
                                                                            <span>Internal note</span>
                                                                        </Badge>
                                                                        <span className="font-medium text-foreground">
                                                                            {message.sender_agent?.display_name ??
                                                                                'Agent'}
                                                                        </span>
                                                                        {message.sender_agent ? (
                                                                            <AgentKindBadge
                                                                                kind={message.sender_agent.kind}
                                                                            />
                                                                        ) : null}
                                                                    </div>

                                                                    {timestamp ? (
                                                                        <span className="text-[11px] text-muted-foreground">
                                                                            {timestamp}
                                                                        </span>
                                                                    ) : null}
                                                                </div>

                                                                {message.body.trim().length > 0 ? (
                                                                    <p className="text-sm whitespace-pre-wrap text-foreground">
                                                                        {message.body}
                                                                    </p>
                                                                ) : null}
                                                                <MessageAttachments attachments={message.attachments} />
                                                            </li>
                                                        );
                                                    }

                                                    return (
                                                        <li
                                                            key={message.uuid}
                                                            data-message-direction={message.direction}
                                                            className={cn(
                                                                'flex flex-col gap-1.5 rounded-xl border p-3 sm:max-w-[85%]',
                                                                isInbound
                                                                    ? 'self-start border-border bg-muted text-foreground'
                                                                    : 'self-end border-primary/25 bg-primary/5 text-foreground',
                                                            )}
                                                        >
                                                            <div className="flex flex-wrap items-center justify-between gap-3 text-xs">
                                                                <div className="flex flex-wrap items-center gap-1.5">
                                                                    <span className="font-medium text-foreground">
                                                                        {isInbound
                                                                            ? liveSelectedConversation.contact.name
                                                                            : (message.sender_agent?.display_name ??
                                                                              'Agent')}
                                                                    </span>
                                                                    {!isInbound && message.sender_agent ? (
                                                                        <AgentKindBadge
                                                                            kind={message.sender_agent.kind}
                                                                        />
                                                                    ) : null}
                                                                    {isInbound ? (
                                                                        <Badge
                                                                            variant="outline"
                                                                            className="text-[10px]"
                                                                        >
                                                                            Inbound
                                                                        </Badge>
                                                                    ) : null}
                                                                </div>

                                                                {timestamp ? (
                                                                    <span className="text-[11px] text-muted-foreground">
                                                                        {timestamp}
                                                                    </span>
                                                                ) : null}
                                                            </div>

                                                            {message.body.trim().length > 0 ? (
                                                                <p className="text-sm whitespace-pre-wrap text-foreground">
                                                                    {message.body}
                                                                </p>
                                                            ) : null}

                                                            <MessageAttachments attachments={message.attachments} />

                                                            {!isInbound ? (
                                                                <div className="flex flex-wrap items-center justify-end gap-2 pt-0.5">
                                                                    <DeliveryStatusIndicator
                                                                        status={message.delivery_status}
                                                                        attempts={message.attempts}
                                                                        lastError={message.last_error}
                                                                    />
                                                                </div>
                                                            ) : null}

                                                            {!isInbound &&
                                                            message.delivery_status === 'failed' &&
                                                            message.last_error ? (
                                                                <p
                                                                    role="alert"
                                                                    className="rounded-md border border-destructive/30 bg-destructive/10 px-2 py-1 text-xs text-destructive"
                                                                >
                                                                    {message.last_error}
                                                                </p>
                                                            ) : null}
                                                        </li>
                                                    );
                                                })}
                                            </ol>
                                        )}

                                        {activeTypers.length > 0 ? (
                                            <div
                                                aria-live="polite"
                                                className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-muted/40 px-3 py-1.5 text-xs text-muted-foreground"
                                            >
                                                <Loader2 className="size-3 animate-spin" aria-hidden="true" />
                                                <div className="flex flex-wrap items-center gap-1.5">
                                                    {activeTypers.map((typer) => (
                                                        <span
                                                            key={typer.agentUuid}
                                                            className="inline-flex items-center gap-1 text-foreground"
                                                        >
                                                            <span>{typer.displayName}</span>
                                                            <AgentKindBadge kind={typer.agentKind} />
                                                        </span>
                                                    ))}
                                                    <span>
                                                        {activeTypers.length === 1 ? 'is typing...' : 'are typing...'}
                                                    </span>
                                                </div>
                                            </div>
                                        ) : null}
                                    </CardContent>
                                </Card>

                                {isWhatsappExpired ? (
                                    <div
                                        role="alert"
                                        data-messaging-window-status="expired"
                                        className="flex items-start gap-3 rounded-xl border border-destructive/40 bg-destructive/10 px-4 py-3 text-sm text-foreground"
                                    >
                                        <Clock className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />
                                        <div className="flex flex-col gap-0.5">
                                            <p className="font-medium text-destructive">
                                                WhatsApp 24-hour messaging window expired
                                            </p>
                                            <p className="text-xs text-muted-foreground">
                                                {whatsappWindowExpiredAtLabel
                                                    ? `The customer service window closed at ${whatsappWindowExpiredAtLabel}. Outbound replies are disabled until the customer sends a new message, while internal notes remain available.`
                                                    : 'No active 24-hour customer service window is open. Outbound replies are disabled until the customer sends a new message, while internal notes remain available.'}
                                            </p>
                                        </div>
                                    </div>
                                ) : null}

                                <MessageComposer
                                    key={liveSelectedConversation.uuid}
                                    conversationUuid={liveSelectedConversation.uuid}
                                    outboundDisabled={isWhatsappExpired}
                                    outboundDisabledReason={isWhatsappExpired ? whatsappExpiredReason : undefined}
                                    onMessageCreated={handleComposerMessageCreated}
                                />

                                {canSimulateInbound ? (
                                    <Card className="py-4" aria-label="Simulate inbound message">
                                        <CardHeader className="pb-2">
                                            <div className="flex items-center justify-between gap-2">
                                                <div className="flex items-center gap-2">
                                                    <FlaskConical className="size-4 text-primary" aria-hidden="true" />
                                                    <CardTitle className="text-sm">
                                                        Simulate inbound (local / testing)
                                                    </CardTitle>
                                                </div>
                                                <Button
                                                    type="button"
                                                    size="xs"
                                                    variant="outline"
                                                    onClick={() => setIsSimulateOpen((prev) => !prev)}
                                                >
                                                    {isSimulateOpen ? 'Hide' : 'Open simulator'}
                                                </Button>
                                            </div>
                                        </CardHeader>

                                        {isSimulateOpen ? (
                                            <CardContent>
                                                {liveSelectedConversation.inbox.deleted_at !== null ? (
                                                    <p className="text-xs text-muted-foreground">
                                                        Inbound simulation is unavailable for conversations belonging to
                                                        a soft-deleted inbox.
                                                    </p>
                                                ) : (
                                                    <form
                                                        onSubmit={handleSimulateInboundSubmit}
                                                        className="flex flex-col gap-3"
                                                        noValidate
                                                    >
                                                        {simulateError ? (
                                                            <div
                                                                role="alert"
                                                                className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
                                                            >
                                                                {simulateError}
                                                            </div>
                                                        ) : null}

                                                        {simulateNotice ? (
                                                            <div
                                                                role="status"
                                                                className="rounded-md border border-border bg-muted px-3 py-2 text-xs text-foreground"
                                                            >
                                                                {simulateNotice}
                                                            </div>
                                                        ) : null}

                                                        <div className="flex flex-col gap-1.5">
                                                            <Label htmlFor="simulate-inbound-body" className="text-xs">
                                                                Customer message body
                                                            </Label>
                                                            <textarea
                                                                id="simulate-inbound-body"
                                                                name="body"
                                                                value={simulateBody}
                                                                onChange={(e) => setSimulateBody(e.target.value)}
                                                                placeholder="Simulate a customer reply arriving through the webhook pipeline..."
                                                                disabled={isSimulating}
                                                                className={TEXTAREA_CLASS_NAME}
                                                            />
                                                        </div>

                                                        <div className="flex flex-col gap-1.5">
                                                            <Label
                                                                htmlFor="simulate-inbound-external-id"
                                                                className="text-xs"
                                                            >
                                                                External message ID (optional)
                                                            </Label>
                                                            <Input
                                                                id="simulate-inbound-external-id"
                                                                name="external_message_id"
                                                                maxLength={255}
                                                                value={simulateExternalId}
                                                                onChange={(e) => setSimulateExternalId(e.target.value)}
                                                                placeholder="sim-msg-001"
                                                                disabled={isSimulating}
                                                                className="h-8 font-mono text-xs"
                                                            />
                                                        </div>

                                                        <div className="flex justify-end">
                                                            <Button
                                                                type="submit"
                                                                size="sm"
                                                                variant="secondary"
                                                                disabled={
                                                                    isSimulating || simulateBody.trim().length === 0
                                                                }
                                                                className="gap-1.5"
                                                            >
                                                                {isSimulating ? (
                                                                    <Loader2
                                                                        className="size-3.5 animate-spin"
                                                                        aria-hidden="true"
                                                                    />
                                                                ) : (
                                                                    <Send className="size-3.5" aria-hidden="true" />
                                                                )}
                                                                <span>
                                                                    {isSimulating ? 'Queueing...' : 'Simulate inbound'}
                                                                </span>
                                                            </Button>
                                                        </div>
                                                    </form>
                                                )}
                                            </CardContent>
                                        ) : null}
                                    </Card>
                                ) : null}
                            </>
                        )}
                    </section>
                </div>
            </div>
        </AppLayout>
    );
}
