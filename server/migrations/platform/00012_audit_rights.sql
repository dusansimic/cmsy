-- +goose Up

-- The log of a tenant has names of its content, for example of files. So the
-- deployment writes to it, but reads only its own events, and that a tenant was
-- made or renamed.
DROP POLICY deployment ON platform.audit_log;
CREATE POLICY deployment_read ON platform.audit_log FOR SELECT TO cmsy_deploy
    USING (tenant_id IS NULL OR action IN ('tenant.created', 'tenant.renamed'));
CREATE POLICY deployment_write ON platform.audit_log FOR INSERT TO cmsy_deploy
    WITH CHECK (true);
