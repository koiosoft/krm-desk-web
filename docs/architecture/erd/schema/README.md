# krm_desk

## Tables

| Name                                                    | Columns | Comment | Type       |
| ------------------------------------------------------- | ------- | ------- | ---------- |
| [public.agents](public.agents.md)                       | 9       |         | BASE TABLE |
| [public.attachments](public.attachments.md)             | 15      |         | BASE TABLE |
| [public.cache](public.cache.md)                         | 3       |         | BASE TABLE |
| [public.cache_locks](public.cache_locks.md)             | 3       |         | BASE TABLE |
| [public.contact_notes](public.contact_notes.md)         | 7       |         | BASE TABLE |
| [public.contacts](public.contacts.md)                   | 9       |         | BASE TABLE |
| [public.conversations](public.conversations.md)         | 15      |         | BASE TABLE |
| [public.failed_jobs](public.failed_jobs.md)             | 7       |         | BASE TABLE |
| [public.inboxes](public.inboxes.md)                     | 15      |         | BASE TABLE |
| [public.job_batch_jobs](public.job_batch_jobs.md)       | 3       |         | BASE TABLE |
| [public.job_batches](public.job_batches.md)             | 9       |         | BASE TABLE |
| [public.jobs](public.jobs.md)                           | 7       |         | BASE TABLE |
| [public.messages](public.messages.md)                   | 15      |         | BASE TABLE |
| [public.migrations](public.migrations.md)               | 3       |         | BASE TABLE |
| [public.sessions](public.sessions.md)                   | 6       |         | BASE TABLE |
| [public.tenant_users](public.tenant_users.md)           | 8       |         | BASE TABLE |
| [public.tenants](public.tenants.md)                     | 10      |         | BASE TABLE |
| [public.users](public.users.md)                         | 8       |         | BASE TABLE |
| [public.visitors](public.visitors.md)                   | 7       |         | BASE TABLE |
| [public.webhook_endpoints](public.webhook_endpoints.md) | 6       |         | BASE TABLE |
| [public.webhook_tenants](public.webhook_tenants.md)     | 3       |         | BASE TABLE |

## Stored procedures and functions

| Name                         | ReturnType | Arguments                          | Type     |
| ---------------------------- | ---------- | ---------------------------------- | -------- |
| public.armor                 | text       | bytea                              | FUNCTION |
| public.armor                 | text       | bytea, text[], text[]              | FUNCTION |
| public.crypt                 | text       | text, text                         | FUNCTION |
| public.dearmor               | bytea      | text                               | FUNCTION |
| public.decrypt               | bytea      | bytea, bytea, text                 | FUNCTION |
| public.decrypt_iv            | bytea      | bytea, bytea, bytea, text          | FUNCTION |
| public.digest                | bytea      | bytea, text                        | FUNCTION |
| public.digest                | bytea      | text, text                         | FUNCTION |
| public.encrypt               | bytea      | bytea, bytea, text                 | FUNCTION |
| public.encrypt_iv            | bytea      | bytea, bytea, bytea, text          | FUNCTION |
| public.gen_random_bytes      | bytea      | integer                            | FUNCTION |
| public.gen_random_uuid       | uuid       |                                    | FUNCTION |
| public.gen_salt              | text       | text                               | FUNCTION |
| public.gen_salt              | text       | text, integer                      | FUNCTION |
| public.hmac                  | bytea      | bytea, bytea, text                 | FUNCTION |
| public.hmac                  | bytea      | text, text, text                   | FUNCTION |
| public.pgp_armor_headers     | record     | text, OUT key text, OUT value text | FUNCTION |
| public.pgp_key_id            | text       | bytea                              | FUNCTION |
| public.pgp_pub_decrypt       | text       | bytea, bytea                       | FUNCTION |
| public.pgp_pub_decrypt       | text       | bytea, bytea, text                 | FUNCTION |
| public.pgp_pub_decrypt       | text       | bytea, bytea, text, text           | FUNCTION |
| public.pgp_pub_decrypt_bytea | bytea      | bytea, bytea                       | FUNCTION |
| public.pgp_pub_decrypt_bytea | bytea      | bytea, bytea, text                 | FUNCTION |
| public.pgp_pub_decrypt_bytea | bytea      | bytea, bytea, text, text           | FUNCTION |
| public.pgp_pub_encrypt       | bytea      | text, bytea                        | FUNCTION |
| public.pgp_pub_encrypt       | bytea      | text, bytea, text                  | FUNCTION |
| public.pgp_pub_encrypt_bytea | bytea      | bytea, bytea                       | FUNCTION |
| public.pgp_pub_encrypt_bytea | bytea      | bytea, bytea, text                 | FUNCTION |
| public.pgp_sym_decrypt       | text       | bytea, text                        | FUNCTION |
| public.pgp_sym_decrypt       | text       | bytea, text, text                  | FUNCTION |
| public.pgp_sym_decrypt_bytea | bytea      | bytea, text                        | FUNCTION |
| public.pgp_sym_decrypt_bytea | bytea      | bytea, text, text                  | FUNCTION |
| public.pgp_sym_encrypt       | bytea      | text, text                         | FUNCTION |
| public.pgp_sym_encrypt       | bytea      | text, text, text                   | FUNCTION |
| public.pgp_sym_encrypt_bytea | bytea      | bytea, text                        | FUNCTION |
| public.pgp_sym_encrypt_bytea | bytea      | bytea, text, text                  | FUNCTION |
| public.sync_webhook_endpoint | trigger    |                                    | FUNCTION |
| public.sync_webhook_tenant   | trigger    |                                    | FUNCTION |
| public.uuid_generate_v1      | uuid       |                                    | FUNCTION |
| public.uuid_generate_v1mc    | uuid       |                                    | FUNCTION |
| public.uuid_generate_v3      | uuid       | namespace uuid, name text          | FUNCTION |
| public.uuid_generate_v4      | uuid       |                                    | FUNCTION |
| public.uuid_generate_v5      | uuid       | namespace uuid, name text          | FUNCTION |
| public.uuid_nil              | uuid       |                                    | FUNCTION |
| public.uuid_ns_dns           | uuid       |                                    | FUNCTION |
| public.uuid_ns_oid           | uuid       |                                    | FUNCTION |
| public.uuid_ns_url           | uuid       |                                    | FUNCTION |
| public.uuid_ns_x500          | uuid       |                                    | FUNCTION |

## Relations

![er](schema.svg)

---

> Generated by [tbls](https://github.com/k1LoW/tbls)
