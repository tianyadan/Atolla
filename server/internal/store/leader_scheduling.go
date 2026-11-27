package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// LeaderPendingDispatch 是全员不可用时的持久待分配任务，不属于报错数字人的队列。
type LeaderPendingDispatch struct {
	ActionID  string
	Task      string
	Role      string
	Project   string
	Path      string
	Direction string
	Reason    string
}

// LeaderAutoInitialization 记录尚未通过运行前置检查的自建数字人；任务仍留在待分配池。
type LeaderAutoInitialization struct {
	AgentID   int64
	BinPath   string
	Engine    string
	WorkDir   string
	Status    string
	LastError string
}

type LeaderAutoCreationAudit struct {
	ActionID   string                `json:"action_id"`
	AgentID    int64                 `json:"agent_id"`
	Role       string                `json:"role"`
	Reason     string                `json:"reason"`
	Status     string                `json:"status"`
	Candidates []LeaderDispatchScore `json:"candidates"`
	CreatedAt  time.Time             `json:"created_at"`
}

type LeaderTaskHealth struct {
	TaskID          int64
	AgentID         int64
	EstimateMinutes int
	StartedAt       time.Time
	NextCheckAt     time.Time
	LastProgressAt  time.Time
	Rounds          int
	State           string
	Reason          string
}

type LeaderNotificationCandidate struct {
	Key      string
	AgentID  int64
	Title    string
	Body     string
	Priority int
	Attempts int
}

