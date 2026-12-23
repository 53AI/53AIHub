-- 唯一索引改为普通复合索引：存量重复行会让唯一键重建失败（见 model/recording_entity_memory.go 注释）。
DROP INDEX IF EXISTS uniq_recording_memory_entity_relation;
CREATE INDEX IF NOT EXISTS idx_recording_memory_entity_relation
    ON recording_memory_entity_relations (eid, owner_id, entity_id, related_entity_id);
