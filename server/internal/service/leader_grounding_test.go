package service

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"atolla/server/internal/store"
)

func TestLeaderDispatchUsesAdjacentUserEvidenceWithoutInventingTask(t *testing.T) {
	ctx := context.Background()
	s, leader, conv := leaderChatFixture(t)
	worker, err := s.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "前端小X", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	previous := "atolla 前端登录按钮颜色错误，需要修复"
	_, _ = s.Store.InsertMessage(ctx, &store.Message{ConversationID: conv, Role: "user", Content: previous})
	messageID, _ := s.Store.InsertMessage(ctx, &store.Message{ConversationID: conv, Role: "user", Content: "那你给我修复一下"})
	result, err := s.ProcessLeaderProposal(ctx, leader, conv, messageID, "owner", `{"leader_action":{"action":"dispatch_task","task":"调整登录按钮颜色","project":"atolla","direction":"frontend"}}`)
	if err != nil || result == nil || result.TaskID == 0 || result.AgentID != worker {
		t.Fatalf("dispatch=%+v err=%v", result, err)
	}
	item, err := s.Store.GetAgentTaskQueueItem(ctx, result.TaskID)
	if err != nil || !strings.Contains(item.Question, previous) || !strings.Contains(item.Question, "那你给我修复一下") || strings.Contains(item.Question, "调整登录按钮颜色") {
		t.Fatalf("task=%+v err=%v", item, err)
	}
	// 重试只能复用消息对应的已落库动作。
	again, err := s.ProcessLeaderProposal(ctx, leader, conv, messageID, "owner", `{"leader_action":{"action":"dispatch_task","task":"调整登录按钮颜色"}}`)
	if err != nil || again.TaskID != result.TaskID {
		t.Fatalf("retry=%+v err=%v", again, err)
	}
}

func TestLeaderScreenshotGroundingAndMissingEvidence(t *testing.T) {
	ctx := context.Background()
	s, leader, conv := leaderChatFixture(t)
	_, _ = s.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex"})
	s.Cfg.WorkspaceRoot = t.TempDir()
	imageID := "current-image"
	imagePath := filepath.Join(s.ChatImageDir(), imageID+".jpg")
	if err := os.MkdirAll(filepath.Dir(imagePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imagePath, []byte("test image"), 0o644); err != nil {
		t.Fatal(err)
	}
	msg, _ := s.Store.InsertMessage(ctx, &store.Message{ConversationID: conv, Role: "user", Content: "这个。", MetaJSON: AttachmentsMetaJSON([]ChatAttachment{{ID: imageID}})})
	result, err := s.ProcessLeaderProposal(ctx, leader, conv, msg, "owner", `{"leader_action":{"action":"dispatch_task","task":"修复截图中的按钮样式"}}`)
	if err != nil || result == nil || result.TaskID == 0 {
		t.Fatalf("screenshot dispatch=%+v err=%v", result, err)
	}
	item, _ := s.Store.GetAgentTaskQueueItem(ctx, result.TaskID)
	if !strings.Contains(item.Question, imagePath) || strings.Contains(item.Question, "修复截图中的按钮样式") {
		t.Fatalf("screenshot evidence not preserved: %q", item.Question)
	}
	missing, _ := s.Store.InsertMessage(ctx, &store.Message{ConversationID: conv, Role: "user", Content: "修复一下"})
	// 上轮截图确实可见，所以承接属于可核验范围。
	continued, err := s.ProcessLeaderProposal(ctx, leader, conv, missing, "owner", `{"leader_action":{"action":"dispatch_task","task":"修复截图中的按钮样式"}}`)
	if err != nil || continued.TaskID == 0 {
		t.Fatalf("previous screenshot=%+v err=%v", continued, err)
	}
	item, _ = s.Store.GetAgentTaskQueueItem(ctx, continued.TaskID)
	if !strings.Contains(item.Question, imagePath) {
		t.Fatalf("lost previous screenshot: %q", item.Question)
	}
}

func TestLeaderCannotInventAbsentContextOrReuseItForInterruption(t *testing.T) {
	ctx := context.Background()
	s, leader, conv := leaderChatFixture(t)
	worker, _ := s.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex"})
	other, _ := s.Store.CreateAndActivateAgentConversation(ctx, leader, "other")
	_, _ = s.Store.InsertMessage(ctx, &store.Message{ConversationID: other.ID, Role: "user", Content: "请修复后台登录接口"})
	msg, _ := s.Store.InsertMessage(ctx, &store.Message{ConversationID: conv, Role: "user", Content: "修复一下"})
	if _, err := s.ProcessLeaderProposal(ctx, leader, conv, msg, "owner", `{"leader_action":{"action":"dispatch_task","task":"修复后台登录接口"}}`); err == nil || !strings.Contains(err.Error(), "无法确定具体改动") {
		t.Fatalf("absent context err=%v", err)
	}
	_, _ = s.Store.InsertMessage(ctx, &store.Message{ConversationID: conv, Role: "user", Content: "今天天气怎么样？"})
	vague, _ := s.Store.InsertMessage(ctx, &store.Message{ConversationID: conv, Role: "user", Content: "修复一下"})
	if _, err := s.ProcessLeaderProposal(ctx, leader, conv, vague, "owner", `{"leader_action":{"action":"dispatch_task","task":"修复天气问题"}}`); err == nil {
		t.Fatal("unrelated small talk is not executable task evidence")
	}
	_, _ = s.Store.InsertMessage(ctx, &store.Message{ConversationID: conv, Role: "user", Content: "打断小X当前任务"})
	next, _ := s.Store.InsertMessage(ctx, &store.Message{ConversationID: conv, Role: "user", Content: "这个"})
	if _, err := s.ProcessLeaderProposal(ctx, leader, conv, next, "owner", `{"leader_action":{"action":"pause_current","agent_id":`+strconv.FormatInt(worker, 10)+`}}`); err == nil {
		t.Fatal("previous user authorization must not enable a sensitive operation")
	}
	items, _ := s.Store.ListAgentTaskQueue(ctx, worker, 0)
	if len(items) != 0 {
		t.Fatalf("unexpected queue item: %+v", items)
	}
}

func TestLeaderUnverifiedReplyBecomesFailure(t *testing.T) {
	for _, tc := range []struct {
		question, reply string
		image           bool
		wantStage       string
	}{
		{"那你给我修复一下", "我马上处理", false, "failed"},
		{"这个。", "我来看看", true, "failed"},
		{"你好", "已安排给小X", false, "failed"},
		{"你好", "你好，有什么可以帮你？", false, "done"},
	} {
		text, stage := leaderNoProposalReply(tc.question, tc.image, tc.reply)
		if stage != tc.wantStage || stage == "failed" && !strings.HasPrefix(text, "未执行") {
			t.Fatalf("%q => %q/%q", tc.question, text, stage)
		}
	}
	if _, ok := leaderActionContext("那你给我修复一下"); !ok {
		t.Fatal("follow-up must request a structured proposal in the existing model turn")
	}
}
