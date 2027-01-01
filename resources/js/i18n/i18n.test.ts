import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { mockIsBrowser, mockReadCsrfHeaders } = vi.hoisted(() => ({
    mockIsBrowser: vi.fn(() => true),
    mockReadCsrfHeaders: vi.fn((base: Record<string, string> = {}) => ({
        ...base,
        'X-CSRF-TOKEN': 'csrf-token-123',
        'X-XSRF-TOKEN': 'xsrf-token-456',
    })),
}));

vi.mock('@/lib/realtime', () => ({
    isBrowser: mockIsBrowser,
    readCsrfHeaders: mockReadCsrfHeaders,
}));

import { en } from './en';
import { es } from './es';
import {
    createTranslator,
    DEFAULT_LOCALE,
    formatSystemEvent,
    LocaleUpdateError,
    resolveLocale,
    SUPPORTED_LOCALES,
    t,
    type TranslationKey,
    updateUserLocale,
} from './index';

beforeEach(() => {
    mockIsBrowser.mockReturnValue(true);
    mockReadCsrfHeaders.mockImplementation((base: Record<string, string> = {}) => ({
        ...base,
        'X-CSRF-TOKEN': 'csrf-token-123',
        'X-XSRF-TOKEN': 'xsrf-token-456',
    }));
});

afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    mockIsBrowser.mockReset();
    mockReadCsrfHeaders.mockReset();
});

describe('UNIT001: dictionaries, lookup, createTranslator, and interpolation', () => {
    it('maintains runtime key parity between es and en alongside the compile-time constraint', () => {
        expect(SUPPORTED_LOCALES).toEqual(['es', 'en']);
        expect(DEFAULT_LOCALE).toBe('es');

        const esKeys = Object.keys(es).sort();
        const enKeys = Object.keys(en).sort();

        expect(esKeys).toEqual(enKeys);
        expect(esKeys.length).toBeGreaterThan(0);

        for (const key of esKeys as TranslationKey[]) {
            expect(typeof es[key]).toBe('string');
            expect(es[key].length).toBeGreaterThan(0);
            expect(typeof en[key]).toBe('string');
            expect(en[key].length).toBeGreaterThan(0);
        }
    });

    it('looks up translations for es and en and falls back to es for unknown locales', () => {
        expect(t('es', 'nav.dashboard')).toBe('Panel');
        expect(t('en', 'nav.dashboard')).toBe('Dashboard');
        expect(t('fr', 'nav.dashboard')).toBe('Panel');
        expect(t(undefined, 'nav.conversations')).toBe('Conversaciones');
    });

    it('creates a locale-bound translator via createTranslator', () => {
        const translateEs = createTranslator('es');
        const translateEn = createTranslator('EN');
        const translateFallback = createTranslator('de');

        expect(translateEs('nav.inboxes')).toBe('Bandejas');
        expect(translateEn('nav.inboxes')).toBe('Inboxes');
        expect(translateFallback('nav.inboxes')).toBe('Bandejas');
        expect(translateEn('conversations.filters.removeInbox', { inbox: 'WhatsApp' })).toBe('Remove WhatsApp');
    });

    it('interpolates placeholders, leaves missing placeholders intact, and returns plain text verbatim', () => {
        expect(t('es', 'conversations.filters.activeCount', { count: '3' })).toBe('Filtros, 3 activos');
        expect(t('en', 'conversations.filters.activeCount', { count: '3' })).toBe('Filters, 3 active');

        expect(t('es', 'conversations.filters.activeCount')).toBe('Filtros, {count} activos');
        expect(t('en', 'conversations.filters.activeCount', {})).toBe('Filters, {count} active');

        expect(t('en', 'conversations.composer.replyPlaceholder', { name: '<b>Ana</b>' })).toBe(
            'Write a reply to <b>Ana</b>...',
        );
    });

    it('only substitutes own properties from params', () => {
        const inherited = Object.create({ count: '99' }) as Record<string, string>;
        expect(t('en', 'conversations.filters.activeCount', inherited)).toBe('Filters, {count} active');

        inherited.count = '4';
        expect(t('en', 'conversations.filters.activeCount', inherited)).toBe('Filters, 4 active');
    });

    it('supports repeated placeholder replacement across templates', () => {
        const template = '{count} of {count}';
        expect(t('en', 'conversations.tabs.count', { count: template })).toBe('{count} of {count}');
        expect(t('en', 'conversations.tabs.count', { count: '2' })).toBe('2');
    });
});

