## Specification: TASK020
Extend the existing DownloadWhatsAppMediaJob source file with an AttachmentReady re-enqueue hook after successful media readiness persistence.
Re-enqueue ProcessAITurnJob in the download job source file only when the effective media_policy is 'analyze_with_ai' and the primary model supports_vision is true.
Perform the attachment-ready dispatch explicitly after commit in the download job source file and return dispatch errors; do not wait for download or re-enqueue analysis for handoff_human, ask_text, or vision-disabled configurations.


## Updated Deadlock Fix (`ready` and `failed`)
When `media_policy == 'analyze_with_ai'` and `primary_model.supports_vision == true`, `DownloadWhatsAppMediaJob` (`jobs/download_whatsapp_media.go`) **MUST** re-enqueue `ProcessAITurnJob` post-COMMIT on **both** `ready` and `failed` transitions. On `failed`, `ProcessAITurnJob` skips the LLM and executes 0-token `handoff_human` with `reason = 'attachment_failed_fallback'`.
