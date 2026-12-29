-- PostgreSQL initialization script for KRM-Desk.
-- Idempotent and cloud-portable (compatible with local Docker PostgreSQL 18+,
-- AWS RDS, DigitalOcean Managed PostgreSQL, and Neon).

-- 1. Extensions
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
CREATE EXTENSION IF NOT EXISTS vector;

\connect template1
CREATE EXTENSION IF NOT EXISTS vector;
\connect krm_desk

-- 2. Roles (DO blocks checking pg_roles; CREATE ROLE IF NOT EXISTS is unsupported in PG 18)
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'krm_migrator') THEN
        CREATE ROLE krm_migrator WITH
            LOGIN
            NOSUPERUSER
            NOCREATEDB
            NOCREATEROLE
            PASSWORD 'krm_migrator_dev_password';
    END IF;
END
$$;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'krm_app') THEN
        CREATE ROLE krm_app WITH
            LOGIN
            NOSUPERUSER
            NOCREATEDB
            NOCREATEROLE
            NOBYPASSRLS
            PASSWORD 'krm_dev_password';
    END IF;
END
$$;

-- 3. Schema & existing object grants
GRANT USAGE, CREATE ON SCHEMA public TO krm_migrator;

-- krm_app receives least-privilege runtime access only (no DDL, no table ownership)
GRANT USAGE ON SCHEMA public TO krm_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO krm_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO krm_app;

-- 4. Default privileges for future tables & sequences
-- Note: On managed PostgreSQL services (RDS, DigitalOcean, Neon) where the admin
-- user is not a true superuser, you may need to grant krm_migrator membership to
-- the admin user (e.g., `GRANT krm_migrator TO <admin_user>;`) before executing
-- `ALTER DEFAULT PRIVILEGES FOR ROLE krm_migrator`.
ALTER DEFAULT PRIVILEGES FOR ROLE krm_migrator IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO krm_app;
ALTER DEFAULT PRIVILEGES FOR ROLE krm_migrator IN SCHEMA public
    GRANT USAGE ON SEQUENCES TO krm_app;

-- Role-less fallback applying default privileges for objects created by the
-- current executing owner role (e.g. managed DB admin owners) without hardcoding
-- `FOR ROLE postgres`.
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO krm_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    GRANT USAGE ON SEQUENCES TO krm_app;
