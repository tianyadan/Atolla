package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
)

const leaderAgentKey = "leader_agent_id"

var ErrLeaderChanged = errors.New("leader changed")

// EnsureLeaderSettings 预置唯一配置行，后续通过条件更新避免并发换任覆盖。
func (s *Store) EnsureLeaderSettings(ctx context.Context) error {
	q := s.insertOnConflictUpdate(
		`app_settings (k, v)`, `(?, ?)`, `k`, `v = v`, `v = app_settings.v`,
	)
	_, err := s.db.ExecContext(ctx, q, leaderAgentKey, "0")
	return err
}

func (s *Store) GetLeaderAgentID(ctx context.Context) (int64, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT v FROM app_settings WHERE k=?`, leaderAgentKey).Scan(&raw)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(raw, 10, 64)
}

// SetLeaderAgentID 仅当前值与页面确认时看到的值一致才更换。
func (s *Store) SetLeaderAgentID(ctx context.Context, expected, next int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 存在性校验放在同一条更新语句中：目标在 HTTP 预检后被解聘时不得写入悬空身份。
	result, err := tx.ExecContext(ctx,
		`UPDATE app_settings SET v=? WHERE k=? AND v=?
		 AND (? = 0 OR EXISTS (SELECT 1 FROM managed_agents WHERE id=?))`,
		strconv.FormatInt(next, 10), leaderAgentKey, strconv.FormatInt(expected, 10), next, next)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return ErrLeaderChanged
	}
	if expected != next {
		// 身份切换时绝不续接此前的受限 thread，更不能继承普通员工 thread。
		if _, err := tx.ExecContext(ctx, `UPDATE conversations SET leader_engine_session_id=NULL, leader_tool_session_id=NULL WHERE agent_id=? OR agent_id=?`, expected, next); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetLeaderEngineSession 仅当前 Leader 可读取自己的受限会话；与普通引擎会话隔离。
func (s *Store) GetLeaderEngineSession(ctx context.Context, agentID, convID int64) (string, error) {
	if agentID <= 0 || convID <= 0 {
		return "", nil
	}
	var session string
	err := s.db.QueryRowContext(ctx, `SELECT IFNULL(c.leader_engine_session_id,'') FROM conversations c
		WHERE c.id=? AND c.agent_id=? AND EXISTS
		(SELECT 1 FROM app_settings WHERE k=? AND v=?)`, convID, agentID, leaderAgentKey, strconv.FormatInt(agentID, 10)).Scan(&session)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return session, err
}

// RememberLeaderEngineSession 只绑定首次受限 thread；迟到的回调不能覆盖已切换身份的 Leader。
func (s *Store) RememberLeaderEngineSession(ctx context.Context, agentID, convID int64, session string) error {
	session = strings.TrimSpace(session)
	if agentID <= 0 || convID <= 0 || session == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE conversations SET leader_engine_session_id=?
		WHERE id=? AND agent_id=? AND (leader_engine_session_id IS NULL OR leader_engine_session_id='')
		AND EXISTS (SELECT 1 FROM app_settings WHERE k=? AND v=?)`,
		session, convID, agentID, leaderAgentKey, strconv.FormatInt(agentID, 10))
	return err
}

// 工具协议使用独立 thread；旧 Leader 会话中保留的动作 JSON 不能污染工具调用。
func (s *Store) GetLeaderToolSession(ctx context.Context, agentID, convID int64) (string, error) {
	if agentID <= 0 || convID <= 0 {
		return "", nil
	}
	var session string
	err := s.db.QueryRowContext(ctx, `SELECT IFNULL(c.leader_tool_session_id,'') FROM conversations c
		WHERE c.id=? AND c.agent_id=? AND EXISTS
		(SELECT 1 FROM app_settings WHERE k=? AND v=?)`, convID, agentID, leaderAgentKey, strconv.FormatInt(agentID, 10)).Scan(&session)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return session, err
}

func (s *Store) RememberLeaderToolSession(ctx context.Context, agentID, convID int64, session string) error {
	session = strings.TrimSpace(session)
	if agentID <= 0 || convID <= 0 || session == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE conversations SET leader_tool_session_id=?
		WHERE id=? AND agent_id=? AND (leader_tool_session_id IS NULL OR leader_tool_session_id='')
		AND EXISTS (SELECT 1 FROM app_settings WHERE k=? AND v=?)`,
		session, convID, agentID, leaderAgentKey, strconv.FormatInt(agentID, 10))
	return err
}

func (s *Store) ClearLeaderToolSession(ctx context.Context, convID int64) error {
	if convID <= 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE conversations SET leader_tool_session_id=NULL WHERE id=?`, convID)
	return err
}

func (s *Store) ClearLeaderEngineSession(ctx context.Context, convID int64) error {
	if convID <= 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE conversations SET leader_engine_session_id=NULL, leader_tool_session_id=NULL WHERE id=?`, convID)
	return err
}
