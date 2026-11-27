package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// LeaderProgressSnapshot 是一次中断的持久工作项；一个任务可被反复中断。
type LeaderProgressSnapshot struct {
	TaskID          int64     `json:"task_id"`
	Generation      int       `json:"generation"`
	Status          string    `json:"status"`
	Summary         string    `json:"summary,omitempty"`
	Error           string    `json:"error,omitempty"`
	Cutoff          time.Time `json:"-"`
	CutoffMessageID int64     `json:"-"`
}

func (s *Store) ensureTaskProgressSchema(ctx context.Context) error {
	if err := s.execDDL(ctx, `CREATE TABLE IF NOT EXISTS task_progress_snapshots (
		task_id BIGINT NOT NULL,
		generation INT NOT NULL,
		status VARCHAR(32) NOT NULL,
		summary TEXT NULL,
		error TEXT NULL,
		cutoff_at DATETIME NOT NULL,
		cutoff_message_id BIGINT NOT NULL DEFAULT 0,
		created_at DATETIME NOT NULL,
		PRIMARY KEY (task_id, generation),
		KEY idx_task_progress_status (status)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		return err
	}
	return s.addColumnIfMissing(ctx, "task_progress_snapshots", "cutoff_message_id", `ALTER TABLE task_progress_snapshots ADD COLUMN cutoff_message_id BIGINT NOT NULL DEFAULT 0`)
}

func (s *Store) GetLeaderProgress(ctx context.Context, taskID int64) (*LeaderProgressSnapshot, error) {
	var p LeaderProgressSnapshot
	var summary, failure sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT task_id,generation,status,summary,error,cutoff_at,cutoff_message_id FROM task_progress_snapshots WHERE task_id=? ORDER BY generation DESC LIMIT 1`, taskID).Scan(&p.TaskID, &p.Generation, &p.Status, &summary, &failure, &p.Cutoff, &p.CutoffMessageID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.Summary, p.Error = summary.String, failure.String
	return &p, nil
}

// BeginLeaderPreempt 在取消之前登记停稳屏障；收尾回调据此不把旧任务误记为 failed。
func (s *Store) BeginLeaderPreempt(ctx context.Context, agentID, taskID int64) error {
	var status string
	if err := s.db.QueryRowContext(ctx, `SELECT status FROM agent_task_queue WHERE id=? AND agent_id=?`, taskID, agentID).Scan(&status); err != nil {
		return err
	}
	if status != TaskRunning && status != TaskExecuting {
		return fmt.Errorf("运行任务已变化")
	}
	p, err := s.GetLeaderProgress(ctx, taskID)
	if err != nil {
		return err
	}
	if p != nil && (p.Status == "stopping" || p.Status == "pending") {
		return fmt.Errorf("任务正在暂停或整理进度")
	}
	gen := 1
	if p != nil {
		gen = p.Generation + 1
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO task_progress_snapshots (task_id,generation,status,cutoff_at,created_at) VALUES (?,?,?,?,?)`, taskID, gen, "stopping", time.Now().UTC(), time.Now().UTC())
	return err
}

// CommitLeaderPreempt 条件事务：旧任务暂停、目标提优和进度待处理一起生效。
func (s *Store) CommitLeaderPreempt(ctx context.Context, agentID, runningID, targetID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current, target string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM agent_task_queue WHERE id=? AND agent_id=?`, runningID, agentID).Scan(&current); err != nil {
		return err
	}
	if current != TaskRunning && current != TaskExecuting {
		return fmt.Errorf("运行任务已变化")
	}
	if err = tx.QueryRowContext(ctx, `SELECT status FROM agent_task_queue WHERE id=? AND agent_id=?`, targetID, agentID).Scan(&target); err != nil {
		return err
	}
	if target != TaskQueued && target != TaskPaused {
		return fmt.Errorf("目标任务已变化")
	}
	var gen int
	var progressStatus string
	if err = tx.QueryRowContext(ctx, `SELECT generation,status FROM task_progress_snapshots WHERE task_id=? ORDER BY generation DESC LIMIT 1`, runningID).Scan(&gen, &progressStatus); err != nil {
		return err
	}
	if progressStatus != "stopping" {
		return fmt.Errorf("停稳记录已变化")
	}
	var paused int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=? AND status=?`, agentID, TaskPaused).Scan(&paused); err != nil {
		return err
	}
	if paused >= TaskQueueMaxPaused {
		return fmt.Errorf("待续任务已达上限")
	}
	var highest sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT MAX(pause_rank) FROM agent_task_queue WHERE agent_id=? AND status IN (?,?)`, agentID, TaskQueued, TaskPaused).Scan(&highest); err != nil {
		return err
	}
	rank := int64(1)
	if highest.Valid {
		rank = highest.Int64 + 1
	}
	result, err := tx.ExecContext(ctx, `UPDATE agent_task_queue SET status=?,pause_rank=? WHERE id=? AND agent_id=? AND status IN (?,?)`, TaskPaused, rank, runningID, agentID, TaskRunning, TaskExecuting)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return fmt.Errorf("运行任务已变化")
	}
	result, err = tx.ExecContext(ctx, `UPDATE agent_task_queue SET pause_rank=? WHERE id=? AND agent_id=? AND status IN (?,?)`, rank+1, targetID, agentID, TaskQueued, TaskPaused)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return fmt.Errorf("目标任务已变化")
	}
	// 停稳时取消息 ID 上界；SQLite 的秒级 created_at 无法区分同秒的前后任务。
	var cutoffID sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT MAX(m.id) FROM messages m JOIN agent_task_queue q ON q.conversation_id=m.conversation_id WHERE q.id=?`, runningID).Scan(&cutoffID); err != nil {
		return err
	}
	result, err = tx.ExecContext(ctx, `UPDATE task_progress_snapshots SET status='pending',cutoff_at=?,cutoff_message_id=? WHERE task_id=? AND generation=? AND status='stopping'`, time.Now().UTC(), cutoffID.Int64, runningID, gen)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return fmt.Errorf("进度状态已变化")
	}
	return tx.Commit()
}

// CommitLeaderPauseOnly 将停稳的当前任务原子地转为待续，不需要接替任务。
func (s *Store) CommitLeaderPauseOnly(ctx context.Context, agentID, runningID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var gen int
	var progressStatus string
	if err = tx.QueryRowContext(ctx, `SELECT generation,status FROM task_progress_snapshots WHERE task_id=? ORDER BY generation DESC LIMIT 1`, runningID).Scan(&gen, &progressStatus); err != nil {
		return err
	}
	if progressStatus != "stopping" {
		return fmt.Errorf("停稳记录已变化")
	}
	var paused int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=? AND status=?`, agentID, TaskPaused).Scan(&paused); err != nil {
		return err
	}
	if paused >= TaskQueueMaxPaused {
		return fmt.Errorf("待续任务已达上限")
	}
	var highest sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT MAX(pause_rank) FROM agent_task_queue WHERE agent_id=? AND status IN (?,?)`, agentID, TaskQueued, TaskPaused).Scan(&highest); err != nil {
		return err
	}
	rank := int64(1)
	if highest.Valid {
		rank = highest.Int64 + 1
	}
	res, err := tx.ExecContext(ctx, `UPDATE agent_task_queue SET status=?,pause_rank=? WHERE id=? AND agent_id=? AND status IN (?,?)`, TaskPaused, rank, runningID, agentID, TaskRunning, TaskExecuting)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("运行任务已变化")
	}
	var cutoffID sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT MAX(m.id) FROM messages m JOIN agent_task_queue q ON q.conversation_id=m.conversation_id WHERE q.id=?`, runningID).Scan(&cutoffID); err != nil {
		return err
	}
	res, err = tx.ExecContext(ctx, `UPDATE task_progress_snapshots SET status='pending',cutoff_at=?,cutoff_message_id=? WHERE task_id=? AND generation=? AND status='stopping'`, time.Now().UTC(), cutoffID.Int64, runningID, gen)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("进度状态已变化")
	}
	return tx.Commit()
}

