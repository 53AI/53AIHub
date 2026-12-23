-- 队列列表按 wiki_queue_updated_time 倒序分页，见 mysql 同名迁移说明。
CREATE INDEX IF NOT EXISTS idx_files_wiki_queue_time ON files (eid, wiki_queue_updated_time);
