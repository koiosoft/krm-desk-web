# public.messages

## Columns

| Name                | Type                        | Default                              | Nullable | Children                                    | Parents                                         | Comment |
| ------------------- | --------------------------- | ------------------------------------ | -------- | ------------------------------------------- | ----------------------------------------------- | ------- |
| attempts            | integer                     | 0                                    | false    |                                             |                                                 |         |
| body                | text                        |                                      | false    |                                             |                                                 |         |
| channel_metadata    | jsonb                       | '{}'::jsonb                          | false    |                                             |                                                 |         |
| conversation_id     | bigint                      |                                      | false    |                                             | [public.conversations](public.conversations.md) |         |
| created_at          | timestamp(6) with time zone |                                      | true     |                                             |                                                 |         |
| delivery_status     | text                        |                                      | false    |                                             |                                                 |         |
| direction           | text                        |                                      | false    |                                             |                                                 |         |
| external_message_id | text                        |                                      | true     |                                             |                                                 |         |
| id                  | bigint                      | nextval('messages_id_seq'::regclass) | false    | [public.attachments](public.attachments.md) |                                                 |         |
| last_error          | text                        |                                      | true     |                                             |                                                 |         |
| sender_agent_id     | bigint                      |                                      | true     |                                             | [public.agents](public.agents.md)               |         |
| sender_type         | text                        |                                      | false    |                                             |                                                 |         |
| tenant_id           | bigint                      |                                      | false    |                                             | [public.tenants](public.tenants.md)             |         |
| updated_at          | timestamp(6) with time zone |                                      | true     |                                             |                                                 |         |
| uuid                | uuid                        |                                      | false    |                                             |                                                 |         |

## Constraints

| Name                             | Type        | Definition                                                                                                                                                                  |
| -------------------------------- | ----------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| messages_conversation_id_foreign | FOREIGN KEY | FOREIGN KEY (conversation_id) REFERENCES conversations(id) ON DELETE CASCADE                                                                                                |
| messages_delivery_status_check   | CHECK       | CHECK ((delivery_status = ANY (ARRAY['pending'::text, 'processing'::text, 'sent'::text, 'failed'::text])))                                                                  |
| messages_direction_check         | CHECK       | CHECK ((direction = ANY (ARRAY['inbound'::text, 'outbound'::text, 'internal_note'::text])))                                                                                 |
| messages_pkey                    | PRIMARY KEY | PRIMARY KEY (id)                                                                                                                                                            |
| messages_sender_agent_check      | CHECK       | CHECK ((((sender_type = 'agent'::text) AND (sender_agent_id IS NOT NULL)) OR ((sender_type = ANY (ARRAY['contact'::text, 'system'::text])) AND (sender_agent_id IS NULL)))) |
| messages_sender_agent_id_foreign | FOREIGN KEY | FOREIGN KEY (sender_agent_id) REFERENCES agents(id)                                                                                                                         |
| messages_sender_type_check       | CHECK       | CHECK ((sender_type = ANY (ARRAY['contact'::text, 'agent'::text, 'system'::text])))                                                                                         |
| messages_tenant_id_foreign       | FOREIGN KEY | FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE                                                                                                            |
| messages_uuid_unique             | UNIQUE      | UNIQUE (uuid)                                                                                                                                                               |

## Indexes

| Name                                                          | Definition                                                                                                                                                                                                 |
| ------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| messages_pkey                                                 | CREATE UNIQUE INDEX messages_pkey ON public.messages USING btree (id)                                                                                                                                      |
| messages_tenant_id_conversation_id_created_at_index           | CREATE INDEX messages_tenant_id_conversation_id_created_at_index ON public.messages USING btree (tenant_id, conversation_id, created_at)                                                                   |
| messages_tenant_id_conversation_id_external_message_id_unique | CREATE UNIQUE INDEX messages_tenant_id_conversation_id_external_message_id_unique ON public.messages USING btree (tenant_id, conversation_id, external_message_id) WHERE (external_message_id IS NOT NULL) |
| messages_tenant_id_external_message_id_index                  | CREATE INDEX messages_tenant_id_external_message_id_index ON public.messages USING btree (tenant_id, external_message_id) WHERE (external_message_id IS NOT NULL)                                          |
| messages_uuid_unique                                          | CREATE UNIQUE INDEX messages_uuid_unique ON public.messages USING btree (uuid)                                                                                                                             |

## Relations

![er](public.messages.svg)

---

> Generated by [tbls](https://github.com/k1LoW/tbls)
