## Specification: TASK013
Add SendOutgoingMessageJob in jobs/send_outgoing_message.go with explicit tenant_id, tenant_uuid, and message_id in its internal queue payload; run database operations through WithTenantOnlyTx.
Claim a message in jobs/send_outgoing_message.go with an atomic pending -> processing update and increment attempts only for the successful claimant; call ChannelDriver.Send only when the claim succeeds.
Persist sent on success or failed with sanitized last_error on driver failure in jobs/send_outgoing_message.go; never persist channel credentials, decrypted configuration, or webhook secrets in last_error.
Dispatch MessageSent and broadcast the resulting delivery status from jobs/send_outgoing_message.go only after the corresponding database transaction commits.