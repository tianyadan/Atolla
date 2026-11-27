package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// LeaderChatRequest 记录一次用户指令；message_id 与调度动作绑定，重试不会重复派发。
type LeaderChatRequest struct {
	ID, Question, Attachments, Actor, Locale, State, QuickText string
	MessageID, ConversationID, LeaderID                        int64
}

// LeaderVisibleStage 是已经提交到聊天时间线的用户可见气泡；内部处理状态不在此列。
type LeaderVisibleStage struct {
	Stage, Content, MetaJSON string
	MessageID                int64
}

func (s *Store) ListLeaderVisibleStages(ctx context.Context, convID int64, requestID string) ([]LeaderVisibleStage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT st.stage,st.message_id,m.content,m.meta_json
		FROM leader_chat_stages st JOIN leader_chat_requests r ON r.id=st.request_id
		JOIN messages m ON m.id=st.message_id AND m.conversation_id=r.conversation_id
		WHERE st.request_id=? AND r.conversation_id=? AND (st.stage IN
		('quick','done','queued','executing','pending_dispatch','needs_confirmation','failed',
			 'decision_succeeded','decision_rejected','decision_expired','decision_failed','decision_stale','decision_uncertain')
		 OR st.stage LIKE 'msg_%' OR st.stage LIKE 'task_%')
		ORDER BY st.message_id`, requestID, convID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var stages []LeaderVisibleStage
	for rows.Next() {
		var stage LeaderVisibleStage
		if err := rows.Scan(&stage.Stage, &stage.MessageID, &stage.Content, &stage.MetaJSON); err != nil {
			return nil, err
		}
		stages = append(stages, stage)
	}
	return stages, rows.Err()
}

func (s *Store) EnsureLeaderChatRequestSchema(ctx context.Context) error {
	if err := s.execDDL(ctx, `CREATE TABLE IF NOT EXISTS leader_chat_requests (
		id VARCHAR(64) NOT NULL PRIMARY KEY,
		message_id BIGINT NOT NULL UNIQUE,
		conversation_id BIGINT NOT NULL,
		leader_id BIGINT NOT NULL,
		question TEXT NOT NULL,
		attachments TEXT NOT NULL,
		actor VARCHAR(255) NOT NULL,
		locale VARCHAR(16) NOT NULL,
		state VARCHAR(16) NOT NULL,
		quick_text TEXT NOT NULL,
		quick_input_tokens BIGINT NOT NULL DEFAULT 0,
		quick_output_tokens BIGINT NOT NULL DEFAULT 0,
		quick_ms BIGINT NOT NULL DEFAULT 0,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		return err
	}
	if err := s.execDDL(ctx, `CREATE TABLE IF NOT EXISTS leader_chat_stages (
		request_id VARCHAR(64) NOT NULL,
		stage VARCHAR(24) NOT NULL,
		message_id BIGINT NOT NULL,
		PRIMARY KEY (request_id,stage)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		return err
	}
	return s.execDDL(ctx, `CREATE TABLE IF NOT EXISTS leader_tool_events (
		request_id VARCHAR(64) NOT NULL,
		call_id VARCHAR(64) NOT NULL,
		tool_name VARCHAR(40) NOT NULL,
		arguments TEXT NOT NULL,
		result TEXT NOT NULL,
		result_code VARCHAR(40) NOT NULL,
		duration_ms BIGINT NOT NULL,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (request_id,call_id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
}

// BeginLeaderChatRequest 在同一事务内落用户消息和待处理请求。
func (s *Store) BeginLeaderChatRequest(ctx context.Context, r *LeaderChatRequest) (bool, error) {
	if r.ID == "" || r.LeaderID <= 0 || r.ConversationID <= 0 || r.Actor == "" {
		return false, fmt.Errorf("invalid leader request")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var old LeaderChatRequest
	err = tx.QueryRowContext(ctx, `SELECT leader_id,conversation_id,message_id,actor,question,attachments,state,quick_text FROM leader_chat_requests WHERE id=?`, r.ID).
		Scan(&old.LeaderID, &old.ConversationID, &old.MessageID, &old.Actor, &old.Question, &old.Attachments, &old.State, &old.QuickText)
	if err == nil {
		if old.LeaderID != r.LeaderID || old.ConversationID != r.ConversationID || old.Actor != r.Actor || old.Question != r.Question || old.Attachments != r.Attachments {
			return false, fmt.Errorf("request id conflicts with another message")
		}
		r.MessageID, r.State, r.QuickText = old.MessageID, old.State, old.QuickText
		return false, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO messages (conversation_id,role,content,status,workspace_path,reply_ms,exclude_from_context,meta_json)
		VALUES (?,'user',?,'ok','',0,0,`+s.jsonParam()+`)`, r.ConversationID, r.Question, r.Attachments)
	if err != nil {
		return false, err
	}
	r.MessageID, err = res.LastInsertId()
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO leader_chat_requests (id,message_id,conversation_id,leader_id,question,attachments,actor,locale,state,quick_text)
		VALUES (?,?,?,?,?,?,?,?,'pending_reply','')`, r.ID, r.MessageID, r.ConversationID, r.LeaderID, r.Question, r.Attachments, r.Actor, r.Locale)
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE conversations SET updated_at=CURRENT_TIMESTAMP WHERE id=?`, r.ConversationID)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// ClaimLeaderQuickRequest 抢占首条模型回应；同一 request_id 只能启动一次模型回合。
func (s *Store) ClaimLeaderQuickRequest(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE leader_chat_requests SET state='replying',updated_at=CURRENT_TIMESTAMP WHERE id=? AND state IN ('pending_reply','quick')`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ClaimPendingLeaderQuick 用于进程重启后的补偿，不让没有首条回应的请求进入派发队列。
func (s *Store) ClaimPendingLeaderQuick(ctx context.Context) (*LeaderChatRequest, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	r := &LeaderChatRequest{}
	err = tx.QueryRowContext(ctx, `SELECT id,message_id,conversation_id,leader_id,question,attachments,actor,locale,state,quick_text
		FROM leader_chat_requests WHERE state IN ('pending_reply','quick') ORDER BY created_at,message_id LIMIT 1`).
		Scan(&r.ID, &r.MessageID, &r.ConversationID, &r.LeaderID, &r.Question, &r.Attachments, &r.Actor, &r.Locale, &r.State, &r.QuickText)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE leader_chat_requests SET state='replying',updated_at=CURRENT_TIMESTAMP WHERE id=? AND state IN ('pending_reply','quick')`, r.ID)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return nil, err
	}
	return r, tx.Commit()
}

// FinishLeaderQuick 写入气泡后才让后台领取，防止调度结果先于即时回应出现。
func (s *Store) FinishLeaderQuick(ctx context.Context, id, text string, input, output int64, ms int) (int64, error) {
	return s.finishLeaderQuick(ctx, id, text, input, output, ms, "queued")
}

// 工具回合发出首条回复后仍由该回合负责调度，不能让旧 JSON worker 再领取。
func (s *Store) FinishLeaderToolReply(ctx context.Context, id, text string, input, output int64, ms int) (int64, error) {
	return s.finishLeaderQuick(ctx, id, text, input, output, ms, "tool_replied")
}

// InsertLeaderUserMessage 在同一事务内写聊天消息与可见阶段；提交成功后 SSE 才能读取。
func (s *Store) InsertLeaderUserMessage(ctx context.Context, requestID string, leaderID int64, content, messageType string, relatedTaskID int64) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var convID, storedLeaderID int64
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT conversation_id,leader_id,state FROM leader_chat_requests WHERE id=?`, requestID).Scan(&convID, &storedLeaderID, &state); err != nil {
		return 0, err
	}
	if storedLeaderID != leaderID || (state != "replying" && state != "tool_active" && state != "tool_replied") {
		return 0, fmt.Errorf("Leader 消息会话无效")
	}
	if relatedTaskID > 0 {
		var taskAgentID int64
		if err = tx.QueryRowContext(ctx, `SELECT agent_id FROM agent_task_queue WHERE id=?`, relatedTaskID).Scan(&taskAgentID); err == sql.ErrNoRows {
			return 0, fmt.Errorf("关联任务不存在")
		} else if err != nil {
			return 0, err
		}
		if taskAgentID == leaderID {
			return 0, fmt.Errorf("关联任务无效")
		}
	}
	metaFields := map[string]any{
		"leader_request_id": requestID,
		"leader_stage":      messageType,
		"sender_type":       "leader",
		"sender_id":         leaderID,
		"conversation_id":   convID,
		"message_type":      messageType,
	}
	if relatedTaskID > 0 {
		metaFields["related_task_id"] = relatedTaskID
	}
	meta, err := json.Marshal(metaFields)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO messages (conversation_id,role,content,status,workspace_path,reply_ms,exclude_from_context,meta_json)
		VALUES (?,'assistant',?,'ok','',0,1,`+s.jsonParam()+`)`, convID, content, string(meta))
	if err != nil {
		return 0, err
	}
	messageID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_chat_stages (request_id,stage,message_id) VALUES (?,?,?)`, requestID, fmt.Sprintf("msg_%d", messageID), messageID); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE leader_chat_requests SET state='tool_replied',quick_text=CASE WHEN quick_text='' THEN ? ELSE quick_text END,updated_at=CURRENT_TIMESTAMP WHERE id=? AND state IN ('replying','tool_active','tool_replied')`, content, requestID); err != nil {
		return 0, err
	}
	return messageID, tx.Commit()
}

// MarkLeaderToolActive 在首次平台调用前留下可恢复标记；无需先生成用户消息气泡。
func (s *Store) MarkLeaderToolActive(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE leader_chat_requests SET state='tool_active',updated_at=CURRENT_TIMESTAMP WHERE id=? AND state='replying'`, id)
	return err
}

func (s *Store) finishLeaderQuick(ctx context.Context, id, text string, input, output int64, ms int, nextState string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var convID int64
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT conversation_id,state FROM leader_chat_requests WHERE id=?`, id).Scan(&convID, &state); err != nil {
		return 0, err
	}
	if state != "replying" && state != "quick" && state != "pending_reply" && state != "tool_active" {
		return 0, tx.Commit()
	}
	meta, _ := json.Marshal(map[string]string{"leader_stage": "quick", "leader_request_id": id})
	res, err := tx.ExecContext(ctx, `INSERT INTO messages (conversation_id,role,content,status,workspace_path,reply_ms,exclude_from_context,meta_json)
		VALUES (?,'assistant',?,'ok','',?,1,`+s.jsonParam()+`)`, convID, text, ms, string(meta))
	if err != nil {
		return 0, err
	}
	msgID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_chat_stages (request_id,stage,message_id) VALUES (?,'quick',?)`, id, msgID); err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE leader_chat_requests SET state=?,quick_text=?,quick_input_tokens=?,quick_output_tokens=?,quick_ms=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND state IN ('replying','quick','pending_reply','tool_active')`, nextState, text, input, output, ms, id)
	if err != nil {
		return 0, err
	}
	return msgID, tx.Commit()
}

func (s *Store) FinishLeaderToolRequest(ctx context.Context, id, state string) error {
	if state != "done" && state != "failed" {
		return fmt.Errorf("invalid leader tool state")
	}
	_, err := s.db.ExecContext(ctx, `UPDATE leader_chat_requests SET state=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND state IN ('tool_replied','tool_active')`, state, id)
	return err
}

func (s *Store) RecordLeaderToolEvent(ctx context.Context, id, callID, name, arguments, result, code string, ms int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO leader_tool_events (request_id,call_id,tool_name,arguments,result,result_code,duration_ms) VALUES (?,?,?,?,?,?,?)`, id, callID, name, arguments, result, code, ms)
	return err
}

