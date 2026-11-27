package store

import (
	"context"
	"database/sql"
)

// LeaderRequestProgress 把聊天请求、平台动作和执行队列串在一起；请求完成不等于任务完成。
type LeaderRequestProgress struct {
	RequestID      string `json:"request_id"`
	LeaderID       int64  `json:"leader_id"`
	ConversationID int64  `json:"conversation_id"`
	Actor          string `json:"-"`
	ReplyStatus    string `json:"reply_status"`
	RequestStatus  string `json:"request_status"`
	ActionID       string `json:"action_id,omitempty"`
	ActionStatus   string `json:"action_status,omitempty"`
	TaskID         int64  `json:"task_id,omitempty"`
	TaskStatus     string `json:"task_status,omitempty"`
}

// LeaderToolDiagnostic 仅提供工具名、结果码和耗时；不返回可能含路径、令牌或用户原文的参数和结果。
type LeaderToolDiagnostic struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms"`
}

type LeaderRequestDiagnostics struct {
	RequestID      string                 `json:"request_id"`
	State          string                 `json:"state"`
	ReplyStatus    string                 `json:"reply_status"`
	CurrentNode    string                 `json:"current_node"`
	Failure        string                 `json:"failure,omitempty"`
	ActionStatus   string                 `json:"action_status,omitempty"`
	TaskStatus     string                 `json:"task_status,omitempty"`
	Tools          []LeaderToolDiagnostic `json:"tools"`
	ToolsTruncated bool                   `json:"tools_truncated,omitempty"`
}

// GetLeaderRequestDiagnostics 以持久化阶段和工具审计重建一次请求的执行路径，供开发诊断使用。
func (s *Store) GetLeaderRequestDiagnostics(ctx context.Context, requestID string) (*LeaderRequestDiagnostics, error) {
	p, err := s.GetLeaderRequestProgress(ctx, requestID)
	if err != nil || p == nil {
		return nil, err
	}
	d := &LeaderRequestDiagnostics{RequestID: requestID, State: p.RequestStatus, ReplyStatus: p.ReplyStatus,
		CurrentNode: "等待模型回应", ActionStatus: p.ActionStatus, TaskStatus: p.TaskStatus, Tools: []LeaderToolDiagnostic{}}
	rows, err := s.db.QueryContext(ctx, `SELECT tool_name,result_code,duration_ms FROM leader_tool_events WHERE request_id=? ORDER BY created_at,call_id LIMIT 41`, requestID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var tool LeaderToolDiagnostic
		if err := rows.Scan(&tool.Name, &tool.Status, &tool.DurationMS); err != nil {
			rows.Close()
			return nil, err
		}
		if len(d.Tools) == 40 {
			d.ToolsTruncated = true
			continue
		}
		d.Tools = append(d.Tools, tool)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if p.ReplyStatus == "replied" {
		d.CurrentNode = "平台工具与任务调度"
	}
	if p.RequestStatus == "done" {
		d.CurrentNode = "请求已处理"
	}
	if p.RequestStatus == "failed" {
		d.CurrentNode = "模型/工具通道"
		if p.ReplyStatus == "replied" {
			d.CurrentNode = "任务处理"
		}
		for _, tool := range d.Tools {
			if tool.Status != "ok" {
				d.CurrentNode = tool.Name
			}
		}
		var reason sql.NullString
		err := s.db.QueryRowContext(ctx, `SELECT m.content FROM leader_chat_stages st JOIN messages m ON m.id=st.message_id WHERE st.request_id=? AND st.stage='failed'`, requestID).Scan(&reason)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if reason.Valid {
			d.Failure = reason.String
		}
	}
	return d, nil
}

func (s *Store) GetLeaderRequestProgress(ctx context.Context, requestID string) (*LeaderRequestProgress, error) {
	var p LeaderRequestProgress
	var reply, actionID, actionStatus, taskStatus sql.NullString
	var taskID sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT r.id,r.leader_id,r.conversation_id,r.actor,r.state,r.quick_text,
		a.id,a.status,a.task_id,q.status
		FROM leader_chat_requests r
		LEFT JOIN leader_actions a ON a.message_id=r.message_id AND a.conversation_id=r.conversation_id AND a.leader_id=r.leader_id
		LEFT JOIN agent_task_queue q ON q.id=a.task_id
		WHERE r.id=?`, requestID).Scan(&p.RequestID, &p.LeaderID, &p.ConversationID, &p.Actor, &p.RequestStatus, &reply,
		&actionID, &actionStatus, &taskID, &taskStatus)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.ReplyStatus = "pending"
	if reply.String != "" {
		p.ReplyStatus = "replied"
	} else if p.RequestStatus == "failed" {
		p.ReplyStatus = "failed"
	}
	p.ActionID, p.ActionStatus, p.TaskID, p.TaskStatus = actionID.String, actionStatus.String, taskID.Int64, taskStatus.String
	return &p, nil
}
