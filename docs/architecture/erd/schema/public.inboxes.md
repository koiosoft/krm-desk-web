# public.inboxes

## Columns

| Name               | Type                        | Default                             | Nullable | Children                                                                                                | Parents                             | Comment |
| ------------------ | --------------------------- | ----------------------------------- | -------- | ------------------------------------------------------------------------------------------------------- | ----------------------------------- | ------- |
| category           | text                        | 'general'::text                     | false    |                                                                                                         |                                     |         |
| channel            | text                        |                                     | false    |                                                                                                         |                                     |         |
| created_at         | timestamp(6) with time zone |                                     | true     |                                                                                                         |                                     |         |
| deleted_at         | timestamp(6) with time zone |                                     | true     |                                                                                                         |                                     |         |
| encrypted_config   | text                        |                                     | false    |                                                                                                         |                                     |         |
| from_address       | text                        |                                     | true     |                                                                                                         |                                     |         |
| from_name_template | text                        |                                     | true     |                                                                                                         |                                     |         |
| id                 | bigint                      | nextval('inboxes_id_seq'::regclass) | false    | [public.conversations](public.conversations.md) [public.webhook_endpoints](public.webhook_endpoints.md) |                                     |         |
| is_active          | boolean                     | true                                | false    |                                                                                                         |                                     |         |
| name               | text                        |                                     | false    |                                                                                                         |                                     |         |
| reply_to_address   | text                        |                                     | true     |                                                                                                         |                                     |         |
| tenant_id          | bigint                      |                                     | false    |                                                                                                         | [public.tenants](public.tenants.md) |         |
| updated_at         | timestamp(6) with time zone |                                     | true     |                                                                                                         |                                     |         |
| uuid               | uuid                        |                                     | false    |                                                                                                         |                                     |         |
| webhook_secret     | text                        |                                     | false    |                                                                                                         |                                     |         |

## Constraints

| Name                      | Type        | Definition                                                                                                             |
| ------------------------- | ----------- | ---------------------------------------------------------------------------------------------------------------------- |
| inboxes_channel_check     | CHECK       | CHECK ((channel = ANY (ARRAY['email'::text, 'livechat'::text, 'whatsapp'::text, 'meta'::text, 'mercadolibre'::text]))) |
| inboxes_pkey              | PRIMARY KEY | PRIMARY KEY (id)                                                                                                       |
| inboxes_tenant_id_foreign | FOREIGN KEY | FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE                                                       |
| inboxes_uuid_unique       | UNIQUE      | UNIQUE (uuid)                                                                                                          |

## Indexes

| Name                             | Definition                                                                                                                   |
| -------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| inboxes_pkey                     | CREATE UNIQUE INDEX inboxes_pkey ON public.inboxes USING btree (id)                                                          |
| inboxes_tenant_id_category_index | CREATE INDEX inboxes_tenant_id_category_index ON public.inboxes USING btree (tenant_id, category) WHERE (deleted_at IS NULL) |
| inboxes_tenant_id_channel_index  | CREATE INDEX inboxes_tenant_id_channel_index ON public.inboxes USING btree (tenant_id, channel) WHERE (deleted_at IS NULL)   |
| inboxes_uuid_unique              | CREATE UNIQUE INDEX inboxes_uuid_unique ON public.inboxes USING btree (uuid)                                                 |

## Triggers

| Name                          | Definition                                                                                                                                  |
| ----------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------- |
| inboxes_sync_webhook_endpoint | CREATE TRIGGER inboxes_sync_webhook_endpoint AFTER INSERT OR UPDATE ON public.inboxes FOR EACH ROW EXECUTE FUNCTION sync_webhook_endpoint() |

## Relations

![er](public.inboxes.svg)

---

> Generated by [tbls](https://github.com/k1LoW/tbls)
