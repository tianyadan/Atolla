package handler

import (
	"strings"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"atolla/server/internal/store"
)

func TestAdminAgentTaskQueueManualResumeRequiresExplicitConfirmation(t *testing.T) {
	router, st, token := newManagedAgentAPITest(t)
	ctx := t.Context()
	agentID, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	a, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskExecuting, Question: "A", Position: 1})
	if err := st.BeginLeaderPreempt(ctx, agentID, a); err != nil { t.Fatal(err) }
	b, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskQueued, Question: "B", Position: 2})
	if err := st.CommitLeaderPreempt(ctx, agentID, a, b); err != nil { t.Fatal(err) }
	if err := st.FailLeaderProgress(ctx, a, "no evidence"); err != nil { t.Fatal(err) }
	post := func(id int64, body string, auth bool) int {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/admin/agents/%d/task-queue/%d/resume-from-history", id, a), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth { req.Header.Set("Authorization", "Bearer "+token) }
		router.ServeHTTP(w, req)
		return w.Code
	}
	if code := post(agentID, `{"confirm":true}`, false); code != http.StatusUnauthorized { t.Fatalf("unauthorized %d", code) }
	if code := post(agentID, `{"confirm":false}`, true); code != http.StatusBadRequest { t.Fatalf("not confirmed %d", code) }
	if code := post(agentID+1, `{"confirm":true}`, true); code != http.StatusConflict { t.Fatalf("cross-agent %d", code) }
	if code := post(agentID, `{"confirm":true}`, true); code != http.StatusOK { t.Fatalf("confirmed %d", code) }
	if code := post(agentID, `{"confirm":true}`, true); code != http.StatusConflict { t.Fatalf("replay %d", code) }
}

func TestAdminAgentTaskQueueNextAuthOwnershipAndState(t *testing.T) {
	router, st, token := newManagedAgentAPITest(t)
	ctx := t.Context()
	owner, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "owner", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "other", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: owner, Status: store.TaskQueued, Question: "待做", Position: 1})
	if err != nil {
		t.Fatal(err)
	}
	post := func(agentID int64, authorization bool) int {
		t.Helper()
		path := fmt.Sprintf("/api/admin/agents/%d/task-queue/%d/next", agentID, id)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, nil)
		if authorization {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		router.ServeHTTP(w, req)
		return w.Code
	}
	if got := post(owner, false); got != http.StatusUnauthorized {
		t.Fatalf("unauthorized=%d", got)
	}
	if got := post(other, true); got != http.StatusBadRequest {
		t.Fatalf("cross-agent=%d", got)
	}
	if got := post(owner, true); got != http.StatusOK {
		t.Fatalf("prioritize=%d", got)
	}
	item, err := st.GetAgentTaskQueueItem(ctx, id)
	if err != nil || item == nil || item.PauseRank == nil || item.Status != store.TaskQueued {
		t.Fatalf("item=%+v err=%v", item, err)
	}
	if ok, err := st.CancelAgentTask(ctx, owner, id); !ok || err != nil {
		t.Fatalf("cancel=%v err=%v", ok, err)
	}
	if got := post(owner, true); got != http.StatusBadRequest {
		t.Fatalf("terminal task=%d", got)
	}
}
