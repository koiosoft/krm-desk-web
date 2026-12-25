## Specification: TASK002
Change mediaDownloadHTTPClient in inbox/whatsapp.go to clone the underlying http.Client struct before assigning CheckRedirect instead of modifying a shared client.
Keep Authorization: Bearer <accessToken> on the initial GET to the validated Meta media host in inbox/whatsapp.go; do not remove the credential required by the initial media download.
Change CheckRedirect in inbox/whatsapp.go to validate every redirect URL through MediaHostAllowlist.ValidateURL, rechecking scheme, port, and allowlist membership on each hop.
Change redirect credential forwarding in inbox/whatsapp.go to remove Authorization whenever the redirected hostname or effective port differs from the initial URL; compare hostnames case-insensitively and treat implicit HTTPS and HTTP ports as 443 and 80 respectively.
Bound media redirects in inbox/whatsapp.go by rejecting redirects when len(via) >= 5, matching the supplied redirect-hardening example.