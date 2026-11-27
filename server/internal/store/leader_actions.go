package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// LeaderActionRequest 是服务端生成的动作/确认卡。模型文本不是执行凭证。
type LeaderActionRequest struct {
	ID             string     `json:"id"`
	MessageID      int64      `json:"message_id"`
	ConversationID int64      `json:"conversation_id"`
	LeaderID       int64      `json:"leader_id"`
	Actor          string     `json:"actor"`
	ConfirmedBy    string     `json:"confirmed_by,omitempty"`
	ConfirmedAt    *time.Time `json:"confirmed_at,omitempty"`
	Action         string     `json:"action"`
	Payload        string     `json:"-"`
	Summary        string     `json:"summary"`
	Status         string     `json:"status"`
	Result         string     `json:"result,omitempty"`
	Error          string     `json:"error,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
}

// LeaderDispatchScore 是派发当时的快照，不受后续岗位/队列变化影响。
type LeaderDispatchScore struct {
	AgentID   int64    `json:"agent_id"`
	AgentName string   `json:"agent_name"`
	Score     int      `json:"score"`
	Reasons   []string `json:"reasons"`
	Active    int      `json:"active"`
	Busy      bool     `json:"busy"`
	Excluded  string   `json:"excluded,omitempty"`
}

type LeaderDispatchAudit struct {
	ActionID        string                `json:"action_id"`
	TaskID          int64                 `json:"task_id"`
	SelectedAgentID int64                 `json:"selected_agent_id"`
	Question        string                `json:"question"`
	Candidates      []LeaderDispatchScore `json:"candidates"`
	CreatedAt       time.Time             `json:"created_at"`
	EstimateMinutes int                   `json:"estimate_minutes"`
	EstimateSource  string                `json:"estimate_source"`
	EstimateSamples int                   `json:"estimate_samples"`
	EstimateProject string                `json:"estimate_project"`
	ActualMinutes   int                   `json:"actual_minutes,omitempty"`
	HealthState     string                `json:"health_state"`
	HealthRounds    int                   `json:"health_rounds"`
	HealthReason    string                `json:"health_reason"`
	LastProgressAt  *time.Time            `json:"last_progress_at,omitempty"`
	NextCheckAt     *time.Time            `json:"next_check_at,omitempty"`
}

// LeaderTaskResult 是 Leader 按 task_id 读取的 Worker 交付事实。
// 完整正文仍以 Worker 会话消息为事实源，这里只返回受限长度的查询结果。
type LeaderTaskResult struct {
	TaskID           int64
	AgentID          int64
	ConversationID   int64
	Status           string
	StartedAt        *time.Time
	FinishedAt       *time.Time
	Error            string
	Result           string
	ResultMessageID  int64
	ResultTruncated  bool
	ResultTotalRunes int
}

func (s *Store) EnsureLeaderActionSchema(ctx context.Context) error {
	if err := s.EnsureLeaderChatRequestSchema(ctx); err != nil {
		return err
	}
	if err := s.execDDL(ctx, `CREATE TABLE IF NOT EXISTS leader_actions (
		id VARCHAR(64) NOT NULL PRIMARY KEY,
		message_id BIGINT NOT NULL,
		conversation_id BIGINT NOT NULL,
		leader_id BIGINT NOT NULL,
		actor VARCHAR(255) NOT NULL,
		action VARCHAR(48) NOT NULL,
		payload TEXT NOT NULL,
		summary TEXT NOT NULL,
		status VARCHAR(32) NOT NULL,
		result TEXT NULL,
		error TEXT NULL,
		expires_at DATETIME NOT NULL,
		created_at DATETIME NOT NULL,
		confirmed_by VARCHAR(255) NULL,
		confirmed_at DATETIME NULL,
		task_id BIGINT NULL,
		reported_at DATETIME NULL,
		UNIQUE KEY idx_leader_action_message (message_id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		return err
	}
	if err := s.addColumnIfMissing(ctx, "leader_actions", "confirmed_by", `ALTER TABLE leader_actions ADD COLUMN confirmed_by VARCHAR(255) NULL`); err != nil {
		return err
	}
	if err := s.addColumnIfMissing(ctx, "leader_actions", "confirmed_at", `ALTER TABLE leader_actions ADD COLUMN confirmed_at DATETIME NULL`); err != nil {
		return err
	}
	if err := s.addColumnIfMissing(ctx, "leader_actions", "task_id", `ALTER TABLE leader_actions ADD COLUMN task_id BIGINT NULL`); err != nil {
		return err
	}
	if err := s.addColumnIfMissing(ctx, "leader_actions", "reported_at", `ALTER TABLE leader_actions ADD COLUMN reported_at DATETIME NULL`); err != nil {
		return err
	}
	if err := s.execDDL(ctx, `CREATE TABLE IF NOT EXISTS leader_file_change_events (
		ask_log_id BIGINT NOT NULL,
		path VARCHAR(512) NOT NULL,
		created_at DATETIME NOT NULL,
		PRIMARY KEY (ask_log_id,path)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		return err
	}
	if err := s.execDDL(ctx, `CREATE TABLE IF NOT EXISTS leader_dispatch_audits (
		action_id VARCHAR(64) NOT NULL PRIMARY KEY,
		task_id BIGINT NOT NULL,
		selected_agent_id BIGINT NOT NULL,
		question TEXT NOT NULL,
		candidates_json TEXT NOT NULL,
		created_at DATETIME NOT NULL
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		return err
	}
	return s.ensureLeaderSchedulingSchema(ctx)
}

func (s *Store) ListLeaderDispatchAudits(ctx context.Context, limit int) ([]LeaderDispatchAudit, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.action_id,a.task_id,a.selected_agent_id,a.question,a.candidates_json,a.created_at,
		COALESCE(h.estimate_minutes,0),COALESCE(e.source,''),COALESCE(e.samples,0),COALESCE(e.project,''),
		COALESCE(h.state,''),COALESCE(h.rounds,0),COALESCE(h.reason,''),h.last_progress_at,h.next_check_at,q.started_at,q.finished_at
		FROM leader_dispatch_audits a
		LEFT JOIN leader_task_health h ON h.task_id=a.task_id
		LEFT JOIN leader_task_estimate_evidence e ON e.task_id=a.task_id
		LEFT JOIN agent_task_queue q ON q.id=a.task_id
		ORDER BY a.created_at DESC,a.action_id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []LeaderDispatchAudit{}
	for rows.Next() {
		var item LeaderDispatchAudit
		var raw string
		var started, finished, progress, next sql.NullTime
		if err := rows.Scan(&item.ActionID, &item.TaskID, &item.SelectedAgentID, &item.Question, &raw, &item.CreatedAt,
			&item.EstimateMinutes, &item.EstimateSource, &item.EstimateSamples, &item.EstimateProject,
			&item.HealthState, &item.HealthRounds, &item.HealthReason, &progress, &next, &started, &finished); err != nil {
			return nil, err
		}
		if progress.Valid {
			item.LastProgressAt = &progress.Time
		}
		if next.Valid {
			item.NextCheckAt = &next.Time
		}
		if started.Valid && finished.Valid && finished.Time.After(started.Time) {
			item.ActualMinutes = int((finished.Time.Sub(started.Time) + time.Minute - 1) / time.Minute)
		}
		if err := json.Unmarshal([]byte(raw), &item.Candidates); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) CreateLeaderAction(ctx context.Context, a LeaderActionRequest) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO leader_actions
		(id,message_id,conversation_id,leader_id,actor,action,payload,summary,status,expires_at,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.MessageID, a.ConversationID, a.LeaderID, a.Actor,
		a.Action, a.Payload, a.Summary, a.Status, a.ExpiresAt, time.Now().UTC())
	return err
}

// CreateLeaderDispatch 把动作回执与队列项放进同一事务，进程在任一提交点退出都不会留下孤立动作。
// 消息唯一约束使跨进程重试只会读取原回执，不会重复入队。
type LeaderDispatchMatch struct {
	JobRole          string
	PreferredWorkDir string
	Candidates       []LeaderDispatchScore
	EstimateMinutes  int
	EstimateEvidence LeaderEstimateEvidence
}

func (s *Store) CreateLeaderDispatch(ctx context.Context, a LeaderActionRequest, agentID, conversationID int64, question, agentName string, match ...LeaderDispatchMatch) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if s.driver == DriverMySQL {
		var id int64
		if err = tx.QueryRowContext(ctx, `SELECT id FROM managed_agents WHERE id=? FOR UPDATE`, agentID).Scan(&id); err != nil {
			return 0, err
		}
	}
	var eligible int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM managed_agents WHERE id=? AND id<>? AND status NOT IN ('initializing','error','disabled')`, agentID, a.LeaderID).Scan(&eligible); err != nil {
		return 0, err
	}
	if eligible != 1 {
		return 0, fmt.Errorf("目标数字人已变化")
	}
	if len(match) > 0 {
		// 自动匹配的岗位和目录也必须在入队事务中保持原样。
		var role, dir string
		if err = tx.QueryRowContext(ctx, `SELECT job_role, preferred_work_dir FROM managed_agents WHERE id=?`, agentID).Scan(&role, &dir); err != nil {
			return 0, err
		}
		if role != match[0].JobRole || dir != match[0].PreferredWorkDir {
			return 0, fmt.Errorf("目标数字人的派发配置已变化")
		}
	}
	var currentLeader string
	if err = tx.QueryRowContext(ctx, `SELECT v FROM app_settings WHERE k=?`, leaderAgentKey).Scan(&currentLeader); err != nil {
		return 0, err
	}
	if currentLeader != fmt.Sprint(a.LeaderID) {
		return 0, fmt.Errorf("Leader 身份已变化")
	}
	var count int
	var max sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*),MAX(position) FROM agent_task_queue WHERE agent_id=? AND status IN (?,?,?,?)`, agentID, TaskQueued, TaskRunning, TaskExecuting, TaskPaused).Scan(&count, &max); err != nil {
		return 0, err
	}
	if count >= TaskQueueMaxActive {
		return 0, fmt.Errorf("任务队列已满（最多 20 条活跃）")
	}
	pos := int64(1)
	if max.Valid {
		pos = max.Int64 + 1
	}
	now := time.Now().UTC()
	if _, err = tx.ExecContext(ctx, `INSERT INTO leader_actions (id,message_id,conversation_id,leader_id,actor,action,payload,summary,status,expires_at,created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.MessageID, a.ConversationID, a.LeaderID, a.Actor, a.Action, a.Payload, a.Summary, "executing", a.ExpiresAt, now); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO agent_task_queue (agent_id,conversation_id,status,question,position,created_at) VALUES (?,?,?,?,?,?)`, agentID, conversationID, TaskQueued, question, pos, now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if len(match) > 0 && match[0].EstimateMinutes > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO leader_task_health (task_id,agent_id,estimate_minutes,state) VALUES (?,?,?,'queued')`, id, agentID, match[0].EstimateMinutes); err != nil {
			return 0, err
		}
		if err = insertLeaderEstimateEvidence(ctx, tx, id, match[0].EstimateEvidence); err != nil {
			return 0, err
		}
	}
	if len(match) > 0 && match[0].Candidates != nil {
		data, marshalErr := json.Marshal(match[0].Candidates)
		if marshalErr != nil {
			return 0, marshalErr
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO leader_dispatch_audits (action_id,task_id,selected_agent_id,question,candidates_json,created_at) VALUES (?,?,?,?,?,?)`, a.ID, id, agentID, question, string(data), now); err != nil {
			return 0, err
		}
	}
	text := fmt.Sprintf("已交给%s，任务 #%d 已入队，前面还有 %d 项。", agentName, id, count)
	if len(match) > 0 && match[0].EstimateMinutes > 0 {
		label := "粗估"
		if match[0].EstimateEvidence.Source == "role_p75" || match[0].EstimateEvidence.Source == "role_project_p75" {
			label = "按历史耗时估算"
		}
		text = fmt.Sprintf("已交给%s，任务 #%d 已入队，前面还有 %d 项；%s执行约 %d 分钟（不含排队）。", agentName, id, count, label, match[0].EstimateMinutes)
	}
	result, err := json.Marshal(map[string]any{"text": text, "task_id": id, "agent_id": agentID, "conversation_id": conversationID})
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE leader_actions SET status='succeeded',result=?,task_id=? WHERE id=? AND status='executing'`, string(result), id, a.ID); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// ReportLeaderTaskExecuting 仅为两阶段聊天请求写一次执行中气泡；老任务没有请求 ID 时不影响出队。
func (s *Store) ReportLeaderTaskExecuting(ctx context.Context, taskID int64) error {
	var requestID string
	var convID int64
	err := s.db.QueryRowContext(ctx, `SELECT r.id,r.conversation_id FROM leader_actions a
		JOIN leader_chat_requests r ON r.message_id=a.message_id
		JOIN agent_task_queue q ON q.id=a.task_id
		JOIN leader_chat_stages stage ON stage.request_id=r.id AND stage.stage='queued'
		WHERE a.task_id=? AND a.action='dispatch_task' AND q.started_at IS NOT NULL LIMIT 1`, taskID).Scan(&requestID, &convID)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.InsertLeaderStage(ctx, convID, requestID, "executing", fmt.Sprintf("任务 #%d 已开始执行。", taskID))
	return err
}

// 派发回执提交后补齐可能先于回执启动/结束的任务阶段，保证聊天气泡仍按入队→执行→终态排序。
func (s *Store) FlushLeaderTaskStages(ctx context.Context, requestID string) error {
	var taskID int64
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT q.id,q.status FROM leader_chat_requests r
		JOIN leader_actions a ON a.message_id=r.message_id AND a.action='dispatch_task'
		JOIN agent_task_queue q ON q.id=a.task_id
		JOIN leader_chat_stages stage ON stage.request_id=r.id AND stage.stage='queued'
		WHERE r.id=? LIMIT 1`, requestID).Scan(&taskID, &status)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if status == TaskRunning || status == TaskExecuting || status == TaskDone || status == TaskFailed {
		if err := s.ReportLeaderTaskExecuting(ctx, taskID); err != nil {
			return err
		}
	}
	if status == TaskDone || status == TaskFailed || status == TaskCancelled {
		_, err = s.ReportLeaderTaskTerminal(ctx, taskID)
	}
	return err
}