// ReturnLeaderUnstartedOnly 只归还尚未进入引擎的领取项，不制造进度摘要。
func (s *Store) ReturnLeaderUnstartedOnly(ctx context.Context, agentID, taskID int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agent_task_queue SET status=?,started_at=NULL WHERE id=? AND agent_id=? AND status=?`, TaskQueued, taskID, agentID, TaskRunning)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("运行任务已变化")
	}
	return nil
}

// CommitLeaderUnstarted 仅领取未进入引擎的 running 项，归还为 queued 后让目标先行。
func (s *Store) CommitLeaderUnstarted(ctx context.Context, agentID, runningID, targetID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var highest sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT MAX(pause_rank) FROM agent_task_queue WHERE agent_id=? AND status IN (?,?)`, agentID, TaskQueued, TaskPaused).Scan(&highest); err != nil {
		return err
	}
	rank := int64(1)
	if highest.Valid {
		rank = highest.Int64 + 1
	}
	result, err := tx.ExecContext(ctx, `UPDATE agent_task_queue SET status=?,pause_rank=?,started_at=NULL WHERE id=? AND agent_id=? AND status=?`, TaskQueued, rank, runningID, agentID, TaskRunning)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return fmt.Errorf("运行任务已变化")
	}
	result, err = tx.ExecContext(ctx, `UPDATE agent_task_queue SET pause_rank=? WHERE id=? AND agent_id=? AND status IN (?,?)`, rank+1, targetID, agentID, TaskQueued, TaskPaused)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return fmt.Errorf("目标任务已变化")
	}
	return tx.Commit()
}

