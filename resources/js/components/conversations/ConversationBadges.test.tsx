/**
 * UIT001 — ConversationBadges unit tests.
 *
 * Verifies extracted badge/indicator/attachment components against expected
 * rendered markup, including null branches, classes, title, aria-label,
 * data-* attributes, delivery states, inbox history, and attachment links.
 */
import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';

import {
    AgentKindBadge,
    DeliveryStatusIndicator,
    InboxHistoryBadges,
    MessageAttachments,
} from '@/components/conversations/ConversationBadges';
import type { Attachment, ConversationInbox } from '@/types';

function makeInbox(overrides: Partial<ConversationInbox> = {}): ConversationInbox {
    return {
        uuid: '01950000-0000-7000-8000-000000000101',
        name: 'Support Email',
        channel: 'email',
        category: 'support',
        is_active: true,
        deleted_at: null,
        ...overrides,
    };
}

function makeAttachment(overrides: Partial<Attachment> = {}): Attachment {
    return {
        uuid: '01950000-0000-7000-8000-000000000901',
        original_filename: 'report.pdf',
        mime_type: 'application/pdf',
        size_bytes: 2048,
        status: 'ready',
        ...overrides,
    };
}

describe('ConversationBadges (UIT001)', () => {
    afterEach(() => {
        cleanup();
    });

    describe('AgentKindBadge', () => {
        it('renders AI badge with data-agent-kind, icon, and merged className', () => {
            render(<AgentKindBadge kind="ai" className="custom-agent-badge" />);

            const badge = screen.getByText('AI').closest('[data-agent-kind]');
            expect(badge).not.toBeNull();
            expect(badge?.getAttribute('data-agent-kind')).toBe('ai');
            expect(badge?.className).toContain('gap-1');
            expect(badge?.className).toContain('uppercase');
            expect(badge?.className).toContain('custom-agent-badge');
            expect(badge?.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
        });

        it('renders Human badge with data-agent-kind and outline classes', () => {
            render(<AgentKindBadge kind="human" />);

            const badge = screen.getByText('Human').closest('[data-agent-kind]');
            expect(badge).not.toBeNull();
            expect(badge?.getAttribute('data-agent-kind')).toBe('human');
            expect(badge?.className).toContain('text-[10px]');
            expect(badge?.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
        });
    });

    describe('DeliveryStatusIndicator', () => {
        it.each([
            {
                status: 'pending' as const,
                label: 'Queued',
                attempts: 1,
                title: 'Queued (1 attempt)',
                destructive: false,
            },
            {
                status: 'processing' as const,
                label: 'Sending',
                attempts: 2,
                title: 'Sending (2 attempts)',
                destructive: false,
            },
            { status: 'sent' as const, label: 'Sent', attempts: 1, title: 'Sent (1 attempt)', destructive: false },
            {
                status: 'failed' as const,
                label: 'Failed',
                attempts: 3,
                title: 'Failed (3 attempts)',
                destructive: true,
            },
        ])(
            'renders $status state with title, classes, and data-delivery-status',
            ({ status, label, attempts, title, destructive }) => {
                render(<DeliveryStatusIndicator status={status} attempts={attempts} lastError={null} />);

                const indicator = screen.getByText(label).closest('[data-delivery-status]');
                expect(indicator).not.toBeNull();
                expect(indicator?.getAttribute('data-delivery-status')).toBe(status);
                expect(indicator?.getAttribute('title')).toBe(title);
                expect(indicator?.className).toContain(destructive ? 'text-destructive' : 'text-muted-foreground');
                expect(indicator?.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
            },
        );

        it('includes lastError in title when present', () => {
            render(<DeliveryStatusIndicator status="failed" attempts={2} lastError="SMTP timeout" />);

            const indicator = screen.getByText('Failed').closest('[data-delivery-status]');
            expect(indicator?.getAttribute('title')).toBe('Failed: SMTP timeout');
        });
    });

    describe('InboxHistoryBadges', () => {
        it('returns null for an active non-deleted inbox', () => {
            const { container } = render(<InboxHistoryBadges inbox={makeInbox()} />);
            expect(container.firstChild).toBeNull();
        });

        it('renders Archived inbox badge when deleted_at is set', () => {
            render(<InboxHistoryBadges inbox={makeInbox({ deleted_at: '2026-12-01T00:00:00Z' })} />);

            const label = screen.getByText('Archived inbox');
            expect(label).toBeTruthy();
            expect(label.parentElement?.className).toContain('bg-muted/60');
            expect(label.parentElement?.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
        });

        it('renders Inactive inbox badge when not deleted and inactive', () => {
            render(<InboxHistoryBadges inbox={makeInbox({ is_active: false })} />);

            const badge = screen.getByText('Inactive inbox');
            expect(badge).toBeTruthy();
            expect(badge.className).toContain('text-[10px]');
            expect(badge.className).toContain('text-muted-foreground');
        });
    });

    describe('MessageAttachments', () => {
        it('returns null when attachments are undefined or empty', () => {
            const { container: c1 } = render(<MessageAttachments />);
            expect(c1.firstChild).toBeNull();

            const { container: c2 } = render(<MessageAttachments attachments={[]} />);
            expect(c2.firstChild).toBeNull();
        });

        it('renders pending attachment with fallback filename, size, and status attributes', () => {
            render(
                <MessageAttachments
                    attachments={[makeAttachment({ status: 'pending', original_filename: '', size_bytes: 1024 })]}
                />,
            );

            const region = screen.getByLabelText('Message attachments');
            const item = region.querySelector('[data-attachment-status="pending"]');
            expect(item?.getAttribute('data-attachment-uuid')).toBe('01950000-0000-7000-8000-000000000901');
            expect(within(region).getByText('attachment')).toBeTruthy();
            expect(within(region).getByText('Pending')).toBeTruthy();
        });

        it('renders failed attachment without size when size_bytes is 0', () => {
            render(
                <MessageAttachments
                    attachments={[makeAttachment({ status: 'failed', original_filename: 'bad.bin', size_bytes: 0 })]}
                />,
            );

            const region = screen.getByLabelText('Message attachments');
            const item = region.querySelector('[data-attachment-status="failed"]');
            expect(item?.className).toContain('border-destructive/40');
            expect(within(region).getByText('bad.bin')).toBeTruthy();
            expect(within(region).getByText('Failed')).toBeTruthy();
            expect(within(region).queryByText('0 B')).toBeNull();
        });

        it('renders ready image, audio, video, and document attachments with download links', () => {
            render(
                <MessageAttachments
                    attachments={[
                        makeAttachment({ uuid: 'att-img', original_filename: 'photo.png', mime_type: 'image/png' }),
                        makeAttachment({
                            uuid: 'att-aud',
                            original_filename: 'voice.ogg',
                            mime_type: 'application/ogg',
                        }),
                        makeAttachment({ uuid: 'att-vid', original_filename: 'clip.mp4', mime_type: 'video/mp4' }),
                        makeAttachment({
                            uuid: 'att-doc',
                            original_filename: 'guide.pdf',
                            mime_type: 'application/pdf',
                        }),
                    ]}
                />,
            );

            const region = screen.getByLabelText('Message attachments');
            expect(region.querySelectorAll('[data-attachment-status="ready"]')).toHaveLength(4);

            const img = within(region).getByRole('img', { name: 'photo.png' });
            expect(img.getAttribute('loading')).toBe('lazy');
            expect(img.getAttribute('src')).toContain('att-img');
            expect(img.closest('a')?.getAttribute('target')).toBe('_blank');
            expect(img.closest('a')?.getAttribute('rel')).toBe('noopener noreferrer');

            const audio = region.querySelector('audio');
            expect(audio?.getAttribute('preload')).toBe('metadata');
            expect(audio?.getAttribute('src')).toContain('att-aud');

            const video = region.querySelector('video');
            expect(video?.getAttribute('preload')).toBe('metadata');
            expect(video?.getAttribute('src')).toContain('att-vid');

            const downloadLinks = within(region).getAllByRole('link', { name: 'Download' });
            expect(downloadLinks).toHaveLength(4);
            expect(downloadLinks[3]?.getAttribute('download')).toBe('guide.pdf');
            expect(downloadLinks[3]?.getAttribute('href')).toContain('att-doc');
        });
    });
});
