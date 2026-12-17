-- Jatigi core schema. "Landlord" tables: they hold every tenant and are read
-- before the current tenant is known, so they have no row-level security.

CREATE TABLE jatigi_tenants (
    id         uuid        PRIMARY KEY,
    slug       text        NOT NULL UNIQUE
               CHECK (slug ~ '^[a-z0-9]$|^[a-z0-9][a-z0-9-]{0,61}[a-z0-9]$'),
    name       text        NOT NULL,
    status     text        NOT NULL DEFAULT 'active'
               CHECK (status IN ('active', 'suspended')),
    plan       text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE jatigi_tenant_domains (
    domain    text PRIMARY KEY CHECK (domain = lower(domain) AND domain <> ''),
    tenant_id uuid NOT NULL REFERENCES jatigi_tenants (id) ON DELETE CASCADE
);
CREATE INDEX jatigi_tenant_domains_tenant_id ON jatigi_tenant_domains (tenant_id);

CREATE TABLE jatigi_members (
    tenant_id  uuid        NOT NULL REFERENCES jatigi_tenants (id) ON DELETE CASCADE,
    user_id    text        NOT NULL CHECK (user_id <> ''),
    role       text        NOT NULL CHECK (role IN ('member', 'admin', 'owner')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, user_id)
);
CREATE INDEX jatigi_members_user_id ON jatigi_members (user_id);

-- The tenant of the current transaction, set by pgstore.InTenant with
-- set_config('jatigi.tenant_id', <id>, true). NULL when unset, so row-level
-- security policies comparing against it match no rows (fail closed).
CREATE FUNCTION jatigi_current_tenant() RETURNS uuid
    LANGUAGE sql STABLE
    AS $$ SELECT NULLIF(current_setting('jatigi.tenant_id', true), '')::uuid $$;
