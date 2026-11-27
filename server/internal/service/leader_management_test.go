package service

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"atolla/server/internal/store"
)

func TestLeaderManagementActionsAreBoundToMessageAndIdempotent(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "management.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	svc := &Service{Store: st}
	message := func(text string) int64 {
		id, err := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: text})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	createMsg := message("创建一个数字人叫小芽，岗位前端")
	create := `{"leader_action":{"action":"create_agent","name":"小芽","role":"前端","engine":"codex"}}`
	result, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, createMsg, "owner", create)
	if err != nil || result.AgentID <= 0 || result.AgentID == leader {
		t.Fatalf("create: %+v %v", result, err)
	}
	agentID := result.AgentID
	if again, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, createMsg, "owner", create); err != nil || again.AgentID != agentID {
		t.Fatalf("duplicate create: %+v %v", again, err)
	}
	created, err := st.GetManagedAgent(ctx, agentID)
	if err != nil || created == nil || created.AllowWrite || created.AllowNetwork || created.AllowRm || created.AllowBrowser {
		t.Fatalf("unsafe default permissions: %+v %v", created, err)
	}
	updateMsg := message("把小芽的提示词修改为：只处理前端页面")
	update := fmt.Sprintf(`{"leader_action":{"action":"update_prompt","agent_id":%d,"prompt":"只处理前端页面"}}`, agentID)
	if _, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, updateMsg, "owner", update); err != nil {
		t.Fatal(err)
	}
	created, _ = st.GetManagedAgent(ctx, agentID)
	if created.RulesPrompt != "只处理前端页面" {
		t.Fatalf("prompt: %q", created.RulesPrompt)
	}
	audit, _ := st.GetLeaderActionByMessage(ctx, updateMsg)
	if strings.Contains(audit.Payload, "只处理前端页面") {
		t.Fatal("prompt leaked to action payload")
	}
	if _, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, message("把小芽的提示词改一下"), "owner", update); err == nil {
		t.Fatal("unrequested prompt change accepted")
	}
	task, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskQueued, Question: "待做", Position: 1})
	cancelMsg := message(fmt.Sprintf("取消小芽的任务 #%d", task))
	cancel := fmt.Sprintf(`{"leader_action":{"action":"cancel_task","agent_id":%d,"task_id":%d}}`, agentID, task)
	if outcome, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, cancelMsg, "owner", cancel); err != nil || outcome.TaskID != task {
		t.Fatalf("cancel: %+v %v", outcome, err)
	}
	item, _ := st.GetAgentTaskQueueItem(ctx, task)
	if item.Status != store.TaskCancelled {
		t.Fatalf("task status: %s", item.Status)
	}
	if again, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, cancelMsg, "owner", cancel); err != nil || again.TaskID != task {
		t.Fatalf("duplicate cancel: %+v %v", again, err)
	}
}
