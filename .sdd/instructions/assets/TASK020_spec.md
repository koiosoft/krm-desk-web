## Specification: TASK020
Extend the existing DownloadWhatsAppMediaJob source file with an AttachmentReady re-enqueue hook after successful media readiness persistence.
Re-enqueue ProcessAITurnJob in the download job source file only when the effective media_policy is 'analyze_with_ai' and the primary model supports_vision is true.
Perform the attachment-ready dispatch explicitly after commit in the download job source file and return dispatch errors; do not wait for download or re-enqueue analysis for handoff_human, ask_text, or vision-disabled configurations.