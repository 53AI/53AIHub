CREATE INDEX IF NOT EXISTS idx_permissions_eid_type_resource ON permissions (eid, resource_type, resource_id);
CREATE INDEX IF NOT EXISTS idx_permissions_eid_subject ON permissions (eid, subject_type, subject_id);
