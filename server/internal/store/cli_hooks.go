package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// CLIHookAdapter 保存 Atolla 管理的单个 Agent CLI Hook 状态。
type CLIHookAdapter struct {
	Provider         string     `json:"provider"`
	Enabled          bool       `json:"enabled"`
	Detected         bool       `json:"detected"`
	CapabilityStatus string     `json:"capability_status"`
	CLIVersion       string     `json:"cli_version"`
	ConfigPath       string     `json:"config_path"`
	ManagedEntryHash string     `json:"-"`
	LastEventAt      *time.Time `json:"last_event_at,omitempty"`
	LastCheckAt      *time.Time `json:"last_check_at,omitempty"`
	LastError        string     `json:"last_error,omitempty"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// EnsureCLIHookSchema 创建 CLI Hook 管理与事件回执表。
func (s *Store) EnsureCLIHookSchema(ctx context.Context) error {
	if err := s.execDDL(ctx, `
		CREATE TABLE IF NOT EXISTS cli_hook_adapters (
		  provider           VARCHAR(32)  NOT NULL,
		  enabled            TINYINT      NOT NULL DEFAULT 0,
		  detected           TINYINT      NOT NULL DEFAULT 0,
		  capability_status  VARCHAR(32)  NOT NULL DEFAULT 'unknown',
		  cli_version        VARCHAR(128) NOT NULL DEFAULT '',
		  config_path        VARCHAR(1024) NOT NULL DEFAULT '',
		  managed_entry_hash VARCHAR(128) NOT NULL DEFAULT '',
		  last_event_at      DATETIME     NULL,
		  last_check_at      DATETIME     NULL,
		  last_error         TEXT         NULL,
		  updated_at         DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
		  PRIMARY KEY (provider)
		) ENGINE=InnoDB`); err != nil {
		return err
	}
	return s.execDDL(ctx, `
		CREATE TABLE IF NOT EXISTS cli_hook_event_receipts (
		  event_id      VARCHAR(191) NOT NULL,
		  provider      VARCHAR(32)  NOT NULL,
		  event_type    VARCHAR(32)  NOT NULL,
		  status        VARCHAR(16)  NOT NULL,
		  notify_result VARCHAR(32)  NOT NULL DEFAULT 'pending',
		  created_at    DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
		  PRIMARY KEY (event_id)
		) ENGINE=InnoDB`)
}

// ListCLIHookAdapters 返回全部已知适配器状态。
func (s *Store) ListCLIHookAdapters(ctx context.Context) ([]CLIHookAdapter, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT provider, enabled, detected, capability_status,
		cli_version, config_path, managed_entry_hash, last_event_at, last_check_at,
		COALESCE(last_error, ''), updated_at FROM cli_hook_adapters ORDER BY provider`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CLIHookAdapter, 0)
	for rows.Next() {
		var item CLIHookAdapter
		var enabled, detected int
		var lastEvent, lastCheck sql.NullTime
		if err := rows.Scan(&item.Provider, &enabled, &detected, &item.CapabilityStatus,
			&item.CLIVersion, &item.ConfigPath, &item.ManagedEntryHash, &lastEvent, &lastCheck,
			&item.LastError, &item.UpdatedAt); err != nil {
			return nil, err
		}
		item.Enabled = enabled != 0
		item.Detected = detected != 0
		if lastEvent.Valid {
			v := lastEvent.Time
			item.LastEventAt = &v
		}
		if lastCheck.Valid {
			v := lastCheck.Time
			item.LastCheckAt = &v
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetCLIHookAdapter 读取一个 provider 状态。
func (s *Store) GetCLIHookAdapter(ctx context.Context, provider string) (*CLIHookAdapter, error) {
	provider = strings.TrimSpace(provider)
	items, err := s.ListCLIHookAdapters(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].Provider == provider {
			return &items[i], nil
		}
	}
	return nil, sql.ErrNoRows
}

// SaveCLIHookAdapter 幂等保存适配器检测和安装状态。
func (s *Store) SaveCLIHookAdapter(ctx context.Context, item CLIHookAdapter) error {
	q := s.insertOnConflictUpdate(
		`cli_hook_adapters (provider, enabled, detected, capability_status, cli_version, config_path, managed_entry_hash, last_event_at, last_check_at, last_error, updated_at)`,
		`(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
		`provider`,
		`enabled=VALUES(enabled), detected=VALUES(detected), capability_status=VALUES(capability_status), cli_version=VALUES(cli_version), config_path=VALUES(config_path), managed_entry_hash=VALUES(managed_entry_hash), last_event_at=VALUES(last_event_at), last_check_at=VALUES(last_check_at), last_error=VALUES(last_error), updated_at=CURRENT_TIMESTAMP`,
		`enabled=excluded.enabled, detected=excluded.detected, capability_status=excluded.capability_status, cli_version=excluded.cli_version, config_path=excluded.config_path, managed_entry_hash=excluded.managed_entry_hash, last_event_at=excluded.last_event_at, last_check_at=excluded.last_check_at, last_error=excluded.last_error, updated_at=CURRENT_TIMESTAMP`,
	)
	_, err := s.db.ExecContext(ctx, q, item.Provider, boolInt(item.Enabled), boolInt(item.Detected),
		item.CapabilityStatus, item.CLIVersion, item.ConfigPath, item.ManagedEntryHash,
		nullTime(item.LastEventAt), nullTime(item.LastCheckAt), nullableString(item.LastError))
	return err
}

// TouchCLIHookEvent 记录适配器最近一次真实事件。
func (s *Store) TouchCLIHookEvent(ctx context.Context, provider string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE cli_hook_adapters SET last_event_at=?, updated_at=CURRENT_TIMESTAMP WHERE provider=?`, at, provider)
	return err
}

// ClaimCLIHookEvent 以 event_id 抢占一次处理权，重复事件返回 false。
func (s *Store) ClaimCLIHookEvent(ctx context.Context, eventID, provider, eventType, status string) (bool, error) {
	if strings.TrimSpace(eventID) == "" {
		return false, errors.New("event_id 不能为空")
	}
	q := s.insertOnConflictDoNothing(
		`cli_hook_event_receipts (event_id, provider, event_type, status, notify_result)`,
		`(?, ?, ?, ?, 'pending')`,
		`event_id`,
	)
	res, err := s.db.ExecContext(ctx, q, eventID, provider, eventType, status)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// FinishCLIHookEvent 更新通知处理结果。
func (s *Store) FinishCLIHookEvent(ctx context.Context, eventID, result string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE cli_hook_event_receipts SET notify_result=? WHERE event_id=?`, result, eventID)
	return err
}

// CleanupCLIHookEvents 清理超过 30 天的幂等回执，避免诊断表无限增长。
func (s *Store) CleanupCLIHookEvents(ctx context.Context) error {
	query := `DELETE FROM cli_hook_event_receipts WHERE created_at < DATE_SUB(CURRENT_TIMESTAMP, INTERVAL 30 DAY)`
	if s.IsSQLite() {
		query = `DELETE FROM cli_hook_event_receipts WHERE created_at < datetime('now', '-30 days')`
	}
	_, err := s.db.ExecContext(ctx, query)
	return err
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func nullTime(v *time.Time) interface{} {
	if v == nil || v.IsZero() {
		return nil
	}
	return *v
}

func nullableString(v string) interface{} {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}
