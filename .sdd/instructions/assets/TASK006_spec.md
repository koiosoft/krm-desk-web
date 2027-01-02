## Specification: TASK006
Change the existing resources/js/components/conversations/MessageComposer.tsx from its current presentation to the final messaging-window chrome, computed by the component itself from the real helper getWhatsAppWindowState(conversation, nowMs) and isWhatsAppWindowExpired(conversation, nowMs) in resources/js/lib/conversation-utils.ts.

Extend MessageComposerProps in resources/js/components/conversations/MessageComposer.tsx with the window fields the component needs to derive that state on its own: messaging_window_expires_at (string or null) and channel (the inbox channel string), plus nowMs (number). Build the argument object getWhatsAppWindowState expects, { inbox: { channel } , messaging_window_expires_at }, pass nowMs, and derive the window state locally; do not import or call a caller-computed window-state prop, and do not accept a precomputed WhatsAppWindowState.

Keep the existing outboundDisabled and outboundDisabledReason props as the outbound-blocking contract and preserve the existing isOutboundBlocked behavior; do not invent WhatsApp HSM-template behavior outside the backend messaging-window contract. When outboundDisabled is true, keep the established blocked-composer behavior rather than re-deriving blocking from the window state.

Apply existing --warning-container, --on-warning-container, and --warning-border tokens for the expiring state below WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS of four hours in MessageComposer.tsx; apply --expired-container, --on-expired-container, and --expired-border for expired windows; use --ai-container, --on-ai-container, --ai-border, --note-container, --on-note-container, and --note-border only where the existing token set already defines them, and never raw hex literals.

Preserve the visible, functional Reply and Internal Note toggle in MessageComposer.tsx with outbound and internal_note modes, existing message sending, attachments, typing, and unchanged fetch/CSRF paths.

Add Mobile safe-area padding and tabular-nums timer presentation in MessageComposer.tsx without conditional component replacement or window-state-based keys that would reset the draft.

Do not change ConversationDetail.tsx, ChatHeader.tsx, MessageTimeline.tsx, ThreadDetailsContent.tsx, Index.tsx, or any Go file as part of this task; verify the change with npm run types:check, npm run check, npm run build, and npm run build:ssr.

Before implementing, read docs/ui-specs/conversations/02-desktop-chat-panel/{ast.json,screen.png} and docs/ui-specs/conversations/07-mobile-chat-fullscreen/{ast.json,screen.png} and map their exact AST nodes (Desktop: mode-reply-btn, mode-note-btn, composer-box, composer-textarea; Mobile: mobile-mode-reply, mobile-mode-note, mobile-composer-bar, mobile-input-wrap, mobile-composer-input) as the normative reference (do not improvise layout or consume code.html).
