SET @index_exists := (
    SELECT COUNT(1)
    FROM information_schema.statistics
    WHERE table_schema = DATABASE()
      AND table_name = 'files'
      AND index_name = 'idx_files_wiki_queue'
);
SET @sql_stmt := IF(
    @index_exists > 0,
    'ALTER TABLE files DROP INDEX idx_files_wiki_queue, ALGORITHM=INPLACE, LOCK=NONE',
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
    @column_exists > 0,
    'ALTER TABLE files DROP COLUMN wiki_queue_updated_time, ALGORITHM=INPLACE, LOCK=NONE',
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
      AND column_name = 'wiki_queue_status'
);
SET @sql_stmt := IF(
    @column_exists > 0,
    'ALTER TABLE files DROP COLUMN wiki_queue_status, ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);
PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
