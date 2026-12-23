-- recording_memory_entity_relations 的 (eid, owner_id, entity_id, related_entity_id)
-- 索引改为普通复合索引：存量数据存在重复行，唯一键会让启动 AutoMigrate 直接失败（Error 1062）。
-- 去重语义由写入侧 FirstOrCreate 与融合迁移的 (低ID, 高ID) 归一保证。
SET @table_exists := (
    SELECT COUNT(1)
    FROM information_schema.tables
    WHERE table_schema = DATABASE()
      AND table_name = 'recording_memory_entity_relations'
);

SET @legacy_index_exists := (
    SELECT COUNT(1)
    FROM information_schema.statistics
    WHERE table_schema = DATABASE()
      AND table_name = 'recording_memory_entity_relations'
      AND index_name = 'uniq_recording_memory_entity_relation'
);
SET @sql_stmt := IF(
    @table_exists > 0 AND @legacy_index_exists > 0,
    'ALTER TABLE recording_memory_entity_relations DROP INDEX uniq_recording_memory_entity_relation, ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);
PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

SET @index_exists := (
    SELECT COUNT(1)
    FROM information_schema.statistics
    WHERE table_schema = DATABASE()
      AND table_name = 'recording_memory_entity_relations'
      AND index_name = 'idx_recording_memory_entity_relation'
);
SET @sql_stmt := IF(
    @table_exists > 0 AND @index_exists = 0,
    'ALTER TABLE recording_memory_entity_relations ADD INDEX idx_recording_memory_entity_relation (eid, owner_id, entity_id, related_entity_id), ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);
PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
