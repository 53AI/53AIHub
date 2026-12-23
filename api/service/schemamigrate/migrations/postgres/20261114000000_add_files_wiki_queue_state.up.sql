ALTER TABLE files ADD COLUMN IF NOT EXISTS wiki_queue_status VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE files ADD COLUMN IF NOT EXISTS wiki_queue_updated_time BIGINT NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_files_wiki_queue ON files (eid, wiki_queue_status, wiki_queue_updated_time);
