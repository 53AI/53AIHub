-- 回滚只移除普通复合索引，不恢复唯一索引（存量重复行会导致重建失败）。
DROP INDEX IF EXISTS idx_recording_memory_entity_relation;
