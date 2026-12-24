## Specification: TASK023
Extend resources/js/pages/Conversations/Index.tsx to render attachment status and ready content through protected /attachments/{uuid} URLs, and add a selector limited to one optional file.
Submit attachment messages as multipart/form-data in resources/js/pages/Conversations/Index.tsx, permitting an empty body when a file is selected while retaining text-only messaging.
Show an expired WhatsApp 24-hour messaging-window banner in resources/js/pages/Conversations/Index.tsx and block only outbound composition when expired; keep internal_note composition and submission available.
Keep resources/js/pages/Conversations/Index.tsx as a minimal vertical slice without the deferred Sprint 2B modular refactor or automation features.