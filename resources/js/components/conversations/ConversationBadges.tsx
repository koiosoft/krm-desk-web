import {
    AlertCircle,
    Archive,
    Bot,
    CheckCheck,
    Clock,
    Download,
    FileText,
    Loader2,
    Paperclip,
    User,
} from 'lucide-react';

import { Badge } from '@/components/ui/badge';
import { buildAttachmentUrl, DELIVERY_STATUS_LABELS, formatAttachmentBytes } from '@/lib/conversation-utils';
import { cn } from '@/lib/utils';
import type { AgentKind, Attachment, ConversationInbox, MessageDeliveryStatus } from '@/types';

export function AgentKindBadge({ kind, className }: { kind: AgentKind; className?: string }) {
    const isAi = kind === 'ai';

    return (
        <Badge
            variant={isAi ? 'secondary' : 'outline'}
            data-agent-kind={kind}
            className={cn('gap-1 px-1.5 py-0 text-[10px] font-medium uppercase', className)}
        >
            {isAi ? <Bot className="size-2.5" aria-hidden="true" /> : <User className="size-2.5" aria-hidden="true" />}
            <span>{isAi ? 'AI' : 'Human'}</span>
        </Badge>
    );
}

export function DeliveryStatusIndicator({
    status,
    attempts,
    lastError,
}: {
    status: MessageDeliveryStatus;
    attempts: number;
    lastError: string | null;
}) {
    const label = DELIVERY_STATUS_LABELS[status] ?? status;

    return (
        <span
            data-delivery-status={status}
            title={lastError ? `${label}: ${lastError}` : `${label} (${attempts} attempt${attempts === 1 ? '' : 's'})`}
            className={cn(
                'inline-flex items-center gap-1 text-[11px] font-medium',
                status === 'failed' ? 'text-destructive' : 'text-muted-foreground',
            )}
        >
            {status === 'pending' ? <Clock className="size-3" aria-hidden="true" /> : null}
            {status === 'processing' ? <Loader2 className="size-3 animate-spin" aria-hidden="true" /> : null}
            {status === 'sent' ? <CheckCheck className="size-3 text-primary" aria-hidden="true" /> : null}
            {status === 'failed' ? <AlertCircle className="size-3 text-destructive" aria-hidden="true" /> : null}
            <span>{label}</span>
        </span>
    );
}

export function InboxHistoryBadges({ inbox }: { inbox: ConversationInbox }) {
    if (inbox.deleted_at !== null) {
        return (
            <Badge variant="outline" className="gap-1 border-border bg-muted/60 text-[10px] text-muted-foreground">
                <Archive className="size-2.5" aria-hidden="true" />
                <span>Archived inbox</span>
            </Badge>
        );
    }

    if (!inbox.is_active) {
        return (
            <Badge variant="outline" className="text-[10px] text-muted-foreground">
                Inactive inbox
            </Badge>
        );
    }

    return null;
}

export function MessageAttachments({ attachments }: { attachments?: Attachment[] }) {
    if (!attachments || attachments.length === 0) {
        return null;
    }

    return (
        <div className="flex flex-col gap-2 pt-1" aria-label="Message attachments">
            {attachments.map((attachment) => {
                const sizeLabel = formatAttachmentBytes(attachment.size_bytes);
                const displayName = attachment.original_filename || 'attachment';

                if (attachment.status === 'pending') {
                    return (
                        <div
                            key={attachment.uuid}
                            data-attachment-uuid={attachment.uuid}
                            data-attachment-status="pending"
                            className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-background/80 px-3 py-2 text-xs"
                        >
                            <div className="flex min-w-0 items-center gap-2">
                                <Loader2
                                    className="size-3.5 shrink-0 animate-spin text-muted-foreground"
                                    aria-hidden="true"
                                />
                                <span className="truncate font-medium text-foreground">{displayName}</span>
                                <span className="shrink-0 text-muted-foreground">{sizeLabel}</span>
                            </div>
                            <Badge variant="outline" className="text-[10px]">
                                Pending
                            </Badge>
                        </div>
                    );
                }

                if (attachment.status === 'failed') {
                    return (
                        <div
                            key={attachment.uuid}
                            data-attachment-uuid={attachment.uuid}
                            data-attachment-status="failed"
                            className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs"
                        >
                            <div className="flex min-w-0 items-center gap-2">
                                <AlertCircle className="size-3.5 shrink-0 text-destructive" aria-hidden="true" />
                                <span className="truncate font-medium text-foreground">{displayName}</span>
                                {attachment.size_bytes > 0 ? (
                                    <span className="shrink-0 text-muted-foreground">{sizeLabel}</span>
                                ) : null}
                            </div>
                            <Badge variant="outline" className="border-destructive/40 text-[10px] text-destructive">
                                Failed
                            </Badge>
                        </div>
                    );
                }

                const attachmentUrl = buildAttachmentUrl(attachment.uuid);
                const mime = attachment.mime_type.toLowerCase();
                const isImage = mime.startsWith('image/');
                const isAudio = mime.startsWith('audio/') || mime === 'application/ogg';
                const isVideo = mime.startsWith('video/');

                return (
                    <div
                        key={attachment.uuid}
                        data-attachment-uuid={attachment.uuid}
                        data-attachment-status="ready"
                        className="flex flex-col gap-2 rounded-lg border border-border bg-background/80 p-2.5 text-xs"
                    >
                        {isImage ? (
                            <a
                                href={attachmentUrl}
                                target="_blank"
                                rel="noopener noreferrer"
                                className="block overflow-hidden rounded-md border border-border bg-muted/30"
                            >
                                <img
                                    src={attachmentUrl}
                                    alt={displayName}
                                    loading="lazy"
                                    className="max-h-64 w-auto max-w-full object-contain"
                                />
                            </a>
                        ) : null}

                        {isAudio ? (
                            <audio controls preload="metadata" src={attachmentUrl} className="w-full max-w-xs" />
                        ) : null}

                        {isVideo ? (
                            <video
                                controls
                                preload="metadata"
                                src={attachmentUrl}
                                className="max-h-64 w-full rounded-md border border-border bg-muted/30"
                            />
                        ) : null}

                        <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex min-w-0 items-center gap-2">
                                {isImage || isAudio || isVideo ? (
                                    <Paperclip className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                                ) : (
                                    <FileText className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                                )}
                                <span className="truncate font-medium text-foreground">{displayName}</span>
                                <span className="shrink-0 text-muted-foreground">{sizeLabel}</span>
                                <Badge variant="outline" className="text-[10px]">
                                    Ready
                                </Badge>
                            </div>

                            <a
                                href={attachmentUrl}
                                download={displayName}
                                target="_blank"
                                rel="noopener noreferrer"
                                className="inline-flex shrink-0 items-center gap-1 font-medium text-primary hover:underline"
                            >
                                <Download className="size-3" aria-hidden="true" />
                                <span>Download</span>
                            </a>
                        </div>
                    </div>
                );
            })}
        </div>
    );
}
