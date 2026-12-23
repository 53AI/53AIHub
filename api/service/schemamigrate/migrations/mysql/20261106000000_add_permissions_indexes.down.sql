SET @idx_exists := (
    SELECT COUNT(1)
    FROM information_schema.statistics
    WHERE table_schema = DATABASE()
      AND table_name = 'permissions'
      AND index_name = 'idx_permissions_eid_type_resource'
);

SET @sql_stmt := IF(
    @idx_exists > 0,
    'ALTER TABLE permissions DROP INDEX idx_permissions_eid_type_resource, ALGORITHM=INPLACE, LOCK=NONE',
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
    @idx_exists > 0,
    'ALTER TABLE permissions DROP INDEX idx_permissions_eid_subject, ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);

PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
