import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { getRealtimeSocketIdMock, isBrowserMock, readCsrfHeadersMock } = vi.hoisted(() => ({
    getRealtimeSocketIdMock: vi.fn<() => string | null | undefined>(() => null),
    isBrowserMock: vi.fn(() => true),
    readCsrfHeadersMock: vi.fn((extra?: Record<string, string>) => ({
        'X-CSRF-TOKEN': 'csrf-test-token',
        ...extra,
    })),
}));

vi.mock('@/lib/realtime', () => ({
    getRealtimeClient: vi.fn(() => null),
    getRealtimeConnectionStatus: vi.fn(() => 'disconnected'),
    getRealtimeSocketId: getRealtimeSocketIdMock,
    isBrowser: isBrowserMock,
    onRealtimeConnectionChange: vi.fn(() => () => {}),
    readCsrfHeaders: readCsrfHeadersMock,
}));

import { PRESENCE_AVAILABILITY_ENDPOINT, updatePresenceAvailability } from './presence';

function createJsonResponse(body: Record<string, unknown>, status = 200): Response {
    return new Response(JSON.stringify(body), {
        status,
        headers: {
            'Content-Type': 'application/json',
        },
    });
}

describe('updatePresenceAvailability', () => {
    const fetchMock = vi.fn<typeof fetch>();

    beforeEach(() => {
        vi.clearAllMocks();
        isBrowserMock.mockReturnValue(true);
        fetchMock.mockResolvedValue(
            createJsonResponse({
                availability: 'away',
                last_active_at: '2026-12-30T19:00:00Z',
            }),
        );
        vi.stubGlobal('fetch', fetchMock);
    });

    afterEach(() => {
        vi.unstubAllGlobals();
    });

    it.each([
        { label: 'empty string', socketId: '' },
        { label: 'whitespace-only string', socketId: '   \t\n  ' },
        { label: 'null', socketId: null },
        { label: 'absent (undefined)', socketId: undefined },
    ])('omits X-Socket-ID and still sends availability update when socket ID is $label', async ({ socketId }) => {
        getRealtimeSocketIdMock.mockReturnValue(socketId);

        const result = await updatePresenceAvailability('away');

        expect(result).toEqual({
            availability: 'away',
            last_active_at: '2026-12-30T19:00:00Z',
        });
        expect(fetchMock).toHaveBeenCalledTimes(1);

        const [url, init] = fetchMock.mock.calls[0];
        expect(url).toBe(PRESENCE_AVAILABILITY_ENDPOINT);
        expect(init?.method).toBe('POST');
        expect(init?.credentials).toBe('same-origin');

        const headers = init?.headers as Record<string, string>;
        expect(headers['X-CSRF-TOKEN']).toBe('csrf-test-token');
        expect(headers.Accept).toBe('application/json');
        expect(headers['Content-Type']).toBe('application/json');
        expect(headers).not.toHaveProperty('X-Socket-ID');

        const parsedBody = JSON.parse(
            typeof init?.body === 'string' ? init.body : JSON.stringify(init?.body),
        ) as Record<string, unknown>;
        expect(parsedBody).toEqual({ availability: 'away' });
        expect(parsedBody).not.toHaveProperty('socket_id');
    });

    it('trims non-empty socket IDs in X-Socket-ID and omits socket_id from the JSON body', async () => {
        getRealtimeSocketIdMock.mockReturnValue('  1234.5678  ');

        const result = await updatePresenceAvailability('online');

        expect(result).toEqual({
            availability: 'away',
            last_active_at: '2026-12-30T19:00:00Z',
        });
        expect(fetchMock).toHaveBeenCalledTimes(1);

        const [url, init] = fetchMock.mock.calls[0];
        expect(url).toBe(PRESENCE_AVAILABILITY_ENDPOINT);

        const headers = init?.headers as Record<string, string>;
        expect(headers['X-Socket-ID']).toBe('1234.5678');

        const parsedBody = JSON.parse(
            typeof init?.body === 'string' ? init.body : JSON.stringify(init?.body),
        ) as Record<string, unknown>;
        expect(parsedBody).toEqual({ availability: 'online' });
        expect(parsedBody).not.toHaveProperty('socket_id');
    });
});