// 进程中途退出的工具回合不可盲目重放写动作，交由人工核对审计记录。
func (s *Store) RecoverLeaderToolRequests(ctx context.Context) ([]LeaderChatRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,message_id,conversation_id,leader_id,question,attachments,actor,locale,state,quick_text FROM leader_chat_requests WHERE state IN ('tool_replied','tool_active')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LeaderChatRequest
	for rows.Next() {
		var r LeaderChatRequest
		if err := rows.Scan(&r.ID, &r.MessageID, &r.ConversationID, &r.LeaderID, &r.Question, &r.Attachments, &r.Actor, &r.Locale, &r.State, &r.QuickText); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LeaderQuickText 以持久化结果为准；并发重试不能向客户端返回与实际气泡不同的文案。
func (s *Store) LeaderQuickText(ctx context.Context, id string) (string, error) {
	var text string
	err := s.db.QueryRowContext(ctx, `SELECT quick_text FROM leader_chat_requests WHERE id=?`, id).Scan(&text)
	return text, err
}

// FailLeaderQuick 保留失败原因；未取得模型回应时不得伪造“收到”的气泡，也不得开始派发。
func (s *Store) FailLeaderQuick(ctx context.Context, id, reason string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var convID int64
	var state string
	if err := tx.QueryRowContext(ctx, `SELECT conversation_id,state FROM leader_chat_requests WHERE id=?`, id).Scan(&convID, &state); err != nil {
		return err
	}
	if state != "replying" && state != "pending_reply" && state != "quick" {
		return tx.Commit()
	}
	meta, _ := json.Marshal(map[string]string{"leader_stage": "failed", "leader_request_id": id})
	res, err := tx.ExecContext(ctx, `INSERT INTO messages (conversation_id,role,content,status,workspace_path,reply_ms,exclude_from_context,meta_json)
		VALUES (?,'assistant',?,'error','',0,1,`+s.jsonParam()+`)`, convID, reason, string(meta))
	if err != nil {
		return err
	}
	msgID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_chat_stages (request_id,stage,message_id) VALUES (?,'failed',?)`, id, msgID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE leader_chat_requests SET state='failed',updated_at=CURRENT_TIMESTAMP WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// RecoverLeaderChatRequests 进程退出前的进行中请求重新排队；动作幂等仍由 leader_actions 保证。
func (s *Store) RecoverLeaderChatRequests(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE leader_chat_requests SET state='pending_reply',updated_at=CURRENT_TIMESTAMP WHERE state='replying'`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE leader_chat_requests SET state='queued',updated_at=CURRENT_TIMESTAMP WHERE state='running'`)
	return err
}

func (s *Store) ClaimLeaderChatRequest(ctx context.Context) (*LeaderChatRequest, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	r := &LeaderChatRequest{}
	err = tx.QueryRowContext(ctx, `SELECT id,message_id,conversation_id,leader_id,question,attachments,actor,locale,state,quick_text FROM leader_chat_requests WHERE state='queued' ORDER BY created_at,message_id LIMIT 1`).
		Scan(&r.ID, &r.MessageID, &r.ConversationID, &r.LeaderID, &r.Question, &r.Attachments, &r.Actor, &r.Locale, &r.State, &r.QuickText)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE leader_chat_requests SET state='running',updated_at=CURRENT_TIMESTAMP WHERE id=? AND state='queued'`, r.ID)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) FinishLeaderChatRequest(ctx context.Context, id, state string) error {
	if state != "done" && state != "failed" {
		return fmt.Errorf("invalid leader request state")
	}
	_, err := s.db.ExecContext(ctx, `UPDATE leader_chat_requests SET state=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND state='running'`, state, id)
	return err
}

func (s *Store) RequeueLeaderChatRequest(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE leader_chat_requests SET state='queued',updated_at=CURRENT_TIMESTAMP WHERE id=? AND state='running'`, id)
	return err
}

func (s *Store) InsertLeaderStage(ctx context.Context, convID int64, id, stage, text string) (int64, error) {
	if id == "" || stage == "" {
		return 0, fmt.Errorf("invalid leader stage")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var existing int64
	err = tx.QueryRowContext(ctx, `SELECT message_id FROM leader_chat_stages WHERE request_id=? AND stage=?`, id, stage).Scan(&existing)
	if err == nil {
		return existing, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	meta, _ := json.Marshal(map[string]string{"leader_stage": stage, "leader_request_id": id})
	res, err := tx.ExecContext(ctx, `INSERT INTO messages (conversation_id,role,content,status,workspace_path,reply_ms,exclude_from_context,meta_json)
		VALUES (?,'assistant',?,'ok','',0,1,`+s.jsonParam()+`)`, convID, text, string(meta))
	if err != nil {
		return 0, err
	}
	messageID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_chat_stages (request_id,stage,message_id) VALUES (?,?,?)`, id, stage, messageID); err != nil {
		return 0, err
	}
	return messageID, tx.Commit()
}

