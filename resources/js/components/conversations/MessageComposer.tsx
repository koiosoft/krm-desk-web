import { AlertCircle, Clock, Loader2, Lock, Paperclip, Send, ShieldAlert, X } from 'lucide-react';
import {
    useCallback,
    useEffect,
    useId,
    useMemo,
    useRef,
    useState,
    type ChangeEvent,
    type FormEvent,
    type KeyboardEvent,
} from 'react';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { createTranslator } from '@/i18n';
import { getWhatsAppWindowState } from '@/lib/conversation-utils';
import { getRealtimeSocketId, isBrowser, readCsrfHeaders } from '@/lib/realtime';
import { cn } from '@/lib/utils';
import type { Message, MessageDirection } from '@/types';

export type ComposerMode = Extract<MessageDirection, 'outbound' | 'internal_note'>;

export interface MessageComposerProps {
    conversationUuid: string;
    channel?: string;
    messaging_window_expires_at?: string | null;
    locale?: string | null;
    nowMs?: number;
    defaultMode?: ComposerMode;
    disabled?: boolean;
    disabledReason?: string;
    outboundDisabled?: boolean;
    outboundDisabledReason?: string;
    placeholder?: string;
    onMessageCreated?: (message: Message) => void;
    className?: string;
}

type ComposerErrorKind = 'authorization' | 'validation' | 'request';

interface ComposerError {
    kind: ComposerErrorKind;
    message: string;
}

const TYPING_THROTTLE_MS = 2_500;
const TYPING_IDLE_TIMEOUT_MS = 3_000;

const TEXTAREA_CLASS_NAME =
    'min-h-24 w-full min-w-0 resize-y rounded-md border border-input bg-background px-3 py-2 text-sm text-foreground shadow-xs transition-[color,box-shadow] outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-destructive/20 dark:bg-input/30 dark:aria-invalid:ring-destructive/40';

const DEFAULT_FORBIDDEN_MESSAGE = 'An active human agent profile is required to send messages.';

function buildConversationMessagesUrl(conversationUuid: string): string {
    return `/conversations/${encodeURIComponent(conversationUuid)}/messages`;
}

function buildConversationTypingUrl(conversationUuid: string): string {
    return `/conversations/${encodeURIComponent(conversationUuid)}/typing`;
}

function buildMultipartRequestHeaders(): Record<string, string> {
    const headers = readCsrfHeaders();

    const socketId = getRealtimeSocketId();
    if (typeof socketId === 'string' && socketId.trim().length > 0) {
        headers['X-Socket-ID'] = socketId.trim();
    }

    return headers;
}

function buildJsonRequestHeaders(): Record<string, string> {
    return {
        ...buildMultipartRequestHeaders(),
        'Content-Type': 'application/json',
    };
}