describe('updatePresenceAvailability integration (INT003)', () => {
    const fetchMock = vi.fn<typeof fetch>();

    beforeEach(() => {
        vi.clearAllMocks();
        isBrowserMock.mockReturnValue(true);
        getRealtimeSocketIdMock.mockReturnValue(null);
        vi.stubGlobal('fetch', fetchMock);
    });

    afterEach(() => {
        vi.unstubAllGlobals();
    });

    it.each([
        { availability: 'online' as const, socketId: '101.202', lastActiveAt: '2026-12-30T19:10:00Z' },
        { availability: 'away' as const, socketId: null, lastActiveAt: '2026-12-30T19:11:00Z' },
        { availability: 'offline' as const, socketId: '303.404', lastActiveAt: null },
    ])(
        'posts $availability with exact payload, headers, credentials, conditional X-Socket-ID, and propagates response',
        async ({ availability, socketId, lastActiveAt }) => {
            getRealtimeSocketIdMock.mockReturnValue(socketId);
            fetchMock.mockResolvedValue(
                createJsonResponse({
                    availability,
                    last_active_at: lastActiveAt,
                }),
            );

            const onError = vi.fn();
            const result = await updatePresenceAvailability(availability, { onError });

            expect(result).toEqual({
                availability,
                last_active_at: lastActiveAt,
            });
            expect(onError).not.toHaveBeenCalled();
            expect(fetchMock).toHaveBeenCalledTimes(1);

            const [url, init] = fetchMock.mock.calls[0];
            expect(url).toBe(PRESENCE_AVAILABILITY_ENDPOINT);
            expect(init?.method).toBe('POST');
            expect(init?.credentials).toBe('same-origin');

            const headers = init?.headers as Record<string, string>;
            expect(headers['X-CSRF-TOKEN']).toBe('csrf-test-token');
            expect(headers.Accept).toBe('application/json');
            expect(headers['Content-Type']).toBe('application/json');

            if (socketId) {
                expect(headers['X-Socket-ID']).toBe(socketId);
            } else {
                expect(headers).not.toHaveProperty('X-Socket-ID');
            }

            expect(init?.body).toBe(JSON.stringify({ availability }));
        },
    );

    it.each([
        { label: 'unauthorized (401)', status: 401, expectedMessage: 'status 401' },
        { label: 'forbidden (403)', status: 403, expectedMessage: 'status 403' },
        { label: 'validation error (422)', status: 422, expectedMessage: 'status 422' },
    ])('returns null and calls onError for $label response', async ({ status, expectedMessage }) => {
        fetchMock.mockResolvedValue(createJsonResponse({ message: 'Request rejected' }, status));
        const onError = vi.fn();

        const result = await updatePresenceAvailability('away', { onError });

        expect(result).toBeNull();
        expect(onError).toHaveBeenCalledTimes(1);
        expect(onError.mock.calls[0][0]).toBeInstanceOf(Error);
        expect((onError.mock.calls[0][0] as Error).message).toContain(expectedMessage);
    });

    it('returns null and calls onError for redirected response', async () => {
        const redirectedResponse = createJsonResponse({ availability: 'online', last_active_at: null }, 200);
        Object.defineProperty(redirectedResponse, 'redirected', { value: true });
        fetchMock.mockResolvedValue(redirectedResponse);
        const onError = vi.fn();

        const result = await updatePresenceAvailability('online', { onError });

        expect(result).toBeNull();
        expect(onError).toHaveBeenCalledTimes(1);
        expect(onError.mock.calls[0][0]).toBeInstanceOf(Error);
        expect((onError.mock.calls[0][0] as Error).message).toContain('status 200');
    });

    it('returns null and calls onError for non-JSON response', async () => {
        fetchMock.mockResolvedValue(
            new Response('<html>Login</html>', {
                status: 200,
                headers: {
                    'Content-Type': 'text/html; charset=utf-8',
                },
            }),
        );
        const onError = vi.fn();

        const result = await updatePresenceAvailability('offline', { onError });

        expect(result).toBeNull();
        expect(onError).toHaveBeenCalledTimes(1);
        expect(onError.mock.calls[0][0]).toBeInstanceOf(Error);
        expect((onError.mock.calls[0][0] as Error).message).toContain('non-JSON');
    });

    it('returns null and calls onError for malformed JSON response', async () => {
        fetchMock.mockResolvedValue(
            new Response('{invalid-json', {
                status: 200,
                headers: {
                    'Content-Type': 'application/json',
                },
            }),
        );
        const onError = vi.fn();

        const result = await updatePresenceAvailability('away', { onError });

        expect(result).toBeNull();
        expect(onError).toHaveBeenCalledTimes(1);
        expect(onError.mock.calls[0][0]).toBeInstanceOf(SyntaxError);
    });

    it('returns null and calls onError for network failure', async () => {
        const networkError = new TypeError('Failed to fetch');
        fetchMock.mockRejectedValue(networkError);
        const onError = vi.fn();

        const result = await updatePresenceAvailability('online', { onError });

        expect(result).toBeNull();
        expect(onError).toHaveBeenCalledTimes(1);
        expect(onError).toHaveBeenCalledWith(networkError);
    });

    it('performs no request and returns null during SSR', async () => {
        isBrowserMock.mockReturnValue(false);
        const onError = vi.fn();

        const result = await updatePresenceAvailability('online', { onError });

        expect(result).toBeNull();
        expect(fetchMock).not.toHaveBeenCalled();
        expect(onError).not.toHaveBeenCalled();
    });

    it('performs no request and returns null when fetch is missing', async () => {
        vi.stubGlobal('fetch', undefined);
        const onError = vi.fn();

        const result = await updatePresenceAvailability('offline', { onError });

        expect(result).toBeNull();
        expect(fetchMock).not.toHaveBeenCalled();
        expect(onError).not.toHaveBeenCalled();
    });
});
