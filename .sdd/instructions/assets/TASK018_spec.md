## Specification: TASK018
Add key={conversation.uuid} to the MessageComposer element in resources/js/pages/Conversations/Index.tsx instead of reusing an unkeyed composer across conversations.
Limit changes in resources/js/pages/Conversations/Index.tsx to the composer identity fix; do not include deferred typing, editing-inbox, clock-tick, copy-handler, banner, placeholder, or broadcast changes.