// LeaderNotificationAudit 保留候选的最终取舍；pending 代表额度尚未释放或正在等待重试。
type LeaderNotificationAudit struct {
	Key       string    `json:"key"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Priority  int       `json:"priority"`
	Attempts  int       `json:"attempts"`
	State     string    `json:"state"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

// LeaderEstimateEvidence 保存估时依据；样本不足时不得把默认档说成统计结论。
type LeaderEstimateEvidence struct {
	Source  string
	Samples int
	Project string
}

// ListLeaderTaskHealth 返回尚需检查的任务；终态亦由此扫描统一收尾。
func (s *Store) ListLeaderTaskHealth(ctx context.Context) ([]LeaderTaskHealth, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id,agent_id,estimate_minutes,started_at,next_check_at,last_progress_at,rounds,state,reason FROM leader_task_health WHERE state NOT IN ('done','failed','cancelled') ORDER BY task_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LeaderTaskHealth
	for rows.Next() {
		var h LeaderTaskHealth
		var started, next, progress sql.NullTime
		if err := rows.Scan(&h.TaskID, &h.AgentID, &h.EstimateMinutes, &started, &next, &progress, &h.Rounds, &h.State, &h.Reason); err != nil {
			return nil, err
		}
		if started.Valid {
			h.StartedAt = started.Time
		}
		if next.Valid {
			h.NextCheckAt = next.Time
		}
		if progress.Valid {
			h.LastProgressAt = progress.Time
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) GetLeaderTaskHealth(ctx context.Context, taskID int64) (*LeaderTaskHealth, error) {
	var h LeaderTaskHealth
	var started, next, progress sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT task_id,agent_id,estimate_minutes,started_at,next_check_at,last_progress_at,rounds,state,reason FROM leader_task_health WHERE task_id=?`, taskID).Scan(&h.TaskID, &h.AgentID, &h.EstimateMinutes, &started, &next, &progress, &h.Rounds, &h.State, &h.Reason)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if started.Valid {
		h.StartedAt = started.Time
	}
	if next.Valid {
		h.NextCheckAt = next.Time
	}
	if progress.Valid {
		h.LastProgressAt = progress.Time
	}
	return &h, nil
}

// ListLeaderQueuedAgentIDs 用于找回事务已提交、进程却在领取前退出的 Leader 任务。
func (s *Store) ListLeaderQueuedAgentIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT q.agent_id FROM leader_task_health h JOIN agent_task_queue q ON q.id=h.task_id WHERE q.status=? ORDER BY q.agent_id`, TaskQueued)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) LatestLeaderTaskToolProgress(ctx context.Context, taskID int64) (time.Time, error) {
	var at sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT MAX(t.created_at) FROM agent_ask_tool_calls t JOIN agent_ask_logs l ON l.id=t.ask_log_id WHERE l.task_id=? AND t.result='ok'`, taskID).Scan(&at)
	return at.Time, err
}

// UpdateLeaderTaskHealthCAS 防止两个检查器同时推进同一轮。
func (s *Store) UpdateLeaderTaskHealthCAS(ctx context.Context, previous, next LeaderTaskHealth) (bool, error) {
	var started, check, progress any
	if !next.StartedAt.IsZero() {
		started = next.StartedAt.UTC()
	}
	if !next.NextCheckAt.IsZero() {
		check = next.NextCheckAt.UTC()
	}
	if !next.LastProgressAt.IsZero() {
		progress = next.LastProgressAt.UTC()
	}
	res, err := s.db.ExecContext(ctx, `UPDATE leader_task_health SET started_at=?,next_check_at=?,last_progress_at=?,rounds=?,state=?,reason=? WHERE task_id=? AND rounds=? AND state=?`, started, check, progress, next.Rounds, next.State, next.Reason, previous.TaskID, previous.Rounds, previous.State)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) ensureLeaderSchedulingSchema(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS leader_auto_agents (
			agent_id BIGINT NOT NULL PRIMARY KEY,
			action_id VARCHAR(64) NOT NULL UNIQUE,
			created_at DATETIME NOT NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS leader_auto_creation_audits (
			action_id VARCHAR(64) NOT NULL PRIMARY KEY,
			agent_id BIGINT NOT NULL,
			role VARCHAR(64) NOT NULL,
			reason VARCHAR(255) NOT NULL,
			status VARCHAR(32) NOT NULL,
			candidates_json TEXT NOT NULL,
			created_at DATETIME NOT NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS leader_pending_dispatch (
			action_id VARCHAR(64) NOT NULL PRIMARY KEY,
			task TEXT NOT NULL,
			role VARCHAR(64) NOT NULL,
			project VARCHAR(255) NOT NULL,
			path VARCHAR(1024) NOT NULL,
			direction VARCHAR(32) NOT NULL,
			reason VARCHAR(255) NOT NULL,
			status VARCHAR(32) NOT NULL,
			created_at DATETIME NOT NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS leader_task_health (
			task_id BIGINT NOT NULL PRIMARY KEY,
			agent_id BIGINT NOT NULL,
			estimate_minutes INT NOT NULL,
			started_at DATETIME NULL,
			next_check_at DATETIME NULL,
			last_progress_at DATETIME NULL,
			rounds INT NOT NULL DEFAULT 0,
			state VARCHAR(32) NOT NULL DEFAULT 'queued',
			reason VARCHAR(255) NOT NULL DEFAULT ''
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS leader_task_estimate_evidence (
			task_id BIGINT NOT NULL PRIMARY KEY,
			source VARCHAR(48) NOT NULL,
			samples INT NOT NULL,
			project VARCHAR(255) NOT NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS leader_notify_gate (
			id INT NOT NULL PRIMARY KEY,
			next_available_at DATETIME NOT NULL,
			lease_key VARCHAR(64) NOT NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS leader_notify_candidates (
			k VARCHAR(64) NOT NULL PRIMARY KEY,
			agent_id BIGINT NOT NULL,
			title VARCHAR(255) NOT NULL,
			body TEXT NOT NULL,
			priority INT NOT NULL,
			attempts INT NOT NULL DEFAULT 0,
			state VARCHAR(16) NOT NULL DEFAULT 'pending',
			reason VARCHAR(255) NOT NULL DEFAULT '',
			available_at DATETIME NOT NULL,
			created_at DATETIME NOT NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	} {
		if err := s.execDDL(ctx, ddl); err != nil {
			return err
		}
	}
	if err := s.addColumnIfMissing(ctx, "leader_task_health", "reason", `ALTER TABLE leader_task_health ADD COLUMN reason VARCHAR(255) NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.addColumnIfMissing(ctx, "leader_notify_candidates", "reason", `ALTER TABLE leader_notify_candidates ADD COLUMN reason VARCHAR(255) NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	return nil
}

func (s *Store) ListLeaderNotificationAudits(ctx context.Context, limit int) ([]LeaderNotificationAudit, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT k,title,body,priority,attempts,state,reason,created_at FROM leader_notify_candidates ORDER BY created_at DESC,k DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LeaderNotificationAudit{}
	for rows.Next() {
		var item LeaderNotificationAudit
		if err := rows.Scan(&item.Key, &item.Title, &item.Body, &item.Priority, &item.Attempts, &item.State, &item.Reason, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) QueueLeaderNotification(ctx context.Context, c LeaderNotificationCandidate, now time.Time) (bool, error) {
	// 统一在持久化入口限制长度，健康异常等非完成通知也不能超过额度。
	if strings.TrimSpace(c.Title) == "" {
		c.Title = "Atolla"
	}
	if strings.TrimSpace(c.Body) == "" {
		c.Body = "请查看任务状态"
	}
	if title := []rune(c.Title); len(title) > 80 {
		c.Title = string(title[:80])
	}
	remaining := 100 - len([]rune(c.Title))
	if body := []rune(c.Body); len(body) > remaining {
		c.Body = string(body[:remaining])
	}
	q := s.insertOnConflictDoNothing(`leader_notify_candidates (k,agent_id,title,body,priority,available_at,created_at)`, `(?,?,?,?,?,?,?)`, `k`)
	res, err := s.db.ExecContext(ctx, q, c.Key, c.AgentID, c.Title, c.Body, c.Priority, now.UTC().Add(5*time.Second), now.UTC())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RecoverUncertainLeaderNotifications 对发送途中进程退出的候选只记未知，不自动重发，
// 避免 Bark 已接收而本地尚未记录结果时重复推送。其它候选仍可继续竞争下一窗口。
func (s *Store) RecoverUncertainLeaderNotifications(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE leader_notify_candidates SET state='unknown',reason='发送结果未知，避免重复推送' WHERE state='sending' AND available_at<?`, now.UTC().Add(-2*time.Hour))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ClaimLeaderNotificationCandidate 先取最高优先级、最新候选；领取后不自动重放发送结果不明的通知。
func (s *Store) ClaimLeaderNotificationCandidate(ctx context.Context, now time.Time) (*LeaderNotificationCandidate, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// 过期候选不会在冷却结束后作为陈旧消息补发，并在审计中留下原因。
	if _, err = tx.ExecContext(ctx, `UPDATE leader_notify_candidates SET state='expired',reason='超过两小时发送窗口' WHERE state='pending' AND created_at<?`, now.UTC().Add(-2*time.Hour)); err != nil {
		return nil, err
	}
	var c LeaderNotificationCandidate
	err = tx.QueryRowContext(ctx, `SELECT k,agent_id,title,body,priority,attempts FROM leader_notify_candidates WHERE state='pending' AND available_at<=? AND created_at>=? ORDER BY priority DESC, created_at DESC LIMIT 1`, now.UTC(), now.UTC().Add(-2*time.Hour)).Scan(&c.Key, &c.AgentID, &c.Title, &c.Body, &c.Priority, &c.Attempts)
	if err == sql.ErrNoRows {
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE leader_notify_candidates SET state='sending' WHERE k=? AND state='pending'`, c.Key)
	if err != nil {
		return nil, err
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return nil, nil
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) ReturnLeaderNotificationCandidate(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE leader_notify_candidates SET state='pending' WHERE k=? AND state='sending'`, key)
	return err
}

func (s *Store) FinishLeaderNotificationCandidate(ctx context.Context, key string, sent bool, now time.Time) error {
	if sent {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// 同窗口其余旧候选不排队逐条补发；站内状态始终保留。
		_, err = tx.ExecContext(ctx, `UPDATE leader_notify_candidates SET state='superseded',reason='同窗口已有更重要通知' WHERE state='pending' AND created_at<=?`, now.UTC())
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE leader_notify_candidates SET state='sent',reason='发送成功' WHERE k=? AND state='sending'`, key)
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE leader_notify_candidates SET state=CASE WHEN attempts>=1 THEN 'failed' ELSE 'pending' END,reason=CASE WHEN attempts>=1 THEN '推送失败，重试已用尽' ELSE '推送失败，等待重试' END,attempts=attempts+1,available_at=? WHERE k=? AND state='sending'`, now.UTC().Add(time.Minute), key)
	return err
}

func (s *Store) SuppressLeaderNotificationCandidate(ctx context.Context, key, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE leader_notify_candidates SET state='suppressed',reason=? WHERE k=? AND state='sending'`, reason, key)
	return err
}

func (s *Store) CountExistingLeaderAutoAgents(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_auto_agents l JOIN managed_agents a ON a.id=l.agent_id`).Scan(&n)
	return n, err
}

func (s *Store) ListLeaderAutoInitializations(ctx context.Context) ([]LeaderAutoInitialization, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.id,m.bin_path,m.engine,m.workspace_path,m.status,COALESCE(m.last_error,'') FROM leader_auto_agents l JOIN managed_agents m ON m.id=l.agent_id WHERE m.status='initializing' OR (m.status='error' AND m.last_error LIKE 'Leader 初始化：%') ORDER BY m.id LIMIT 20`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LeaderAutoInitialization
	for rows.Next() {
		var a LeaderAutoInitialization
		if err := rows.Scan(&a.AgentID, &a.BinPath, &a.Engine, &a.WorkDir, &a.Status, &a.LastError); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ListLeaderAutoCreationAudits(ctx context.Context, limit int) ([]LeaderAutoCreationAudit, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT action_id,agent_id,role,reason,status,candidates_json,created_at FROM leader_auto_creation_audits ORDER BY created_at DESC,action_id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LeaderAutoCreationAudit{}
	for rows.Next() {
		var a LeaderAutoCreationAudit
		var raw string
		if err := rows.Scan(&a.ActionID, &a.AgentID, &a.Role, &a.Reason, &a.Status, &raw, &a.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &a.Candidates); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// FinishLeaderAutoInitialization 使用状态条件避免异步检查覆盖人为禁用/删除。
func (s *Store) FinishLeaderAutoInitialization(ctx context.Context, id int64, checkErr string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	status := "idle"
	if checkErr != "" {
		status = "error"
		checkErr = "Leader 初始化：" + checkErr
	}
	res, err := tx.ExecContext(ctx, `UPDATE managed_agents SET status=?,last_error=? WHERE id=? AND (status='initializing' OR (?='' AND status='error' AND last_error LIKE 'Leader 初始化：%')) AND EXISTS (SELECT 1 FROM leader_auto_agents WHERE agent_id=?)`, status, checkErr, id, checkErr, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 1 && checkErr != "" {
		var actionID string
		var convID int64
		if err = tx.QueryRowContext(ctx, `SELECT l.action_id,a.conversation_id FROM leader_auto_agents l JOIN leader_actions a ON a.id=l.action_id WHERE l.agent_id=?`, id).Scan(&actionID, &convID); err != nil {
			return false, err
		}
		text := "自建数字人初始化失败（" + checkErr + "），原任务仍在待分配池，恢复可用后自动重新匹配。"
		result, _ := json.Marshal(map[string]any{"text": text, "agent_id": id})
		if _, err = tx.ExecContext(ctx, `UPDATE leader_pending_dispatch SET reason=? WHERE action_id=? AND status='pending'`, "初始化失败："+checkErr, actionID); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE leader_actions SET result=?,summary=? WHERE id=? AND task_id IS NULL`, string(result), "初始化失败，等待重新匹配", actionID); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO messages (conversation_id,role,content,status,exclude_from_context) VALUES (?,'assistant',?,'ok',0)`, convID, text); err != nil {
			return false, err
		}
	}
	if n == 1 {
		auditStatus := "ready"
		if checkErr != "" {
			auditStatus = "failed"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE leader_auto_creation_audits SET status=? WHERE agent_id=?`, auditStatus, id); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return n == 1, nil
}