function formatAttachmentSize(sizeBytes: number): string {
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

function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function readFirstString(value: unknown): string | null {
    if (typeof value === 'string') {
        const trimmed = value.trim();
        return trimmed.length > 0 ? trimmed : null;
    }

    if (Array.isArray(value)) {
        for (const item of value) {
            const found = readFirstString(item);
            if (found) {
                return found;
            }
        }
    }

    return null;
}

async function parseJsonPayload(response: Response): Promise<unknown> {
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

function extractValidationErrorMessage(payload: unknown): string {
    if (!isRecord(payload)) {
        return 'Please check your message and try again.';
    }

    const errors = payload.errors;
    if (isRecord(errors)) {
        const attachmentError = readFirstString(errors.attachment) ?? readFirstString(errors.attachments);
        if (attachmentError) {
            return attachmentError;
        }

        const bodyError = readFirstString(errors.body);
        if (bodyError) {
            return bodyError;
        }

        const directionError = readFirstString(errors.direction);
        if (directionError) {
            return directionError;
        }

        for (const value of Object.values(errors)) {
            const fieldError = readFirstString(value);
            if (fieldError) {
                return fieldError;
            }
        }
    }

    const topLevelMessage = readFirstString(payload.message);
    if (topLevelMessage) {
        return topLevelMessage;
    }

    return 'Please check your message and try again.';
}

function extractErrorMessage(payload: unknown, fallback: string): string {
    if (isRecord(payload)) {
        const message = readFirstString(payload.message);
        if (message) {
            return message;
        }
    }

    return fallback;
}

function isMessagePayload(payload: unknown): payload is Message {
    return (
        isRecord(payload) &&
        typeof payload.uuid === 'string' &&
        typeof payload.direction === 'string' &&
        typeof payload.body === 'string'
    );
}

function formatRemainingWindow(expiresAt: string | null | undefined, nowMs: number): string {
    if (!expiresAt) {
        return '';
    }
    const expiresMs = Date.parse(expiresAt);
    if (Number.isNaN(expiresMs) || expiresMs <= nowMs) {
        return '0m';
    }
    const totalMinutes = Math.max(1, Math.ceil((expiresMs - nowMs) / 60_000));
    const hours = Math.floor(totalMinutes / 60);
    const minutes = totalMinutes % 60;
    if (hours > 0 && minutes > 0) {
        return `${hours}h ${minutes}m`;
    }
    if (hours > 0) {
        return `${hours}h`;
    }
    return `${minutes}m`;
}

export function MessageComposer({
    conversationUuid,
    channel,
    messaging_window_expires_at = null,
    locale,
    nowMs,
    defaultMode = 'outbound',
    disabled = false,
    disabledReason,
    outboundDisabled = false,
    outboundDisabledReason,
    placeholder,
    onMessageCreated,
    className,
}: MessageComposerProps) {
    const textareaId = useId();
    const fileInputId = useId();
    const errorId = useId();
    const t = useMemo(() => createTranslator(locale), [locale]);

    const [mode, setMode] = useState<ComposerMode>(outboundDisabled ? 'internal_note' : defaultMode);
    const [draft, setDraft] = useState('');
    const [selectedFile, setSelectedFile] = useState<File | null>(null);
    const [isSubmitting, setIsSubmitting] = useState(false);
    const [error, setError] = useState<ComposerError | null>(null);

    const fileInputRef = useRef<HTMLInputElement | null>(null);
    const activeConversationRef = useRef(conversationUuid);
    const isTypingActiveRef = useRef(false);
    const lastTypingSentAtRef = useRef(0);
    const typingIdleTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    const typingDisabledRef = useRef(false);

    const resolvedNowMs = nowMs ?? Date.now();
    const windowState = channel
        ? getWhatsAppWindowState({ inbox: { channel }, messaging_window_expires_at }, resolvedNowMs)
        : 'none';
    const remainingWindowLabel =
        windowState === 'expiring' ? formatRemainingWindow(messaging_window_expires_at, resolvedNowMs) : '';

    const isOutboundBlocked = mode === 'outbound' && outboundDisabled;
    const isCompositionBlocked = disabled || isOutboundBlocked;

    const clearSelectedFile = useCallback(() => {
        setSelectedFile(null);
        if (fileInputRef.current) {
            fileInputRef.current.value = '';
        }
    }, []);

    const clearTypingIdleTimer = useCallback(() => {
        if (typingIdleTimerRef.current !== null) {
            clearTimeout(typingIdleTimerRef.current);
            typingIdleTimerRef.current = null;
        }
    }, []);

    const dispatchTypingNotification = useCallback(
        async (targetConversationUuid: string, isTyping: boolean, options?: { keepalive?: boolean }) => {
            if (!isBrowser() || typeof fetch !== 'function' || !targetConversationUuid) {
                return;
            }
            if (isTyping && typingDisabledRef.current) {
                return;
            }

            try {
                const response = await fetch(buildConversationTypingUrl(targetConversationUuid), {
                    method: 'POST',
                    credentials: 'same-origin',
                    keepalive: options?.keepalive ?? false,
                    headers: buildJsonRequestHeaders(),
                    body: JSON.stringify({ is_typing: isTyping }),
                });

                if (response.status === 403 && activeConversationRef.current === targetConversationUuid) {
                    typingDisabledRef.current = true;
                    isTypingActiveRef.current = false;
                    clearTypingIdleTimer();
                }
            } catch {
                // Typing indicators are ephemeral; never disrupt message drafting on transient failures.
            }
        },
        [clearTypingIdleTimer],
    );

    const stopTypingNotification = useCallback(
        (targetConversationUuid: string, options?: { keepalive?: boolean }) => {
            clearTypingIdleTimer();
            if (!isTypingActiveRef.current) {
                return;
            }

            isTypingActiveRef.current = false;
            lastTypingSentAtRef.current = 0;
            void dispatchTypingNotification(targetConversationUuid, false, options);
        },
        [clearTypingIdleTimer, dispatchTypingNotification],
    );

    useEffect(() => {
        activeConversationRef.current = conversationUuid;
        typingDisabledRef.current = false;
        setDraft('');
        setError(null);
        clearSelectedFile();
        setMode(outboundDisabled ? 'internal_note' : defaultMode);

        return () => {
            stopTypingNotification(conversationUuid, { keepalive: true });
        };
    }, [conversationUuid, clearSelectedFile, stopTypingNotification]);

    useEffect(() => {
        if (outboundDisabled && mode === 'outbound') {
            setMode('internal_note');
        }
    }, [outboundDisabled, mode]);

    const scheduleTypingStop = useCallback(
        (targetConversationUuid: string) => {
            clearTypingIdleTimer();
            typingIdleTimerRef.current = setTimeout(() => {
                typingIdleTimerRef.current = null;
                if (isTypingActiveRef.current && activeConversationRef.current === targetConversationUuid) {
                    isTypingActiveRef.current = false;
                    lastTypingSentAtRef.current = 0;
                    void dispatchTypingNotification(targetConversationUuid, false);
                }
            }, TYPING_IDLE_TIMEOUT_MS);
        },
        [clearTypingIdleTimer, dispatchTypingNotification],
    );

    const handleDraftChange = (event: ChangeEvent<HTMLTextAreaElement>) => {
        const nextValue = event.target.value;
        setDraft(nextValue);

        if (error?.kind === 'validation' && (nextValue.trim().length > 0 || selectedFile !== null)) {
            setError(null);
        }

        if (isCompositionBlocked || isSubmitting || !conversationUuid) {
            return;
        }

        if (nextValue.trim().length === 0) {
            stopTypingNotification(conversationUuid);
            return;
        }

        const now = Date.now();
        if (!isTypingActiveRef.current || now - lastTypingSentAtRef.current >= TYPING_THROTTLE_MS) {
            isTypingActiveRef.current = true;
            lastTypingSentAtRef.current = now;
            void dispatchTypingNotification(conversationUuid, true);
        }

        scheduleTypingStop(conversationUuid);
    };

    const handleFileChange = (event: ChangeEvent<HTMLInputElement>) => {
        const files = event.target.files;
        if (!files || files.length === 0) {
            return;
        }

        if (files.length > 1) {
            setError({
                kind: 'validation',
                message: 'At most one attachment file may be uploaded per message.',
            });
            if (fileInputRef.current) {
                fileInputRef.current.value = '';
            }
            return;
        }

        setSelectedFile(files[0]);
        if (error?.kind === 'validation') {
            setError(null);
        }
    };

    const submitMessage = async () => {
        if (isCompositionBlocked || isSubmitting || !conversationUuid) {
            return;
        }

        const targetMode = mode;
        if (targetMode === 'outbound' && outboundDisabled) {
            return;
        }

        const trimmedBody = draft.trim();
        const fileToUpload = selectedFile;
        if (trimmedBody.length === 0 && fileToUpload === null) {
            setError({
                kind: 'validation',
                message: 'Please enter a message or attach a file before sending.',
            });
            return;
        }

        if (!isBrowser() || typeof fetch !== 'function') {
            return;
        }

        const targetConversationUuid = conversationUuid;

        setIsSubmitting(true);
        setError(null);

        try {
            let response: Response;
            if (fileToUpload !== null) {
                const formData = new FormData();
                formData.append('direction', targetMode);
                formData.append('body', trimmedBody);
                formData.append('attachment', fileToUpload);

                response = await fetch(buildConversationMessagesUrl(targetConversationUuid), {
                    method: 'POST',
                    credentials: 'same-origin',
                    headers: buildMultipartRequestHeaders(),
                    body: formData,
                });
            } else {
                response = await fetch(buildConversationMessagesUrl(targetConversationUuid), {
                    method: 'POST',
                    credentials: 'same-origin',
                    headers: buildJsonRequestHeaders(),
                    body: JSON.stringify({
                        direction: targetMode,
                        body: trimmedBody,
                    }),
                });
            }

            if (activeConversationRef.current !== targetConversationUuid) {
                return;
            }

            if (response.redirected || response.status === 401 || response.status === 419) {
                setError({
                    kind: 'request',
                    message:
                        'Your session or CSRF token has expired. Refresh the page and retry — your draft is preserved.',
                });
                return;
            }

            const payload = await parseJsonPayload(response);

            if (response.status === 403) {
                setError({
                    kind: 'authorization',
                    message: extractErrorMessage(payload, DEFAULT_FORBIDDEN_MESSAGE),
                });
                return;
            }

            if (response.status === 413) {
                setError({
                    kind: 'validation',
                    message: extractErrorMessage(payload, 'The attachment exceeds the maximum allowed file size.'),
                });
                return;
            }

            if (response.status === 422) {
                setError({
                    kind: 'validation',
                    message: extractValidationErrorMessage(payload),
                });
                return;
            }

            if (!response.ok) {
                setError({
                    kind: 'request',
                    message: extractErrorMessage(
                        payload,
                        `Unable to send message (HTTP ${response.status}). Your draft has been preserved.`,
                    ),
                });
                return;
            }

            setDraft('');
            clearSelectedFile();
            setError(null);
            stopTypingNotification(targetConversationUuid);

            if (isMessagePayload(payload)) {
                onMessageCreated?.(payload);
            }
        } catch {
            if (activeConversationRef.current !== targetConversationUuid) {
                return;
            }

            setError({
                kind: 'request',
                message: 'Network error while sending message. Your draft has been preserved.',
            });
        } finally {
            if (activeConversationRef.current === targetConversationUuid) {
                setIsSubmitting(false);
            }
        }
    };

    const handleFormSubmit = (event: FormEvent<HTMLFormElement>) => {
        event.preventDefault();
        void submitMessage();
    };

    const handleKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
        if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
            event.preventDefault();
            void submitMessage();
        }
    };

    const isInternalNote = mode === 'internal_note';
    const resolvedPlaceholder =
        placeholder ??
        (isInternalNote
            ? 'Write an internal note for teammates (never sent to the customer)...'
            : 'Write a reply to the contact...');
    const canSubmit = !isCompositionBlocked && !isSubmitting && (draft.trim().length > 0 || selectedFile !== null);

    return (
        <section
            aria-label="Message composer"
            data-composer-mode={mode}
            data-window-state={windowState !== 'none' ? windowState : undefined}
            className={cn(
                'overflow-hidden rounded-xl border pb-[env(safe-area-inset-bottom)] shadow-xs transition-colors',
                isInternalNote
                    ? 'border-note-border bg-note-container/60 text-foreground'
                    : 'border-border bg-card text-card-foreground',
                className,
            )}
        >
            {windowState === 'expiring' ? (
                <div
                    role="status"
                    data-window-banner="expiring"
                    className="flex items-center gap-1.5 border-b border-warning-border bg-warning-container px-4 py-1.5 text-xs font-medium text-on-warning-container"
                >
                    <Clock className="size-3.5 shrink-0" aria-hidden="true" />
                    <span className="tabular-nums">
                        {remainingWindowLabel
                            ? t('conversations.composer.windowBanner', { remaining: remainingWindowLabel })
                            : t('conversations.window.expiring')}
                    </span>
                </div>
            ) : windowState === 'expired' ? (
                <div
                    role="status"
                    data-window-banner="expired"
                    className="flex items-center gap-1.5 border-b border-expired-border bg-expired-container px-4 py-1.5 text-xs font-medium text-on-expired-container"
                >
                    <AlertCircle className="size-3.5 shrink-0" aria-hidden="true" />
                    <span>{t('conversations.composer.windowExpired')}</span>
                </div>
            ) : null}

            <form onSubmit={handleFormSubmit} className="flex flex-col gap-3 p-3 sm:p-4" noValidate>
                <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5" role="group" aria-label="Message mode">
                        <Button
                            type="button"
                            size="sm"
                            variant={mode === 'outbound' ? 'default' : 'outline'}
                            aria-pressed={mode === 'outbound'}
                            disabled={disabled || isSubmitting || outboundDisabled}
                            title={outboundDisabled ? outboundDisabledReason : undefined}
                            onClick={() => setMode('outbound')}
                        >
                            <Send className="size-3.5" aria-hidden="true" />
                            <span>{t('conversations.composer.reply')}</span>
                        </Button>
                        <Button
                            type="button"
                            size="sm"
                            variant={mode === 'internal_note' ? 'secondary' : 'outline'}
                            aria-pressed={mode === 'internal_note'}
                            disabled={disabled || isSubmitting}
                            onClick={() => setMode('internal_note')}
                        >
                            <Lock className="size-3.5" aria-hidden="true" />
                            <span>{t('conversations.composer.internalNote')}</span>
                        </Button>
                    </div>

                    <Badge variant={isInternalNote ? 'secondary' : 'outline'}>
                        {isInternalNote ? 'Internal note · Agents only' : 'Outbound reply'}
                    </Badge>
                </div>

                {error ? (
                    <div
                        id={errorId}
                        role="alert"
                        data-error-kind={error.kind}
                        className="flex items-start gap-2 rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive"
                    >
                        {error.kind === 'authorization' ? (
                            <ShieldAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                        ) : (
                            <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                        )}
                        <div className="flex flex-col gap-0.5">
                            {error.kind === 'authorization' ? (
                                <span className="font-medium">Permission denied</span>
                            ) : null}
                            <span>{error.message}</span>
                        </div>
                    </div>
                ) : null}

                <div className="flex flex-col gap-1.5">
                    <Label htmlFor={textareaId} className="sr-only">
                        {isInternalNote ? 'Internal note' : 'Reply message'}
                    </Label>
                    <textarea
                        id={textareaId}
                        name="body"
                        value={draft}
                        onChange={handleDraftChange}
                        onKeyDown={handleKeyDown}
                        placeholder={resolvedPlaceholder}
                        disabled={isCompositionBlocked || isSubmitting}
                        aria-invalid={error !== null}
                        aria-describedby={error ? errorId : undefined}
                        rows={3}
                        className={TEXTAREA_CLASS_NAME}
                    />
                </div>

                <div className="flex flex-wrap items-center gap-2">
                    <Label htmlFor={fileInputId} className="sr-only">
                        Attach optional file
                    </Label>
                    <input
                        ref={fileInputRef}
                        id={fileInputId}
                        name="attachment"
                        type="file"
                        disabled={isCompositionBlocked || isSubmitting}
                        onChange={handleFileChange}
                        className="sr-only"
                    />
                    <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        disabled={isCompositionBlocked || isSubmitting}
                        onClick={() => fileInputRef.current?.click()}
                        className="gap-1.5"
                    >
                        <Paperclip className="size-3.5" aria-hidden="true" />
                        <span>{selectedFile ? 'Replace attachment' : 'Attach file'}</span>
                    </Button>

                    {selectedFile ? (
                        <div
                            data-selected-attachment={selectedFile.name}
                            className="inline-flex max-w-full items-center gap-2 rounded-md border border-border bg-muted/60 px-2.5 py-1 text-xs text-foreground"
                        >
                            <span className="truncate font-medium">{selectedFile.name}</span>
                            <span className="shrink-0 text-muted-foreground">
                                {formatAttachmentSize(selectedFile.size)}
                            </span>
                            <Button
                                type="button"
                                size="icon-xs"
                                variant="ghost"
                                aria-label="Remove selected attachment"
                                disabled={isSubmitting}
                                onClick={clearSelectedFile}
                            >
                                <X className="size-3" aria-hidden="true" />
                            </Button>
                        </div>
                    ) : (
                        <span className="text-xs text-muted-foreground">Optional single file attachment</span>
                    )}
                </div>

                <div className="flex flex-wrap items-center justify-between gap-2">
                    <p className="text-xs text-muted-foreground">
                        {disabled && disabledReason
                            ? disabledReason
                            : outboundDisabled && outboundDisabledReason
                              ? outboundDisabledReason
                              : isInternalNote
                                ? 'Notes stay private to active tenant agents. Press Ctrl/⌘ + Enter to save.'
                                : 'Sent through the conversation channel. Press Ctrl/⌘ + Enter to send.'}
                    </p>

                    <Button
                        type="submit"
                        size="sm"
                        variant={isInternalNote ? 'secondary' : 'default'}
                        disabled={!canSubmit}
                    >
                        {isSubmitting ? (
                            <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
                        ) : isInternalNote ? (
                            <Lock className="size-3.5" aria-hidden="true" />
                        ) : (
                            <Send className="size-3.5" aria-hidden="true" />
                        )}
                        <span>{isSubmitting ? 'Sending...' : isInternalNote ? 'Add internal note' : 'Send reply'}</span>
                    </Button>
                </div>
            </form>
        </section>
    );
}
