package store

import "context"

// EnsureAvatarPackSchema 创建自定义数字员工头像包及不可变版本表，并扩展员工头像引用。
func (s *Store) EnsureAvatarPackSchema(ctx context.Context) error {
	if err := s.execDDL(ctx, `
		CREATE TABLE IF NOT EXISTS avatar_packs (
		  id BIGINT NOT NULL AUTO_INCREMENT,
		  pack_id VARCHAR(64) NOT NULL,
		  name VARCHAR(128) NOT NULL,
		  author VARCHAR(128) NOT NULL DEFAULT '',
		  license VARCHAR(255) NOT NULL DEFAULT '',
		  sync_status VARCHAR(16) NOT NULL DEFAULT 'pending',
		  sync_error TEXT NULL,
		  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		  PRIMARY KEY (id),
		  UNIQUE (pack_id)
		)`); err != nil {
		return err
	}
	if err := s.execDDL(ctx, `
		CREATE TABLE IF NOT EXISTS avatar_pack_versions (
		  id BIGINT NOT NULL AUTO_INCREMENT,
		  pack_id VARCHAR(64) NOT NULL,
		  version INT NOT NULL,
		  source_version VARCHAR(64) NOT NULL DEFAULT '',
		  package_checksum VARCHAR(64) NOT NULL,
		  file_checksums_json TEXT NOT NULL,
		  frame_size INT NOT NULL DEFAULT 48,
		  storage_path VARCHAR(1024) NOT NULL,
		  size_bytes BIGINT NOT NULL DEFAULT 0,
		  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		  PRIMARY KEY (id),
		  UNIQUE (pack_id, version),
		  UNIQUE (package_checksum)
		)`); err != nil {
		return err
	}
	if err := s.execDDL(ctx, `
		CREATE TABLE IF NOT EXISTS avatar_pack_tombstones (
		  pack_id VARCHAR(64) NOT NULL,
		  sync_status VARCHAR(16) NOT NULL DEFAULT 'pending',
		  sync_error TEXT NULL,
		  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		  PRIMARY KEY (pack_id)
		)`); err != nil {
		return err
	}
	if err := s.addColumnIfMissing(ctx, "managed_agents", "avatar_pack_id",
		`ALTER TABLE managed_agents ADD COLUMN avatar_pack_id VARCHAR(64) NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	return s.addColumnIfMissing(ctx, "managed_agents", "avatar_pack_version",
		`ALTER TABLE managed_agents ADD COLUMN avatar_pack_version INT NOT NULL DEFAULT 0`)
}
