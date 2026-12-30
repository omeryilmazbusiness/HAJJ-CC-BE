-- The mobile app is where field work is finished and checked. The Camp Manager
-- checks what the amirs send in; an amir sees the tasks of their own tents and
-- sends the work in. New companies get this from DefaultRoles; this brings the
-- roles of existing ones up to date, as long as they still are the default ones.
--
-- The owner of the tables is held to row-level security too; it is let past it
-- for these statements only.
ALTER TABLE roles NO FORCE ROW LEVEL SECURITY;
ALTER TABLE role_permissions NO FORCE ROW LEVEL SECURITY;
ALTER TABLE role_assignments NO FORCE ROW LEVEL SECURITY;
ALTER TABLE users NO FORCE ROW LEVEL SECURITY;

WITH granted AS (
    INSERT INTO role_permissions (tenant_id, role_id, permission)
    SELECT r.tenant_id, r.id, g.permission
    FROM roles r
    JOIN (VALUES ('camp manager', 'camp', 'task.verify'),
                 ('amir', 'tent', 'task.read.subtree'),
                 ('amir', 'tent', 'task.submit_test')) AS g (role, scope_type, permission)
      ON lower(r.name) = g.role AND r.scope_type = g.scope_type
    WHERE NOT r.full_access
    ON CONFLICT (role_id, permission) DO NOTHING
    RETURNING role_id
)
-- Whoever holds a changed role loads anew what they may do.
UPDATE users u SET scope_version = scope_version + 1
WHERE EXISTS (SELECT 1 FROM role_assignments a JOIN granted g ON g.role_id = a.role_id WHERE a.user_id = u.id);

ALTER TABLE roles FORCE ROW LEVEL SECURITY;
ALTER TABLE role_permissions FORCE ROW LEVEL SECURITY;
ALTER TABLE role_assignments FORCE ROW LEVEL SECURITY;
ALTER TABLE users FORCE ROW LEVEL SECURITY;
