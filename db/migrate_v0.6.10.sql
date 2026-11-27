-- v0.6.10: 自定义数字员工像素头像包。
CREATE TABLE IF NOT EXISTS avatar_packs (
  id BIGINT NOT NULL AUTO_INCREMENT,
  pack_id VARCHAR(64) NOT NULL,
  name VARCHAR(128) NOT NULL,
  author VARCHAR(128) NOT NULL DEFAULT '',
  license VARCHAR(255) NOT NULL DEFAULT '',
  sync_status VARCHAR(16) NOT NULL DEFAULT 'pending',
  sync_error TEXT NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_avatar_pack_id (pack_id)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS avatar_pack_versions (
  id BIGINT NOT NULL AUTO_INCREMENT,
  pack_id VARCHAR(64) NOT NULL,
  version INT NOT NULL,
  source_version VARCHAR(64) NOT NULL DEFAULT '',
  package_checksum VARCHAR(64) NOT NULL,
  file_checksums_json LONGTEXT NOT NULL,
  frame_size INT NOT NULL DEFAULT 48,
  storage_path VARCHAR(1024) NOT NULL,
  size_bytes BIGINT NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_avatar_pack_version (pack_id, version),
  UNIQUE KEY uk_avatar_package_checksum (package_checksum)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS avatar_pack_tombstones (
  pack_id VARCHAR(64) NOT NULL,
  sync_status VARCHAR(16) NOT NULL DEFAULT 'pending',
  sync_error TEXT NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (pack_id)
) ENGINE=InnoDB;

ALTER TABLE managed_agents
  ADD COLUMN avatar_pack_id VARCHAR(64) NOT NULL DEFAULT '',
  ADD COLUMN avatar_pack_version INT NOT NULL DEFAULT 0;