func (s *Store) CompleteLeaderProgress(ctx context.Context, taskID int64, summary string) error {
	p, err := s.GetLeaderProgress(ctx, taskID)
	if err != nil {
		return err
	}
	if p == nil || p.Status != "pending" {
		return fmt.Errorf("进度工作项不在待处理状态")
	}
	_, err = s.db.ExecContext(ctx, `UPDATE task_progress_snapshots SET status='ready',summary=? WHERE task_id=? AND generation=? AND status='pending'`, summary, taskID, p.Generation)
	return err
}

func (s *Store) FailLeaderProgress(ctx context.Context, taskID int64, reason string) error {
	p, err := s.GetLeaderProgress(ctx, taskID)
	if err != nil {
		return err
	}
	if p == nil {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `UPDATE task_progress_snapshots SET status='failed',error=? WHERE task_id=? AND generation=? AND status='pending'`, reason, taskID, p.Generation)
	return err
}

// ConfirmLeaderResumeFromHistory 仅把该数字人已暂停且摘要失败的最新一代标为人工准许；
// 不伪造“进度已采集”或覆盖失败原因，领取时仍必须核对原对话与实际副作用。
func (s *Store) ConfirmLeaderResumeFromHistory(ctx context.Context, agentID, taskID int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE task_progress_snapshots SET status='manual_ready'
		WHERE task_id=? AND status='failed' AND generation=(SELECT MAX(generation) FROM task_progress_snapshots WHERE task_id=?)
		AND EXISTS (SELECT 1 FROM agent_task_queue WHERE id=? AND agent_id=? AND status=?)`,
		taskID, taskID, taskID, agentID, TaskPaused)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n != 1 {
		return false, fmt.Errorf("待续任务或进度状态已变化，请刷新后重试")
	}
	return true, tx.Commit()
}

func (s *Store) ListPendingLeaderProgress(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id FROM task_progress_snapshots WHERE status='pending' ORDER BY created_at`)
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

// FailInterruptedLeaderStops 只用于进程启动恢复：旧进程已退出，不可再声称仍在停稳中。
// 任务本身由队列启动修复转为 paused 并保持 hold，进度失败需人工核验。
func (s *Store) FailInterruptedLeaderStops(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE task_progress_snapshots SET status='failed',error='服务重启前未完成停稳确认，请人工核对' WHERE status='stopping'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ReadLeaderProgressEvidence 只返回可信消息 ID，不把可能含密钥/提示注入的正文写进续做上下文。
func (s *Store) ReadLeaderProgressEvidence(ctx context.Context, taskID int64) ([]string, error) {
	p, err := s.GetLeaderProgress(ctx, taskID)
	if err != nil || p == nil {
		return nil, err
	}
	startFilter := "m.created_at>=q.started_at"
	if s.driver == DriverSQLite {
		startFilter = "datetime(m.created_at)>=datetime(q.started_at)"
	}
	query := `SELECT m.id FROM messages m JOIN agent_task_queue q ON q.conversation_id=m.conversation_id WHERE q.id=? AND m.role='assistant' AND m.status='ok' AND m.content IS NOT NULL AND m.content<>'' AND ` + startFilter + ` AND m.id<=? ORDER BY m.id DESC LIMIT 8`
	rows, err := s.db.QueryContext(ctx, query, taskID, p.CutoffMessageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var texts []string
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		texts = append(texts, fmt.Sprintf("#%d", id))
	}
	return texts, rows.Err()
}
