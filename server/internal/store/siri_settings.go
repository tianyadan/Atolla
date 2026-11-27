package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

const (
	siriDefaultAgentKey = "siri_default_agent_id"
	siriConversationKey = "siri_conversation_id"
)

// SiriAgentSettings 是 Siri 独立于旧前台访客功能的实例级配置。
type SiriAgentSettings struct {
	AgentID        int64 `json:"agent_id"`
	ConversationID int64 `json:"conversation_id"`
}

// EnsureSiriAgentSettingsSchema 迁移旧前台数字人配置，并物理移除访客专属结构。
func (s *Store) EnsureSiriAgentSettingsSchema(ctx context.Context) error {
	if err := s.execDDL(ctx, `
		CREATE TABLE IF NOT EXISTS app_settings (
		  k          VARCHAR(64)  NOT NULL,
		  v          VARCHAR(255) NOT NULL,
		  updated_at DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
		  PRIMARY KEY (k)
		) ENGINE=InnoDB`); err != nil {
		return err
	}

	// 旧实例升级时，仅在尚未配置 Siri 的情况下继承原前台数字人。
	if ok, err := s.hasColumn(ctx, "managed_agents", "is_receptionist"); err != nil {
		return err
	} else if ok {
		var legacyID int64
		_ = s.db.QueryRowContext(ctx,
			`SELECT id FROM managed_agents WHERE IFNULL(is_receptionist,0)=1 ORDER BY id LIMIT 1`,
		).Scan(&legacyID)
		current, err := s.GetSiriAgentSettings(ctx)
		if err != nil {
			return err
		}
		if current.AgentID == 0 && legacyID > 0 {
			if err := s.SetSiriDefaultAgent(ctx, legacyID); err != nil {
				return err
			}
		}
	}

	if ok, err := s.hasTable(ctx, "visitors"); err != nil {
		return err
	} else if ok {
		if err := s.execDDL(ctx, `DROP TABLE visitors`); err != nil {
			return err
		}
	}
	if ok, err := s.hasColumn(ctx, "conversations", "visitor_id"); err != nil {
		return err
	} else if ok {
		if err := s.execDDL(ctx, `ALTER TABLE conversations DROP COLUMN visitor_id`); err != nil {
			return err
		}
	}
	if ok, err := s.hasColumn(ctx, "managed_agents", "is_receptionist"); err != nil {
		return err
	} else if ok {
		if err := s.execDDL(ctx, `ALTER TABLE managed_agents DROP COLUMN is_receptionist`); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) GetSiriAgentSettings(ctx context.Context) (SiriAgentSettings, error) {
	out := SiriAgentSettings{}
	rows, err := s.db.QueryContext(ctx,
		`SELECT k, v FROM app_settings WHERE k IN (?, ?)`,
		siriDefaultAgentKey, siriConversationKey)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return out, err
		}
		id, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		switch key {
		case siriDefaultAgentKey:
			out.AgentID = id
		case siriConversationKey:
			out.ConversationID = id
		}
	}
	return out, rows.Err()
}

// SetSiriDefaultAgent 更新 Siri 默认数字人；切换数字人时重置 Siri 独立会话。
func (s *Store) SetSiriDefaultAgent(ctx context.Context, agentID int64) error {
	if agentID < 0 {
		agentID = 0
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.insertOnConflictUpdate(
		`app_settings (k, v)`, `(?, ?)`, `k`,
		`v = VALUES(v)`, `v = excluded.v`,
	)
	if _, err := tx.ExecContext(ctx, q, siriDefaultAgentKey, strconv.FormatInt(agentID, 10)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, q, siriConversationKey, "0"); err != nil {
		return err
	}
	return tx.Commit()
}

// EnsureSiriConversation 为 Siri 创建不占用数字员工主会话的独立上下文。
func (s *Store) EnsureSiriConversation(ctx context.Context, agentID int64) (int64, error) {
	if agentID <= 0 {
		return 0, sql.ErrNoRows
	}
	settings, err := s.GetSiriAgentSettings(ctx)
	if err != nil {
		return 0, err
	}
	if settings.AgentID != agentID {
		return 0, sql.ErrNoRows
	}
	if settings.ConversationID > 0 {
		alive, aliveErr := s.ConversationAlive(ctx, settings.ConversationID)
		ownerAgentID, ownerErr := s.ConversationAgentID(ctx, settings.ConversationID)
		if aliveErr == nil && ownerErr == nil && alive && ownerAgentID == agentID {
			return settings.ConversationID, nil
		}
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO conversations (user_ip, mode, agent_id) VALUES (?,?,?)`,
		"siri", "siri", agentID)
	if err != nil {
		return 0, err
	}
	conversationID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	q := s.insertOnConflictUpdate(
		`app_settings (k, v)`, `(?, ?)`, `k`,
		`v = VALUES(v)`, `v = excluded.v`,
	)
	if _, err := s.db.ExecContext(ctx, q, siriConversationKey, strconv.FormatInt(conversationID, 10)); err != nil {
		return 0, err
	}
	return conversationID, nil
}

// ClearSiriDefaultAgentIf 避免数字员工被解聘后留下失效配置。
func (s *Store) ClearSiriDefaultAgentIf(ctx context.Context, agentID int64) error {
	settings, err := s.GetSiriAgentSettings(ctx)
	if err != nil || settings.AgentID != agentID {
		return err
	}
	return s.SetSiriDefaultAgent(ctx, 0)
}
