## Specification: TASK011
Replace direct ws publisher calls in handlers/presence/presence.go with corresponding methods on the injectable presence-handler broadcaster.
Preserve existing presence response contracts, event payloads, error handling, and transaction requirements in handlers/presence/presence.go; retain PublishTyping as ephemeral with BroadcastNow() == true wherever used.