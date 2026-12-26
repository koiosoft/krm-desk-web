import { Link, router, useForm, usePage } from '@inertiajs/react';
import {
    Check,
    Copy,
    EyeOff,
    Inbox as InboxIcon,
    KeyRound,
    Loader2,
    Mail,
    MessageCircle,
    MessageSquare,
    Pencil,
    Plus,
    Power,
    RefreshCw,
    Share2,
    ShieldCheck,
    ShoppingBag,
    Trash2,
    X,
    type LucideIcon,
} from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
    Card,
    CardAction,
    CardContent,
    CardDescription,
    CardFooter,
    CardHeader,
    CardTitle,
} from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import AppLayout from '@/layouts/AppLayout';
import { cn } from '@/lib/utils';
import { INBOX_CHANNELS, type Inbox, type InboxChannel, type InboxFlashData, type PageProps } from '@/types';

interface InboxesPageProps extends PageProps {
    inboxes?: Inbox[];
}

interface InboxFormState {
    name: string;
    channel: InboxChannel;
    category: string;
    is_active: boolean;
    from_address: string;
    from_name_template: string;
    reply_to_address: string;
    phone_number_id: string;
    waba_id: string;
    api_version: string;
    access_token: string;
    verify_token: string;
    app_secret: string;
    config: string;
}

type InboxFilter = 'all' | 'active' | 'inactive';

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

const INITIAL_FORM_STATE: InboxFormState = {
    name: '',
    channel: 'email',
    category: 'general',
    is_active: true,
    from_address: '',
    from_name_template: '',
    reply_to_address: '',
    phone_number_id: '',
    waba_id: '',
    api_version: '',
    access_token: '',
    verify_token: '',
    app_secret: '',
    config: '',
};

const SELECT_CLASS_NAME =
    'h-9 w-full min-w-0 rounded-md border border-input bg-background px-3 py-1 text-base text-foreground shadow-xs transition-[color,box-shadow] outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-destructive/20 md:text-sm dark:bg-input/30 dark:aria-invalid:ring-destructive/40';

const TEXTAREA_CLASS_NAME =
    'min-h-24 w-full min-w-0 rounded-md border border-input bg-transparent px-3 py-2 font-mono text-xs text-foreground shadow-xs transition-[color,box-shadow] outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-destructive/20 dark:bg-input/30 dark:aria-invalid:ring-destructive/40';

function getActiveFilter(currentUrl: string): InboxFilter {
    const queryIndex = currentUrl.indexOf('?');
    if (queryIndex === -1) {
        return 'all';
    }

    const params = new URLSearchParams(currentUrl.slice(queryIndex + 1));
    const activeParam = params.get('active');
    if (activeParam === 'true') {
        return 'active';
    }
    if (activeParam === 'false') {
        return 'inactive';
    }

    return 'all';
}

function getFieldError(
    errors: Partial<Record<keyof InboxFormState, string>>,
    field: keyof InboxFormState,
): string | undefined {
    const message = errors[field];
    return typeof message === 'string' && message.length > 0 ? message : undefined;
}

function getUncapturedErrors(errors: Record<string, string | undefined>): string[] {
    const knownFields = new Set<string>([
        'name',
        'channel',
        'category',
        'is_active',
        'from_address',
        'from_name_template',
        'reply_to_address',
        'phone_number_id',
        'waba_id',
        'api_version',
        'access_token',
        'verify_token',
        'app_secret',
        'config',
    ]);

    return Object.entries(errors)
        .filter(([key, value]) => !knownFields.has(key) && typeof value === 'string' && value.length > 0)
        .map(([, value]) => value as string);
}

function getInboxWebhookUrl(inbox: Inbox, tenantUuid?: string): string {
    if (inbox.channel === 'whatsapp' && tenantUuid) {
        return `/webhooks/whatsapp/${tenantUuid}/${inbox.uuid}`;
    }

    return inbox.webhook_url;
}

function buildWhatsAppCreateConfig(data: InboxFormState): Record<string, string> {
    const config: Record<string, string> = {
        phone_number_id: data.phone_number_id.trim(),
        access_token: data.access_token.trim(),
        verify_token: data.verify_token.trim(),
    };

    const wabaId = data.waba_id.trim();
    if (wabaId.length > 0) {
        config.waba_id = wabaId;
    }

    const apiVersion = data.api_version.trim();
    if (apiVersion.length > 0) {
        config.api_version = apiVersion;
    }

    const appSecret = data.app_secret.trim();
    if (appSecret.length > 0) {
        config.app_secret = appSecret;
    }

    return config;
}

function buildWhatsAppUpdateConfig(data: InboxFormState): Record<string, string> {
    const config: Record<string, string> = {
        phone_number_id: data.phone_number_id.trim(),
        waba_id: data.waba_id.trim(),
        api_version: data.api_version.trim(),
    };

    const accessToken = data.access_token.trim();
    if (accessToken.length > 0) {
        config.access_token = accessToken;
    }

    const verifyToken = data.verify_token.trim();
    if (verifyToken.length > 0) {
        config.verify_token = verifyToken;
    }

    const appSecret = data.app_secret.trim();
    if (appSecret.length > 0) {
        config.app_secret = appSecret;
    }

    return config;
}

function hasWhatsAppConfigChanges(data: InboxFormState, existing?: Inbox['whatsapp_config']): boolean {
    if (
        data.phone_number_id.trim() !== (existing?.phone_number_id ?? '') ||
        data.waba_id.trim() !== (existing?.waba_id ?? '') ||
        data.api_version.trim() !== (existing?.api_version ?? '')
    ) {
        return true;
    }

    return (
        data.access_token.trim().length > 0 || data.verify_token.trim().length > 0 || data.app_secret.trim().length > 0
    );
}

function SecretPresenceBadge({ configured, optional = false }: { configured: boolean; optional?: boolean }) {
    if (configured) {
        return (
            <Badge variant="outline" className="gap-1 text-[11px] font-normal">
                <ShieldCheck className="size-3 text-primary" aria-hidden="true" />
                <span>Configured</span>
            </Badge>
        );
    }

    return (
        <Badge variant="secondary" className="gap-1 text-[11px] font-normal">
            <EyeOff className="size-3 text-muted-foreground" aria-hidden="true" />
            <span>{optional ? 'Optional · Not set' : 'Not set'}</span>
        </Badge>
    );
}

function trimToNull(value: string): string | null {
    const trimmed = value.trim();
    return trimmed.length > 0 ? trimmed : null;
}

