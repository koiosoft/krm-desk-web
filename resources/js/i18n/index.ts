import { isBrowser, readCsrfHeaders } from '@/lib/realtime';

import { en } from './en';
import { es } from './es';

export const SUPPORTED_LOCALES = ['es', 'en'] as const;
export type SupportedLocale = (typeof SUPPORTED_LOCALES)[number];
export const DEFAULT_LOCALE: SupportedLocale = 'es';

export type TranslationKey = keyof typeof es;
export type Translator = (key: TranslationKey, params?: Record<string, string>) => string;

const DICTIONARIES: Record<SupportedLocale, Record<TranslationKey, string>> = {
    es,
    en,
};

const SYSTEM_EVENT_KEYS: Record<string, TranslationKey> = {
    inactivity_abandoned: 'systemEvent.inactivity_abandoned',
    reopen_human_to_bot: 'systemEvent.reopen_human_to_bot',
    human_takeover: 'systemEvent.human_takeover',
    return_to_ai: 'systemEvent.return_to_ai',
    agent_assigned: 'systemEvent.agent_assigned',
    jev_handoff: 'systemEvent.jev_handoff',
    media_policy_handoff: 'systemEvent.media_policy_handoff',
    ai_fallback_handoff: 'systemEvent.ai_fallback_handoff',
};

const ALLOWED_SYSTEM_PARAM_KEYS = ['agent_name', 'reason'] as const;

export function resolveLocale(locale?: string | null): SupportedLocale {
    if (typeof locale !== 'string') {
        return DEFAULT_LOCALE;
    }

    const normalized = locale.trim().toLowerCase();
    if (normalized === 'es' || normalized === 'en') {
        return normalized;
    }

    return DEFAULT_LOCALE;
}

export function t(locale: string | null | undefined, key: TranslationKey, params?: Record<string, string>): string {
    const dictionary = DICTIONARIES[resolveLocale(locale)];
    const template = dictionary[key];

    if (!params) {
        return template;
    }

    return template.replace(/\{([a-zA-Z0-9_]+)\}/g, (match, name: string) => {
        if (Object.prototype.hasOwnProperty.call(params, name)) {
            return params[name];
        }
        return match;
    });
}

export function createTranslator(locale?: string | null): Translator {
    const resolved = resolveLocale(locale);
    return (key: TranslationKey, params?: Record<string, string>) => t(resolved, key, params);
}

export function formatSystemEvent(
    locale: string | null | undefined,
    systemEvent?: string | null,
    systemParams?: Record<string, string | null | undefined> | null,
    fallbackBody?: string | null,
): string {
    const fallback = typeof fallbackBody === 'string' ? fallbackBody : '';

    if (typeof systemEvent !== 'string') {
        return fallback;
    }

    const code = systemEvent.trim();
    if (!code || !Object.prototype.hasOwnProperty.call(SYSTEM_EVENT_KEYS, code)) {
        return fallback;
    }

    const translationKey = SYSTEM_EVENT_KEYS[code];
    const safeParams: Record<string, string> = {};

    if (systemParams && typeof systemParams === 'object') {
        for (const paramKey of ALLOWED_SYSTEM_PARAM_KEYS) {
            if (Object.prototype.hasOwnProperty.call(systemParams, paramKey)) {
                const rawValue = systemParams[paramKey];
                if (typeof rawValue === 'string') {
                    const trimmed = rawValue.trim();
                    if (trimmed.length > 0) {
                        safeParams[paramKey] = trimmed;
                    }
                }
            }
        }
    }

    const formatted = t(locale, translationKey, safeParams);
    if (formatted.includes('{agent_name}') || formatted.includes('{reason}')) {
        return fallback;
    }

    return formatted;
}

export class LocaleUpdateError extends Error {
    readonly status?: number;

    constructor(message: string, options?: { status?: number; cause?: unknown }) {
        super(message, options?.cause !== undefined ? { cause: options.cause } : undefined);
        this.name = 'LocaleUpdateError';
        this.status = options?.status;
    }
}

export async function updateUserLocale(locale: SupportedLocale): Promise<{ locale: SupportedLocale } | null> {
    if (!isBrowser() || typeof fetch !== 'function') {
        return null;
    }

    const headers = readCsrfHeaders({ 'Content-Type': 'application/json' });
    headers['Accept'] = 'application/json';

    const response = await fetch('/locale', {
        method: 'POST',
        credentials: 'same-origin',
        headers,
        body: JSON.stringify({ locale }),
    });

    if (!response.ok || response.redirected) {
        throw new LocaleUpdateError(`Locale update failed with status ${response.status}`, {
            status: response.status,
        });
    }

    const contentType = response.headers.get('content-type') ?? '';
    if (!contentType.toLowerCase().includes('application/json')) {
        throw new LocaleUpdateError('Locale update returned a non-JSON response', {
            status: response.status,
        });
    }

    let payload: unknown;
    try {
        payload = await response.json();
    } catch (error) {
        throw new LocaleUpdateError('Locale update returned invalid JSON', {
            status: response.status,
            cause: error,
        });
    }

    if (
        !payload ||
        typeof payload !== 'object' ||
        !('locale' in payload) ||
        typeof (payload as { locale: unknown }).locale !== 'string'
    ) {
        throw new LocaleUpdateError('Locale update response did not include a confirmed locale', {
            status: response.status,
        });
    }

    const normalized = (payload as { locale: string }).locale.trim().toLowerCase();
    if (normalized !== 'es' && normalized !== 'en') {
        throw new LocaleUpdateError('Locale update response returned an unsupported locale', {
            status: response.status,
        });
    }

    return { locale: normalized };
}
