---
primary: '#0F172A'
on-primary: '#FFFFFF'
secondary: '#F1F5F9'
on-secondary: '#0F172A'
background: '#F8FAFC'
on-background: '#0F172A'
surface: '#FFFFFF'
on-surface: '#0F172A'
on-surface-variant: '#475569'
on-surface-subtle: '#64748B'
border: '#E2E8F0'
border-strong: '#CBD5E1'
ai-container: '#EEF2FF'
on-ai-container: '#4338CA'
ai-border: '#C7D2FE'
warning-container: '#FEF3C7'
on-warning-container: '#B45309'
warning-border: '#FDE68A'
expired-container: '#FEF2F2'
on-expired-container: '#B91C1C'
expired-border: '#FECACA'
note-container: '#FEFCE8'
on-note-container: '#854D0E'
note-border: '#FEF08A'
unread-badge: '#2563EB'
on-unread-badge: '#FFFFFF'
emerald-dot: '#10B981'
whatsapp-brand: '#16A34A'
instagram-brand: '#DB2777'
mercadolibre-brand: '#D97706'
livechat-brand: '#475569'
typography:
  headline-lg:
    fontFamily: Inter
    fontSize: 20px
    fontWeight: 700
    lineHeight: 28px
    letterSpacing: -0.02em
  headline-md:
    fontFamily: Inter
    fontSize: 16px
    fontWeight: 600
    lineHeight: 24px
    letterSpacing: -0.01em
  title-sm:
    fontFamily: Inter
    fontSize: 14px
    fontWeight: 600
    lineHeight: 20px
    letterSpacing: -0.01em
  body-md:
    fontFamily: Inter
    fontSize: 14px
    fontWeight: 400
    lineHeight: 20px
  body-sm:
    fontFamily: Inter
    fontSize: 13px
    fontWeight: 400
    lineHeight: 18px
  label-lg:
    fontFamily: Inter
    fontSize: 13px
    fontWeight: 500
    lineHeight: 18px
  label-md:
    fontFamily: Inter
    fontSize: 12px
    fontWeight: 500
    lineHeight: 16px
  label-sm:
    fontFamily: Inter
    fontSize: 12px
    fontWeight: 600
    lineHeight: 14px
    letterSpacing: 0.01em
spacing:
  xs: 4px
  sm: 8px
  md: 12px
  lg: 16px
  xl: 20px
  2xl: 24px
rounded:
  sm: 4px
  DEFAULT: 6px
  md: 8px
  lg: 12px
  full: 9999px
motion:
  state-change:
    duration: 120ms
    delay: 0ms
    timingFunction: ease-out
  surface-enter:
    duration: 180ms
    delay: 0ms
    timingFunction: cubic-bezier(0.2, 0, 0, 1)
---

# KRM-Desk Design System

## Overview

KRM-Desk is a multi-tenant omnichannel customer support and AI agent workspace supporting WhatsApp, Live Chat, Instagram, MercadoLibre, and Email. The visual style is clean, high-density operational B2B SaaS: crisp 1px borders, zero visual fluff, and high information scannability. Light mode is the primary workspace polarity, using cool off-white canvas framing and pure white operational surfaces so tenant branding can be injected cleanly without breaking contrast.

## Colors

The palette uses Slate 900 (`#0F172A`) as the primary action and active state color against pure white (`#FFFFFF`) and cool off-white (`#F8FAFC`) surfaces, paired with `#E2E8F0` 1px hairline dividers. Status and semantic badges use subtle tinted pills—never loud saturated blocks.

- **Primary:** Slate 900 (`#0F172A`) for active navigation pills, primary buttons, and key emphasis.
- **Surfaces & Borders:** `#F8FAFC` app canvas, `#FFFFFF` primary workspace surface, and `#E2E8F0` hairline dividers.
- **AI Active (`Sofía IA`):** Soft Indigo tint (`#EEF2FF` background, `#4338CA` text, `#C7D2FE` border).
- **Human Control:** Soft Slate tint (`#F1F5F9` background, `#0F172A` text).
- **Realtime & Availability:** Emerald dot (`#10B981`) for connected/online states; Amber tint (`#FEF3C7` background, `#B45309` text) for disconnected or 24h WhatsApp window expiration warnings.
- **Unread Counter:** `#2563EB` or `#0F172A` compact pill with white text.

```yaml
colors:
  primary: "#0F172A"
  on-primary: "#FFFFFF"
  secondary: "#F1F5F9"
  on-secondary: "#0F172A"
  background: "#F8FAFC"
  on-background: "#0F172A"
  surface: "#FFFFFF"
  on-surface: "#0F172A"
  on-surface-variant: "#475569"
  on-surface-subtle: "#64748B"
  border: "#E2E8F0"
  border-strong: "#CBD5E1"
  ai-container: "#EEF2FF"
  on-ai-container: "#4338CA"
  ai-border: "#C7D2FE"
  warning-container: "#FEF3C7"
  on-warning-container: "#B45309"
  warning-border: "#FDE68A"
  expired-container: "#FEF2F2"
  on-expired-container: "#B91C1C"
  expired-border: "#FECACA"
  note-container: "#FEFCE8"
  on-note-container: "#854D0E"
  note-border: "#FEF08A"
  unread-badge: "#2563EB"
  on-unread-badge: "#FFFFFF"
  emerald-dot: "#10B981"
  whatsapp-brand: "#16A34A"
  instagram-brand: "#DB2777"
  mercadolibre-brand: "#D97706"
  livechat-brand: "#475569"
```