function parseConfigJsonObject(
    raw: string,
): { ok: true; value: Record<string, unknown> } | { ok: false; error: string } {
    const trimmed = raw.trim();
    if (trimmed.length === 0) {
        return { ok: true, value: {} };
    }

    try {
        const parsed: unknown = JSON.parse(trimmed);
        if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
            return {
                ok: false,
                error: 'Channel configuration must be a JSON object (e.g. {"smtp_host": "smtp.example.com"}).',
            };
        }
        return { ok: true, value: parsed as Record<string, unknown> };
    } catch {
        return { ok: false, error: 'Channel configuration must be valid JSON.' };
    }
}

function FieldError({ id, message }: { id: string; message?: string }) {
    if (!message) {
        return null;
    }

    return (
        <p id={id} role="alert" className="text-xs text-destructive">
            {message}
        </p>
    );
}

export default function InboxesIndex({ active_tenant: activeTenant, inboxes = [], status }: InboxesPageProps) {
    const { url, flash } = usePage<InboxesPageProps>();
    const typedFlash = flash as InboxFlashData | undefined;
    const revealedWebhookSecret =
        typeof typedFlash?.revealed_webhook_secret === 'string' && typedFlash.revealed_webhook_secret.length > 0
            ? typedFlash.revealed_webhook_secret
            : null;

    const [dismissedSecret, setDismissedSecret] = useState<string | null>(null);
    const [copiedKey, setCopiedKey] = useState<string | null>(null);
    const [editingInbox, setEditingInbox] = useState<Inbox | null>(null);
    const [replaceConfig, setReplaceConfig] = useState(false);
    const [busyAction, setBusyAction] = useState<{ uuid: string; action: 'toggle' | 'rotate' | 'delete' } | null>(null);
    const [confirmingRotateUuid, setConfirmingRotateUuid] = useState<string | null>(null);
    const [confirmingDeleteUuid, setConfirmingDeleteUuid] = useState<string | null>(null);

    const form = useForm<InboxFormState>(INITIAL_FORM_STATE);
    const activeFilter = getActiveFilter(url);
    const activeEditingInbox =
        editingInbox ? (inboxes.find((item) => item.uuid === editingInbox.uuid) ?? null) : null;
    const isEditing = activeEditingInbox !== null;
    const visibleRevealedSecret =
        revealedWebhookSecret !== null && revealedWebhookSecret !== dismissedSecret ? revealedWebhookSecret : null;
    const copyTimerRef = useRef<number | null>(null);

    useEffect(() => {
        return () => {
            if (copyTimerRef.current !== null) {
                window.clearTimeout(copyTimerRef.current);
                copyTimerRef.current = null;
            }
        };
    }, []);

    async function handleCopy(key: string, value: string) {
        try {
            await navigator.clipboard.writeText(value);
            setCopiedKey(key);
            if (copyTimerRef.current !== null) {
                window.clearTimeout(copyTimerRef.current);
            }
            copyTimerRef.current = window.setTimeout(() => {
                copyTimerRef.current = null;
                setCopiedKey((current) => (current === key ? null : current));
            }, 2000);
        } catch {
            // Clipboard access may be unavailable in restricted contexts; keep UI responsive.
        }
    }

    function startCreateMode() {
        setEditingInbox(null);
        setReplaceConfig(false);
        form.clearErrors();
        form.setData(INITIAL_FORM_STATE);
    }

    function startEditMode(inbox: Inbox) {
        setEditingInbox(inbox);
        setReplaceConfig(false);
        setConfirmingDeleteUuid(null);
        setConfirmingRotateUuid(null);
        form.clearErrors();
        form.setData({
            name: inbox.name,
            channel: inbox.channel,
            category: inbox.category,
            is_active: inbox.is_active,
            from_address: inbox.from_address ?? '',
            from_name_template: inbox.from_name_template ?? '',
            reply_to_address: inbox.reply_to_address ?? '',
            phone_number_id: inbox.whatsapp_config?.phone_number_id ?? '',
            waba_id: inbox.whatsapp_config?.waba_id ?? '',
            api_version: inbox.whatsapp_config?.api_version ?? '',
            access_token: '',
            verify_token: '',
            app_secret: '',
            config: '',
        });
    }

    function handleSubmit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        form.clearErrors();

        const isWhatsAppChannel = form.data.channel === 'whatsapp';
        const shouldSendRawConfig =
            !isWhatsAppChannel && (isEditing ? replaceConfig : form.data.config.trim().length > 0);
        let parsedConfig: Record<string, unknown> | undefined;

        if (shouldSendRawConfig) {
            const parsed = parseConfigJsonObject(form.data.config);
            if (!parsed.ok) {
                form.setError('config', parsed.error);
                return;
            }
            parsedConfig = parsed.value;
        }

        if (isEditing && activeEditingInbox) {
            const updatePayload: Record<string, unknown> = {
                name: form.data.name,
                channel: form.data.channel,
                category: trimToNull(form.data.category),
                is_active: form.data.is_active,
            };

            if (form.data.channel === 'email') {
                updatePayload.from_address = trimToNull(form.data.from_address);
                updatePayload.from_name_template = trimToNull(form.data.from_name_template);
                updatePayload.reply_to_address = trimToNull(form.data.reply_to_address);
            }

            if (isWhatsAppChannel) {
                const switchedToWhatsApp = activeEditingInbox.channel !== 'whatsapp';
                if (switchedToWhatsApp || hasWhatsAppConfigChanges(form.data, activeEditingInbox.whatsapp_config)) {
                    // Omit blank secrets so existing encrypted WhatsApp secrets are preserved on edit.
                    updatePayload.config = buildWhatsAppUpdateConfig(form.data);
                }
            } else if (replaceConfig && parsedConfig !== undefined) {
                // Omit config completely when the user is not replacing it so existing encrypted_config is preserved.
                updatePayload.config = parsedConfig;
            }

            form.transform(() => updatePayload as unknown as InboxFormState);
            form.put(`/inboxes/${activeEditingInbox.uuid}`, {
                preserveScroll: true,
                onSuccess: () => {
                    startCreateMode();
                },
            });
            return;
        }

        const createPayload: Record<string, unknown> = {
            name: form.data.name,
            channel: form.data.channel,
            category: trimToNull(form.data.category),
            is_active: form.data.is_active,
        };

        if (form.data.channel === 'email') {
            createPayload.from_address = trimToNull(form.data.from_address);
            createPayload.from_name_template = trimToNull(form.data.from_name_template);
            createPayload.reply_to_address = trimToNull(form.data.reply_to_address);
        }

        if (isWhatsAppChannel) {
            createPayload.config = buildWhatsAppCreateConfig(form.data);
        } else if (parsedConfig !== undefined) {
            createPayload.config = parsedConfig;
        }

        form.transform(() => createPayload as unknown as InboxFormState);
        form.post('/inboxes', {
            preserveScroll: true,
            onSuccess: () => {
                startCreateMode();
            },
        });
    }

    function handleToggleInbox(inbox: Inbox) {
        if (busyAction !== null) {
            return;
        }

        setConfirmingDeleteUuid(null);
        setConfirmingRotateUuid(null);

        router.post(
            `/inboxes/${inbox.uuid}/toggle`,
            {},
            {
                preserveScroll: true,
                onStart: () => setBusyAction({ uuid: inbox.uuid, action: 'toggle' }),
                onSuccess: () => {
                    if (activeEditingInbox?.uuid === inbox.uuid) {
                        form.setData('is_active', !inbox.is_active);
                    }
                },
                onFinish: () => setBusyAction(null),
            },
        );
    }

    function handleRotateSecret(inbox: Inbox) {
        if (busyAction !== null) {
            return;
        }

        setConfirmingRotateUuid(null);
        setConfirmingDeleteUuid(null);

        router.post(
            `/inboxes/${inbox.uuid}/rotate-secret`,
            {},
            {
                preserveScroll: true,
                onStart: () => setBusyAction({ uuid: inbox.uuid, action: 'rotate' }),
                onFinish: () => setBusyAction(null),
            },
        );
    }

    function handleSoftDelete(inbox: Inbox) {
        if (busyAction !== null) {
            return;
        }

        setConfirmingDeleteUuid(null);
        setConfirmingRotateUuid(null);

        router.delete(`/inboxes/${inbox.uuid}`, {
            preserveScroll: true,
            onStart: () => setBusyAction({ uuid: inbox.uuid, action: 'delete' }),
            onFinish: () => {
                setBusyAction(null);
                if (activeEditingInbox?.uuid === inbox.uuid) {
                    startCreateMode();
                }
            },
        });
    }

    const nameError = getFieldError(form.errors, 'name');
    const channelError = getFieldError(form.errors, 'channel');
    const categoryError = getFieldError(form.errors, 'category');
    const isActiveError = getFieldError(form.errors, 'is_active');
    const fromAddressError = getFieldError(form.errors, 'from_address');
    const fromNameTemplateError = getFieldError(form.errors, 'from_name_template');
    const replyToAddressError = getFieldError(form.errors, 'reply_to_address');
    const phoneNumberIdError = getFieldError(form.errors, 'phone_number_id');
    const wabaIdError = getFieldError(form.errors, 'waba_id');
    const apiVersionError = getFieldError(form.errors, 'api_version');
    const accessTokenError = getFieldError(form.errors, 'access_token');
    const verifyTokenError = getFieldError(form.errors, 'verify_token');
    const appSecretError = getFieldError(form.errors, 'app_secret');
    const configError = getFieldError(form.errors, 'config');
    const uncapturedErrors = getUncapturedErrors(form.errors);

    const tenantName = activeTenant?.name ?? 'Active workspace';

    return (
        <AppLayout title={activeTenant ? `Inboxes · ${activeTenant.name}` : 'Inboxes'}>
            <div className="flex flex-col gap-6">
                <section className="flex flex-col justify-between gap-4 sm:flex-row sm:items-end">
                    <div className="flex flex-col gap-1">
                        <p className="text-xs font-medium tracking-wide text-muted-foreground uppercase">Channels</p>
                        <h1 className="text-2xl font-semibold tracking-tight text-foreground">Inboxes</h1>
                        <p className="text-sm text-muted-foreground">
                            Manage channel connections, email sender identities, and webhook credentials for{' '}
                            <span className="font-medium text-foreground">{tenantName}</span>.
                        </p>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                        <div
                            role="group"
                            aria-label="Filter inboxes by status"
                            className="inline-flex items-center rounded-md border border-border bg-card p-0.5"
                        >
                            {(
                                [
                                    { key: 'all', label: 'All', href: '/inboxes' },
                                    { key: 'active', label: 'Active', href: '/inboxes?active=true' },
                                    { key: 'inactive', label: 'Inactive', href: '/inboxes?active=false' },
                                ] as const
                            ).map((item) => {
                                const selected = activeFilter === item.key;

                                return (
                                    <Link
                                        key={item.key}
                                        href={item.href}
                                        preserveScroll
                                        className={cn(
                                            'rounded-sm px-2.5 py-1 text-xs font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring',
                                            selected
                                                ? 'bg-primary text-primary-foreground'
                                                : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                                        )}
                                    >
                                        {item.label}
                                    </Link>
                                );
                            })}
                        </div>

                        <Button
                            type="button"
                            variant={isEditing ? 'outline' : 'secondary'}
                            size="sm"
                            onClick={startCreateMode}
                            className="gap-1.5"
                        >
                            <Plus className="size-3.5" aria-hidden="true" />
                            <span>New inbox</span>
                        </Button>
                    </div>
                </section>

                {typeof status === 'string' && status.length > 0 ? (
                    <div
                        role="status"
                        className="rounded-lg border border-border bg-muted px-4 py-3 text-sm text-foreground"
                    >
                        {status}
                    </div>
                ) : null}

                {visibleRevealedSecret ? (
                    <Card role="status" aria-live="polite" className="border-primary/40 bg-primary/5 py-4">
                        <CardHeader className="pb-2">
                            <div className="flex items-start justify-between gap-4">
                                <div className="flex flex-col gap-1">
                                    <CardTitle className="flex items-center gap-2 text-base">
                                        <KeyRound className="size-4 text-primary" aria-hidden="true" />
                                        <span>One-time webhook secret</span>
                                    </CardTitle>
                                    <CardDescription>
                                        Copy and store this webhook secret now. For security, it will not be shown again
                                        unless you rotate it.
                                    </CardDescription>
                                </div>
                                <Button
                                    type="button"
                                    variant="ghost"
                                    size="icon-sm"
                                    aria-label="Dismiss revealed webhook secret"
                                    onClick={() => setDismissedSecret(visibleRevealedSecret)}
                                >
                                    <X className="size-4" aria-hidden="true" />
                                </Button>
                            </div>
                        </CardHeader>
                        <CardContent>
                            <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
                                <Input
                                    readOnly
                                    value={visibleRevealedSecret}
                                    aria-label="Revealed webhook secret"
                                    className="bg-background font-mono text-xs"
                                />
                                <Button
                                    type="button"
                                    variant="default"
                                    size="sm"
                                    className="shrink-0 gap-1.5"
                                    onClick={() => void handleCopy('revealed-secret', visibleRevealedSecret)}
                                >
                                    {copiedKey === 'revealed-secret' ? (
                                        <>
                                            <Check className="size-3.5" aria-hidden="true" />
                                            <span>Copied</span>
                                        </>
                                    ) : (
                                        <>
                                            <Copy className="size-3.5" aria-hidden="true" />
                                            <span>Copy secret</span>
                                        </>
                                    )}
                                </Button>
                            </div>
                        </CardContent>
                    </Card>
                ) : null}

                <div className="grid gap-6 lg:grid-cols-12 lg:items-start">
                    <section aria-label="Tenant inboxes" className="flex flex-col gap-4 lg:col-span-7">
                        {inboxes.length === 0 ? (
                            <Card>
                                <CardContent className="flex flex-col items-center justify-center gap-3 py-10 text-center">
                                    <div className="flex size-10 items-center justify-center rounded-full bg-muted text-muted-foreground">
                                        <InboxIcon className="size-5" aria-hidden="true" />
                                    </div>
                                    <div className="flex flex-col gap-1">
                                        <p className="text-sm font-medium text-foreground">
                                            {activeFilter === 'all'
                                                ? 'No inboxes configured yet'
                                                : `No ${activeFilter} inboxes found`}
                                        </p>
                                        <p className="text-xs text-muted-foreground">
                                            {activeFilter === 'all'
                                                ? 'Create your first channel inbox using the form to generate a webhook URL and secret.'
                                                : 'Switch the status filter or create a new inbox.'}
                                        </p>
                                    </div>
                                    {activeFilter !== 'all' ? (
                                        <Button asChild variant="outline" size="sm">
                                            <Link href="/inboxes">Show all inboxes</Link>
                                        </Button>
                                    ) : null}
                                </CardContent>
                            </Card>
                        ) : (
                            inboxes.map((inbox) => {
                                const ChannelIcon = CHANNEL_ICONS[inbox.channel] ?? InboxIcon;
                                const webhookUrl = getInboxWebhookUrl(inbox, activeTenant?.uuid);
                                const isBeingEdited = activeEditingInbox?.uuid === inbox.uuid;
                                const isRowBusy = busyAction?.uuid === inbox.uuid;
                                const isToggling = isRowBusy && busyAction?.action === 'toggle';
                                const isRotating = isRowBusy && busyAction?.action === 'rotate';
                                const isDeleting = isRowBusy && busyAction?.action === 'delete';

                                return (
                                    <Card
                                        key={inbox.uuid}
                                        className={cn(isBeingEdited && 'border-primary ring-1 ring-primary/30')}
                                    >
                                        <CardHeader className="border-b border-border">
                                            <div className="flex min-w-0 items-start gap-3">
                                                <div className="flex size-9 shrink-0 items-center justify-center rounded-lg border border-border bg-muted text-foreground">
                                                    <ChannelIcon className="size-4" aria-hidden="true" />
                                                </div>
                                                <div className="flex min-w-0 flex-col gap-1">
                                                    <CardTitle className="flex flex-wrap items-center gap-2 text-base">
                                                        <span className="truncate">{inbox.name}</span>
                                                    </CardTitle>
                                                    <CardDescription className="flex flex-wrap items-center gap-2 text-xs">
                                                        <span>{CHANNEL_LABELS[inbox.channel] ?? inbox.channel}</span>
                                                        <span aria-hidden="true">·</span>
                                                        <span className="capitalize">{inbox.category}</span>
                                                    </CardDescription>
                                                </div>
                                            </div>

                                            <CardAction className="flex flex-wrap items-center justify-end gap-1.5">
                                                <Badge variant={inbox.is_active ? 'default' : 'secondary'}>
                                                    {inbox.is_active ? 'Active' : 'Inactive'}
                                                </Badge>
                                                <Badge variant="outline" className="gap-1">
                                                    {inbox.has_secret ? (
                                                        <>
                                                            <ShieldCheck
                                                                className="size-3 text-primary"
                                                                aria-hidden="true"
                                                            />
                                                            <span>Secret configured</span>
                                                        </>
                                                    ) : (
                                                        <>
                                                            <EyeOff
                                                                className="size-3 text-muted-foreground"
                                                                aria-hidden="true"
                                                            />
                                                            <span>No secret</span>
                                                        </>
                                                    )}
                                                </Badge>
                                            </CardAction>
                                        </CardHeader>

                                        <CardContent className="flex flex-col gap-4">
                                            <div className="flex flex-col gap-1.5">
                                                <Label
                                                    htmlFor={`webhook-url-${inbox.uuid}`}
                                                    className="text-xs text-muted-foreground"
                                                >
                                                    Webhook URL (read-only)
                                                </Label>
                                                <div className="flex items-center gap-2">
                                                    <Input
                                                        id={`webhook-url-${inbox.uuid}`}
                                                        readOnly
                                                        value={webhookUrl}
                                                        className="bg-muted/40 font-mono text-xs"
                                                    />
                                                    <Button
                                                        type="button"
                                                        variant="outline"
                                                        size="sm"
                                                        aria-label={`Copy webhook URL for ${inbox.name}`}
                                                        onClick={() =>
                                                            void handleCopy(`webhook-${inbox.uuid}`, webhookUrl)
                                                        }
                                                        className="shrink-0 gap-1.5"
                                                    >
                                                        {copiedKey === `webhook-${inbox.uuid}` ? (
                                                            <>
                                                                <Check className="size-3.5" aria-hidden="true" />
                                                                <span>Copied</span>
                                                            </>
                                                        ) : (
                                                            <>
                                                                <Copy className="size-3.5" aria-hidden="true" />
                                                                <span>Copy</span>
                                                            </>
                                                        )}
                                                    </Button>
                                                </div>
                                            </div>

                                            {inbox.channel === 'email' ? (
                                                <dl className="grid gap-3 rounded-lg border border-border bg-muted/30 p-3 text-xs sm:grid-cols-3">
                                                    <div className="flex flex-col gap-0.5">
                                                        <dt className="font-medium text-muted-foreground">
                                                            From address
                                                        </dt>
                                                        <dd className="truncate text-foreground">
                                                            {inbox.from_address ?? 'Not set'}
                                                        </dd>
                                                    </div>
                                                    <div className="flex flex-col gap-0.5">
                                                        <dt className="font-medium text-muted-foreground">
                                                            From name template
                                                        </dt>
                                                        <dd className="truncate text-foreground">
                                                            {inbox.from_name_template ?? 'Default'}
                                                        </dd>
                                                    </div>
                                                    <div className="flex flex-col gap-0.5">
                                                        <dt className="font-medium text-muted-foreground">Reply-to</dt>
                                                        <dd className="truncate text-foreground">
                                                            {inbox.reply_to_address ?? 'Not set'}
                                                        </dd>
                                                    </div>
                                                </dl>
                                            ) : null}

                                            {inbox.channel === 'whatsapp' ? (
                                                <div className="flex flex-col gap-3 rounded-lg border border-border bg-muted/30 p-3 text-xs">
                                                    <dl className="grid gap-3 sm:grid-cols-3">
                                                        <div className="flex flex-col gap-0.5">
                                                            <dt className="font-medium text-muted-foreground">
                                                                Phone Number ID
                                                            </dt>
                                                            <dd className="truncate font-mono text-foreground">
                                                                {inbox.whatsapp_config?.phone_number_id || 'Not set'}
                                                            </dd>
                                                        </div>
                                                        <div className="flex flex-col gap-0.5">
                                                            <dt className="font-medium text-muted-foreground">
                                                                WABA ID
                                                            </dt>
                                                            <dd className="truncate font-mono text-foreground">
                                                                {inbox.whatsapp_config?.waba_id || 'Not set'}
                                                            </dd>
                                                        </div>
                                                        <div className="flex flex-col gap-0.5">
                                                            <dt className="font-medium text-muted-foreground">
                                                                API Version
                                                            </dt>
                                                            <dd className="truncate font-mono text-foreground">
                                                                {inbox.whatsapp_config?.api_version || '—'}
                                                            </dd>
                                                        </div>
                                                    </dl>

                                                    <div className="flex flex-wrap items-center gap-2 border-t border-border/70 pt-2">
                                                        <span className="font-medium text-muted-foreground">
                                                            Access token:
                                                        </span>
                                                        <SecretPresenceBadge
                                                            configured={Boolean(
                                                                inbox.whatsapp_config?.has_access_token,
                                                            )}
                                                        />
                                                        <span className="font-medium text-muted-foreground">
                                                            Verify token:
                                                        </span>
                                                        <SecretPresenceBadge
                                                            configured={Boolean(
                                                                inbox.whatsapp_config?.has_verify_token,
                                                            )}
                                                        />
                                                        <span className="font-medium text-muted-foreground">
                                                            App secret:
                                                        </span>
                                                        <SecretPresenceBadge
                                                            configured={Boolean(inbox.whatsapp_config?.has_app_secret)}
                                                            optional
                                                        />
                                                    </div>
                                                </div>
                                            ) : null}

                                            {confirmingRotateUuid === inbox.uuid ? (
                                                <div
                                                    role="alert"
                                                    className="flex flex-col justify-between gap-3 rounded-lg border border-border bg-muted p-3 sm:flex-row sm:items-center"
                                                >
                                                    <p className="text-xs text-foreground">
                                                        Rotating generates a new webhook secret and immediately
                                                        invalidates the previous secret.
                                                    </p>
                                                    <div className="flex shrink-0 items-center gap-2">
                                                        <Button
                                                            type="button"
                                                            variant="outline"
                                                            size="xs"
                                                            onClick={() => setConfirmingRotateUuid(null)}
                                                            disabled={isRowBusy}
                                                        >
                                                            Cancel
                                                        </Button>
                                                        <Button
                                                            type="button"
                                                            variant="default"
                                                            size="xs"
                                                            onClick={() => handleRotateSecret(inbox)}
                                                            disabled={isRowBusy}
                                                        >
                                                            {isRotating ? 'Rotating...' : 'Confirm rotate'}
                                                        </Button>
                                                    </div>
                                                </div>
                                            ) : null}

                                            {confirmingDeleteUuid === inbox.uuid ? (
                                                <div
                                                    role="alert"
                                                    className="flex flex-col justify-between gap-3 rounded-lg border border-destructive/40 bg-destructive/10 p-3 sm:flex-row sm:items-center"
                                                >
                                                    <p className="text-xs text-foreground">
                                                        Soft-delete this inbox? Conversation history is preserved, and
                                                        the inbox will be hidden from active lists.
                                                    </p>
                                                    <div className="flex shrink-0 items-center gap-2">
                                                        <Button
                                                            type="button"
                                                            variant="outline"
                                                            size="xs"
                                                            onClick={() => setConfirmingDeleteUuid(null)}
                                                            disabled={isRowBusy}
                                                        >
                                                            Cancel
                                                        </Button>
                                                        <Button
                                                            type="button"
                                                            variant="destructive"
                                                            size="xs"
                                                            onClick={() => handleSoftDelete(inbox)}
                                                            disabled={isRowBusy}
                                                        >
                                                            {isDeleting ? 'Deleting...' : 'Confirm delete'}
                                                        </Button>
                                                    </div>
                                                </div>
                                            ) : null}
                                        </CardContent>

                                        <CardFooter className="flex flex-wrap items-center justify-between gap-2 border-t border-border">
                                            <span className="font-mono text-[11px] text-muted-foreground">
                                                {inbox.uuid}
                                            </span>

                                            <div className="flex flex-wrap items-center gap-2">
                                                <Button
                                                    type="button"
                                                    variant="outline"
                                                    size="sm"
                                                    onClick={() => startEditMode(inbox)}
                                                    disabled={isRowBusy}
                                                    className="gap-1.5"
                                                >
                                                    <Pencil className="size-3.5" aria-hidden="true" />
                                                    <span>Edit</span>
                                                </Button>

                                                <Button
                                                    type="button"
                                                    variant="outline"
                                                    size="sm"
                                                    onClick={() => handleToggleInbox(inbox)}
                                                    disabled={busyAction !== null}
                                                    className="gap-1.5"
                                                >
                                                    {isToggling ? (
                                                        <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
                                                    ) : (
                                                        <Power className="size-3.5" aria-hidden="true" />
                                                    )}
                                                    <span>{inbox.is_active ? 'Deactivate' : 'Activate'}</span>
                                                </Button>

                                                <Button
                                                    type="button"
                                                    variant="outline"
                                                    size="sm"
                                                    onClick={() => {
                                                        setConfirmingDeleteUuid(null);
                                                        setConfirmingRotateUuid((current) =>
                                                            current === inbox.uuid ? null : inbox.uuid,
                                                        );
                                                    }}
                                                    disabled={busyAction !== null}
                                                    className="gap-1.5"
                                                >
                                                    <RefreshCw className="size-3.5" aria-hidden="true" />
                                                    <span>Rotate secret</span>
                                                </Button>

                                                <Button
                                                    type="button"
                                                    variant="outline"
                                                    size="sm"
                                                    onClick={() => {
                                                        setConfirmingRotateUuid(null);
                                                        setConfirmingDeleteUuid((current) =>
                                                            current === inbox.uuid ? null : inbox.uuid,
                                                        );
                                                    }}
                                                    disabled={busyAction !== null}
                                                    className="gap-1.5 text-destructive hover:bg-destructive/10 hover:text-destructive"
                                                >
                                                    <Trash2 className="size-3.5" aria-hidden="true" />
                                                    <span>Delete</span>
                                                </Button>
                                            </div>
                                        </CardFooter>
                                    </Card>
                                );
                            })
                        )}
                    </section>

                    <section aria-label={isEditing ? 'Edit inbox' : 'Create inbox'} className="lg:col-span-5">
                        <Card>
                            <CardHeader className="border-b border-border">
                                <div className="flex items-start justify-between gap-2">
                                    <div className="flex flex-col gap-1">
                                        <CardTitle className="text-base">
                                            {isEditing ? `Edit inbox: ${activeEditingInbox.name}` : 'Create inbox'}
                                        </CardTitle>
                                        <CardDescription>
                                            {isEditing
                                                ? 'Update inbox metadata and channel settings. Encrypted configuration and stored secrets are kept intact unless replaced.'
                                                : 'Configure a new channel inbox. A webhook secret will be generated and shown once.'}
                                        </CardDescription>
                                    </div>

                                    {isEditing ? (
                                        <Button type="button" variant="ghost" size="sm" onClick={startCreateMode}>
                                            Cancel
                                        </Button>
                                    ) : null}
                                </div>
                            </CardHeader>

                            <CardContent>
                                <form onSubmit={handleSubmit} className="flex flex-col gap-4" noValidate>
                                    {form.hasErrors ? (
                                        <div
                                            role="alert"
                                            className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
                                        >
                                            <p className="font-medium">
                                                Please review the highlighted fields before submitting.
                                            </p>
                                            {uncapturedErrors.length > 0 ? (
                                                <ul className="mt-1 list-disc pl-4">
                                                    {uncapturedErrors.map((errMsg, index) => (
                                                        <li key={index}>{errMsg}</li>
                                                    ))}
                                                </ul>
                                            ) : null}
                                        </div>
                                    ) : null}

                                    <div className="flex flex-col gap-1.5">
                                        <Label htmlFor="inbox-name">Name</Label>
                                        <Input
                                            id="inbox-name"
                                            name="name"
                                            type="text"
                                            required
                                            maxLength={255}
                                            value={form.data.name}
                                            onChange={(e) => form.setData('name', e.target.value)}
                                            aria-invalid={Boolean(nameError)}
                                            aria-describedby={nameError ? 'inbox-name-error' : undefined}
                                            placeholder="Support Email"
                                        />
                                        <FieldError id="inbox-name-error" message={nameError} />
                                    </div>

                                    <div className="grid gap-4 sm:grid-cols-2">
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="inbox-channel">Channel</Label>
                                            <select
                                                id="inbox-channel"
                                                name="channel"
                                                value={form.data.channel}
                                                onChange={(e) => {
                                                    form.clearErrors(
                                                        'channel',
                                                        'from_address',
                                                        'reply_to_address',
                                                        'phone_number_id',
                                                        'waba_id',
                                                        'api_version',
                                                        'access_token',
                                                        'verify_token',
                                                        'app_secret',
                                                        'config',
                                                    );
                                                    form.setData('channel', e.target.value as InboxChannel);
                                                }}
                                                aria-invalid={Boolean(channelError)}
                                                aria-describedby={channelError ? 'inbox-channel-error' : undefined}
                                                className={SELECT_CLASS_NAME}
                                            >
                                                {INBOX_CHANNELS.map((channel) => (
                                                    <option key={channel} value={channel}>
                                                        {CHANNEL_LABELS[channel]}
                                                    </option>
                                                ))}
                                            </select>
                                            <FieldError id="inbox-channel-error" message={channelError} />
                                        </div>

                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="inbox-category">Category</Label>
                                            <Input
                                                id="inbox-category"
                                                name="category"
                                                type="text"
                                                maxLength={100}
                                                value={form.data.category}
                                                onChange={(e) => form.setData('category', e.target.value)}
                                                aria-invalid={Boolean(categoryError)}
                                                aria-describedby={categoryError ? 'inbox-category-error' : undefined}
                                                placeholder="general"
                                            />
                                            <FieldError id="inbox-category-error" message={categoryError} />
                                        </div>
                                    </div>

                                    <div className="flex flex-col gap-1.5">
                                        <div className="flex items-center gap-2">
                                            <input
                                                id="inbox-is-active"
                                                name="is_active"
                                                type="checkbox"
                                                checked={form.data.is_active}
                                                onChange={(e) => form.setData('is_active', e.target.checked)}
                                                aria-invalid={Boolean(isActiveError)}
                                                className="size-4 rounded border-input accent-primary focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                                            />
                                            <Label htmlFor="inbox-is-active" className="font-normal">
                                                Active inbox
                                            </Label>
                                        </div>
                                        <FieldError id="inbox-is-active-error" message={isActiveError} />
                                    </div>

                                    {form.data.channel === 'email' ? (
                                        <div className="flex flex-col gap-3 rounded-lg border border-border bg-muted/30 p-3">
                                            <p className="text-xs font-medium text-foreground">
                                                Email channel settings
                                            </p>

                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="inbox-from-address">From address</Label>
                                                <Input
                                                    id="inbox-from-address"
                                                    name="from_address"
                                                    type="email"
                                                    value={form.data.from_address}
                                                    onChange={(e) => form.setData('from_address', e.target.value)}
                                                    aria-invalid={Boolean(fromAddressError)}
                                                    aria-describedby={
                                                        fromAddressError ? 'inbox-from-address-error' : undefined
                                                    }
                                                    placeholder="support@company.com"
                                                />
                                                <FieldError id="inbox-from-address-error" message={fromAddressError} />
                                            </div>

                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="inbox-from-name-template">From name template</Label>
                                                <Input
                                                    id="inbox-from-name-template"
                                                    name="from_name_template"
                                                    type="text"
                                                    value={form.data.from_name_template}
                                                    onChange={(e) => form.setData('from_name_template', e.target.value)}
                                                    aria-invalid={Boolean(fromNameTemplateError)}
                                                    aria-describedby={
                                                        fromNameTemplateError
                                                            ? 'inbox-from-name-template-error'
                                                            : undefined
                                                    }
                                                    placeholder="{{agent.name}} | Support"
                                                />
                                                <FieldError
                                                    id="inbox-from-name-template-error"
                                                    message={fromNameTemplateError}
                                                />
                                            </div>

                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="inbox-reply-to-address">Reply-to address</Label>
                                                <Input
                                                    id="inbox-reply-to-address"
                                                    name="reply_to_address"
                                                    type="email"
                                                    value={form.data.reply_to_address}
                                                    onChange={(e) => form.setData('reply_to_address', e.target.value)}
                                                    aria-invalid={Boolean(replyToAddressError)}
                                                    aria-describedby={
                                                        replyToAddressError ? 'inbox-reply-to-address-error' : undefined
                                                    }
                                                    placeholder="reply@company.com"
                                                />
                                                <FieldError
                                                    id="inbox-reply-to-address-error"
                                                    message={replyToAddressError}
                                                />
                                            </div>
                                        </div>
                                    ) : null}

                                    {form.data.channel === 'whatsapp' ? (
                                        <div className="flex flex-col gap-3 rounded-lg border border-border bg-muted/30 p-3">
                                            <div className="flex flex-col gap-1">
                                                <p className="text-xs font-medium text-foreground">
                                                    WhatsApp Cloud API settings
                                                </p>
                                                <p className="text-xs text-muted-foreground">
                                                    Existing secrets remain hidden. Leave a secret field blank on edit
                                                    to preserve its stored encrypted value.
                                                </p>
                                            </div>

                                            {isEditing && activeEditingInbox ? (
                                                <div className="flex flex-col gap-1.5">
                                                    <Label
                                                        htmlFor="inbox-wa-webhook-url"
                                                        className="text-xs text-muted-foreground"
                                                    >
                                                        WhatsApp webhook URL (read-only)
                                                    </Label>
                                                    <div className="flex items-center gap-2">
                                                        <Input
                                                            id="inbox-wa-webhook-url"
                                                            readOnly
                                                            value={
                                                                activeTenant?.uuid
                                                                    ? `/webhooks/whatsapp/${activeTenant.uuid}/${activeEditingInbox.uuid}`
                                                                    : activeEditingInbox.webhook_url
                                                            }
                                                            className="bg-background font-mono text-xs"
                                                        />
                                                        <Button
                                                            type="button"
                                                            variant="outline"
                                                            size="sm"
                                                            aria-label="Copy WhatsApp webhook URL"
                                                            onClick={() =>
                                                                void handleCopy(
                                                                    'form-wa-webhook',
                                                                    activeTenant?.uuid
                                                                        ? `/webhooks/whatsapp/${activeTenant.uuid}/${activeEditingInbox.uuid}`
                                                                        : activeEditingInbox.webhook_url,
                                                                )
                                                            }
                                                            className="shrink-0 gap-1.5"
                                                        >
                                                            {copiedKey === 'form-wa-webhook' ? (
                                                                <>
                                                                    <Check className="size-3.5" aria-hidden="true" />
                                                                    <span>Copied</span>
                                                                </>
                                                            ) : (
                                                                <>
                                                                    <Copy className="size-3.5" aria-hidden="true" />
                                                                    <span>Copy</span>
                                                                </>
                                                            )}
                                                        </Button>
                                                    </div>
                                                </div>
                                            ) : (
                                                <p className="rounded-md border border-border bg-background px-2.5 py-2 font-mono text-[11px] text-muted-foreground">
                                                    Webhook URL:{' '}
                                                    {`/webhooks/whatsapp/${activeTenant?.uuid ?? '{tenant_uuid}'}/{inbox_uuid}`}
                                                </p>
                                            )}

                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="inbox-wa-phone-number-id">Phone Number ID</Label>
                                                <Input
                                                    id="inbox-wa-phone-number-id"
                                                    name="phone_number_id"
                                                    type="text"
                                                    required
                                                    maxLength={255}
                                                    value={form.data.phone_number_id}
                                                    onChange={(e) => form.setData('phone_number_id', e.target.value)}
                                                    aria-invalid={Boolean(phoneNumberIdError)}
                                                    aria-describedby={
                                                        phoneNumberIdError
                                                            ? 'inbox-wa-phone-number-id-error'
                                                            : undefined
                                                    }
                                                    placeholder="109876543210"
                                                    className="font-mono text-xs"
                                                />
                                                <FieldError
                                                    id="inbox-wa-phone-number-id-error"
                                                    message={phoneNumberIdError}
                                                />
                                            </div>

                                            <div className="grid gap-3 sm:grid-cols-2">
                                                <div className="flex flex-col gap-1.5">
                                                    <Label htmlFor="inbox-wa-waba-id">WABA ID (optional)</Label>
                                                    <Input
                                                        id="inbox-wa-waba-id"
                                                        name="waba_id"
                                                        type="text"
                                                        maxLength={255}
                                                        value={form.data.waba_id}
                                                        onChange={(e) => form.setData('waba_id', e.target.value)}
                                                        aria-invalid={Boolean(wabaIdError)}
                                                        aria-describedby={
                                                            wabaIdError ? 'inbox-wa-waba-id-error' : undefined
                                                        }
                                                        placeholder="209876543210"
                                                        className="font-mono text-xs"
                                                    />
                                                    <FieldError id="inbox-wa-waba-id-error" message={wabaIdError} />
                                                </div>

                                                <div className="flex flex-col gap-1.5">
                                                    <Label htmlFor="inbox-wa-api-version">API Version</Label>
                                                    <Input
                                                        id="inbox-wa-api-version"
                                                        name="api_version"
                                                        type="text"
                                                        maxLength={32}
                                                        value={form.data.api_version}
                                                        onChange={(e) => form.setData('api_version', e.target.value)}
                                                        aria-invalid={Boolean(apiVersionError)}
                                                        aria-describedby={
                                                            apiVersionError ? 'inbox-wa-api-version-error' : undefined
                                                        }
                                                        placeholder="v21.0"
                                                        className="font-mono text-xs"
                                                    />
                                                    <FieldError
                                                        id="inbox-wa-api-version-error"
                                                        message={apiVersionError}
                                                    />
                                                </div>
                                            </div>

                                            <div className="flex flex-col gap-1.5">
                                                <div className="flex items-center justify-between gap-2">
                                                    <Label htmlFor="inbox-wa-access-token">Access Token</Label>
                                                    {isEditing && activeEditingInbox?.channel === 'whatsapp' ? (
                                                        <SecretPresenceBadge
                                                            configured={Boolean(
                                                                activeEditingInbox.whatsapp_config?.has_access_token,
                                                            )}
                                                        />
                                                    ) : null}
                                                </div>
                                                <Input
                                                    id="inbox-wa-access-token"
                                                    name="access_token"
                                                    type="password"
                                                    autoComplete="off"
                                                    required={!isEditing || activeEditingInbox?.channel !== 'whatsapp'}
                                                    maxLength={4096}
                                                    value={form.data.access_token}
                                                    onChange={(e) => form.setData('access_token', e.target.value)}
                                                    aria-invalid={Boolean(accessTokenError)}
                                                    aria-describedby={
                                                        accessTokenError ? 'inbox-wa-access-token-error' : undefined
                                                    }
                                                    placeholder={
                                                        isEditing &&
                                                        activeEditingInbox?.whatsapp_config?.has_access_token
                                                            ? 'Leave blank to keep stored access token'
                                                            : 'EAA...'
                                                    }
                                                    className="font-mono text-xs"
                                                />
                                                <FieldError
                                                    id="inbox-wa-access-token-error"
                                                    message={accessTokenError}
                                                />
                                            </div>

                                            <div className="flex flex-col gap-1.5">
                                                <div className="flex items-center justify-between gap-2">
                                                    <Label htmlFor="inbox-wa-verify-token">Verify Token</Label>
                                                    {isEditing && activeEditingInbox?.channel === 'whatsapp' ? (
                                                        <SecretPresenceBadge
                                                            configured={Boolean(
                                                                activeEditingInbox.whatsapp_config?.has_verify_token,
                                                            )}
                                                        />
                                                    ) : null}
                                                </div>
                                                <Input
                                                    id="inbox-wa-verify-token"
                                                    name="verify_token"
                                                    type="password"
                                                    autoComplete="off"
                                                    required={!isEditing || activeEditingInbox?.channel !== 'whatsapp'}
                                                    maxLength={512}
                                                    value={form.data.verify_token}
                                                    onChange={(e) => form.setData('verify_token', e.target.value)}
                                                    aria-invalid={Boolean(verifyTokenError)}
                                                    aria-describedby={
                                                        verifyTokenError ? 'inbox-wa-verify-token-error' : undefined
                                                    }
                                                    placeholder={
                                                        isEditing &&
                                                        activeEditingInbox?.whatsapp_config?.has_verify_token
                                                            ? 'Leave blank to keep stored verify token'
                                                            : 'Enter webhook verify token'
                                                    }
                                                    className="font-mono text-xs"
                                                />
                                                <FieldError
                                                    id="inbox-wa-verify-token-error"
                                                    message={verifyTokenError}
                                                />
                                            </div>

                                            <div className="flex flex-col gap-1.5">
                                                <div className="flex items-center justify-between gap-2">
                                                    <Label htmlFor="inbox-wa-app-secret">App Secret (optional)</Label>
                                                    {isEditing && activeEditingInbox?.channel === 'whatsapp' ? (
                                                        <SecretPresenceBadge
                                                            configured={Boolean(
                                                                activeEditingInbox.whatsapp_config?.has_app_secret,
                                                            )}
                                                            optional
                                                        />
                                                    ) : null}
                                                </div>
                                                <Input
                                                    id="inbox-wa-app-secret"
                                                    name="app_secret"
                                                    type="password"
                                                    autoComplete="off"
                                                    maxLength={512}
                                                    value={form.data.app_secret}
                                                    onChange={(e) => form.setData('app_secret', e.target.value)}
                                                    aria-invalid={Boolean(appSecretError)}
                                                    aria-describedby={
                                                        appSecretError ? 'inbox-wa-app-secret-error' : undefined
                                                    }
                                                    placeholder={
                                                        isEditing && activeEditingInbox?.whatsapp_config?.has_app_secret
                                                            ? 'Leave blank to keep stored app secret'
                                                            : 'Optional Meta X-Hub-Signature-256 secret'
                                                    }
                                                    className="font-mono text-xs"
                                                />
                                                <FieldError id="inbox-wa-app-secret-error" message={appSecretError} />
                                            </div>
                                        </div>
                                    ) : (
                                        <div className="flex flex-col gap-2 rounded-lg border border-border bg-muted/30 p-3">
                                            {isEditing ? (
                                                <div className="flex items-center gap-2">
                                                    <input
                                                        id="inbox-replace-config"
                                                        type="checkbox"
                                                        checked={replaceConfig}
                                                        onChange={(e) => {
                                                            setReplaceConfig(e.target.checked);
                                                            if (!e.target.checked) {
                                                                form.clearErrors('config');
                                                            }
                                                        }}
                                                        className="size-4 rounded border-input accent-primary focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                                                    />
                                                    <Label
                                                        htmlFor="inbox-replace-config"
                                                        className="text-xs font-medium"
                                                    >
                                                        Replace encrypted channel configuration
                                                    </Label>
                                                </div>
                                            ) : null}

                                            {!isEditing || replaceConfig ? (
                                                <div className="flex flex-col gap-1.5">
                                                    <Label htmlFor="inbox-config">Channel configuration (JSON)</Label>
                                                    <textarea
                                                        id="inbox-config"
                                                        name="config"
                                                        value={form.data.config}
                                                        onChange={(e) => form.setData('config', e.target.value)}
                                                        aria-invalid={Boolean(configError)}
                                                        aria-describedby={
                                                            configError ? 'inbox-config-error' : undefined
                                                        }
                                                        placeholder='{"smtp_host": "smtp.example.com"}'
                                                        className={TEXTAREA_CLASS_NAME}
                                                    />
                                                    <p className="text-xs text-muted-foreground">
                                                        Encrypted at rest with APP_KEY and never returned after saving.
                                                    </p>
                                                    <FieldError id="inbox-config-error" message={configError} />
                                                </div>
                                            ) : (
                                                <p className="text-xs text-muted-foreground">
                                                    Existing encrypted channel configuration is preserved when omitted.
                                                </p>
                                            )}
                                        </div>
                                    )}

                                    <div className="flex items-center justify-end gap-2 pt-1">
                                        {isEditing ? (
                                            <Button
                                                type="button"
                                                variant="outline"
                                                onClick={startCreateMode}
                                                disabled={form.processing}
                                            >
                                                Cancel
                                            </Button>
                                        ) : null}
                                        <Button type="submit" disabled={form.processing} className="gap-1.5">
                                            {form.processing ? (
                                                <>
                                                    <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
                                                    <span>{isEditing ? 'Saving...' : 'Creating...'}</span>
                                                </>
                                            ) : (
                                                <span>{isEditing ? 'Save changes' : 'Create inbox'}</span>
                                            )}
                                        </Button>
                                    </div>
                                </form>
                            </CardContent>
                        </Card>
                    </section>
                </div>
            </div>
        </AppLayout>
    );
}
