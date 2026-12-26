# public.conversations

## Columns

| Name                        | Type                        | Default                                   | Nullable | Children                                                                          | Parents                               | Comment |
| --------------------------- | --------------------------- | ----------------------------------------- | -------- | --------------------------------------------------------------------------------- | ------------------------------------- | ------- |
| assigned_agent_id           | bigint                      |                                           | true     |                                                                                   | [public.agents](public.agents.md)     |         |
| channel_metadata            | jsonb                       | '{}'::jsonb                               | false    |                                                                                   |                                       |         |
| contact_id                  | bigint                      |                                           | false    |                                                                                   | [public.contacts](public.contacts.md) |         |
| created_at                  | timestamp(6) with time zone |                                           | true     |                                                                                   |                                       |         |
| external_thread_id          | text                        |                                           | true     |                                                                                   |                                       |         |
| id                          | bigint                      | nextval('conversations_id_seq'::regclass) | false    | [public.attachments](public.attachments.md) [public.messages](public.messages.md) |                                       |         |
| inbox_id                    | bigint                      |                                           | false    |                                                                                   | [public.inboxes](public.inboxes.md)   |         |
| interaction_type            | text                        | 'direct_message'::text                    | false    |                                                                                   |                                       |         |
| last_message_at             | timestamp(6) with time zone |                                           | true     |                                                                                   |                                       |         |
| messaging_window_expires_at | timestamp(6) with time zone |                                           | true     |                                                                                   |                                       |         |
| status                      | text                        | 'open'::text                              | false    |                                                                                   |                                       |         |
| subject                     | text                        |                                           | true     |                                                                                   |                                       |         |
| tenant_id                   | bigint                      |                                           | false    |                                                                                   | [public.tenants](public.tenants.md)   |         |
| updated_at                  | timestamp(6) with time zone |                                           | true     |                                                                                   |                                       |         |
| uuid                        | uuid                        |                                           | false    |                                                                                   |                                       |         |

## Constraints

| Name                                    | Type        | Definition                                                                                                                                       |
| --------------------------------------- | ----------- | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| conversations_assigned_agent_id_foreign | FOREIGN KEY | FOREIGN KEY (assigned_agent_id) REFERENCES agents(id) ON DELETE SET NULL                                                                         |
| conversations_contact_id_foreign        | FOREIGN KEY | FOREIGN KEY (contact_id) REFERENCES contacts(id)                                                                                                 |
| conversations_inbox_id_foreign          | FOREIGN KEY | FOREIGN KEY (inbox_id) REFERENCES inboxes(id)                                                                                                    |
| conversations_interaction_type_check    | CHECK       | CHECK ((interaction_type = ANY (ARRAY['direct_message'::text, 'post_comment'::text, 'public_question'::text, 'email'::text, 'livechat'::text]))) |
| conversations_pkey                      | PRIMARY KEY | PRIMARY KEY (id)                                                                                                                                 |
| conversations_status_check              | CHECK       | CHECK ((status = ANY (ARRAY['open'::text, 'abandoned'::text, 'resolved'::text])))                                                                |
| conversations_tenant_id_foreign         | FOREIGN KEY | FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE                                                                                 |
| conversations_uuid_unique               | UNIQUE      | UNIQUE (uuid)                                                                                                                                    |

## Indexes

| Name                                                      | Definition                                                                                                                                                                                  |
| --------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| conversations_pkey                                        | CREATE UNIQUE INDEX conversations_pkey ON public.conversations USING btree (id)                                                                                                             |
| conversations_tenant_id_assigned_agent_id_index           | CREATE INDEX conversations_tenant_id_assigned_agent_id_index ON public.conversations USING btree (tenant_id, assigned_agent_id) WHERE (assigned_agent_id IS NOT NULL)                       |
| conversations_tenant_id_inbox_id_external_thread_id_index | CREATE INDEX conversations_tenant_id_inbox_id_external_thread_id_index ON public.conversations USING btree (tenant_id, inbox_id, external_thread_id) WHERE (external_thread_id IS NOT NULL) |
| conversations_tenant_id_status_last_message_at_index      | CREATE INDEX conversations_tenant_id_status_last_message_at_index ON public.conversations USING btree (tenant_id, status, last_message_at DESC)                                             |
| conversations_uuid_unique                                 | CREATE UNIQUE INDEX conversations_uuid_unique ON public.conversations USING btree (uuid)                                                                                                    |

## Relations

![er](public.conversations.svg)

---

> Generated by [tbls](https://github.com/k1LoW/tbls)
