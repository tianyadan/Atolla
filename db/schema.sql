-- colleague_avatar schema v0.0.3
-- MySQL 8 (本地 docker,端口 3307)
-- v0.0.3: 引入会话模型 conversations + messages;废弃 questions 表。

CREATE DATABASE IF NOT EXISTS colleague_avatar
  DEFAULT CHARACTER SET utf8mb4
  DEFAULT COLLATE utf8mb4_unicode_ci;

USE colleague_avatar;

-- 授权工作区 allowlist
CREATE TABLE IF NOT EXISTS authorized_workspaces (
  id         BIGINT        NOT NULL AUTO_INCREMENT,
  name       VARCHAR(255)  NOT NULL UNIQUE,
  path       VARCHAR(1024) NOT NULL,
  type       VARCHAR(16)    NOT NULL DEFAULT 'code',  -- code / db
  enabled    TINYINT       NOT NULL DEFAULT 1,
  created_at DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_path (path(255))
) ENGINE=InnoDB;

-- 分身配置(预留人设/语气等,key-value)
CREATE TABLE IF NOT EXISTS agent_config (
  id         BIGINT        NOT NULL AUTO_INCREMENT,
  config_key VARCHAR(128) NOT NULL UNIQUE,
  config_value JSON         NULL,
  updated_at DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id)
) ENGINE=InnoDB;

-- 会话(按 user_ip 分组;管理型智能体可挂 agent_id)
CREATE TABLE IF NOT EXISTS conversations (
  id         BIGINT        NOT NULL AUTO_INCREMENT,
  user_ip     VARCHAR(64)   NOT NULL,
  mode       VARCHAR(16)    NOT NULL DEFAULT 'single',  -- single / chat
  agent_id   BIGINT        NULL,
  engine_session_id     VARCHAR(512) NULL,
  leader_engine_session_id VARCHAR(512) NULL,
  leader_tool_session_id VARCHAR(512) NULL,
  engine_used_tokens    BIGINT NOT NULL DEFAULT 0,
  engine_window_tokens  BIGINT NOT NULL DEFAULT 0,
  engine_total_tokens   BIGINT NOT NULL DEFAULT 0,
  engine_context_source VARCHAR(64) NOT NULL DEFAULT '',
  engine_context_updated_at DATETIME NULL,
  needs_system_reinject TINYINT NOT NULL DEFAULT 0,
  created_at DATETIME       NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME       NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_ip (user_ip, updated_at),
  KEY idx_agent_id (agent_id)
) ENGINE=InnoDB;