describe('UNIT002: resolveLocale', () => {
    it('resolves supported locales with case and whitespace normalization', () => {
        expect(resolveLocale('es')).toBe('es');
        expect(resolveLocale('en')).toBe('en');
        expect(resolveLocale('ES')).toBe('es');
        expect(resolveLocale('EN')).toBe('en');
        expect(resolveLocale('  es  ')).toBe('es');
        expect(resolveLocale('\ten\n')).toBe('en');
    });

    it('defaults to es for null, undefined, empty, whitespace-only, and unknown locales', () => {
        expect(resolveLocale(null)).toBe('es');
        expect(resolveLocale(undefined)).toBe('es');
        expect(resolveLocale('')).toBe('es');
        expect(resolveLocale('   ')).toBe('es');
        expect(resolveLocale('fr')).toBe('es');
        expect(resolveLocale('en-US')).toBe('es');
        expect(resolveLocale('es-MX')).toBe('es');
    });

    it('ignores navigator.language, browser storage, and document when resolving locale', () => {
        vi.stubGlobal('navigator', { language: 'en-US' });

        const storageGetter = vi.fn(() => 'en');
        vi.stubGlobal('localStorage', { getItem: storageGetter });
        vi.stubGlobal('document', {
            get cookie() {
                throw new Error('document.cookie must not be read');
            },
            documentElement: {
                get lang() {
                    throw new Error('documentElement.lang must not be read');
                },
            },
        });

        expect(resolveLocale(undefined)).toBe('es');
        expect(resolveLocale(null)).toBe('es');
        expect(resolveLocale('fr')).toBe('es');
        expect(resolveLocale('')).toBe('es');
        expect(storageGetter).not.toHaveBeenCalled();
    });
});

