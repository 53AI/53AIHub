-- 回滚只移除本次加上的普通复合索引，不恢复唯一索引：
-- 存量重复行仍可能存在，重建唯一索引会失败（Error 1062）。
-- 需要恢复唯一约束时请先按 (eid, owner_id, entity_id, related_entity_id) 去重。
SET @index_exists := (
    SELECT COUNT(1)
    FROM information_schema.statistics
    WHERE table_schema = DATABASE()
      AND table_name = 'recording_memory_entity_relations'
      AND index_name = 'idx_recording_memory_entity_relation'
);
SET @sql_stmt := IF(
    @index_exists > 0,
    'ALTER TABLE recording_memory_entity_relations DROP INDEX idx_recording_memory_entity_relation, ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);
PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
