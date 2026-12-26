# public.attachments

## Columns

| Name              | Type                     | Default       | Nullable | Children | Parents                                         | Comment |
| ----------------- | ------------------------ | ------------- | -------- | -------- | ----------------------------------------------- | ------- |
| conversation_id   | bigint                   |               | false    |          | [public.conversations](public.conversations.md) |         |
| created_at        | timestamp with time zone | now()         | false    |          |                                                 |         |
| external_media_id | text                     |               | true     |          |                                                 |         |
| id                | bigint                   |               | false    |          |                                                 |         |
| last_error        | text                     |               | true     |          |                                                 |         |
| message_id        | bigint                   |               | false    |          | [public.messages](public.messages.md)           |         |
| mime_type         | text                     |               | false    |          |                                                 |         |
| original_filename | text                     |               | false    |          |                                                 |         |
| size_bytes        | bigint                   |               | false    |          |                                                 |         |
| status            | text                     | 'ready'::text | false    |          |                                                 |         |
| storage_disk      | text                     | 'local'::text | false    |          |                                                 |         |
| storage_path      | text                     |               | false    |          |                                                 |         |
| tenant_id         | bigint                   |               | false    |          | [public.tenants](public.tenants.md)             |         |
| updated_at        | timestamp with time zone | now()         | false    |          |                                                 |         |
| uuid              | uuid                     |               | false    |          |                                                 |         |

## Constraints

| Name                                | Type        | Definition                                                                     |
| ----------------------------------- | ----------- | ------------------------------------------------------------------------------ |
| attachments_conversation_id_foreign | FOREIGN KEY | FOREIGN KEY (conversation_id) REFERENCES conversations(id) ON DELETE CASCADE   |
| attachments_message_id_foreign      | FOREIGN KEY | FOREIGN KEY (message_id) REFERENCES messages(id) ON DELETE CASCADE             |
| attachments_pkey                    | PRIMARY KEY | PRIMARY KEY (id)                                                               |
| attachments_size_bytes_check        | CHECK       | CHECK ((size_bytes >= 0))                                                      |
| attachments_status_check            | CHECK       | CHECK ((status = ANY (ARRAY['pending'::text, 'ready'::text, 'failed'::text]))) |
| attachments_storage_disk_check      | CHECK       | CHECK ((storage_disk = ANY (ARRAY['local'::text, 's3'::text])))                |
| attachments_tenant_id_foreign       | FOREIGN KEY | FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE               |
| attachments_uuid_unique             | UNIQUE      | UNIQUE (uuid)                                                                  |

## Indexes

| Name                                                   | Definition                                                                                                                                                                |
| ------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| attachments_pkey                                       | CREATE UNIQUE INDEX attachments_pkey ON public.attachments USING btree (id)                                                                                               |
| attachments_tenant_id_conversation_id_created_at_index | CREATE INDEX attachments_tenant_id_conversation_id_created_at_index ON public.attachments USING btree (tenant_id, conversation_id, created_at)                            |
| attachments_tenant_id_external_media_id_unique         | CREATE UNIQUE INDEX attachments_tenant_id_external_media_id_unique ON public.attachments USING btree (tenant_id, external_media_id) WHERE (external_media_id IS NOT NULL) |
| attachments_tenant_id_message_id_index                 | CREATE INDEX attachments_tenant_id_message_id_index ON public.attachments USING btree (tenant_id, message_id)                                                             |
| attachments_uuid_unique                                | CREATE UNIQUE INDEX attachments_uuid_unique ON public.attachments USING btree (uuid)                                                                                      |

## Relations

![er](public.attachments.svg)

---

> Generated by [tbls](https://github.com/k1LoW/tbls)
