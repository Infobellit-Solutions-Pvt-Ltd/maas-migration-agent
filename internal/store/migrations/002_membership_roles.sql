-- Allow multiple roles per user within a tenant (Operator + Approver for local admin bootstrap).
ALTER TABLE memberships DROP CONSTRAINT IF EXISTS memberships_tenant_id_user_id_key;
ALTER TABLE memberships DROP CONSTRAINT IF EXISTS memberships_tenant_id_user_id_role_key;
ALTER TABLE memberships ADD CONSTRAINT memberships_tenant_id_user_id_role_key UNIQUE (tenant_id, user_id, role);
