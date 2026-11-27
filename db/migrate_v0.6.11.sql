-- v0.6.11: 保存模型命令执行耗时，供 Runtime Detail 刷新后准确恢复时间线。
ALTER TABLE command_audits
  ADD COLUMN duration_ms BIGINT NOT NULL DEFAULT 0 AFTER note;