// InsertLeaderDecisionStage 只为已落库的聊天请求记录确认结果；旧版直接调用的动作没有请求 ID，保持兼容。
// 阶段键保证重复点击、接口重试或确认卡重新读取都不会产生第二条回执。
func (s *Store) InsertLeaderDecisionStage(ctx context.Context, actionID string) (int64, error) {
	var requestID, status, result, failure string
	var convID int64
	err := s.db.QueryRowContext(ctx, `SELECT r.id,a.conversation_id,a.status,COALESCE(a.result,''),COALESCE(a.error,'')
		FROM leader_actions a JOIN leader_chat_requests r ON r.message_id=a.message_id
		WHERE a.id=? AND r.conversation_id=a.conversation_id AND r.leader_id=a.leader_id`, actionID).
		Scan(&requestID, &convID, &status, &result, &failure)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var text string
	switch status {
	case "succeeded":
		text = "已确认并执行。" + result
	case "rejected":
		text = "已拒绝，本次操作未执行。"
	case "expired":
		text = "确认已超时，本次操作未执行。"
	case "failed", "stale", "uncertain":
		text = "操作未确认完成，请核对当前状态。" + failure
	default:
		return 0, nil // pending/executing 不是终态，不能提前宣布结果。
	}
	return s.InsertLeaderStage(ctx, convID, requestID, "decision_"+status, text)
}