describe('UNIT003: formatSystemEvent', () => {
    const SYSTEM_EVENT_CODES = [
        'inactivity_abandoned',
        'reopen_human_to_bot',
        'human_takeover',
        'return_to_ai',
        'agent_assigned',
        'jev_handoff',
        'media_policy_handoff',
        'ai_fallback_handoff',
    ] as const;

    it('formats all eight system-event codes in both es and en without returning raw keys', () => {
        const params = {
            agent_name: 'María',
            reason: 'solicitud de factura',
        };

        for (const locale of SUPPORTED_LOCALES) {
            for (const code of SYSTEM_EVENT_CODES) {
                const formatted = formatSystemEvent(locale, code, params, 'fallback body');
                expect(formatted.length).toBeGreaterThan(0);
                expect(formatted).not.toContain('systemEvent.');
                expect(formatted).not.toBe('fallback body');
            }
        }

        expect(formatSystemEvent('es', 'inactivity_abandoned', null, 'fallback')).toBe(
            'Conversación marcada como abandonada por inactividad.',
        );
        expect(formatSystemEvent('en', 'inactivity_abandoned', null, 'fallback')).toBe(
            'Conversation marked abandoned due to inactivity.',
        );

        expect(formatSystemEvent('es', 'reopen_human_to_bot', null, 'fallback')).toBe(
            'Conversación reabierta y devuelta a la IA.',
        );
        expect(formatSystemEvent('en', 'reopen_human_to_bot', null, 'fallback')).toBe(
            'Conversation reopened and returned to AI.',
        );

        expect(formatSystemEvent('es', 'human_takeover', { agent_name: 'Ana' }, 'fallback')).toBe(
            'Ana tomó el control de la conversación.',
        );
        expect(formatSystemEvent('en', 'human_takeover', { agent_name: 'Ana' }, 'fallback')).toBe(
            'Ana took control of the conversation.',
        );

        expect(formatSystemEvent('es', 'return_to_ai', { agent_name: 'Ana' }, 'fallback')).toBe(
            'Ana devolvió la conversación a la IA.',
        );
        expect(formatSystemEvent('en', 'return_to_ai', { agent_name: 'Ana' }, 'fallback')).toBe(
            'Ana returned the conversation to AI.',
        );

        expect(formatSystemEvent('es', 'agent_assigned', { agent_name: 'Carlos' }, 'fallback')).toBe(
            'Conversación asignada a Carlos.',
        );
        expect(formatSystemEvent('en', 'agent_assigned', { agent_name: 'Carlos' }, 'fallback')).toBe(
            'Conversation assigned to Carlos.',
        );

        expect(formatSystemEvent('es', 'jev_handoff', { reason: 'escalation' }, 'fallback')).toBe(
            'Derivada a un agente humano por escalation.',
        );
        expect(formatSystemEvent('en', 'jev_handoff', { reason: 'escalation' }, 'fallback')).toBe(
            'Handed off to a human agent: escalation.',
        );

        expect(formatSystemEvent('es', 'media_policy_handoff', { reason: 'video' }, 'fallback')).toBe(
            'Derivada a un agente humano por política de medios: video.',
        );
        expect(formatSystemEvent('en', 'media_policy_handoff', { reason: 'video' }, 'fallback')).toBe(
            'Handed off to a human agent due to media policy: video.',
        );

        expect(formatSystemEvent('es', 'ai_fallback_handoff', { reason: 'timeout' }, 'fallback')).toBe(
            'Derivada a un agente humano por respaldo de IA: timeout.',
        );
        expect(formatSystemEvent('en', 'ai_fallback_handoff', { reason: 'timeout' }, 'fallback')).toBe(
            'Handed off to a human agent due to AI fallback: timeout.',
        );
    });

    it('trims valid parameters and ignores empty, whitespace-only, or non-whitelisted parameters', () => {
        expect(
            formatSystemEvent(
                'en',
                'human_takeover',
                { agent_name: '  Elena  ', extra: 'ignored', secret: 'nope' },
                'fallback',
            ),
        ).toBe('Elena took control of the conversation.');

        expect(formatSystemEvent('en', 'human_takeover', { agent_name: '   ' }, 'fallback')).toBe(
            '{agent_name} took control of the conversation.',
        );

        expect(formatSystemEvent('en', 'jev_handoff', { reason: '' }, 'fallback')).toBe(
            'Handed off to a human agent: {reason}.',
        );
    });

    it('returns fallback body verbatim for null, empty, whitespace-only, or unknown codes', () => {
        expect(formatSystemEvent('es', null, null, 'Mensaje original')).toBe('Mensaje original');
        expect(formatSystemEvent('en', undefined, null, 'Original message')).toBe('Original message');
        expect(formatSystemEvent('es', '', null, 'Fallback vacío')).toBe('Fallback vacío');
        expect(formatSystemEvent('en', '   ', null, 'Whitespace fallback')).toBe('Whitespace fallback');
        expect(formatSystemEvent('en', 'unknown_event', { agent_name: 'Ana' }, 'Raw fallback')).toBe('Raw fallback');
        expect(formatSystemEvent('en', 'unknown_event', null, null)).toBe('');
    });
});

describe('INT001: updateUserLocale request contract and confirmed locale', () => {
    it('sends exactly one POST /locale with JSON-only body, same-origin credentials, Accept/Content-Type, and CSRF headers', async () => {
        const fetchMock = vi.fn().mockResolvedValue(
            new Response(JSON.stringify({ locale: 'en' }), {
                status: 200,
                headers: { 'content-type': 'application/json; charset=utf-8' },
            }),
        );
        vi.stubGlobal('fetch', fetchMock);

        const result = await updateUserLocale('en');

        expect(result).toEqual({ locale: 'en' });
        expect(mockIsBrowser).toHaveBeenCalledTimes(1);
        expect(mockReadCsrfHeaders).toHaveBeenCalledWith({ 'Content-Type': 'application/json' });
        expect(fetchMock).toHaveBeenCalledTimes(1);
        expect(fetchMock).toHaveBeenCalledWith('/locale', {
            method: 'POST',
            credentials: 'same-origin',
            headers: {
                'Content-Type': 'application/json',
                Accept: 'application/json',
                'X-CSRF-TOKEN': 'csrf-token-123',
                'X-XSRF-TOKEN': 'xsrf-token-456',
            },
            body: JSON.stringify({ locale: 'en' }),
        });

        const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
        expect(JSON.parse(init.body as string)).toEqual({ locale: 'en' });
    });

    it('returns the server-confirmed locale even when it differs from the requested locale', async () => {
        const fetchMock = vi.fn().mockResolvedValue(
            new Response(JSON.stringify({ locale: 'es' }), {
                status: 200,
                headers: { 'content-type': 'application/json' },
            }),
        );
        vi.stubGlobal('fetch', fetchMock);

        const result = await updateUserLocale('en');

        expect(result).toEqual({ locale: 'es' });
        expect(fetchMock).toHaveBeenCalledTimes(1);
    });
});

