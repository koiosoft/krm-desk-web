/// <reference types="node" />
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

const LAYER_2_TOKENS = [
    'surface',
    'border-strong',
    'on-surface-variant',
    'on-surface-subtle',
    'ai-container',
    'on-ai-container',
    'ai-border',
    'warning-container',
    'on-warning-container',
    'warning-border',
    'expired-container',
    'on-expired-container',
    'expired-border',
    'note-container',
    'on-note-container',
    'note-border',
    'unread-badge',
    'on-unread-badge',
    'emerald-dot',
    'channel-whatsapp',
    'channel-instagram',
    'channel-mercadolibre',
    'channel-livechat',
    'channel-email',
] as const;

const INVARIANT_TOKENS = ['unread-badge', 'on-unread-badge', 'emerald-dot'] as const;

const NEW_UI_PRIMITIVES = [
    'popover.tsx',
    'dialog.tsx',
    'sheet.tsx',
    'select.tsx',
    'tabs.tsx',
    'tooltip.tsx',
    'separator.tsx',
    'textarea.tsx',
    'checkbox.tsx',
] as const;

const TAILWIND_PALETTE_REGEX =
    /\b(?:bg|text|border|ring|outline|fill|stroke|divide|from|via|to|shadow)-(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)-\d{2,3}\b/;

const HEX_LITERAL_REGEX = /#[0-9a-fA-F]{3,8}\b/;

function extractBlock(css: string, selector: string): string {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const match = new RegExp(`(?:^|\\n)\\s*${escaped}\\s*\\{`).exec(css);
    if (!match) {
        throw new Error(`Block not found for selector: ${selector}`);
    }
    const openBrace = match.index + match[0].length - 1;
    let depth = 0;
    for (let i = openBrace; i < css.length; i++) {
        if (css[i] === '{') depth++;
        if (css[i] === '}') depth--;
        if (depth === 0) {
            return css.slice(openBrace + 1, i);
        }
    }
    throw new Error(`Closing brace not found for selector: ${selector}`);
}

function parseDeclarations(block: string): Map<string, string> {
    const map = new Map<string, string>();
    for (const match of block.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
        map.set(match[1], match[2].trim());
    }
    return map;
}

describe('Design token contract (app.css)', () => {
    const cssPath = resolve(import.meta.dirname, 'app.css');
    const css = readFileSync(cssPath, 'utf8');
    const rootVars = parseDeclarations(extractBlock(css, ':root'));
    const darkVars = parseDeclarations(extractBlock(css, '.dark'));
    const themeVars = parseDeclarations(extractBlock(css, '@theme inline'));

    it('declares all 24 Layer-2 operational tokens in :root, .dark, and @theme inline', () => {
        expect(LAYER_2_TOKENS).toHaveLength(24);
        expect(rootVars.get('--surface')).not.toBe(darkVars.get('--surface'));

        for (const token of LAYER_2_TOKENS) {
            expect(rootVars.has(`--${token}`), `:root missing --${token}`).toBe(true);
            expect(darkVars.has(`--${token}`), `.dark missing --${token}`).toBe(true);
            expect(themeVars.get(`--color-${token}`), `@theme inline missing --color-${token}`).toBe(`var(--${token})`);
        }
    });

    it('keeps invariant tokens identical between :root and .dark (case-insensitive)', () => {
        for (const token of INVARIANT_TOKENS) {
            const lightVal = rootVars.get(`--${token}`)?.toLowerCase();
            const darkVal = darkVars.get(`--${token}`)?.toLowerCase();
            expect(lightVal, `:root missing --${token}`).toBeDefined();
            expect(darkVal, `.dark missing --${token}`).toBeDefined();
            expect(darkVal, `--${token} mismatch between :root and .dark`).toBe(lightVal);
        }
    });

    it('contains no Tailwind palette color classes or hex literals in the 9 new UI primitives', () => {
        const uiDir = resolve(import.meta.dirname, '../js/components/ui');

        for (const file of NEW_UI_PRIMITIVES) {
            const content = readFileSync(resolve(uiDir, file), 'utf8');
            expect(content, `${file} contains a Tailwind palette color class`).not.toMatch(TAILWIND_PALETTE_REGEX);
            expect(content, `${file} contains a hex color literal`).not.toMatch(HEX_LITERAL_REGEX);
        }
    });
});
