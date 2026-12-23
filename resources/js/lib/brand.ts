import type { CSSProperties } from 'react';

import type { TenantSummary } from '@/types';

export type BrandStyle = CSSProperties & {
    '--primary': string;
    '--primary-foreground': '#ffffff' | '#0a0a0a';
    '--accent': string;
};

const DEFAULT_BRAND_PRIMARY = '#0f172a';
const DEFAULT_BRAND_ACCENT = '#38bdf8';
const HEX_COLOR_PATTERN = /^#?([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/;

/**
 * Normalizes a 3- or 6-digit hex color string into lowercase `#rrggbb` form.
 */
export function normalizeHexColor(value: string | null | undefined): string | null {
    if (!value) {
        return null;
    }

    const trimmed = value.trim();
    const match = HEX_COLOR_PATTERN.exec(trimmed);
    if (!match) {
        return null;
    }

    const hex = match[1];
    if (hex.length === 3) {
        return `#${hex[0]}${hex[0]}${hex[1]}${hex[1]}${hex[2]}${hex[2]}`.toLowerCase();
    }

    return `#${hex.toLowerCase()}`;
}

function linearizeSrgbChannel(channel: number): number {
    const srgb = channel / 255;
    return srgb <= 0.04045 ? srgb / 12.92 : ((srgb + 0.055) / 1.055) ** 2.4;
}

/**
 * Computes WCAG 2.x relative luminance in [0, 1] for a hex color.
 */
export function getRelativeLuminance(hexColor: string): number {
    const normalized = normalizeHexColor(hexColor);
    if (!normalized) {
        return 0;
    }

    const red = Number.parseInt(normalized.slice(1, 3), 16);
    const green = Number.parseInt(normalized.slice(3, 5), 16);
    const blue = Number.parseInt(normalized.slice(5, 7), 16);

    return (
        0.2126 * linearizeSrgbChannel(red) + 0.7152 * linearizeSrgbChannel(green) + 0.0722 * linearizeSrgbChannel(blue)
    );
}

const DARK_FOREGROUND_LUMINANCE = getRelativeLuminance('#0a0a0a');
const LIGHT_FOREGROUND_LUMINANCE = 1;

/**
 * Chooses `#ffffff` or `#0a0a0a` for maximum WCAG contrast against `brandPrimary`.
 */
export function computeContrastForeground(brandPrimary: string | null | undefined): '#ffffff' | '#0a0a0a' {
    const normalized = normalizeHexColor(brandPrimary) ?? DEFAULT_BRAND_PRIMARY;
    const backgroundLuminance = getRelativeLuminance(normalized);

    const whiteContrast = (LIGHT_FOREGROUND_LUMINANCE + 0.05) / (backgroundLuminance + 0.05);
    const darkContrast = (backgroundLuminance + 0.05) / (DARK_FOREGROUND_LUMINANCE + 0.05);

    return whiteContrast >= darkContrast ? '#ffffff' : '#0a0a0a';
}

/**
 * Derives reactive CSS custom properties for the active tenant's white-label theme.
 */
export function buildBrandCssVariables(
    tenant: Pick<TenantSummary, 'brand_primary' | 'brand_accent'> | null | undefined,
): BrandStyle {
    const primary = normalizeHexColor(tenant?.brand_primary) ?? DEFAULT_BRAND_PRIMARY;
    const accent = normalizeHexColor(tenant?.brand_accent) ?? DEFAULT_BRAND_ACCENT;

    return {
        '--primary': primary,
        '--primary-foreground': computeContrastForeground(primary),
        '--accent': accent,
    };
}

/**
 * Returns 1-2 uppercase initials for a tenant name fallback avatar.
 */
export function getTenantInitials(name: string | null | undefined): string {
    if (!name) {
        return 'KD';
    }

    const words = name
        .trim()
        .split(/\s+/)
        .filter((word) => word.length > 0);

    if (words.length === 0) {
        return 'KD';
    }

    if (words.length === 1) {
        return words[0].slice(0, 2).toUpperCase();
    }

    return `${words[0][0]}${words[1][0]}`.toUpperCase();
}
