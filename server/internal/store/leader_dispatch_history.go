package store

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"
)

// LeaderWorkEvidence 只包含确认为完成的队列任务；任务文案中的路径不是文件修改证明。
type LeaderWorkEvidence struct {
	TaskID        int64     `json:"task_id"`
	Question      string    `json:"question"`
	Result        string    `json:"result"`
	WorkspacePath string    `json:"workspace_path,omitempty"`
	Source        string    `json:"source,omitempty"`
	ChangedPaths  []string  `json:"changed_paths,omitempty"`
	FinishedAt    time.Time `json:"finished_at"`
}

func (s *Store) RecentCompletedLeaderWork(ctx context.Context, agentID int64) ([]LeaderWorkEvidence, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,question,finished_at FROM agent_task_queue
		WHERE agent_id=? AND status=? AND finished_at IS NOT NULL
		ORDER BY finished_at DESC,id DESC LIMIT 40`, agentID, TaskDone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LeaderWorkEvidence
	for rows.Next() {
		var e LeaderWorkEvidence
		if err := rows.Scan(&e.TaskID, &e.Question, &e.FinishedAt); err != nil {
			return nil, err
		}
		e.Result = "completed"
		e.Source = "queue"
		if len(e.Question) > 512 {
			e.Question = e.Question[:512]
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		// 队列项自身没有工作目录；以实际完成回合的用户消息为准，不拿配置目录冒充执行位置。
		var workspace sql.NullString
		err := s.db.QueryRowContext(ctx, `SELECT m.workspace_path FROM agent_ask_logs l
			JOIN messages m ON m.id=l.user_message_id
			WHERE l.task_id=? AND l.status=? AND m.workspace_path IS NOT NULL AND m.workspace_path<>''
			ORDER BY l.id DESC LIMIT 1`, out[i].TaskID, AgentAskStatusCompleted).Scan(&workspace)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		out[i].WorkspacePath = workspace.String
		// 一条队列任务可能多次续做；只收成功回合确认的修改文件，整项仍只计一次。
		paths, err := s.db.QueryContext(ctx, `SELECT DISTINCT e.path FROM leader_file_change_events e
			JOIN agent_ask_logs l ON l.id=e.ask_log_id
			WHERE l.task_id=? AND l.status=? ORDER BY e.path LIMIT 20`, out[i].TaskID, AgentAskStatusCompleted)
		if err != nil {
			return nil, err
		}
		for paths.Next() {
			var path string
			if err := paths.Scan(&path); err != nil {
				paths.Close()
				return nil, err
			}
			out[i].ChangedPaths = append(out[i].ChangedPaths, path)
		}
		err = paths.Err()
		paths.Close()
		if err != nil {
			return nil, err
		}
	}
	// 普通直发没有队列项，使用已完成的 Ask 终态而非仅凭用户指令猜测执行成果。
	asks, err := s.db.QueryContext(ctx, `SELECT l.id,m.content,m.workspace_path,l.finished_at FROM agent_ask_logs l
		JOIN messages m ON m.id=l.user_message_id
		WHERE l.agent_id=? AND l.status=? AND l.task_id=0 AND l.finished_at IS NOT NULL AND m.role='user'
		ORDER BY l.finished_at DESC,l.id DESC LIMIT 40`, agentID, AgentAskStatusCompleted)
	if err != nil {
		return nil, err
	}
	defer asks.Close()
	for asks.Next() {
		var e LeaderWorkEvidence
		var path sql.NullString
		if err := asks.Scan(&e.TaskID, &e.Question, &path, &e.FinishedAt); err != nil {
			return nil, err
		}
		e.WorkspacePath, e.Result, e.Source = path.String, "completed", "ask"
		if len(e.Question) > 512 {
			e.Question = e.Question[:512]
		}
		out = append(out, e)
	}
	if err := asks.Err(); err != nil {
		return nil, err
	}
	// 仅成功完成的 Ask 所报告的已完成 file_change 才作为实际变更证据。
	for i := range out {
		if out[i].Source != "ask" {
			continue
		}
		paths, err := s.db.QueryContext(ctx, `SELECT e.path FROM leader_file_change_events e WHERE e.ask_log_id=? ORDER BY e.path LIMIT 20`, out[i].TaskID)
		if err != nil {
			return nil, err
		}
		for paths.Next() {
			var path string
			if err := paths.Scan(&path); err != nil {
				paths.Close()
				return nil, err
			}
			out[i].ChangedPaths = append(out[i].ChangedPaths, path)
		}
		err = paths.Err()
		paths.Close()
		if err != nil {
			return nil, err
		}
	}
	// 队列与普通直发来自不同查询；统一按结束时间排序，确保最近实践不会被旧队列项挤出前三次命中。
	sort.SliceStable(out, func(i, j int) bool { return out[i].FinishedAt.After(out[j].FinishedAt) })
	return out, nil
}

func (s *Store) RecordLeaderFileChanges(ctx context.Context, askLogID int64, paths []string) error {
	if askLogID <= 0 {
		return nil
	}
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" || len(path) > 512 {
			continue
		}
		// 使用预先核验的 completed 事件，INSERT 忽略重发，不推断命令会修改文件。
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_file_change_events WHERE ask_log_id=? AND path=?`, askLogID, path).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO leader_file_change_events (ask_log_id,path,created_at) VALUES (?,?,?)`, askLogID, path, time.Now().UTC()); err != nil {
			return err
		}
	}
	return nil
}

// RecentAgentUserRequests 只读取有限条历史用户指令作为派发统计数据，不提供给模型执行。
func (s *Store) RecentAgentUserRequests(ctx context.Context, agentID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT content FROM messages m
		JOIN conversations c ON c.id=m.conversation_id
		WHERE c.agent_id=? AND m.role='user' AND m.content<>''
		ORDER BY m.id DESC LIMIT 30`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		if len(text) > 512 {
			text = text[:512]
		}
		out = append(out, text)
	}
	return out, rows.Err()
}
