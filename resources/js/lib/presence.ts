import {
    getRealtimeClient,
    getRealtimeConnectionStatus,
    getRealtimeSocketId,
    isBrowser,
    onRealtimeConnectionChange,
    readCsrfHeaders,
    type RealtimeUnsubscribe,
} from '@/lib/realtime';
import type { AgentAvailability } from '@/types';

export type { AgentAvailability };

export const PRESENCE_HEARTBEAT_ENDPOINT = '/presence/heartbeat';
export const PRESENCE_DISCONNECT_ENDPOINT = '/presence/disconnect';
export const PRESENCE_AVAILABILITY_ENDPOINT = '/presence/availability';

/**
 * Backend Redis socket ZSET TTL (`ws.SocketPresenceTTL = 90 * time.Second`).
 */
export const SOCKET_PRESENCE_TTL_MS = 90_000;

/**
 * Default heartbeat interval (30s) so multiple refreshes land within the 90s TTL window.
 */
export const PRESENCE_HEARTBEAT_INTERVAL_MS = 30_000;

export interface PresenceHeartbeatResponse {
    availability: string;
    last_active_at: string | null;
}

export interface PresenceDisconnectResponse {
    remaining_sockets: number;
    offline_check_dispatched: boolean;
}

export interface PresenceAvailabilityResponse {
    availability: string;
    last_active_at: string | null;
}

export interface PresenceLifecycleOptions {
    /**
     * Heartbeat interval in milliseconds. Must be positive and strictly below
     * `SOCKET_PRESENCE_TTL_MS` (90,000 ms). Defaults to 30,000 ms.
     */
    heartbeatIntervalMs?: number;
    /**
     * Invoked when a heartbeat succeeds with the updated presence state.
     */
    onHeartbeat?: (response: PresenceHeartbeatResponse) => void;
    /**
     * Invoked when a heartbeat or disconnect request fails.
     */
    onError?: (error: unknown) => void;
}

interface PresenceController {
    getSocketId: () => string | null;
    dispose: (options?: { disconnect?: boolean; keepSocketId?: string | null }) => void;
}

let activeController: PresenceController | null = null;
let requestQueue: Promise<void> = Promise.resolve();

function normalizeSocketId(socketId: string | null | undefined): string | null {
    if (typeof socketId !== 'string') {
        return null;
    }

    const trimmed = socketId.trim();
    if (trimmed.length === 0 || trimmed.length > 255 || trimmed !== socketId) {
        return null;
    }

    return trimmed;
}

function resolveHeartbeatIntervalMs(value: number | undefined): number {
    if (typeof value === 'number' && Number.isFinite(value) && value > 0 && value < SOCKET_PRESENCE_TTL_MS) {
        return Math.floor(value);
    }

    return PRESENCE_HEARTBEAT_INTERVAL_MS;
}

function enqueuePresenceWork(task: () => Promise<void>): void {
    requestQueue = requestQueue.then(task, task);
}

async function postPresenceJson<T>(
    endpoint: string,
    socketId: string,
    options?: { keepalive?: boolean; onError?: (error: unknown) => void },
): Promise<T | null> {
    if (!isBrowser() || typeof fetch !== 'function') {
        return null;
    }

    const normalizedSocketId = normalizeSocketId(socketId);
    if (!normalizedSocketId) {
        return null;
    }

    try {
        const response = await fetch(endpoint, {
            method: 'POST',
            credentials: 'same-origin',
            keepalive: options?.keepalive ?? false,
            headers: readCsrfHeaders({
                'Content-Type': 'application/json',
            }),
            body: JSON.stringify({ socket_id: normalizedSocketId }),
        });

        if (!response.ok || response.redirected) {
            options?.onError?.(new Error(`Presence request to ${endpoint} failed with status ${response.status}`));
            return null;
        }

        const contentType = response.headers.get('content-type') ?? '';
        if (!contentType.toLowerCase().includes('application/json')) {
            return null;
        }

        return (await response.json()) as T;
    } catch (error) {
        options?.onError?.(error);
        return null;
    }
}

/**
 * Sends a single `POST /presence/heartbeat` request for `socketId` using JSON fetch and CSRF headers.
 * Safe to invoke during SSR (returns `null`).
 */
