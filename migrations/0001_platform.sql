-- Platform foundation: the restricted application role and the primitives
-- every tenant-owned table uses for isolation.
--
-- Migrations run as the schema owner and contain no transaction control: the
-- migrator wraps each file in a transaction.

-- hajjcc_app is a group role holding the API's privileges. The login role the
-- API connects with is created by operations and made a member of it, so no
-- credential ever appears in a migration. Pre-create the role if the migrator
-- lacks CREATEROLE.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'hajjcc_app') THEN
        CREATE ROLE hajjcc_app NOLOGIN;
    END IF;
END
$$;

GRANT USAGE ON SCHEMA public TO hajjcc_app;

-- The tenant bound to the current transaction, or NULL when none is bound.
-- A custom setting reads back as '' (not NULL) on a pooled connection that
-- used it before, hence NULLIF: both cases must mean "no tenant".
CREATE FUNCTION app_current_tenant_id() RETURNS uuid
    LANGUAGE sql STABLE PARALLEL SAFE
    AS $$ SELECT NULLIF(current_setting('app.tenant_id', true), '')::uuid $$;

-- Turns a table with a tenant_id column into a tenant-owned table: rows are
-- visible and writable only inside a transaction bound to their tenant.
-- FORCE makes the policy apply to the table owner too. With no tenant bound
-- the comparison is against NULL, so nothing is visible: isolation fails
-- closed. Every tenant-owned table must call this in its migration; a test
-- fails the build if one does not.
CREATE FUNCTION app_enable_tenant_rls(target regclass) RETURNS void
    LANGUAGE plpgsql
    AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_attribute
        WHERE attrelid = target AND attname = 'tenant_id' AND NOT attisdropped
    ) THEN
        RAISE EXCEPTION 'table % has no tenant_id column', target;
    END IF;

    EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', target);
    EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY', target);
    -- The scalar subquery lets the planner evaluate the tenant once per
    -- statement instead of once per row.
    EXECUTE format(
        'CREATE POLICY tenant_isolation ON %s
             USING (tenant_id = (SELECT app_current_tenant_id()))
             WITH CHECK (tenant_id = (SELECT app_current_tenant_id()))',
        target);
END
$$;

REVOKE ALL ON FUNCTION app_enable_tenant_rls(regclass) FROM PUBLIC;