-- v0.1.3: 管理台智能体注册表
CREATE TABLE IF NOT EXISTS agent_folders (
  id         BIGINT       NOT NULL AUTO_INCREMENT,
  name       VARCHAR(128) NOT NULL,
  sort_order INT          NOT NULL DEFAULT 0,
  created_at DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS managed_agents (
  id              BIGINT         NOT NULL AUTO_INCREMENT,
  name            VARCHAR(128)   NOT NULL,
  avatar_url      VARCHAR(512)   NULL,
  jelly_color     VARCHAR(16)    NOT NULL DEFAULT '', -- orange|yellow|blue|green|purple|red|cyan|teal|pink|lime|coral|sky
  avatar_pack_id  VARCHAR(64)    NOT NULL DEFAULT '',
  avatar_pack_version INT        NOT NULL DEFAULT 0,
  folder_id       BIGINT         NULL,
  job_role        VARCHAR(64)    NOT NULL DEFAULT '', -- 调度岗位（单选）
  preferred_work_dir VARCHAR(1024) NOT NULL DEFAULT '', -- Leader 派发参考目录，非权限边界
  engine          VARCHAR(32)    NOT NULL,           -- claude | codex | agent
  context_window_tokens BIGINT NOT NULL DEFAULT 1000000, -- display denominator only
  bin_path        VARCHAR(512)   NOT NULL DEFAULT '',
  rules_prompt    LONGTEXT       NULL,
  auto_review     TINYINT        NOT NULL DEFAULT 0,
  auto_approve_all TINYINT       NOT NULL DEFAULT 0, -- 命令全部审批通过
  task_plan_enabled TINYINT      NOT NULL DEFAULT 1,
  allow_write     TINYINT        NOT NULL DEFAULT 1,
  allow_network   TINYINT        NOT NULL DEFAULT 1,
  allow_rm        TINYINT        NOT NULL DEFAULT 0,
  allow_browser   TINYINT        NOT NULL DEFAULT 0,
  workspace_path  VARCHAR(1024)  NOT NULL DEFAULT '',
  schedule_enabled TINYINT       NOT NULL DEFAULT 0,
  schedule_cron   VARCHAR(128)   NOT NULL DEFAULT '',
  schedule_label  VARCHAR(128)   NOT NULL DEFAULT '',
  status          VARCHAR(32)    NOT NULL DEFAULT 'idle', -- idle|running|waiting|error
  conversation_id BIGINT         NULL,
  cloned_from_id  BIGINT         NULL,
  last_error      TEXT           NULL,
  last_run_ms     INT            NULL,
  task_unread     TINYINT        NOT NULL DEFAULT 0,
  task_unread_kind VARCHAR(16)    NOT NULL DEFAULT '', -- completed|error
  task_unread_at  DATETIME       NULL,
  task_unread_duration_ms INT     NULL,
  task_unread_summary TEXT        NULL,
  run_started_at  DATETIME       NULL,
  created_at      DATETIME       NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at      DATETIME       NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_engine (engine),
  KEY idx_status (status),
  KEY idx_folder (folder_id)
) ENGINE=InnoDB;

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

-- 消息
CREATE TABLE IF NOT EXISTS messages (
  id              BIGINT         NOT NULL AUTO_INCREMENT,
  conversation_id BIGINT         NOT NULL,
  role           VARCHAR(16)     NOT NULL,            -- user / assistant / invoke_quote / invoke_divider
  content        LONGTEXT        NULL,
  status         VARCHAR(20)      NOT NULL DEFAULT 'ok', -- ok / rejected / error
  workspace_path VARCHAR(1024)   NULL,
  reply_ms       INT             NULL,
  exclude_from_context TINYINT   NOT NULL DEFAULT 0,
  meta_json      JSON            NULL,
  created_at     DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_conv (conversation_id, id),
  KEY idx_ws (workspace_path(191)),
  CONSTRAINT fk_msg_conv FOREIGN KEY (conversation_id) REFERENCES conversations(id) ON DELETE CASCADE
) ENGINE=InnoDB;

-- 多 Agent 统一管理中心: 各 agent(可插拔,agent_type 区分)上报任务进度
CREATE TABLE IF NOT EXISTS agent_tasks (
  id         BIGINT         NOT NULL AUTO_INCREMENT,
  agent_type  VARCHAR(64)    NOT NULL,   -- codex / cursor / claude / ...
  agent_id    VARCHAR(128)   DEFAULT '',
  task_id     VARCHAR(128)   NOT NULL,   -- agent 侧任务ID(与 agent_type 组成幂等键)
  task_name   VARCHAR(512)   DEFAULT '',
  status     VARCHAR(32)    NOT NULL,   -- running / done / failed / waiting
  progress  INT            DEFAULT 0,    -- 0-100
  message   TEXT            NULL,         -- 进度说明/汇报
  payload   JSON            NULL,         -- 附加结构化信息(可插拔扩展)
  created_at DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_agent_task (agent_type, task_id),
  KEY idx_agent (agent_type, updated_at)
) ENGINE=InnoDB;

-- v0.1.8: 命令审批审计
CREATE TABLE IF NOT EXISTS command_audits (
  id              BIGINT        NOT NULL AUTO_INCREMENT,
  conversation_id BIGINT        NOT NULL DEFAULT 0,
  agent_id        BIGINT        NOT NULL DEFAULT 0,
  tool_name       VARCHAR(64)   NOT NULL DEFAULT '',
  command_text    TEXT          NOT NULL,
  decision        VARCHAR(16)   NOT NULL,
  decided_by      VARCHAR(32)   NOT NULL,
  engine          VARCHAR(32)   NOT NULL DEFAULT '',
  action_type     VARCHAR(64)   NOT NULL DEFAULT '',
  environment     VARCHAR(128)  NOT NULL DEFAULT '',
  risk_score      DOUBLE        NOT NULL DEFAULT 0,
  risk            VARCHAR(16)   DEFAULT '',
  meaning         TEXT          NULL,
  note            TEXT          NULL,
  duration_ms     BIGINT        NOT NULL DEFAULT 0,
  created_at      DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_conv_time (conversation_id, created_at),
  KEY idx_agent_time (agent_id, created_at)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS session_permissions (
  id                 BIGINT        NOT NULL AUTO_INCREMENT,
  conversation_id    BIGINT        NOT NULL,
  action_type        VARCHAR(64)   NOT NULL,
  command_signature  VARCHAR(768)  NOT NULL,
  working_dir        VARCHAR(1024) NOT NULL DEFAULT '',
  environment        VARCHAR(128)  NOT NULL DEFAULT '',
  resource_scope     VARCHAR(1024) NOT NULL DEFAULT '',
  created_at         DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_conv_sig (conversation_id, command_signature(191)),
  CONSTRAINT fk_sp_conv FOREIGN KEY (conversation_id) REFERENCES conversations(id) ON DELETE CASCADE
) ENGINE=InnoDB;

-- 种子: 授权工作区(code 类型 + 数据查询 db 项目)
INSERT INTO authorized_workspaces (name, path, type, enabled) VALUES
  ('kfi-cloud-api',            '/Users/tianhaowen/Desktop/code_work_space/kfi-cloud-api',            'code', 1),
  ('kfi-cloud-admin',         '/Users/tianhaowen/Desktop/code_work_space/kfi-cloud-admin',         'code', 1),
  ('kesong-sales-dashboard',  '/Users/tianhaowen/Desktop/code_work_space/kesong-sales-dashboard', 'code', 1),
  ('数据查询',                'db://data-query',                                                   'db',   1)
ON DUPLICATE KEY UPDATE enabled = VALUES(enabled), type = VALUES(type);

-- 种子: 人设(田浩文的赛博助理)
INSERT INTO agent_config (config_key, config_value) VALUES
  ('persona', JSON_OBJECT('name','田浩文的赛博助理','style','严谨、简洁、专业'))
ON DUPLICATE KEY UPDATE config_value = VALUES(config_value);

-- v0.1.1: 测试服务器治理
CREATE TABLE IF NOT EXISTS test_servers (
  id            BIGINT        NOT NULL AUTO_INCREMENT,
  name          VARCHAR(128)  NOT NULL DEFAULT '',
  host          VARCHAR(255)  NOT NULL,
  port          INT           NOT NULL DEFAULT 22,
  username      VARCHAR(128)  NOT NULL,
  password_enc  TEXT          NOT NULL,
  enabled       TINYINT       NOT NULL DEFAULT 1,
  created_at    DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at    DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_host_user (host, username)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS test_server_allowed_ips (
  id         BIGINT       NOT NULL AUTO_INCREMENT,
  ip         VARCHAR(64)  NOT NULL,
  note       VARCHAR(255) DEFAULT '',
  enabled    TINYINT      NOT NULL DEFAULT 1,
  created_at DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_ip (ip)
) ENGINE=InnoDB;

INSERT INTO test_server_allowed_ips (ip, note, enabled) VALUES
  ('127.0.0.1', '本机调试', 1)
ON DUPLICATE KEY UPDATE enabled = VALUES(enabled);

-- v0.2.7: 团队编排 / 占用 / 长期记忆
CREATE TABLE IF NOT EXISTS workflow_definitions (
  id           BIGINT        NOT NULL AUTO_INCREMENT,
  name         VARCHAR(255)  NOT NULL,
  description  TEXT          NULL,
  graph_json   JSON          NOT NULL,
  version      INT           NOT NULL DEFAULT 1,
  created_at   DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at   DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_updated (updated_at)
) ENGINE=InnoDB;

-- v0.2.23: 项目 × 数字员工持久协作会话
CREATE TABLE IF NOT EXISTS workflow_agent_sessions (
  id              BIGINT   NOT NULL AUTO_INCREMENT,
  definition_id   BIGINT   NOT NULL,
  agent_id        BIGINT   NOT NULL,
  conversation_id BIGINT   NOT NULL,
  created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_def_agent (definition_id, agent_id),
  KEY idx_agent (agent_id),
  CONSTRAINT fk_was_def FOREIGN KEY (definition_id) REFERENCES workflow_definitions(id) ON DELETE CASCADE
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS workflow_runs (
  id                   BIGINT        NOT NULL AUTO_INCREMENT,
  definition_id        BIGINT        NOT NULL,
  status               VARCHAR(32)   NOT NULL DEFAULT 'pending',
  input_prompt         LONGTEXT      NULL,
  current_node_ids_json JSON         NULL,
  parallel_state_json  JSON          NULL,
  fail_node_id         VARCHAR(64)   NOT NULL DEFAULT '',
  fail_reason          TEXT          NULL,
  progress_json        JSON          NULL,
  resume_cursor_json   JSON          NULL,
  started_at           DATETIME      NULL,
  finished_at          DATETIME      NULL,
  created_at           DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_def (definition_id, created_at),
  KEY idx_status (status),
  CONSTRAINT fk_run_def FOREIGN KEY (definition_id) REFERENCES workflow_definitions(id) ON DELETE CASCADE
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS node_executions (
  id                BIGINT        NOT NULL AUTO_INCREMENT,
  run_id            BIGINT        NOT NULL,
  node_id           VARCHAR(64)   NOT NULL,
  attempt           INT           NOT NULL DEFAULT 1,
  node_type         VARCHAR(32)   NOT NULL,
  agent_id          BIGINT        NOT NULL DEFAULT 0,
  status            VARCHAR(32)   NOT NULL DEFAULT 'pending',
  conversation_id   BIGINT        NOT NULL DEFAULT 0,
  input_json        JSON          NULL,
  output_json       JSON          NULL,
  events_json       JSON          NULL,
  error_text        TEXT          NULL,
  parent_attempt_id BIGINT        NULL,
  started_at        DATETIME      NULL,
  finished_at       DATETIME      NULL,
  created_at        DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_run_node (run_id, node_id, attempt),
  KEY idx_run_status (run_id, status),
  CONSTRAINT fk_ne_run FOREIGN KEY (run_id) REFERENCES workflow_runs(id) ON DELETE CASCADE
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS agent_occupancy (
  agent_id            BIGINT        NOT NULL,
  source_type         VARCHAR(32)   NOT NULL,
  source_id           VARCHAR(128)  NOT NULL DEFAULT '',
  source_name         VARCHAR(255)  NOT NULL DEFAULT '',
  workflow_run_id     BIGINT        NOT NULL DEFAULT 0,
  node_execution_id   BIGINT        NOT NULL DEFAULT 0,
  task_name           VARCHAR(512)  NOT NULL DEFAULT '',
  started_at          DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (agent_id),
  KEY idx_source (source_type, source_id)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS agent_memories (
  id             BIGINT        NOT NULL AUTO_INCREMENT,
  agent_id       BIGINT        NOT NULL,
  source_type    VARCHAR(32)   NOT NULL DEFAULT '',
  source_id      VARCHAR(128)  NOT NULL DEFAULT '',
  workflow_id    BIGINT        NOT NULL DEFAULT 0,
  workspace      VARCHAR(1024) NOT NULL DEFAULT '',
  title          VARCHAR(512)  NOT NULL DEFAULT '',
  summary        TEXT          NOT NULL,
  metadata_json  JSON          NULL,
  created_at     DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_agent_time (agent_id, created_at),
  KEY idx_agent_source (agent_id, source_type, source_id)
) ENGINE=InnoDB;

-- v0.4.0 技能商店目录 + 按数字人安装
CREATE TABLE IF NOT EXISTS skill_catalog (
  id VARCHAR(64) PRIMARY KEY,
  name VARCHAR(128) NOT NULL,
  summary VARCHAR(512) NOT NULL DEFAULT '',
  description TEXT NOT NULL,
  icon_key VARCHAR(64) NOT NULL DEFAULT 'custom',
  icon_url VARCHAR(1024) NULL,
  source ENUM('builtin','custom') NOT NULL DEFAULT 'builtin',
  publisher_id VARCHAR(64) NULL,
  publisher_name VARCHAR(128) NULL,
  author VARCHAR(128) NOT NULL DEFAULT 'Atolla',
  category VARCHAR(64) NOT NULL DEFAULT 'general',
  risk VARCHAR(16) NOT NULL DEFAULT 'mid',
  rules_json JSON NOT NULL,
  capabilities_json JSON NOT NULL,
  version VARCHAR(32) NOT NULL DEFAULT '1.0.0',
  enabled TINYINT(1) NOT NULL DEFAULT 1,
  install_count INT NOT NULL DEFAULT 0,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_skill_source (source),
  INDEX idx_skill_category (category),
  INDEX idx_skill_enabled (enabled)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Atolla 多 Agent CLI 完成通知适配器与幂等回执
CREATE TABLE IF NOT EXISTS cli_hook_adapters (
  provider VARCHAR(32) NOT NULL,
  enabled TINYINT NOT NULL DEFAULT 0,
  detected TINYINT NOT NULL DEFAULT 0,
  capability_status VARCHAR(32) NOT NULL DEFAULT 'unknown',
  cli_version VARCHAR(128) NOT NULL DEFAULT '',
  config_path VARCHAR(1024) NOT NULL DEFAULT '',
  managed_entry_hash VARCHAR(128) NOT NULL DEFAULT '',
  last_event_at DATETIME NULL,
  last_check_at DATETIME NULL,
  last_error TEXT NULL,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (provider)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS cli_hook_event_receipts (
  event_id VARCHAR(191) NOT NULL,
  provider VARCHAR(32) NOT NULL,
  event_type VARCHAR(32) NOT NULL,
  status VARCHAR(16) NOT NULL,
  notify_result VARCHAR(32) NOT NULL DEFAULT 'pending',
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (event_id),
  KEY idx_cli_hook_receipts_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS agent_skill_installs (
  agent_id BIGINT NOT NULL,
  skill_id VARCHAR(64) NOT NULL,
  enabled TINYINT(1) NOT NULL DEFAULT 1,
  enabled_capabilities_json JSON NOT NULL,
  config_json JSON NULL,
  installed_by VARCHAR(64) NULL,
  installed_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (agent_id, skill_id),
  CONSTRAINT fk_asi_agent FOREIGN KEY (agent_id) REFERENCES managed_agents(id) ON DELETE CASCADE,
  CONSTRAINT fk_asi_skill FOREIGN KEY (skill_id) REFERENCES skill_catalog(id) ON DELETE CASCADE,
  INDEX idx_asi_skill (skill_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Agent 级 MCP 策略：只保存启停/移除决策，不复制 CLI 配置或密钥。
CREATE TABLE IF NOT EXISTS agent_mcp_policies (
  agent_id BIGINT NOT NULL,
  engine VARCHAR(32) NOT NULL,
  mcp_name VARCHAR(191) NOT NULL,
  state VARCHAR(16) NOT NULL DEFAULT 'enabled',
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (agent_id, engine, mcp_name),
  CONSTRAINT fk_amp_agent FOREIGN KEY (agent_id) REFERENCES managed_agents(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- v0.4.1 数据库技能多数据源（密码 AES 密文）
CREATE TABLE IF NOT EXISTS agent_db_sources (
  id BIGINT NOT NULL AUTO_INCREMENT,
  agent_id BIGINT NOT NULL,
  name VARCHAR(64) NOT NULL,
  db_type VARCHAR(16) NOT NULL,
  url VARCHAR(512) NOT NULL,
  database_name VARCHAR(128) NOT NULL DEFAULT '',
  username VARCHAR(128) NOT NULL DEFAULT '',
  password_enc TEXT NULL,
  perm_list TINYINT(1) NOT NULL DEFAULT 1,
  perm_read TINYINT(1) NOT NULL DEFAULT 1,
  perm_create TINYINT(1) NOT NULL DEFAULT 0,
  perm_update TINYINT(1) NOT NULL DEFAULT 0,
  perm_delete TINYINT(1) NOT NULL DEFAULT 0,
  enabled TINYINT(1) NOT NULL DEFAULT 1,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_ads_agent (agent_id),
  CONSTRAINT fk_ads_agent FOREIGN KEY (agent_id) REFERENCES managed_agents(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- v0.4.3 服务器控制技能多服务器（SSH，密码 AES 密文）
CREATE TABLE IF NOT EXISTS agent_server_sources (
  id BIGINT NOT NULL AUTO_INCREMENT,
  agent_id BIGINT NOT NULL,
  name VARCHAR(64) NOT NULL,
  host VARCHAR(512) NOT NULL,
  port INT NOT NULL DEFAULT 22,
  username VARCHAR(128) NOT NULL DEFAULT '',
  password_enc TEXT NULL,
  allow_delete TINYINT(1) NOT NULL DEFAULT 0,
  allow_docker_restart TINYINT(1) NOT NULL DEFAULT 0,
  enabled TINYINT(1) NOT NULL DEFAULT 1,
  reachable TINYINT(1) NOT NULL DEFAULT 0,
  last_test_at DATETIME(3) NULL,
  last_test_error VARCHAR(512) NOT NULL DEFAULT '',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_ass_agent (agent_id),
  CONSTRAINT fk_ass_agent FOREIGN KEY (agent_id) REFERENCES managed_agents(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- v0.4.5: 命令全部审批通过的审计（保留约 7 天，定时清理）
CREATE TABLE IF NOT EXISTS auto_approve_audits (
  id BIGINT NOT NULL AUTO_INCREMENT,
  agent_id BIGINT NOT NULL DEFAULT 0,
  conversation_id BIGINT NOT NULL DEFAULT 0,
  tool_name VARCHAR(64) NOT NULL DEFAULT '',
  command_text TEXT NOT NULL,
  reason VARCHAR(512) NOT NULL DEFAULT '',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_aaa_created (created_at),
  KEY idx_aaa_agent (agent_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- v0.4.7: 解聘离职记忆书（仅 AI 生成，可认领挂载）
CREATE TABLE IF NOT EXISTS legacy_memories (
  id BIGINT NOT NULL AUTO_INCREMENT,
  source_agent_id BIGINT NOT NULL DEFAULT 0,
  agent_name VARCHAR(128) NOT NULL DEFAULT '',
  job_title VARCHAR(128) NOT NULL DEFAULT '数字员工',
  avatar_url VARCHAR(512) NOT NULL DEFAULT '',
  engine VARCHAR(32) NOT NULL DEFAULT '',
  sections_json JSON NOT NULL,
  body_markdown LONGTEXT NOT NULL,
  materials_json LONGTEXT NULL,
  status VARCHAR(32) NOT NULL DEFAULT 'generating',
  error_message VARCHAR(512) NOT NULL DEFAULT '',
  claimed_by_agent_id BIGINT NULL,
  claimed_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_lm_status (status, created_at),
  KEY idx_lm_source (source_agent_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS agent_legacy_memory_mounts (
  id BIGINT NOT NULL AUTO_INCREMENT,
  agent_id BIGINT NOT NULL,
  legacy_memory_id BIGINT NOT NULL,
  source_agent_name VARCHAR(128) NOT NULL DEFAULT '',
  source_job_title VARCHAR(128) NOT NULL DEFAULT '',
  source_avatar_url VARCHAR(512) NOT NULL DEFAULT '',
  mounted_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_alm_mem (legacy_memory_id),
  KEY idx_alm_agent (agent_id),
  CONSTRAINT fk_alm_agent FOREIGN KEY (agent_id) REFERENCES managed_agents(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 规则调度建议：每个来源修订一条记录，精确重复由 idempotency_key 拦截。
CREATE TABLE IF NOT EXISTS task_dispatches (
  id BIGINT NOT NULL AUTO_INCREMENT,
  source_type VARCHAR(32) NOT NULL,
  source_key VARCHAR(512) NOT NULL,
  source_key_hash CHAR(64) NOT NULL,
  source_revision VARCHAR(128) NOT NULL,
  event_action VARCHAR(32) NOT NULL,
  delivery_id VARCHAR(128) NOT NULL DEFAULT '',
  idempotency_key CHAR(64) NOT NULL,
  parent_dispatch_id BIGINT NULL,
  superseded_by_id BIGINT NULL,
  source_url VARCHAR(1024) NOT NULL DEFAULT '',
  task_title VARCHAR(512) NOT NULL DEFAULT '',
  task_body LONGTEXT NULL,
  task_type VARCHAR(64) NOT NULL DEFAULT '',
  required_role VARCHAR(64) NOT NULL DEFAULT '',
  required_capabilities_json JSON NOT NULL,
  optional_tags_json JSON NOT NULL,
  required_permissions_json JSON NOT NULL,
  priority VARCHAR(16) NOT NULL DEFAULT 'normal',
  deadline_at DATETIME NULL,
  status VARCHAR(32) NOT NULL,
  state_version INT NOT NULL DEFAULT 1,
  recommended_agent_id BIGINT NULL,
  assigned_agent_id BIGINT NULL,
  queue_task_id BIGINT NULL,
  candidates_json JSON NOT NULL,
  decision_json JSON NOT NULL,
  confidence DOUBLE NOT NULL DEFAULT 0,
  llm_used TINYINT NOT NULL DEFAULT 0,
  requires_review TINYINT NOT NULL DEFAULT 1,
  confirmed_by VARCHAR(128) NOT NULL DEFAULT '',
  status_reason VARCHAR(512) NOT NULL DEFAULT '',
  last_error TEXT NULL,
  classified_at DATETIME NULL,
  recommended_at DATETIME NULL,
  confirmed_at DATETIME NULL,
  queued_at DATETIME NULL,
  started_at DATETIME NULL,
  finished_at DATETIME NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uq_task_dispatch_idempotency (idempotency_key),
  KEY idx_task_dispatch_source (source_type, source_key_hash, created_at),
  KEY idx_task_dispatch_status (status, created_at),
  KEY idx_task_dispatch_agent (assigned_agent_id, status),
  KEY idx_task_dispatch_parent (parent_dispatch_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
