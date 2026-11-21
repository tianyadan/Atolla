package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func newTimelineTestStore(t *testing.T) (*Store, context.Context, int64) {
	t.Helper()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "timeline.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.SQLDB().Close() })
	ctx := context.Background()
	convID, err := st.CreateConversation(ctx, "127.0.0.1", "timeline")
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	return st, ctx, convID
}

func insertTimelineMessage(t *testing.T, st *Store, ctx context.Context, convID int64, role, content string) int64 {
	t.Helper()
	id, err := st.InsertMessage(ctx, &Message{ConversationID: convID, Role: role, Content: content, Status: "ok"})
	if err != nil {
		t.Fatalf("insert %s: %v", role, err)
	}
	return id
}

func TestTimelinePageCollapsesCommandsByUserTurn(t *testing.T) {
	st, ctx, convID := newTimelineTestStore(t)
	userID := insertTimelineMessage(t, st, ctx, convID, "user", "排查问题")
	insertTimelineMessage(t, st, ctx, convID, "assistant", "先检查")
	firstCommandID := insertTimelineMessage(t, st, ctx, convID, "command", `{"command":"pwd"}`)
	insertTimelineMessage(t, st, ctx, convID, "assistant", "继续处理")
	lastCommandID := insertTimelineMessage(t, st, ctx, convID, "command", `{"command":"go test ./..."}`)
	insertTimelineMessage(t, st, ctx, convID, "assistant", "完成")

	items, total, hasMore, err := st.TimelinePage(ctx, convID, 0, 20)
	if err != nil {
		t.Fatalf("TimelinePage: %v", err)
	}
	if hasMore || total != 5 || len(items) != 5 {
		t.Fatalf("page len=%d total=%d hasMore=%v", len(items), total, hasMore)
	}
	var process *TimelineItem
	for i := range items {
		if items[i].Role == "process" {
			process = &items[i]
		}
		if items[i].Role == "command" {
			t.Fatal("timeline must not expose command body")
		}
	}
	if process == nil {
		t.Fatal("missing process summary")
	}
	if process.CommandCount != 2 || process.FirstCommandID != firstCommandID || process.LastCommandID != lastCommandID {
		t.Fatalf("process=%+v", *process)
	}
	if process.TurnID != userID {
		t.Fatalf("turn id=%d want=%d", process.TurnID, userID)
	}
}

func TestProcessCommandsPageLoadsLatestFiftyThenOlder(t *testing.T) {
	st, ctx, convID := newTimelineTestStore(t)
	insertTimelineMessage(t, st, ctx, convID, "user", "长任务")
	var firstID, lastID int64
	for i := 1; i <= 75; i++ {
		id := insertTimelineMessage(t, st, ctx, convID, "command", fmt.Sprintf(`{"command":"step-%02d"}`, i))
		if i == 1 {
			firstID = id
		}
		lastID = id
	}

	latest, total, hasMore, err := st.ProcessCommandsPage(ctx, convID, firstID, lastID, 0, 50)
	if err != nil {
		t.Fatalf("latest page: %v", err)
	}
	if len(latest) != 50 || total != 75 || !hasMore {
		t.Fatalf("latest len=%d total=%d hasMore=%v", len(latest), total, hasMore)
	}
	if latest[0].ID != firstID+25 || latest[len(latest)-1].ID != lastID {
		t.Fatalf("latest range=%d..%d", latest[0].ID, latest[len(latest)-1].ID)
	}

	older, _, hasMore, err := st.ProcessCommandsPage(ctx, convID, firstID, lastID, latest[0].ID, 50)
	if err != nil {
		t.Fatalf("older page: %v", err)
	}
	if len(older) != 25 || hasMore || older[0].ID != firstID {
		t.Fatalf("older len=%d hasMore=%v first=%d", len(older), hasMore, older[0].ID)
	}
}
