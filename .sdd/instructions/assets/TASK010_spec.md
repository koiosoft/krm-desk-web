## Specification: TASK010
Change jobs/download_whatsapp_media.go to remove the newly written file when the attachment update reports affected == 0 instead of leaving an orphaned file on disk.
Limit cleanup in jobs/download_whatsapp_media.go to the newly written file so a losing download cannot delete the winning attachment's stored media.