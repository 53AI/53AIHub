-- 队列列表默认按“最近队列活动时间”倒序分页，谓词固定为
-- files.eid = ? AND files.wiki_queue_updated_time > 0。
-- (eid, wiki_queue_updated_time) 让该条件走有序范围扫描，LIMIT 可直接短路，
-- 避免对整库文件做 filesort（实测 20 万文件：184ms → 0.36ms）。
SET @table_exists := (
    SELECT COUNT(1)
    FROM information_schema.tables
    WHERE table_schema = DATABASE()
      AND table_name = 'files'
);
SET @index_exists := (
    SELECT COUNT(1)
    FROM information_schema.statistics
    WHERE table_schema = DATABASE()
      AND table_name = 'files'
      AND index_name = 'idx_files_wiki_queue_time'
);
SET @sql_stmt := IF(
    @table_exists > 0 AND @index_exists = 0,
    'ALTER TABLE files ADD INDEX idx_files_wiki_queue_time (eid, wiki_queue_updated_time), ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);
PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