export function sendPresenceHeartbeat(
    socketId: string,
    options?: { onError?: (error: unknown) => void },
): Promise<PresenceHeartbeatResponse | null> {
    return postPresenceJson<PresenceHeartbeatResponse>(PRESENCE_HEARTBEAT_ENDPOINT, socketId, options);
}

/**
 * Sends a single `POST /presence/disconnect` request for `socketId` without triggering Inertia navigation.
 * Uses `keepalive: true` so disconnects during page unload can still complete.
 */
export function sendPresenceDisconnect(
    socketId: string,
    options?: { keepalive?: boolean; onError?: (error: unknown) => void },
): Promise<PresenceDisconnectResponse | null> {
    return postPresenceJson<PresenceDisconnectResponse>(PRESENCE_DISCONNECT_ENDPOINT, socketId, {
        keepalive: options?.keepalive ?? true,
        onError: options?.onError,
    });
}

/**
 * Updates the current agent's availability via `POST /presence/availability`.
 * Safe to invoke during SSR or when no live realtime socket is connected.
 */
export async function updatePresenceAvailability(
    availability: AgentAvailability,
    options?: { onError?: (error: unknown) => void },
): Promise<PresenceAvailabilityResponse | null> {
    if (!isBrowser() || typeof fetch !== 'function') {
        return null;
    }

    const headers = readCsrfHeaders({
        Accept: 'application/json',
        'Content-Type': 'application/json',
    });

    const rawSocketId = getRealtimeSocketId();
    if (typeof rawSocketId === 'string') {
        const trimmedSocketId = rawSocketId.trim();
        if (trimmedSocketId.length > 0) {
            headers['X-Socket-ID'] = trimmedSocketId;
        }
    }

    try {
        const response = await fetch(PRESENCE_AVAILABILITY_ENDPOINT, {
            method: 'POST',
            credentials: 'same-origin',
            headers,
            body: JSON.stringify({ availability }),
        });

        if (!response.ok || response.redirected) {
            options?.onError?.(
                new Error(
                    `Presence request to ${PRESENCE_AVAILABILITY_ENDPOINT} failed with status ${response.status}`,
                ),
            );
            return null;
        }

        const contentType = response.headers.get('content-type') ?? '';
        if (!contentType.toLowerCase().includes('application/json')) {
            options?.onError?.(
                new Error(`Presence request to ${PRESENCE_AVAILABILITY_ENDPOINT} returned non-JSON content type`),
            );
            return null;
        }

        return (await response.json()) as PresenceAvailabilityResponse;
    } catch (error) {
        options?.onError?.(error);
        return null;
    }
}

/**
 * Returns the currently tracked connected Reverb `socket_id`, or `null` when disconnected / SSR.
 */
export function getActivePresenceSocketId(): string | null {
    if (!isBrowser() || !activeController) {
        return null;
    }

    return activeController.getSocketId();
}

/**
 * Stops the active presence heartbeat lifecycle (if any) and disconnects its tracked socket.
 */
export function stopPresenceHeartbeat(): void {
    if (!isBrowser() || !activeController) {
        return;
    }

    activeController.dispose({ disconnect: true });
}

/**
 * Starts browser presence heartbeats and disconnect reporting for the shared Reverb Echo connection.
 * Replaces any previously active presence controller, stops timers/listeners on disconnect or unmount,
 * and is safe to call during SSR (returns a no-op cleanup).
 */
