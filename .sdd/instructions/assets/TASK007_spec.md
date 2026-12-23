## Specification: TASK007
Add ChannelDriver and its registry in inbox/channel_driver.go, registering exactly the required channel constants email, livechat, whatsapp, meta, and mercadolibre.
Implement safe stub drivers in inbox/channel_driver.go that support the outgoing job contract without real external integrations, webhook consumers, polling goroutines, or external delivery claims.
Reject unknown channel names through inbox/channel_driver.go so request handlers can return 422 Unprocessable Entity.