describe('INT002: updateUserLocale error handling and SSR guard', () => {
    it('throws LocaleUpdateError on non-ok responses including invalid-locale rejection', async () => {
        const fetchMock = vi.fn().mockResolvedValue(
            new Response(JSON.stringify({ error: 'invalid_locale' }), {
                status: 422,
                headers: { 'content-type': 'application/json' },
            }),
        );
        vi.stubGlobal('fetch', fetchMock);

        await expect(updateUserLocale('en')).rejects.toMatchObject({
            name: 'LocaleUpdateError',
            status: 422,
        });
        await expect(updateUserLocale('en')).rejects.toBeInstanceOf(LocaleUpdateError);
    });

    it('throws LocaleUpdateError on redirected status-200 HTML login responses', async () => {
        const redirectedResponse = {
            ok: true,
            redirected: true,
            status: 200,
            headers: new Headers({ 'content-type': 'text/html; charset=utf-8' }),
            json: vi.fn(),
        } as unknown as Response;
        const fetchMock = vi.fn().mockResolvedValue(redirectedResponse);
        vi.stubGlobal('fetch', fetchMock);

        await expect(updateUserLocale('en')).rejects.toMatchObject({
            name: 'LocaleUpdateError',
            status: 200,
        });
    });

    it('throws LocaleUpdateError on non-JSON content types', async () => {
        const fetchMock = vi.fn().mockResolvedValue(
            new Response('<html><body>ok</body></html>', {
                status: 200,
                headers: { 'content-type': 'text/html' },
            }),
        );
        vi.stubGlobal('fetch', fetchMock);

        await expect(updateUserLocale('en')).rejects.toMatchObject({
            name: 'LocaleUpdateError',
            status: 200,
        });
    });

    it('throws LocaleUpdateError on malformed JSON', async () => {
        const fetchMock = vi.fn().mockResolvedValue(
            new Response('{not-valid-json', {
                status: 200,
                headers: { 'content-type': 'application/json' },
            }),
        );
        vi.stubGlobal('fetch', fetchMock);

        await expect(updateUserLocale('en')).rejects.toMatchObject({
            name: 'LocaleUpdateError',
            status: 200,
        });
    });

    it('throws LocaleUpdateError when confirmed locale is missing from JSON payload', async () => {
        const fetchMock = vi.fn().mockResolvedValue(
            new Response(JSON.stringify({ ok: true }), {
                status: 200,
                headers: { 'content-type': 'application/json' },
            }),
        );
        vi.stubGlobal('fetch', fetchMock);

        await expect(updateUserLocale('en')).rejects.toMatchObject({
            name: 'LocaleUpdateError',
            status: 200,
        });
    });

    it('throws LocaleUpdateError when confirmed locale is empty', async () => {
        const fetchMock = vi.fn().mockResolvedValue(
            new Response(JSON.stringify({ locale: '' }), {
                status: 200,
                headers: { 'content-type': 'application/json' },
            }),
        );
        vi.stubGlobal('fetch', fetchMock);

        await expect(updateUserLocale('en')).rejects.toMatchObject({
            name: 'LocaleUpdateError',
            status: 200,
        });
    });

    it('throws LocaleUpdateError when confirmed locale is unsupported', async () => {
        const fetchMock = vi.fn().mockResolvedValue(
            new Response(JSON.stringify({ locale: 'fr' }), {
                status: 200,
                headers: { 'content-type': 'application/json' },
            }),
        );
        vi.stubGlobal('fetch', fetchMock);

        await expect(updateUserLocale('en')).rejects.toMatchObject({
            name: 'LocaleUpdateError',
            status: 200,
        });
    });

    it('rejects when fetch itself fails', async () => {
        const networkError = new TypeError('Failed to fetch');
        const fetchMock = vi.fn().mockRejectedValue(networkError);
        vi.stubGlobal('fetch', fetchMock);

        await expect(updateUserLocale('en')).rejects.toBe(networkError);
    });

    it('returns null without calling fetch when running outside the browser (SSR guard)', async () => {
        mockIsBrowser.mockReturnValue(false);
        const fetchMock = vi.fn();
        vi.stubGlobal('fetch', fetchMock);

        const result = await updateUserLocale('en');

        expect(result).toBeNull();
        expect(fetchMock).not.toHaveBeenCalled();
    });
});