// EstimateLeaderTaskMinutes 只取已完成队列任务的实际执行时长，避免把排队时间算进估算。
func (s *Store) EstimateLeaderTaskMinutes(ctx context.Context, role string, project ...string) (int, int, error) {
	projectName := ""
	if len(project) > 0 {
		projectName = project[0]
	}
	rows, err := s.db.QueryContext(ctx, `SELECT q.started_at,q.finished_at FROM agent_task_queue q
		JOIN managed_agents a ON a.id=q.agent_id
		WHERE q.status=? AND q.started_at IS NOT NULL AND q.finished_at IS NOT NULL
		AND q.finished_at>=? AND (?='' OR a.job_role=?) AND (?='' OR INSTR(q.question,?)>0)
		ORDER BY q.finished_at DESC LIMIT 100`, TaskDone, time.Now().UTC().Add(-30*24*time.Hour), role, role, projectName, projectName)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	var durations []int
	for rows.Next() {
		var start, finish time.Time
		if err := rows.Scan(&start, &finish); err != nil {
			return 0, 0, err
		}
		if duration := finish.Sub(start); duration > 0 {
			minutes := int((duration + time.Minute - 1) / time.Minute)
			if minutes > 0 && minutes <= 24*60 {
				durations = append(durations, minutes)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	if len(durations) < 5 {
		return 0, len(durations), nil
	}
	// 样本上限不大，局部排序即可；P75 比平均数更能覆盖较慢的一般任务。
	for i := 1; i < len(durations); i++ {
		for j := i; j > 0 && durations[j] < durations[j-1]; j-- {
			durations[j], durations[j-1] = durations[j-1], durations[j]
		}
	}
	return durations[(3*len(durations)-1)/4], len(durations), nil
}

func insertLeaderEstimateEvidence(ctx context.Context, tx *sql.Tx, taskID int64, e LeaderEstimateEvidence) error {
	if e.Source == "" {
		e.Source = "default"
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO leader_task_estimate_evidence (task_id,source,samples,project) VALUES (?,?,?,?)`, taskID, e.Source, e.Samples, e.Project)
	return err
}

func (s *Store) GetLeaderEstimateEvidence(ctx context.Context, taskID int64) (LeaderEstimateEvidence, error) {
	var e LeaderEstimateEvidence
	err := s.db.QueryRowContext(ctx, `SELECT source,samples,project FROM leader_task_estimate_evidence WHERE task_id=?`, taskID).Scan(&e.Source, &e.Samples, &e.Project)
	return e, err
}

func (s *Store) SetLeaderTaskEstimate(ctx context.Context, taskID, agentID int64, minutes int) error {
	if minutes < 1 {
		return fmt.Errorf("invalid estimate")
	}
	q := s.insertOnConflictUpdate(`leader_task_health (task_id,agent_id,estimate_minutes,state)`, `(?,?,?,'queued')`, `task_id`, `estimate_minutes=estimate_minutes`, `estimate_minutes=leader_task_health.estimate_minutes`)
	_, err := s.db.ExecContext(ctx, q, taskID, agentID, minutes)
	return err
}

// CreateLeaderPendingDispatch 将待分配回执与任务原文原子提交；重复消息沿用原动作。
func (s *Store) CreateLeaderPendingDispatch(ctx context.Context, a LeaderActionRequest, pending LeaderPendingDispatch) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var leader string
	if err = tx.QueryRowContext(ctx, `SELECT v FROM app_settings WHERE k=?`, leaderAgentKey).Scan(&leader); err != nil {
		return err
	}
	if leader != fmt.Sprint(a.LeaderID) {
		return ErrLeaderChanged
	}
	now := time.Now().UTC()
	result, _ := json.Marshal(map[string]any{"text": "当前没有可安全承接的数字人，任务已进入 Leader 待分配队列；恢复可用后自动匹配。"})
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_actions (id,message_id,conversation_id,leader_id,actor,action,payload,summary,status,result,expires_at,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.MessageID, a.ConversationID, a.LeaderID, a.Actor, a.Action, a.Payload, a.Summary, "succeeded", string(result), a.ExpiresAt, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_pending_dispatch (action_id,task,role,project,path,direction,reason,status,created_at)
		VALUES (?,?,?,?,?,?,?,'pending',?)`, a.ID, pending.Task, pending.Role, pending.Project, pending.Path, pending.Direction, pending.Reason, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListLeaderPendingDispatch(ctx context.Context) ([]LeaderPendingDispatch, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT action_id,task,role,project,path,direction,reason FROM leader_pending_dispatch WHERE status='pending' ORDER BY created_at,action_id LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LeaderPendingDispatch
	for rows.Next() {
		var p LeaderPendingDispatch
		if err := rows.Scan(&p.ActionID, &p.Task, &p.Role, &p.Project, &p.Path, &p.Direction, &p.Reason); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AssignLeaderPendingDispatch 只有同一个持久任务能从 pending 进入队列一次。
func (s *Store) AssignLeaderPendingDispatch(ctx context.Context, p LeaderPendingDispatch, agentID, convID int64, agentName string, estimate int, scores []LeaderDispatchScore, evidence ...LeaderEstimateEvidence) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE leader_pending_dispatch SET status='assigning' WHERE action_id=? AND status='pending'`, p.ActionID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return 0, fmt.Errorf("待分配任务已被领取")
	}
	var leaderID, leaderConversationID int64
	if err = tx.QueryRowContext(ctx, `SELECT leader_id,conversation_id FROM leader_actions WHERE id=?`, p.ActionID).Scan(&leaderID, &leaderConversationID); err != nil {
		return 0, err
	}
	var current string
	if err = tx.QueryRowContext(ctx, `SELECT v FROM app_settings WHERE k=?`, leaderAgentKey).Scan(&current); err != nil {
		return 0, err
	}
	if current != fmt.Sprint(leaderID) {
		return 0, ErrLeaderChanged
	}
	// 评分之后状态可能已变；在提交队列前复核身份、会话及岗位。
	var liveConversation int64
	var liveStatus string
	if err = tx.QueryRowContext(ctx, `SELECT conversation_id,status FROM managed_agents WHERE id=? AND id<>?`, agentID, leaderID).Scan(&liveConversation, &liveStatus); err != nil {
		return 0, err
	}
	if liveConversation != convID || liveStatus == "initializing" || liveStatus == "error" || liveStatus == "disabled" {
		return 0, fmt.Errorf("目标数字人状态已变化")
	}
	var count int
	var max sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*),MAX(position) FROM agent_task_queue WHERE agent_id=? AND status IN (?,?,?,?)`, agentID, TaskQueued, TaskPaused, TaskRunning, TaskExecuting).Scan(&count, &max); err != nil {
		return 0, err
	}
	if count >= TaskQueueMaxActive {
		return 0, fmt.Errorf("目标数字人队列已满")
	}
	pos := int64(1)
	if max.Valid {
		pos = max.Int64 + 1
	}
	now := time.Now().UTC()
	res, err = tx.ExecContext(ctx, `INSERT INTO agent_task_queue (agent_id,conversation_id,status,question,position,created_at) VALUES (?,?,?,?,?,?)`, agentID, convID, TaskQueued, p.Task, pos, now)
	if err != nil {
		return 0, err
	}
	taskID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if estimate > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO leader_task_health (task_id,agent_id,estimate_minutes,state) VALUES (?,?,?,'queued')`, taskID, agentID, estimate); err != nil {
			return 0, err
		}
		meta := LeaderEstimateEvidence{Project: p.Project}
		if len(evidence) > 0 {
			meta = evidence[0]
		}
		if err = insertLeaderEstimateEvidence(ctx, tx, taskID, meta); err != nil {
			return 0, err
		}
	}
	data, _ := json.Marshal(scores)
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_dispatch_audits (action_id,task_id,selected_agent_id,question,candidates_json,created_at) VALUES (?,?,?,?,?,?)`, p.ActionID, taskID, agentID, p.Task, string(data), now); err != nil {
		return 0, err
	}
	label := "粗估"
	if len(evidence) > 0 && (evidence[0].Source == "role_p75" || evidence[0].Source == "role_project_p75") {
		label = "按历史耗时估算"
	}
	text := fmt.Sprintf("待分配任务已交给%s，任务 #%d 已入队，前面还有 %d 项；%s执行约 %d 分钟（不含排队）。", agentName, taskID, count, label, estimate)
	result, _ := json.Marshal(map[string]any{"text": text, "task_id": taskID, "agent_id": agentID, "conversation_id": convID})
	if _, err = tx.ExecContext(ctx, `UPDATE leader_actions SET result=?,task_id=?,summary=? WHERE id=?`, string(result), taskID, "自动重新匹配并派发", p.ActionID); err != nil {
		return 0, err
	}
	// 入队阶段与任务在同一事务提交；否则执行器可能先完成，而终态回执因缺少 queued 阶段被跳过。
	var requestID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM leader_chat_requests WHERE message_id=(SELECT message_id FROM leader_actions WHERE id=?) AND conversation_id=?`, p.ActionID, leaderConversationID).Scan(&requestID)
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	if requestID != "" {
		meta, _ := json.Marshal(map[string]string{"leader_stage": "queued", "leader_request_id": requestID})
		res, err = tx.ExecContext(ctx, `INSERT INTO messages (conversation_id,role,content,status,workspace_path,reply_ms,exclude_from_context,meta_json)
			VALUES (?,'assistant',?,'ok','',0,1,`+s.jsonParam()+`)`, leaderConversationID, text, string(meta))
		if err != nil {
			return 0, err
		}
		stageMessageID, idErr := res.LastInsertId()
		if idErr != nil {
			return 0, idErr
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO leader_chat_stages (request_id,stage,message_id) VALUES (?,'queued',?)`, requestID, stageMessageID); err != nil {
			return 0, err
		}
	} else {
		// 旧版无聊天请求的动作仍保留可见的普通回执。
		if _, err = tx.ExecContext(ctx, `INSERT INTO messages (conversation_id,role,content,status,exclude_from_context) VALUES (?,'assistant',?,'ok',0)`, leaderConversationID, text); err != nil {
			return 0, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE leader_pending_dispatch SET status='assigned' WHERE action_id=?`, p.ActionID); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return taskID, nil
}

// 兼容旧版本已派发但缺失入队阶段的记录；每轮只取少量，避免拖慢调度器。
func (s *Store) ListLeaderAssignedRequestsMissingQueued(ctx context.Context) ([]LeaderChatRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id,r.message_id,r.conversation_id,r.leader_id,r.actor
		FROM leader_chat_requests r JOIN leader_actions a ON a.message_id=r.message_id
		JOIN agent_task_queue q ON q.id=a.task_id
		LEFT JOIN leader_chat_stages stage ON stage.request_id=r.id AND stage.stage='queued'
		WHERE a.action='dispatch_task' AND a.status='succeeded' AND stage.message_id IS NULL
		ORDER BY r.created_at,r.id LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LeaderChatRequest
	for rows.Next() {
		var r LeaderChatRequest
		if err := rows.Scan(&r.ID, &r.MessageID, &r.ConversationID, &r.LeaderID, &r.Actor); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateLeaderAutoAgentPending 原子占用额度并保留任务；初始化通过前绝不入执行队列。
func (s *Store) CreateLeaderAutoAgentPending(ctx context.Context, a LeaderActionRequest, name, role, engine, workDir string, pending LeaderPendingDispatch, candidates ...LeaderDispatchScore) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// 同一配置行串行化 MySQL 写事务；SQLite 写锁保证同样的额度约束。
	if _, err = tx.ExecContext(ctx, `UPDATE app_settings SET v=v WHERE k=? AND v=?`, leaderAgentKey, fmt.Sprint(a.LeaderID)); err != nil {
		return 0, err
	}
	var leader string
	if err = tx.QueryRowContext(ctx, `SELECT v FROM app_settings WHERE k=?`, leaderAgentKey).Scan(&leader); err != nil {
		return 0, err
	}
	if leader != fmt.Sprint(a.LeaderID) {
		return 0, ErrLeaderChanged
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_auto_agents l JOIN managed_agents m ON m.id=l.agent_id`).Scan(&count); err != nil {
		return 0, err
	}
	if count >= 3 {
		return 0, fmt.Errorf("Leader 自建数字人已达到 3 位")
	}
	now := time.Now().UTC()
	res, err := tx.ExecContext(ctx, `INSERT INTO managed_agents (name,jelly_color,job_role,preferred_work_dir,engine,context_window_tokens,bin_path,rules_prompt,status,allow_write,allow_network,allow_rm,allow_browser,workspace_path,schedule_enabled)
		VALUES (?,?,?,?,?,?,?,'','initializing',1,1,0,0,?,0)`, name, JellyColors[0], role, workDir, engine, DefaultContextWindow(engine), DefaultBin(engine), workDir)
	if err != nil {
		return 0, err
	}
	agentID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	color, err := ResolveJellyColor(agentID, "")
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE managed_agents SET jelly_color=? WHERE id=?`, color, agentID); err != nil {
		return 0, err
	}
	res, err = tx.ExecContext(ctx, `INSERT INTO conversations (user_ip,mode,agent_id,title) VALUES ('admin','chat',?,?)`, agentID, name)
	if err != nil {
		return 0, err
	}
	convID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE managed_agents SET conversation_id=? WHERE id=?`, convID, agentID); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_auto_agents (agent_id,action_id,created_at) VALUES (?,?,?)`, agentID, a.ID, now); err != nil {
		return 0, err
	}
	data, _ := json.Marshal(candidates)
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_auto_creation_audits (action_id,agent_id,role,reason,status,candidates_json,created_at) VALUES (?,?,?,?,'initializing',?,?)`, a.ID, agentID, role, pending.Reason, string(data), now); err != nil {
		return 0, err
	}
	text := fmt.Sprintf("已创建 %s，正在检查运行条件；任务保留在待分配池，尚未开始执行。", name)
	result, _ := json.Marshal(map[string]any{"text": text, "agent_id": agentID, "conversation_id": convID})
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_actions (id,message_id,conversation_id,leader_id,actor,action,payload,summary,status,result,expires_at,created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.MessageID, a.ConversationID, a.LeaderID, a.Actor, a.Action, a.Payload, a.Summary, "succeeded", string(result), a.ExpiresAt, now); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_pending_dispatch (action_id,task,role,project,path,direction,reason,status,created_at) VALUES (?,?,?,?,?,?,?,'pending',?)`, a.ID, pending.Task, pending.Role, pending.Project, pending.Path, pending.Direction, pending.Reason, now); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return agentID, nil
}

func (s *Store) ClaimLeaderNotification(ctx context.Context, key string, now time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	q := s.insertOnConflictUpdate(`leader_notify_gate (id,next_available_at,lease_key)`, `(1,?, '')`, `id`, `next_available_at=next_available_at`, `next_available_at=leader_notify_gate.next_available_at`)
	if _, err = tx.ExecContext(ctx, q, time.Time{}); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE leader_notify_gate SET next_available_at=?,lease_key=? WHERE id=1 AND next_available_at<=?`, now.Add(time.Hour).UTC(), key, now.UTC())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return n == 1, nil
}

func (s *Store) ReleaseLeaderNotification(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE leader_notify_gate SET next_available_at=?,lease_key='' WHERE id=1 AND lease_key=?`, time.Time{}, key)
	return err
}
