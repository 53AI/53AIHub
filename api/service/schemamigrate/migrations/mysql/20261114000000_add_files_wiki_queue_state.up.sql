-- files 表新增 Wiki 文档队列状态列：队列接口按这两列过滤/排序/分页，
-- 避免每次请求重算全部文档的生成与向量化状态（见 model.RefreshWikiQueueState）。
SET @column_exists := (
    SELECT COUNT(1)
    FROM information_schema.columns
    WHERE table_schema = DATABASE()
      AND table_name = 'files'
      AND column_name = 'wiki_queue_status'
);
SET @sql_stmt := IF(
    @column_exists = 0,
    'ALTER TABLE files ADD COLUMN wiki_queue_status VARCHAR(16) NOT NULL DEFAULT '''', ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);
PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

SET @column_exists := (
    SELECT COUNT(1)
    FROM information_schema.columns
    WHERE table_schema = DATABASE()
      AND table_name = 'files'
      AND column_name = 'wiki_queue_updated_time'
);
SET @sql_stmt := IF(
    @column_exists = 0,
    'ALTER TABLE files ADD COLUMN wiki_queue_updated_time BIGINT NOT NULL DEFAULT 0, ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);
PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

SET @index_exists := (
    SELECT COUNT(1)
    FROM information_schema.statistics
    WHERE table_schema = DATABASE()
      AND table_name = 'files'
      AND index_name = 'idx_files_wiki_queue'
);
SET @sql_stmt := IF(
    @index_exists = 0,
    'ALTER TABLE files ADD INDEX idx_files_wiki_queue (eid, wiki_queue_status, wiki_queue_updated_time), ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);
PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
