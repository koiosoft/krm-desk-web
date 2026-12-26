# public.tenants

## Columns

| Name          | Type                        | Default                             | Nullable | Children                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      | Parents | Comment |
| ------------- | --------------------------- | ----------------------------------- | -------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------- | ------- |
| brand_accent  | text                        |                                     | false    |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |         |         |
| brand_primary | text                        |                                     | false    |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |         |         |
| created_at    | timestamp(6) with time zone |                                     | true     |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |         |         |
| id            | bigint                      | nextval('tenants_id_seq'::regclass) | false    | [public.agents](public.agents.md) [public.attachments](public.attachments.md) [public.contact_notes](public.contact_notes.md) [public.contacts](public.contacts.md) [public.conversations](public.conversations.md) [public.inboxes](public.inboxes.md) [public.messages](public.messages.md) [public.tenant_users](public.tenant_users.md) [public.visitors](public.visitors.md) [public.webhook_endpoints](public.webhook_endpoints.md) [public.webhook_tenants](public.webhook_tenants.md) |         |         |
| is_active     | boolean                     | true                                | false    |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |         |         |
| logo_url      | text                        |                                     | true     |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |         |         |
| name          | text                        |                                     | false    |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |         |         |
| slug          | text                        |                                     | false    |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |         |         |
| updated_at    | timestamp(6) with time zone |                                     | true     |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |         |         |
| uuid          | uuid                        |                                     | false    |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |         |         |

## Constraints

| Name                | Type        | Definition       |
| ------------------- | ----------- | ---------------- |
| tenants_pkey        | PRIMARY KEY | PRIMARY KEY (id) |
| tenants_slug_unique | UNIQUE      | UNIQUE (slug)    |
| tenants_uuid_unique | UNIQUE      | UNIQUE (uuid)    |

## Indexes

| Name                | Definition                                                                   |
| ------------------- | ---------------------------------------------------------------------------- |
| tenants_pkey        | CREATE UNIQUE INDEX tenants_pkey ON public.tenants USING btree (id)          |
| tenants_slug_unique | CREATE UNIQUE INDEX tenants_slug_unique ON public.tenants USING btree (slug) |
| tenants_uuid_unique | CREATE UNIQUE INDEX tenants_uuid_unique ON public.tenants USING btree (uuid) |

## Triggers

| Name                        | Definition                                                                                                                              |
| --------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| tenants_sync_webhook_tenant | CREATE TRIGGER tenants_sync_webhook_tenant AFTER INSERT OR UPDATE ON public.tenants FOR EACH ROW EXECUTE FUNCTION sync_webhook_tenant() |

## Relations

![er](public.tenants.svg)

---

> Generated by [tbls](https://github.com/k1LoW/tbls)
