## Specification: TASK005
Replace transaction-callback dispatch in handlers/webhook/handler.go with direct queue.Dispatch calls after the read-only WithTenantOnlyTx transaction has closed.
Check each queue.Dispatch error directly in handlers/webhook/handler.go and return 500 Internal Server Error if any dispatch fails instead of returning 202 Accepted.
Change successful webhook responses in handlers/webhook/handler.go to return 202 Accepted with the actual number of successfully queued jobs rather than an assumed queued count.