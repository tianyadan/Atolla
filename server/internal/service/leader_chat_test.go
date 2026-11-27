package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"atolla/server/internal/store"
)

func leaderChatFixture(t *testing.T) (*Service, int64, int64) {
	t.Helper()
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "leader-chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, id, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, id); err != nil {
		t.Fatal(err)
	}
	return &Service{Store: st}, id, conv.ID
}

func TestLeaderQuickClaimAndRetryCannotDuplicate(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	calls := 0
	s.leaderQuickEngine = func(context.Context, *store.ManagedAgent, string) (string, int64, int64, error) {
		calls++
		return "我先核对你说的任务。", 8, 3, nil
	}
	text, msgID, err := s.AskLeaderQuick(ctx, leaderID, convID, "request-1", "帮我处理任务", nil, "owner", "zh-CN")
	if err != nil || text != "我先核对你说的任务。" || msgID <= 0 {
		t.Fatalf("quick=%q id=%d err=%v", text, msgID, err)
	}
	text, id2, err := s.AskLeaderQuick(ctx, leaderID, convID, "request-1", "帮我处理任务", nil, "owner", "zh-CN")
	if err != nil || text != "我先核对你说的任务。" || id2 != msgID || calls != 1 {
		t.Fatalf("retry=%q id=%d calls=%d err=%v", text, id2, calls, err)
	}
	claimed, err := s.Store.ClaimLeaderChatRequest(ctx)
	if err != nil || claimed == nil || claimed.MessageID != msgID {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
}

func TestLeaderQuickConcurrentRetryReturnsPersistedBubble(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	s.leaderQuickEngine = func(context.Context, *store.ManagedAgent, string) (string, int64, int64, error) {
		close(started)
		<-release
		return "这次先核对具体问题", 5, 6, nil
	}
	result := make(chan string, 1)
	go func() {
		text, _, _ := s.AskLeaderQuick(ctx, leaderID, convID, "quick-race", "检查任务", nil, "owner", "zh-CN")
		result <- text
	}()
	<-started
	type reply struct {
		text string
		err  error
	}
	retried := make(chan reply, 1)
	go func() {
		text, _, err := s.AskLeaderQuick(ctx, leaderID, convID, "quick-race", "检查任务", nil, "owner", "zh-CN")
		retried <- reply{text, err}
	}()
	select {
	case got := <-retried:
		t.Fatalf("retry returned before model reply: %+v", got)
	case <-time.After(40 * time.Millisecond):
	}
	close(release)
	first := <-result
	retry := <-retried
	var stored string
	var err error
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		stored, err = s.Store.LeaderQuickText(ctx, "quick-race")
		if err != nil || stored != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || retry.err != nil || first != "这次先核对具体问题" || retry.text != first || stored != first {
		t.Fatalf("first=%q retry=%+v stored=%q err=%v", first, retry, stored, err)
	}
}

func TestLeaderQuickWaitsForReplyUntilCallerCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, leaderID, convID := leaderChatFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	s.leaderQuickEngine = func(ctx context.Context, _ *store.ManagedAgent, _ string) (string, int64, int64, error) {
		close(started)
		<-release
		return "我来查看状态。", 0, 0, nil
	}
	result := make(chan error, 1)
	go func() {
		_, _, err := s.AskLeaderQuick(ctx, leaderID, convID, "cancelled-wait", "检查状态", nil, "owner", "zh-CN")
		result <- err
	}()
	<-started
	select {
	case err := <-result:
		t.Fatalf("first reply ended before caller cancelled: %v", err)
	case <-time.After(40 * time.Millisecond):
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel wait: %v", err)
	}
	claimed, err := s.Store.ClaimLeaderChatRequest(context.Background())
	if err != nil || claimed != nil {
		t.Fatalf("pending request was dispatched: %+v %v", claimed, err)
	}
	close(release)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		claimed, err = s.Store.ClaimLeaderChatRequest(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if claimed != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if claimed == nil || claimed.QuickText != "我来查看状态。" {
		t.Fatalf("late reply lost: %+v", claimed)
	}
}

func TestLeaderQuickErrorStopsDispatchWithoutFakeReply(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	s.leaderQuickEngine = func(context.Context, *store.ManagedAgent, string) (string, int64, int64, error) {
		return "", 0, 0, errors.New("CLI 启动失败")
	}
	text, _, err := s.AskLeaderQuick(ctx, leaderID, convID, "error", "检查任务", nil, "owner", "zh-CN")
	if err == nil || text != "" {
		t.Fatalf("error=%v text=%q", err, text)
	}
	state, err := s.Store.LeaderChatRequestState(ctx, "error")
	if err != nil || state != "failed" {
		t.Fatalf("state=%q err=%v", state, err)
	}
	if claimed, err := s.Store.ClaimLeaderChatRequest(ctx); err != nil || claimed != nil {
		t.Fatalf("error request dispatched: %+v %v", claimed, err)
	}
}

func TestLeaderReplySurvivesLaterToolFailureAndRetry(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "reply-then-fail", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "安排任务", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.FinishLeaderToolReply(ctx, r.ID, "我先核对这件事。", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.FinishLeaderToolRequest(ctx, r.ID, "failed"); err != nil {
		t.Fatal(err)
	}
	text, id, err := s.AskLeaderQuick(ctx, leaderID, convID, r.ID, r.Question, nil, r.Actor, "")
	if err != nil || id != r.MessageID || text != "我先核对这件事。" {
		t.Fatalf("text=%q id=%d err=%v", text, id, err)
	}
}

func TestLeaderDispatchFailureIsDurableAndStagesAreIdempotent(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	s.leaderQuickEngine = func(context.Context, *store.ManagedAgent, string) (string, int64, int64, error) {
		return "我先核对", 0, 0, nil
	}
	_, _, err := s.AskLeaderQuick(ctx, leaderID, convID, "failed", "安排修复", nil, "owner", "zh-CN")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Store.ClaimLeaderChatRequest(ctx)
	if err != nil || r == nil {
		t.Fatalf("claim=%+v %v", r, err)
	}
	s.leaderChatDispatch = func(context.Context, *store.LeaderChatRequest) error { return errors.New("执行失败") }
	if err := s.executeLeaderChatRequest(ctx, r); err == nil {
		t.Fatal("missing dispatch error")
	}
	if state, err := s.Store.LeaderChatRequestState(ctx, r.ID); err != nil || state != "failed" {
		t.Fatalf("state=%s err=%v", state, err)
	}
	if _, err := s.Store.InsertLeaderStage(ctx, convID, r.ID, "failed", "重复失败"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_chat_stages WHERE request_id=? AND stage='failed'`, r.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("stages=%d err=%v", count, err)
	}
}

func TestLeaderDeterministicQueryRejectsAmbiguousQuestion(t *testing.T) {
	if _, ok := deterministicLeaderTaskQuery("查看任务 #42 进度"); !ok {
		t.Fatal("simple query not recognized")
	}
	for _, q := range []string{"任务 #42", "查看任务 #42 和任务 #43", "删除任务 #42"} {
		if proposal, ok := deterministicLeaderTaskQuery(q); ok {
			t.Fatalf("accepted %q: %s", q, proposal)
		}
	}
	for _, q := range []string{"删除任务 #42 并查看进度", "查看任务 #42 后强制执行", "查看任务 #42，清空队列"} {
		if proposal, ok := deterministicLeaderTaskQuery(q); ok {
			t.Fatalf("mixed action bypassed review %q: %s", q, proposal)
		}
	}
	if proposal, ok := deterministicLeaderTaskQuery("查看任务 #42 进度"); !ok || !strings.Contains(proposal, `"task_id":42`) {
		t.Fatalf("proposal=%q", proposal)
	}
}

func TestLeaderFinalReplyCarriesRequestAndStage(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	request := &store.LeaderChatRequest{ID: "request-31", LeaderID: leaderID, ConversationID: convID, Question: "修复问题", Attachments: "null", Actor: "owner"}
	if created, err := s.Store.BeginLeaderChatRequest(ctx, request); err != nil || !created {
		t.Fatalf("begin: created=%v err=%v", created, err)
	}
	if _, err := s.Store.FinishLeaderQuick(ctx, request.ID, "我先核对", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if claimed, err := s.Store.ClaimLeaderChatRequest(ctx); err != nil || claimed == nil {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	a, err := s.Store.GetManagedAgent(ctx, leaderID)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.finishManagedAsk(ctx, a, convID, true, "已交给测试数字人，任务 #31 已入队。", 12, nil, nil,
		askCoreOpts{leaderRequestID: "request-31", leaderStage: "queued", holdStatus: true}, nil)
	if err != nil || msg == nil || msg.ID <= 0 || !strings.Contains(msg.MetaJSON, `"leader_request_id":"request-31"`) || !strings.Contains(msg.MetaJSON, `"leader_stage":"queued"`) {
		t.Fatalf("reply=%+v err=%v", msg, err)
	}
	if state, err := s.Store.LeaderChatRequestState(ctx, request.ID); err != nil || state != "done" {
		t.Fatalf("state=%s err=%v", state, err)
	}
	if err := s.Store.RecoverLeaderChatRequests(ctx); err != nil {
		t.Fatal(err)
	}
	if next, err := s.Store.ClaimLeaderChatRequest(ctx); err != nil || next != nil {
		t.Fatalf("terminal request re-claimed: %+v %v", next, err)
	}
}

func TestLeaderUnverifiedActionPersistsFailedRequest(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "unverified-action", LeaderID: leaderID, ConversationID: convID, Question: "那你给我修复一下", Attachments: "null", Actor: "owner"}
	if created, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil || !created {
		t.Fatalf("begin=%v err=%v", created, err)
	}
	if _, err := s.Store.FinishLeaderQuick(ctx, r.ID, "我先核对", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if claimed, err := s.Store.ClaimLeaderChatRequest(ctx); err != nil || claimed == nil {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	text, stage := leaderNoProposalReply(r.Question, false, "我马上处理")
	if stage != "failed" {
		t.Fatalf("stage=%q", stage)
	}
	a, err := s.Store.GetManagedAgent(ctx, leaderID)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.finishManagedAsk(ctx, a, convID, true, text, 12, nil, nil,
		askCoreOpts{leaderRequestID: r.ID, leaderStage: stage, holdStatus: true}, nil)
	if err != nil || msg == nil || !strings.Contains(msg.MetaJSON, `"leader_stage":"failed"`) {
		t.Fatalf("reply=%+v err=%v", msg, err)
	}
	if state, err := s.Store.LeaderChatRequestState(ctx, r.ID); err != nil || state != "failed" {
		t.Fatalf("state=%q err=%v", state, err)
	}
}

func TestLeaderEmptyReplyPersistsFailureBubble(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "empty-reply", LeaderID: leaderID, ConversationID: convID, Question: "安排任务", Attachments: "null", Actor: "owner"}
	if created, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil || !created {
		t.Fatalf("begin=%v err=%v", created, err)
	}
	if _, err := s.Store.FinishLeaderQuick(ctx, r.ID, "我来核对", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if claimed, err := s.Store.ClaimLeaderChatRequest(ctx); err != nil || claimed == nil {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	a, err := s.Store.GetManagedAgent(ctx, leaderID)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.finishManagedAsk(ctx, a, convID, true, "", 10, nil, nil,
		askCoreOpts{leaderRequestID: r.ID, holdStatus: true}, nil)
	if err != nil || msg == nil || msg.ID <= 0 || msg.Status != "error" || !strings.Contains(msg.MetaJSON, `"leader_stage":"failed"`) {
		t.Fatalf("empty reply=%+v err=%v", msg, err)
	}
	if state, err := s.Store.LeaderChatRequestState(ctx, r.ID); err != nil || state != "failed" {
		t.Fatalf("state=%q err=%v", state, err)
	}
}
