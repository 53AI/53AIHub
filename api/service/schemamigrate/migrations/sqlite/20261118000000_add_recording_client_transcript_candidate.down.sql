-- SQLite ≥3.35 支持 DROP COLUMN，但不支持 IF EXISTS 修饰（pg 有 IF EXISTS、
-- mysql 用 information_schema 存在性检查，两者都做不到语法对齐）。
-- 幂等性由 golang-migrate 的版本追踪保证：down 只会执行一次，故此处裸 DROP 安全。
ALTER TABLE recording_jobs DROP COLUMN client_transcript_json;
