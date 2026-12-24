import { AlertCircle, Loader2, Lock, Send, ShieldAlert } from 'lucide-react';
import {
    useCallback,
    useEffect,
    useId,
    useRef,
    useState,
    type ChangeEvent,
    type FormEvent,
    type KeyboardEvent,
} from 'react';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { getRealtimeSocketId, isBrowser, readCsrfHeaders } from '@/lib/realtime';
import { cn } from '@/lib/utils';
import type { Message, MessageDirection } from '@/types';

export type ComposerMode = Extract<MessageDirection, 'outbound' | 'internal_note'>;

export interface MessageComposerProps {
    conversationUuid: string;
    defaultMode?: ComposerMode;
    disabled?: boolean;
    disabledReason?: string;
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

function buildJsonRequestHeaders(): Record<string, string> {
    const headers = readCsrfHeaders({
        'Content-Type': 'application/json',
    });

    const socketId = getRealtimeSocketId();
    if (typeof socketId === 'string' && socketId.trim().length > 0) {
        headers['X-Socket-ID'] = socketId.trim();
    }

    return headers;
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

export function MessageComposer({
    conversationUuid,
    defaultMode = 'outbound',
    disabled = false,
    disabledReason,
    placeholder,
    onMessageCreated,
    className,
}: MessageComposerProps) {
    const textareaId = useId();
    const errorId = useId();

    const [mode, setMode] = useState<ComposerMode>(defaultMode);
    const [draft, setDraft] = useState('');
    const [isSubmitting, setIsSubmitting] = useState(false);
    const [error, setError] = useState<ComposerError | null>(null);

    const activeConversationRef = useRef(conversationUuid);
    const isTypingActiveRef = useRef(false);
    const lastTypingSentAtRef = useRef(0);
    const typingIdleTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    const typingDisabledRef = useRef(false);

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
        setError(null);

        return () => {
            stopTypingNotification(conversationUuid, { keepalive: true });
        };
    }, [conversationUuid, stopTypingNotification]);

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

        if (error?.kind === 'validation' && nextValue.trim().length > 0) {
            setError(null);
        }

        if (disabled || isSubmitting || !conversationUuid) {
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

    const submitMessage = async () => {
        if (disabled || isSubmitting || !conversationUuid) {
            return;
        }

        const trimmedBody = draft.trim();
        if (trimmedBody.length === 0) {
            setError({
                kind: 'validation',
                message: 'Please enter a message before sending.',
            });
            return;
        }

        if (!isBrowser() || typeof fetch !== 'function') {
            return;
        }

        const targetConversationUuid = conversationUuid;
        const targetMode = mode;

        setIsSubmitting(true);
        setError(null);

        try {
            const response = await fetch(buildConversationMessagesUrl(targetConversationUuid), {
                method: 'POST',
                credentials: 'same-origin',
                headers: buildJsonRequestHeaders(),
                body: JSON.stringify({
                    direction: targetMode,
                    body: trimmedBody,
                }),
            });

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

    return (
        <section
            aria-label="Message composer"
            data-composer-mode={mode}
            className={cn(
                'rounded-xl border border-border p-4 shadow-xs transition-colors',
                isInternalNote ? 'bg-muted/50 text-foreground' : 'bg-card text-card-foreground',
                className,
            )}
        >
            <form onSubmit={handleFormSubmit} className="flex flex-col gap-3" noValidate>
                <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5" role="group" aria-label="Message mode">
                        <Button
                            type="button"
                            size="sm"
                            variant={mode === 'outbound' ? 'default' : 'outline'}
                            aria-pressed={mode === 'outbound'}
                            disabled={disabled || isSubmitting}
                            onClick={() => setMode('outbound')}
                        >
                            <Send className="size-3.5" aria-hidden="true" />
                            <span>Reply</span>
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
                            <span>Internal note</span>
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
                        disabled={disabled || isSubmitting}
                        aria-invalid={error !== null}
                        aria-describedby={error ? errorId : undefined}
                        rows={3}
                        className={TEXTAREA_CLASS_NAME}
                    />
                </div>

                <div className="flex flex-wrap items-center justify-between gap-2">
                    <p className="text-xs text-muted-foreground">
                        {disabled && disabledReason
                            ? disabledReason
                            : isInternalNote
                              ? 'Notes stay private to active tenant agents. Press Ctrl/⌘ + Enter to save.'
                              : 'Sent through the conversation channel. Press Ctrl/⌘ + Enter to send.'}
                    </p>

                    <Button
                        type="submit"
                        size="sm"
                        variant={isInternalNote ? 'secondary' : 'default'}
                        disabled={disabled || isSubmitting || draft.trim().length === 0}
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