describe('UNIT007: filter panel labels, count summaries, and CTA states', () => {
    const FILTER_KEYS = [
        'conversations.filters.clearAll',
        'conversations.filters.apply',
        'conversations.filters.showThreads',
        'conversations.filters.showCountThreads',
        'conversations.filters.matchingCount',
        'conversations.filters.showingMatchingConversations',
        'conversations.filters.selectedInboxes',
        'conversations.window.any',
        'conversations.window.expiringShort',
        'conversations.window.expiredShort',
    ] as const;

    it('defines non-empty matching keys in both es and en dictionaries', () => {
        for (const key of FILTER_KEYS) {
            expect(Object.prototype.hasOwnProperty.call(es, key)).toBe(true);
            expect(Object.prototype.hasOwnProperty.call(en, key)).toBe(true);
            expect(es[key].length).toBeGreaterThan(0);
            expect(en[key].length).toBeGreaterThan(0);
        }
    });

    it('interpolates dynamic counts for filter summaries and mobile CTA states in es and en', () => {
        expect(t('en', 'conversations.filters.showCountThreads', { count: '12' })).toBe('Show 12 threads');
        expect(t('es', 'conversations.filters.showCountThreads', { count: '12' })).toBe('Mostrar 12 hilos');

        expect(t('en', 'conversations.filters.matchingCount', { count: '7' })).toBe('7 matching');
        expect(t('es', 'conversations.filters.matchingCount', { count: '7' })).toBe('7 coinciden');

        expect(t('en', 'conversations.filters.showingMatchingConversations', { count: '24' })).toBe(
            'Showing 24 matching conversations',
        );
        expect(t('es', 'conversations.filters.showingMatchingConversations', { count: '24' })).toBe(
            'Mostrando 24 conversaciones que coinciden',
        );

        expect(t('en', 'conversations.filters.selectedInboxes', { count: '3' })).toBe('3 selected');
        expect(t('es', 'conversations.filters.selectedInboxes', { count: '3' })).toBe('3 seleccionadas');

        expect(t('en', 'conversations.filters.apply')).toBe('Apply filters');
        expect(t('es', 'conversations.filters.apply')).toBe('Aplicar filtros');
        expect(t('en', 'conversations.filters.showThreads')).toBe('Show threads');
        expect(t('es', 'conversations.filters.showThreads')).toBe('Mostrar hilos');
        expect(t('en', 'conversations.filters.clearAll')).toBe('Clear all');
        expect(t('es', 'conversations.filters.clearAll')).toBe('Limpiar todo');

        expect(t('en', 'conversations.window.any')).toBe('Any');
        expect(t('es', 'conversations.window.any')).toBe('Cualquiera');
        expect(t('en', 'conversations.window.expiringShort')).toBe('Expiring (<4h)');
        expect(t('es', 'conversations.window.expiringShort')).toBe('Por vencer (<4h)');
        expect(t('en', 'conversations.window.expiredShort')).toBe('24h Expired');
        expect(t('es', 'conversations.window.expiredShort')).toBe('24h expirada');
    });
});