export function startPresenceHeartbeat(options: PresenceLifecycleOptions = {}): () => void {
    if (!isBrowser()) {
        return () => {};
    }

    const echo = getRealtimeClient();
    if (!echo) {
        stopPresenceHeartbeat();
        return () => {};
    }

    const currentConnectedSocketId =
        getRealtimeConnectionStatus() === 'connected' ? normalizeSocketId(getRealtimeSocketId()) : null;

    if (activeController) {
        activeController.dispose({
            disconnect: true,
            keepSocketId: currentConnectedSocketId,
        });
    }

    const heartbeatIntervalMs = resolveHeartbeatIntervalMs(options.heartbeatIntervalMs);

    let disposed = false;
    let activeSocketId: string | null = null;
    let heartbeatTimerId: number | null = null;
    let lastHeartbeatAt = 0;

    const clearHeartbeatTimer = () => {
        if (heartbeatTimerId !== null) {
            window.clearInterval(heartbeatTimerId);
            heartbeatTimerId = null;
        }
    };

    const queueHeartbeat = (socketId: string) => {
        lastHeartbeatAt = Date.now();
        enqueuePresenceWork(async () => {
            if (disposed || activeSocketId !== socketId) {
                return;
            }

            const result = await sendPresenceHeartbeat(socketId, { onError: options.onError });
            if (result && !disposed && activeSocketId === socketId) {
                options.onHeartbeat?.(result);
            }
        });
    };

    const dispatchDisconnect = (socketId: string, immediate: boolean) => {
        if (immediate) {
            void sendPresenceDisconnect(socketId, { keepalive: true, onError: options.onError });
            return;
        }

        enqueuePresenceWork(async () => {
            await sendPresenceDisconnect(socketId, { keepalive: true, onError: options.onError });
        });
    };

    const startHeartbeatTimer = (socketId: string) => {
        clearHeartbeatTimer();
        heartbeatTimerId = window.setInterval(() => {
            if (disposed || activeSocketId !== socketId) {
                clearHeartbeatTimer();
                return;
            }

            queueHeartbeat(socketId);
        }, heartbeatIntervalMs);
    };

    const syncConnectionState = () => {
        if (disposed) {
            return;
        }

        const status = getRealtimeConnectionStatus();
        const socketId = status === 'connected' ? normalizeSocketId(getRealtimeSocketId()) : null;

        if (status === 'connected' && socketId) {
            if (activeSocketId && activeSocketId !== socketId) {
                const previousSocketId = activeSocketId;
                clearHeartbeatTimer();
                activeSocketId = null;
                dispatchDisconnect(previousSocketId, false);
            }

            if (activeSocketId !== socketId) {
                activeSocketId = socketId;
                queueHeartbeat(socketId);
                startHeartbeatTimer(socketId);
            }

            return;
        }

        clearHeartbeatTimer();
        if (activeSocketId) {
            const previousSocketId = activeSocketId;
            activeSocketId = null;
            dispatchDisconnect(previousSocketId, false);
        }
    };

    const handlePageHide = () => {
        clearHeartbeatTimer();
        if (activeSocketId) {
            const previousSocketId = activeSocketId;
            activeSocketId = null;
            dispatchDisconnect(previousSocketId, true);
        }
    };

    const handlePageShow = (event: PageTransitionEvent) => {
        if (!disposed && event.persisted) {
            syncConnectionState();
        }
    };

    const handleVisibilityChange = () => {
        if (disposed || typeof document === 'undefined' || document.visibilityState !== 'visible') {
            return;
        }

        if (!activeSocketId) {
            syncConnectionState();
            return;
        }

        if (Date.now() - lastHeartbeatAt >= heartbeatIntervalMs) {
            queueHeartbeat(activeSocketId);
        }
    };

    const unsubscribeConnection: RealtimeUnsubscribe = onRealtimeConnectionChange(() => {
        syncConnectionState();
    });

    window.addEventListener('pagehide', handlePageHide);
    window.addEventListener('pageshow', handlePageShow);
    if (typeof document !== 'undefined') {
        document.addEventListener('visibilitychange', handleVisibilityChange);
    }

    const controller: PresenceController = {
        getSocketId: () => activeSocketId,
        dispose: (disposeOptions) => {
            if (disposed) {
                return;
            }
            disposed = true;

            clearHeartbeatTimer();
            unsubscribeConnection();
            window.removeEventListener('pagehide', handlePageHide);
            window.removeEventListener('pageshow', handlePageShow);
            if (typeof document !== 'undefined') {
                document.removeEventListener('visibilitychange', handleVisibilityChange);
            }

            if (activeController === controller) {
                activeController = null;
            }

            const socketToDisconnect = activeSocketId;
            activeSocketId = null;

            const shouldDisconnect = disposeOptions?.disconnect ?? true;
            const keepSocketId = disposeOptions?.keepSocketId ?? null;
            if (shouldDisconnect && socketToDisconnect && socketToDisconnect !== keepSocketId) {
                dispatchDisconnect(socketToDisconnect, false);
            }
        },
    };

    activeController = controller;
    syncConnectionState();

    return () => {
        controller.dispose({ disconnect: true });
    };
}
