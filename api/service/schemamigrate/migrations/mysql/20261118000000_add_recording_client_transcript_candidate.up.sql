SET @column_exists := (
    SELECT COUNT(1)
    FROM information_schema.columns
    WHERE table_schema = DATABASE()
      AND table_name = 'recording_jobs'
      AND column_name = 'client_transcript_json'
);
SET @sql_stmt := IF(
    @column_exists = 0,
    'ALTER TABLE recording_jobs ADD COLUMN client_transcript_json LONGTEXT NULL, ALGORITHM=INPLACE, LOCK=NONE',
    'SELECT 1'
);
PREPARE stmt FROM @sql_stmt;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
