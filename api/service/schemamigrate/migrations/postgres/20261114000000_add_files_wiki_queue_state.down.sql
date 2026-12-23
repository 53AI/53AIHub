DROP INDEX IF EXISTS idx_files_wiki_queue;
ALTER TABLE files DROP COLUMN IF EXISTS wiki_queue_updated_time;
ALTER TABLE files DROP COLUMN IF EXISTS wiki_queue_status;
