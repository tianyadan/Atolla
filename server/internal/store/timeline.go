package store

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

// TimelineItem 是 PC 对话骨架中的一项。process 只携带摘要，不返回命令正文。
type TimelineItem struct {
	Message
	CursorID       int64 `json:"cursor_id"`
	TurnID         int64 `json:"turn_id,omitempty"`
	CommandCount   int   `json:"command_count,omitempty"`
	FirstCommandID int64 `json:"first_command_id,omitempty"`
	LastCommandID  int64 `json:"last_command_id,omitempty"`
}

type timelineRef struct {
	messageID int64
	cursorID  int64
	turnID    int64
	role      string
	count     int
	firstID   int64
	lastID    int64
	createdAt time.Time
}

// TimelinePage 返回不含命令正文的对话骨架；同一用户轮次内的命令聚合为一个 process。
func (s *Store) TimelinePage(ctx context.Context, conversationID, beforeID int64, limit int) ([]TimelineItem, int, bool, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, role, created_at FROM messages WHERE conversation_id=? ORDER BY id ASC`, conversationID)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()

	refs := make([]timelineRef, 0, limit*2)
	turnID := int64(0)
	processIndex := -1
	for rows.Next() {
		var id int64
		var role string
		var createdAt time.Time
		if err := rows.Scan(&id, &role, &createdAt); err != nil {
			return nil, 0, false, err
		}
		if role == "user" {
			turnID = id
			processIndex = -1
		}
		if role != "command" {
			refs = append(refs, timelineRef{messageID: id, cursorID: id, turnID: turnID, role: role, createdAt: createdAt})
			continue
		}
		if processIndex < 0 {
			refs = append(refs, timelineRef{
				messageID: id, cursorID: id, turnID: turnID, role: "process",
				count: 1, firstID: id, lastID: id, createdAt: createdAt,
			})
			processIndex = len(refs) - 1
			continue
		}
		ref := &refs[processIndex]
		ref.count++
		ref.lastID = id
		ref.cursorID = id
		ref.createdAt = createdAt
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}

	// process 按该轮最后一条命令的位置展示，避免长执行过程摘要被挤出最新页。
	sort.SliceStable(refs, func(i, j int) bool { return refs[i].cursorID < refs[j].cursorID })
	total := len(refs)
	eligible := refs[:0]
	for _, ref := range refs {
		if beforeID <= 0 || ref.cursorID < beforeID {
			eligible = append(eligible, ref)
		}
	}
	hasMore := len(eligible) > limit
	if len(eligible) > limit {
		eligible = eligible[len(eligible)-limit:]
	}

	items := make([]TimelineItem, 0, len(eligible))
	for _, ref := range eligible {
		if ref.role == "process" {
			items = append(items, TimelineItem{
				Message: Message{
					ID: ref.messageID, ConversationID: conversationID, Role: "process",
					Status: "ok", CreatedAt: ref.createdAt,
				},
				CursorID: ref.cursorID, TurnID: ref.turnID, CommandCount: ref.count,
				FirstCommandID: ref.firstID, LastCommandID: ref.lastID,
			})
			continue
		}
		msg, err := s.messageByID(ctx, conversationID, ref.messageID)
		if err != nil {
			return nil, 0, false, err
		}
		items = append(items, TimelineItem{Message: *msg, CursorID: ref.cursorID, TurnID: ref.turnID})
	}
	return items, total, hasMore, nil
}

// ProcessCommandsPage 按执行过程范围分页返回命令，默认取最近 50 条。
func (s *Store) ProcessCommandsPage(ctx context.Context, conversationID, firstID, lastID, beforeID int64, limit int) ([]Message, int, bool, error) {
	if firstID <= 0 || lastID < firstID {
		return []Message{}, 0, false, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	var total int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages WHERE conversation_id=? AND role='command' AND id BETWEEN ? AND ?`,
		conversationID, firstID, lastID).Scan(&total); err != nil {
		return nil, 0, false, err
	}
	query := `SELECT id, conversation_id, role, content, status, IFNULL(workspace_path,''), IFNULL(reply_ms,0),
	                 IFNULL(exclude_from_context,0), IFNULL(CAST(meta_json AS CHAR), ''), created_at
	          FROM messages
	          WHERE conversation_id=? AND role='command' AND id BETWEEN ? AND ?`
	args := []interface{}{conversationID, firstID, lastID}
	if beforeID > 0 {
		query += ` AND id < ?`
		args = append(args, beforeID)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()
	items := make([]Message, 0, limit)
	for rows.Next() {
		msg, err := scanMessage(rows)
		if err != nil {
			return nil, 0, false, err
		}
		items = append(items, *msg)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	if len(items) == 0 {
		return items, total, false, nil
	}
	var older int
	_ = s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages
		 WHERE conversation_id=? AND role='command' AND id BETWEEN ? AND ? AND id < ?`,
		conversationID, firstID, lastID, items[0].ID).Scan(&older)
	return items, total, older > 0, nil
}

func (s *Store) messageByID(ctx context.Context, conversationID, messageID int64) (*Message, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, conversation_id, role, content, status, IFNULL(workspace_path,''), IFNULL(reply_ms,0),
		        IFNULL(exclude_from_context,0), IFNULL(CAST(meta_json AS CHAR), ''), created_at
		 FROM messages WHERE conversation_id=? AND id=?`, conversationID, messageID)
	return scanMessage(row)
}

type messageScanner interface {
	Scan(dest ...interface{}) error
}

func scanMessage(scanner messageScanner) (*Message, error) {
	var msg Message
	var excluded int
	var meta sql.NullString
	if err := scanner.Scan(&msg.ID, &msg.ConversationID, &msg.Role, &msg.Content,
		&msg.Status, &msg.WorkspacePath, &msg.ReplyMs, &excluded, &meta, &msg.CreatedAt); err != nil {
		return nil, err
	}
	msg.ExcludeFromContext = excluded != 0
	if meta.Valid && meta.String != "null" {
		msg.MetaJSON = meta.String
	}
	return &msg, nil
}
