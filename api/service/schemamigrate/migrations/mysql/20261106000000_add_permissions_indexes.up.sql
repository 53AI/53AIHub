-- permissions 表此前只有主键，权限解析（/api/permissions/my、Wiki 页面 ACL、
-- 空间/知识库权限）都是全表扫描。补两个覆盖查询谓词的复合索引。
SET @idx_exists := (
    SELECT COUNT(1)
    FROM information_schema.statistics
    WHERE table_schema = DATABASE()
      AND table_name = 'permissions'
      AND index_name = 'idx_permissions_eid_type_resource'
);

SET @sql_stmt := IF(
    @idx_exists = 0,
    'ALTER TABLE permissions ADD INDEX idx_permissions_eid_type_resource (eid, resource_type, resource_id), ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);

PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

SET @idx_exists := (
    SELECT COUNT(1)
    FROM information_schema.statistics
    WHERE table_schema = DATABASE()
      AND table_name = 'permissions'
      AND index_name = 'idx_permissions_eid_subject'
);

SET @sql_stmt := IF(
    @idx_exists = 0,
    'ALTER TABLE permissions ADD INDEX idx_permissions_eid_subject (eid, subject_type, subject_id), ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);

PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
