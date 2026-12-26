# public.agents

## Columns

| Name         | Type                        | Default                            | Nullable | Children                                                                              | Parents                                                                           | Comment |
| ------------ | --------------------------- | ---------------------------------- | -------- | ------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------- | ------- |
| created_at   | timestamp(6) with time zone |                                    | true     |                                                                                       |                                                                                   |         |
| display_name | text                        |                                    | false    |                                                                                       |                                                                                   |         |
| id           | bigint                      | nextval('agents_id_seq'::regclass) | false    | [public.conversations](public.conversations.md) [public.messages](public.messages.md) |                                                                                   |         |
| is_active    | boolean                     | true                               | false    |                                                                                       |                                                                                   |         |
| kind         | text                        |                                    | false    |                                                                                       |                                                                                   |         |
| tenant_id    | bigint                      |                                    | false    |                                                                                       | [public.tenant_users](public.tenant_users.md) [public.tenants](public.tenants.md) |         |
| updated_at   | timestamp(6) with time zone |                                    | true     |                                                                                       |                                                                                   |         |
| user_id      | bigint                      |                                    | true     |                                                                                       | [public.tenant_users](public.tenant_users.md)                                     |         |
| uuid         | uuid                        |                                    | false    |                                                                                       |                                                                                   |         |

## Constraints

| Name                       | Type        | Definition                                                                                                  |
| -------------------------- | ----------- | ----------------------------------------------------------------------------------------------------------- |
| agents_kind_user_check     | CHECK       | CHECK ((((kind = 'human'::text) AND (user_id IS NOT NULL)) OR ((kind = 'ai'::text) AND (user_id IS NULL)))) |
| agents_pkey                | PRIMARY KEY | PRIMARY KEY (id)                                                                                            |
| agents_tenant_id_foreign   | FOREIGN KEY | FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE                                            |
| agents_tenant_user_foreign | FOREIGN KEY | FOREIGN KEY (tenant_id, user_id) REFERENCES tenant_users(tenant_id, user_id) ON DELETE CASCADE              |
| agents_uuid_unique         | UNIQUE      | UNIQUE (uuid)                                                                                               |

## Indexes

| Name                            | Definition                                                                                                                        |
| ------------------------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| agents_pkey                     | CREATE UNIQUE INDEX agents_pkey ON public.agents USING btree (id)                                                                 |
| agents_tenant_id_user_id_unique | CREATE UNIQUE INDEX agents_tenant_id_user_id_unique ON public.agents USING btree (tenant_id, user_id) WHERE (user_id IS NOT NULL) |
| agents_uuid_unique              | CREATE UNIQUE INDEX agents_uuid_unique ON public.agents USING btree (uuid)                                                        |

## Relations

![er](public.agents.svg)

---

> Generated by [tbls](https://github.com/k1LoW/tbls)