// InsertLeaderFinalMessage 将最终气泡、阶段索引和请求终态一起提交。
// 重启恢复时只会领取 queued/running，请求与回执不再出现一边成功、一边待重试的窗口。
func (s *Store) InsertLeaderFinalMessage(ctx context.Context, requestID, stage string, m *Message) (int64, error) {
	if requestID == "" || m == nil || m.ConversationID <= 0 || m.Role != "assistant" {
		return 0, fmt.Errorf("invalid leader final message")
	}
	state := "done"
	if stage == "failed" {
		state = "failed"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var oldID int64
	err = tx.QueryRowContext(ctx, `SELECT message_id FROM leader_chat_stages WHERE request_id=? AND stage=?`, requestID, stage).Scan(&oldID)
	if err == nil {
		return oldID, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	var convID int64
	var requestState string
	if err = tx.QueryRowContext(ctx, `SELECT conversation_id,state FROM leader_chat_requests WHERE id=?`, requestID).Scan(&convID, &requestState); err != nil {
		return 0, err
	}
	if convID != m.ConversationID || requestState != "running" {
		return 0, fmt.Errorf("leader request is not running")
	}
	meta := m.MetaJSON
	if meta == "" {
		meta = "null"
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO messages (conversation_id,role,content,status,workspace_path,reply_ms,exclude_from_context,meta_json)
		VALUES (?,'assistant',?,?,?,?,0,`+s.jsonParam()+`)`, m.ConversationID, m.Content, m.Status, m.WorkspacePath, m.ReplyMs, meta)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_chat_stages (request_id,stage,message_id) VALUES (?,?,?)`, requestID, stage, id); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE leader_chat_requests SET state=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND state='running'`, state, requestID); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET updated_at=CURRENT_TIMESTAMP WHERE id=?`, convID); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func (s *Store) LeaderChatRequestState(ctx context.Context, id string) (string, error) {
	var state string
	err := s.db.QueryRowContext(ctx, `SELECT state FROM leader_chat_requests WHERE id=?`, id).Scan(&state)
	return state, err
}