// GetLeaderTaskResult 校验任务由当前 Leader 会话派发后，按需读取 Worker 的真实最终输出。
// 固定上限避免将超大交付无条件注入模型上下文；调用方可根据截断元数据提示用户查看原会话。
func (s *Store) GetLeaderTaskResult(ctx context.Context, leaderID, leaderConversationID, taskID int64) (*LeaderTaskResult, error) {
	const maxResultRunes = 12000
	row := s.db.QueryRowContext(ctx, `SELECT q.id,q.agent_id,q.conversation_id,q.status,q.error_text,q.started_at,q.finished_at
		FROM leader_actions a JOIN agent_task_queue q ON q.id=a.task_id
		WHERE a.action='dispatch_task' AND a.status='succeeded' AND a.leader_id=?
		AND a.conversation_id=? AND a.task_id=? ORDER BY a.created_at DESC LIMIT 1`, leaderID, leaderConversationID, taskID)
	var out LeaderTaskResult
	var failure sql.NullString
	var started, finished sql.NullTime
	if err := row.Scan(&out.TaskID, &out.AgentID, &out.ConversationID, &out.Status, &failure, &started, &finished); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	out.Error = failure.String
	if started.Valid {
		value := started.Time
		out.StartedAt = &value
	}
	if finished.Valid {
		value := finished.Time
		out.FinishedAt = &value
	}
	if out.Status != TaskDone || out.ConversationID <= 0 {
		return &out, nil
	}
	var userMessageID sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(user_message_id) FROM agent_ask_logs
		WHERE task_id=? AND conversation_id=? AND status=?`, taskID, out.ConversationID, AgentAskStatusCompleted).Scan(&userMessageID); err != nil {
		return nil, err
	}
	if !userMessageID.Valid || userMessageID.Int64 <= 0 {
		return &out, nil
	}
	query := `SELECT id,content FROM messages WHERE conversation_id=? AND role='assistant' AND status='ok'
		AND exclude_from_context=0 AND content<>'' AND id>?`
	args := []any{out.ConversationID, userMessageID.Int64}
	if out.FinishedAt != nil {
		query += ` AND created_at<=?`
		args = append(args, out.FinishedAt.Truncate(time.Second).Format("2006-01-02 15:04:05"))
	}
	query += ` ORDER BY id DESC LIMIT 1`
	var full string
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&out.ResultMessageID, &full); err != nil {
		if err == sql.ErrNoRows {
			return &out, nil
		}
		return nil, err
	}
	runes := []rune(full)
	out.ResultTotalRunes = len(runes)
	if len(runes) > maxResultRunes {
		out.Result = string(runes[:maxResultRunes])
		out.ResultTruncated = true
	} else {
		out.Result = full
	}
	return &out, nil
}

// ReportLeaderTaskTerminal 将终态回执与去重标记一起提交；重试不会发送第二条消息。
// 结果引用任务运行期间的最后一条助手交付消息；没有证据时明确说明缺失。
func (s *Store) ReportLeaderTaskTerminal(ctx context.Context, taskID int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	query := `SELECT a.id,a.message_id,a.conversation_id,q.agent_id,q.conversation_id,q.question,
		COALESCE(ma.name,'Worker'),q.status,q.error_text,q.started_at,q.finished_at
		FROM leader_actions a JOIN agent_task_queue q ON q.id=a.task_id
		LEFT JOIN managed_agents ma ON ma.id=q.agent_id
		LEFT JOIN leader_chat_requests r ON r.message_id=a.message_id
		LEFT JOIN leader_chat_stages stage ON stage.request_id=r.id AND stage.stage='queued'
		WHERE a.action='dispatch_task' AND a.status='succeeded' AND a.task_id=? AND a.reported_at IS NULL
		AND q.status IN (?,?,?) AND (r.id IS NULL OR stage.message_id IS NOT NULL)`
	if s.driver == DriverMySQL {
		query += ` FOR UPDATE`
	}
	var actionID, taskTitle, workerName, status string
	var leaderConv, agentID, taskConv, sourceMessageID int64
	var failure sql.NullString
	var started, finished sql.NullTime
	err = tx.QueryRowContext(ctx, query, taskID, TaskDone, TaskFailed, TaskCancelled).Scan(&actionID, &sourceMessageID, &leaderConv, &agentID, &taskConv, &taskTitle, &workerName, &status, &failure, &started, &finished)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	workerName = truncateRunes(strings.TrimSpace(workerName), 30)
	if workerName == "" {
		workerName = "Worker"
	}
	taskTitle = truncateRunes(strings.Join(strings.Fields(strings.TrimSpace(taskTitle)), " "), 45)
	if taskTitle == "" {
		taskTitle = "未命名任务"
	}
	completedAt := "未记录"
	if finished.Valid {
		completedAt = finished.Time.Format("2006-01-02 15:04:05")
	}
	resultSummary := "暂无可核验结果"
	var resultMessageID int64
	if status == TaskDone && started.Valid && finished.Valid {
		var output string
		// messages.created_at 使用数据库默认秒级时间；队列时间带亚秒，按消息列精度比较。
		startSecond := started.Time.Truncate(time.Second).Format("2006-01-02 15:04:05")
		finishSecond := finished.Time.Truncate(time.Second).Format("2006-01-02 15:04:05")
		var userMessageID sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT MAX(user_message_id) FROM agent_ask_logs WHERE task_id=? AND status=?`, taskID, AgentAskStatusCompleted).Scan(&userMessageID); err != nil {
			return false, err
		}
		if userMessageID.Valid && userMessageID.Int64 > 0 {
			// 有回合关联时使用消息 ID 边界，避免同一秒内把上一任务的输出当作本次交付。
			err = tx.QueryRowContext(ctx, `SELECT id,content FROM messages WHERE conversation_id=? AND role='assistant' AND status='ok'
				AND exclude_from_context=0 AND content<>'' AND id>? AND created_at<=?
				ORDER BY id DESC LIMIT 1`, taskConv, userMessageID.Int64, finishSecond).Scan(&resultMessageID, &output)
		} else {
			// 兼容老队列：没有 task_id 的历史审计只能按秒级运行窗口查找。
			err = tx.QueryRowContext(ctx, `SELECT id,content FROM messages WHERE conversation_id=? AND role='assistant' AND status='ok'
				AND exclude_from_context=0 AND content<>'' AND created_at>=? AND created_at<=?
				ORDER BY id DESC LIMIT 1`, taskConv, startSecond, finishSecond).Scan(&resultMessageID, &output)
		}
		if err != nil && err != sql.ErrNoRows {
			return false, err
		}
		if err == nil {
			// 只浓缩实际输出，不把提问或尚未验证的工具调用包装成交付成果。
			brief := strings.Join(strings.Fields(strings.TrimSpace(output)), " ")
			brief = strings.TrimLeft(brief, "#*- ")
			if brief != "" {
				resultSummary = truncateRunes(brief, 90)
			}
		}
	}
	text := fmt.Sprintf("%s 完成任务 #%d「%s」；状态：已完成；结果摘要：%s；完成时间：%s", workerName, taskID, taskTitle, resultSummary, completedAt)
	if status == TaskFailed {
		reason := strings.TrimSpace(truncateRunes(failure.String, 90))
		if reason == "" {
			reason = "未记录具体原因"
		}
		text = fmt.Sprintf("%s 的任务 #%d「%s」执行失败；错误原因：%s；完成时间：%s", workerName, taskID, taskTitle, reason, completedAt)
	}
	if status == TaskCancelled {
		reason := strings.TrimSpace(truncateRunes(failure.String, 90))
		if reason == "" {
			reason = "任务已取消"
		}
		text = fmt.Sprintf("%s 的任务 #%d「%s」已取消；原因：%s；完成时间：%s", workerName, taskID, taskTitle, reason, completedAt)
	}
	text = truncateRunes(text, 220)
	messageType := "worker_result"
	if status == TaskFailed {
		messageType = "worker_error"
	} else if status == TaskCancelled {
		messageType = "worker_cancelled"
	}
	resultReference := map[string]any{"task_id": taskID, "conversation_id": taskConv}
	if resultMessageID > 0 {
		resultReference["message_id"] = resultMessageID
	}
	metaFields := map[string]any{
		"sender_type":                 "platform",
		"sender_id":                   0,
		"conversation_id":             leaderConv,
		"message_type":                messageType,
		"platform_event":              "worker_task_terminal",
		"related_task_id":             taskID,
		"task_status":                 status,
		"task_title":                  taskTitle,
		"worker_id":                   agentID,
		"worker_name":                 workerName,
		"completed_at":                completedAt,
		"result_reference":            resultReference,
		"leader_task_agent_id":        agentID,
		"leader_task_conversation_id": taskConv,
	}
	var requestID string
	lookupErr := tx.QueryRowContext(ctx, `SELECT id FROM leader_chat_requests WHERE message_id=?`, sourceMessageID).Scan(&requestID)
	if lookupErr != nil && lookupErr != sql.ErrNoRows {
		return false, lookupErr
	}
	if requestID != "" {
		metaFields["leader_request_id"] = requestID
	}
	if status == TaskDone {
		metaFields["leader_stage"] = "done"
	} else if status == TaskCancelled {
		metaFields["leader_stage"] = "cancelled"
	} else {
		metaFields["leader_stage"] = "failed"
	}
	meta, err := json.Marshal(metaFields)
	if err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE leader_actions SET reported_at=? WHERE id=? AND reported_at IS NULL`, time.Now().UTC(), actionID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false, nil
	}
	messageResult, err := tx.ExecContext(ctx, `INSERT INTO messages (conversation_id,role,content,status,exclude_from_context,meta_json)
		VALUES (?,?,?,'ok',1,`+s.jsonParam()+`)`, leaderConv, "assistant", text, string(meta))
	if err != nil {
		return false, err
	}
	messageID, err := messageResult.LastInsertId()
	if err != nil {
		return false, err
	}
	if requestID != "" {
		stage := "task_" + strconv.FormatInt(taskID, 10)
		if _, err = tx.ExecContext(ctx, `INSERT INTO leader_chat_stages (request_id,stage,message_id) VALUES (?,?,?)`, requestID, stage, messageID); err != nil {
			return false, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET updated_at=? WHERE id=?`, time.Now().UTC(), leaderConv); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// 启动时补报“队列已收尾但回执还未提交”的任务，例如进程在两次事务间退出。