## Typography

KRM-Desk uses **Inter** across all interface levels for crisp legibility at high information density, with `tabular-nums` applied to timestamps, counters, and operational timers. Icons use crisp inline SVGs matching Lucide (16px, stroke-width 1.75px) plus compact channel micro-icons.

Icons: inline SVG

```yaml
typography:
  headline-lg:
    fontFamily: "Inter"
    fontSize: 20px
    fontWeight: 700
    lineHeight: 28px
    letterSpacing: -0.02em
  headline-md:
    fontFamily: "Inter"
    fontSize: 16px
    fontWeight: 600
    lineHeight: 24px
    letterSpacing: -0.01em
  title-sm:
    fontFamily: "Inter"
    fontSize: 14px
    fontWeight: 600
    lineHeight: 20px
    letterSpacing: -0.01em
  body-md:
    fontFamily: "Inter"
    fontSize: 14px
    fontWeight: 400
    lineHeight: 20px
  body-sm:
    fontFamily: "Inter"
    fontSize: 13px
    fontWeight: 400
    lineHeight: 18px
  label-lg:
    fontFamily: "Inter"
    fontSize: 13px
    fontWeight: 500
    lineHeight: 18px
  label-md:
    fontFamily: "Inter"
    fontSize: 12px
    fontWeight: 500
    lineHeight: 16px
  label-sm:
    fontFamily: "Inter"
    fontSize: 12px
    fontWeight: 600
    lineHeight: 14px
    letterSpacing: 0.01em
```

## Layout & Spacing

The application shell is a full-viewport (`100dvh`, `overflow-hidden` on desktop) workspace with a ~52px horizontal top navigation bar, a compact 1-row page header (~44px), a 1-row list toolbar, and a full-width scrollable thread list. A 4px base grid governs all padding and gaps.

```yaml
spacing:
  xs: 4px
  sm: 8px
  md: 12px
  lg: 16px
  xl: 20px
  2xl: 24px
```

## Elevation & Depth

KRM-Desk relies on **flat tonal separation and 1px hairline borders** (`#E2E8F0`) rather than drop shadows. Conversation rows are flat table-like rows separated by 1px horizontal dividers—never nested card-in-card containers. Subtle hover states (`#F8FAFC`) provide immediate row feedback without elevation shifts.

## Shapes

Inputs, buttons, and panels use subtle `6px`–`8px` radii (`rounded-md` / `rounded-lg`), while status pills, filter chips, and avatars use full pill radii (`9999px`).

```yaml
rounded:
  sm: 4px
  DEFAULT: 6px
  md: 8px
  lg: 12px
  full: 9999px
```

## Motion & Micro-interaction

Interactions are crisp and immediate, with 100ms–150ms color and opacity transitions on row hovers, tab switches, and dropdowns. Nothing loops or animates purely for decoration.

```yaml
motion:
  state-change:
    duration: 120ms
    delay: 0ms
    timingFunction: ease-out
  surface-enter:
    duration: 180ms
    delay: 0ms
    timingFunction: cubic-bezier(0.2, 0, 0, 1)
```

## Voice & Content Strategy

Copy is direct, operational, and concise in English UI chrome with authentic Spanish/LATAM customer thread content. Use sentence case for labels and tabs, concise relative timestamps (`2m`, `14m`, `16:17`, `Yesterday`), and explicit operational statuses (`Sofía IA`, `Human`, `Open`, `Pending`, `2h left`, `24h expired`).

## Components

Component implementations live as individual HTML sticker sheet files in
`components/`. Each file contains the canonical, styled HTML components with
`<!-- COMPONENT: name -->` comment markers. Read each file before use.

- **Button** → `@components/button.html` — `button-primary`, `button-icon`, `button-with-icon`
- **Chip** → `@components/chip.html` — `chip-action`, `chip-input`, `chip-with-icon`
- **Input Field** → `@components/input-field.html` — `input-field-text`, `input-field-icon`
- **List** → `@components/list.html` — `list-single`, `list-two-line`, `list-leading-icon`, `list-trailing-action`, `list-interactive`, `list-interactive-2`
- **Tabs** → `@components/tabs.html` — `tabs-horizontal`, `tabs-with-icon`

## Do's and Don'ts

- **DO** use flat, full-width table-like rows separated by 1px `#E2E8F0` horizontal dividers.
- **DO** keep the top navigation bar clean and identical to the existing KRM-Desk shell (KOIOSOFT logo, Dashboard, Inboxes, active dark pill Conversations, workspace selector, KOIOSOFT Admin, Log out).
- **DON'T** use card-in-card containers or shadows for conversation rows.
- **DON'T** render a permanent/fixed left filter card, an "INBOX" eyebrow label, a "+ New conversation" button, or a right-side empty-state card ("Select a conversation").
