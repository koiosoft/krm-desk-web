## Specification: TASK013
Replace duplicated supported-channel lists and declarative capability checks in inbox/channel_driver.go with models.SupportedInboxChannels, models.IsSupportedInboxChannel, and the relevant model-owned capability helpers.
Preserve driver selection and inbox.ErrUnknownChannel behavior in inbox/channel_driver.go, including HTTP 422 semantics for unsupported channels.
Retain the existing inbox-to-models dependency direction in inbox/channel_driver.go and leave protocol literals such as messaging_product: "whatsapp" in inbox/whatsapp.go untouched; do not implement Meta or MercadoLibre drivers.

Precedence: Requires TASK012 (canonical channel definitions in models/inbox.go) to be completed first.