func (s *Store) ListUnreportedLeaderTasks(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.task_id FROM leader_actions a JOIN agent_task_queue q ON q.id=a.task_id
		WHERE a.action='dispatch_task' AND a.status='succeeded' AND a.reported_at IS NULL
		AND q.status IN (?,?,?)`, TaskDone, TaskFailed, TaskCancelled)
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

// CreateLeaderPrioritize 将排序与成功回执一起提交；重复消息不能重复提升优先级。
func (s *Store) CreateLeaderPrioritize(ctx context.Context, a LeaderActionRequest, agentID, taskID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.driver == DriverMySQL {
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM managed_agents WHERE id=? FOR UPDATE`, agentID).Scan(&id); err != nil {
			return err
		}
	}
	var leader string
	if err := tx.QueryRowContext(ctx, `SELECT v FROM app_settings WHERE k=?`, leaderAgentKey).Scan(&leader); err != nil {
		return err
	}
	if leader != fmt.Sprint(a.LeaderID) || agentID == a.LeaderID {
		return fmt.Errorf("Leader 身份已变化")
	}
	var max sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(pause_rank) FROM agent_task_queue WHERE agent_id=? AND status IN (?,?)`, agentID, TaskQueued, TaskPaused).Scan(&max); err != nil {
		return err
	}
	rank := int64(1)
	if max.Valid {
		rank = max.Int64 + 1
	}
	res, err := tx.ExecContext(ctx, `UPDATE agent_task_queue SET pause_rank=? WHERE id=? AND agent_id=? AND status IN (?,?)`, rank, taskID, agentID, TaskQueued, TaskPaused)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("目标任务已变化")
	}
	result, err := json.Marshal(map[string]any{"text": fmt.Sprintf("任务 #%d 已调整为下一项；当前任务不受影响。", taskID), "task_id": taskID, "agent_id": agentID})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO leader_actions (id,message_id,conversation_id,leader_id,actor,action,payload,summary,status,result,expires_at,created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.MessageID, a.ConversationID, a.LeaderID, a.Actor, a.Action, a.Payload, a.Summary, "succeeded", string(result), a.ExpiresAt, time.Now().UTC())
	if err != nil {
		return err
	}
	return tx.Commit()
}

// applyLeaderAgentChange 将人员变更与回执放在同一事务中；消息唯一键阻止跨进程重复执行。
func (s *Store) applyLeaderAgentChange(ctx context.Context, a LeaderActionRequest, change func(*sql.Tx) (map[string]any, error)) (map[string]any, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var leader string
	if err := tx.QueryRowContext(ctx, `SELECT v FROM app_settings WHERE k=?`, leaderAgentKey).Scan(&leader); err != nil {
		return nil, err
	}
	if leader != fmt.Sprint(a.LeaderID) {
		return nil, fmt.Errorf("Leader 身份已变化")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO leader_actions (id,message_id,conversation_id,leader_id,actor,action,payload,summary,status,expires_at,created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.MessageID, a.ConversationID, a.LeaderID, a.Actor, a.Action, a.Payload, a.Summary, "executing", a.ExpiresAt, time.Now().UTC()); err != nil {
		return nil, err
	}
	result, err := change(tx)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE leader_actions SET status='succeeded',result=? WHERE id=? AND status='executing'`, string(encoded), a.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) CreateLeaderManagedAgent(ctx context.Context, a LeaderActionRequest, name, role, engine, workspace string) (int64, error) {
	result, err := s.applyLeaderAgentChange(ctx, a, func(tx *sql.Tx) (map[string]any, error) {
		res, err := tx.ExecContext(ctx, `INSERT INTO managed_agents
			(name,jelly_color,job_role,engine,context_window_tokens,bin_path,rules_prompt,status,
			allow_write,allow_network,allow_rm,allow_browser,workspace_path,schedule_enabled)
			VALUES (?,?,?,?,?,?,?,'idle',0,0,0,0,?,0)`, name, JellyColors[0], role, engine, DefaultContextWindow(engine), DefaultBin(engine), "", workspace)
		if err != nil {
			return nil, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		color, err := ResolveJellyColor(id, "")
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE managed_agents SET jelly_color=? WHERE id=?`, color, id); err != nil {
			return nil, err
		}
		return map[string]any{"text": fmt.Sprintf("已创建数字人 %s (#%d)，权限默认关闭，请到管理页核对。", name, id), "agent_id": id}, nil
	})
	if err != nil {
		return 0, err
	}
	return result["agent_id"].(int64), nil
}

func (s *Store) UpdateLeaderAgentPrompt(ctx context.Context, a LeaderActionRequest, agentID int64, name, prompt string) error {
	_, err := s.applyLeaderAgentChange(ctx, a, func(tx *sql.Tx) (map[string]any, error) {
		res, err := tx.ExecContext(ctx, `UPDATE managed_agents SET rules_prompt=?,updated_at=? WHERE id=? AND name=? AND id<>?`, prompt, time.Now().UTC(), agentID, name, a.LeaderID)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, fmt.Errorf("目标数字人已变化")
		}
		return map[string]any{"text": fmt.Sprintf("已更新 %s 的提示词。", name), "agent_id": agentID}, nil
	})
	return err
}

func (s *Store) CancelLeaderTask(ctx context.Context, a LeaderActionRequest, agentID, taskID int64) error {
	_, err := s.applyLeaderAgentChange(ctx, a, func(tx *sql.Tx) (map[string]any, error) {
		res, err := tx.ExecContext(ctx, `UPDATE agent_task_queue SET status=?,finished_at=?,pause_rank=NULL WHERE id=? AND agent_id=? AND status=?`, TaskCancelled, time.Now().UTC(), taskID, agentID, TaskQueued)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, fmt.Errorf("目标任务已变化")
		}
		return map[string]any{"text": fmt.Sprintf("已取消待做任务 #%d。", taskID), "agent_id": agentID, "task_id": taskID}, nil
	})
	return err
}

func (s *Store) GetLeaderAction(ctx context.Context, id string) (*LeaderActionRequest, error) {
	return s.scanLeaderAction(s.db.QueryRowContext(ctx, `SELECT id,message_id,conversation_id,leader_id,actor,action,payload,summary,status,result,error,expires_at,confirmed_by,confirmed_at FROM leader_actions WHERE id=?`, id))
}

func (s *Store) GetLeaderActionByMessage(ctx context.Context, messageID int64) (*LeaderActionRequest, error) {
	return s.scanLeaderAction(s.db.QueryRowContext(ctx, `SELECT id,message_id,conversation_id,leader_id,actor,action,payload,summary,status,result,error,expires_at,confirmed_by,confirmed_at FROM leader_actions WHERE message_id=?`, messageID))
}

func (s *Store) scanLeaderAction(row *sql.Row) (*LeaderActionRequest, error) {
	a := &LeaderActionRequest{}
	var result, failure, confirmedBy sql.NullString
	var confirmedAt sql.NullTime
	err := row.Scan(&a.ID, &a.MessageID, &a.ConversationID, &a.LeaderID, &a.Actor, &a.Action,
		&a.Payload, &a.Summary, &a.Status, &result, &failure, &a.ExpiresAt, &confirmedBy, &confirmedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.Result, a.Error = result.String, failure.String
	a.ConfirmedBy = confirmedBy.String
	if confirmedAt.Valid {
		a.ConfirmedAt = &confirmedAt.Time
	}
	return a, nil
}

// RecordLeaderDecision 在 pending CAS 上绑定真实认证身份；双击和跨进程只有一人能消费。
func (s *Store) RecordLeaderDecision(ctx context.Context, id, actor, to string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE leader_actions SET status=?,confirmed_by=?,confirmed_at=? WHERE id=? AND actor=? AND status='pending'`, to, actor, time.Now().UTC(), id, actor)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// TransitionLeaderAction 是跨请求、跨进程唯一执行权；终态不再回到 pending。
func (s *Store) TransitionLeaderAction(ctx context.Context, id, from, to string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE leader_actions SET status=? WHERE id=? AND status=?`, to, id, from)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) FinishLeaderAction(ctx context.Context, id, status, result, failure string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE leader_actions SET status=?,result=?,error=? WHERE id=? AND status='executing'`, status, result, failure, id)
	return err
}

// 重启后不能判定执行中动作的外部副作用：封存卡片，禁止重放并要求人工核对。
func (s *Store) MarkInterruptedLeaderActions(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE leader_actions SET status='uncertain',error='进程中断，结果无法自动确认；请核对数字人和队列现状，勿重复执行' WHERE status='executing'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListLeaderActions 仅返回给服务端可见的卡片字段，参数原文不返回给客户端。
func (s *Store) ListLeaderActions(ctx context.Context, conversationID int64) ([]LeaderActionRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM leader_actions WHERE conversation_id=? ORDER BY created_at DESC LIMIT 100`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]LeaderActionRequest, 0, len(ids))
	for _, id := range ids {
		a, err := s.GetLeaderAction(ctx, id)
		if err != nil {
			return nil, err
		}
		if a != nil {
			out = append(out, *a)
		}
	}
	return out, nil
}

// CancelLeaderQueuedSnapshot 在一个事务中复核队列快照；不删除已完成/执行中记录。
func (s *Store) CancelLeaderQueuedSnapshot(ctx context.Context, agentID int64, ids []int64, includePaused bool) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id,status FROM agent_task_queue WHERE agent_id=? AND status IN ('queued','paused') ORDER BY id`, agentID)
	if err != nil {
		return 0, err
	}
	type row struct {
		id     int64
		status string
	}
	var existing []row
	for rows.Next() {
		var item row
		if err = rows.Scan(&item.id, &item.status); err != nil {
			rows.Close()
			return 0, err
		}
		existing = append(existing, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	var selected []int64
	for _, item := range existing {
		if item.status == TaskQueued || includePaused {
			selected = append(selected, item.id)
		}
	}
	if len(selected) != len(ids) {
		return 0, fmt.Errorf("队列已变化，请重新确认")
	}
	for i, id := range ids {
		if selected[i] != id {
			return 0, fmt.Errorf("队列已变化，请重新确认")
		}
	}
	for _, id := range ids {
		states := "'queued'"
		if includePaused {
			states = "'queued','paused'"
		}
		res, execErr := tx.ExecContext(ctx, `UPDATE agent_task_queue SET status='cancelled',finished_at=?,pause_rank=NULL WHERE agent_id=? AND id=? AND status IN (`+states+`)`, time.Now().UTC(), agentID, id)
		if execErr != nil {
			return 0, execErr
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return 0, fmt.Errorf("队列已变化，请重新确认")
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return len(ids), nil
}

func (s *Store) LeaderConversationBelongsTo(ctx context.Context, conversationID, leaderID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversations WHERE id=? AND agent_id=?`, conversationID, leaderID).Scan(&n)
	return n == 1, err
}

func (s *Store) LeaderMessageBelongsTo(ctx context.Context, messageID, conversationID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE id=? AND conversation_id=? AND role='user'`, messageID, conversationID).Scan(&n)
	return n == 1, err
}

// LeaderUserMessageText 只读原始用户消息，防止模型扩大清空/打断范围。
func (s *Store) LeaderUserMessageText(ctx context.Context, messageID, conversationID int64) (string, error) {
	var text string
	err := s.db.QueryRowContext(ctx, `SELECT content FROM messages WHERE id=? AND conversation_id=? AND role='user'`, messageID, conversationID).Scan(&text)
	return text, err
}

func (s *Store) LeaderUserMessageEvidence(ctx context.Context, messageID, conversationID int64) (Message, error) {
	var m Message
	var meta sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT id,content,IFNULL(CAST(meta_json AS CHAR),'') FROM messages
		WHERE id=? AND conversation_id=? AND role='user'`, messageID, conversationID).
		Scan(&m.ID, &m.Content, &meta)
	m.MetaJSON = meta.String
	return m, err
}

// RecentLeaderUserMessages 只取同一会话、本轮之前的用户原文；助手回复和其他会话不能成为派发依据。
func (s *Store) RecentLeaderUserMessages(ctx context.Context, messageID, conversationID int64, limit int) ([]Message, error) {
	if limit < 1 || limit > 5 {
		return nil, fmt.Errorf("invalid leader history limit")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,content,IFNULL(CAST(meta_json AS CHAR),'') FROM messages
		WHERE conversation_id=? AND role='user' AND id<? AND IFNULL(exclude_from_context,0)=0
		ORDER BY id DESC LIMIT ?`, conversationID, messageID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var meta sql.NullString
		if err := rows.Scan(&m.ID, &m.Content, &meta); err != nil {
			return nil, err
		}
		m.MetaJSON = meta.String
		out = append(out, m)
	}
	return out, rows.Err()
}
