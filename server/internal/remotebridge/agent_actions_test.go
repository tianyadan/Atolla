package remotebridge

import (
	"context"
	"testing"

	"atolla/server/internal/store"
)

type stubRuntime struct {
	asked      bool
	agent      int64
	q          string
	stopOK     bool
	autoReview *bool
	approveAll *bool
	decideID   string
	decideBeh  string
	jevosPkg   string
	jevosChina bool
}

func (s *stubRuntime) AskManagedBackground(_ context.Context, agentID int64, question string, _ []ChatAtt, _ string) error {
	s.asked = true
	s.agent = agentID
	s.q = question
	return nil
}

func (s *stubRuntime) ListAgentTaskQueue(context.Context, int64) (any, error) {
	return map[string]any{}, nil
}
func (s *stubRuntime) EnqueueAgentTaskQueue(context.Context, int64, string, []ChatAtt) (any, error) {
	return map[string]any{}, nil
}
func (s *stubRuntime) InterruptAgentTaskQueue(context.Context, int64, string, []ChatAtt) (any, error) {
	return map[string]any{}, nil
}
func (s *stubRuntime) ContinueAndRunAgentTaskQueue(context.Context, int64) (any, error) {
	return map[string]any{"ok": true}, nil
}
func (s *stubRuntime) CancelAgentTaskQueue(context.Context, int64, int64) error { return nil }
func (s *stubRuntime) UpdateAgentTaskQueue(context.Context, int64, int64, string) error {
	return nil
}
func (s *stubRuntime) ClearAgentTaskQueueDone(context.Context, int64) error { return nil }
func (s *stubRuntime) AskSiriAgent(_ context.Context, question string) (any, error) {
	s.q = question
	return map[string]any{"answer": "reply", "conversation_id": int64(9), "reply_ms": 12}, nil
}

func (s *stubRuntime) SaveChatImageFromBytes(context.Context, []byte, string) (*ChatAtt, error) {
	return &ChatAtt{ID: "x", URL: "https://example.com/x.jpg", Mime: "image/jpeg", Name: "x.jpg"}, nil
}
func (s *stubRuntime) ReadChatImageBytes(context.Context, string) ([]byte, string, error) {
	return []byte("test-image"), "image/jpeg", nil
}

func (s *stubRuntime) StopManaged(agentID int64) bool {
	s.agent = agentID
	return s.stopOK
}

func (s *stubRuntime) SetAutoReview(_ context.Context, agentID int64, enabled bool) error {
	s.agent = agentID
	s.autoReview = &enabled
	return nil
}

func (s *stubRuntime) SetAutoApproveAll(_ context.Context, agentID int64, enabled bool) error {
	s.agent = agentID
	s.approveAll = &enabled
	return nil
}

func (s *stubRuntime) DecidePermission(requestID, behavior string) error {
	s.decideID = requestID
	s.decideBeh = behavior
	return nil
}

func (s *stubRuntime) ListAgentSkills(context.Context, int64) ([]store.AgentSkillView, error) {
	return nil, nil
}

func (s *stubRuntime) ListSkillStore(context.Context, string, string, string) ([]store.SkillCatalogItem, error) {
	return nil, nil
}

func (s *stubRuntime) InstallAgentSkill(context.Context, int64, string, string, []string) ([]store.AgentSkillView, error) {
	return nil, nil
}

func (s *stubRuntime) UninstallAgentSkill(context.Context, int64, string) ([]store.AgentSkillView, error) {
	return nil, nil
}

func (s *stubRuntime) JevosSettingsGet(bool) (any, error) { return map[string]any{}, nil }
func (s *stubRuntime) JevosSettingsInstall(pkg string, chinaMirror bool) (any, error) {
	s.jevosPkg = pkg
	s.jevosChina = chinaMirror
	return map[string]any{}, nil
}
func (s *stubRuntime) JevosSettingsSet(bool) (any, error)   { return map[string]any{}, nil }
func (s *stubRuntime) JevosSettingsUninstall() (any, error) { return map[string]any{}, nil }
func (s *stubRuntime) ListAgentLegacyMounts(context.Context, int64) ([]store.AgentLegacyMemoryMount, error) {
	return nil, nil
}
func (s *stubRuntime) SaveNotifyPrefs(context.Context, store.NotifyPrefs) error { return nil }
func (s *stubRuntime) GetNotifyPrefs(context.Context) (store.NotifyPrefs, error) {
	return store.NotifyPrefs{}, nil
}
func (s *stubRuntime) SendNotifyBarkOTP(context.Context) (int, error)               { return 600, nil }
func (s *stubRuntime) ConfirmNotifyBarkOTP(context.Context, string) error           { return nil }
func (s *stubRuntime) ListCLIHooks(context.Context) ([]store.CLIHookAdapter, error) { return nil, nil }
func (s *stubRuntime) DetectCLIHooks(context.Context) ([]store.CLIHookAdapter, error) {
	return nil, nil
}
func (s *stubRuntime) SetCLIHookEnabled(context.Context, string, bool) (*store.CLIHookAdapter, error) {
	return &store.CLIHookAdapter{}, nil
}
func (s *stubRuntime) RepairCLIHook(context.Context, string) (*store.CLIHookAdapter, error) {
	return &store.CLIHookAdapter{}, nil
}

func (s *stubRuntime) GetActiveTaskPlan(context.Context, int64) (any, error) { return nil, nil }
func (s *stubRuntime) ConfirmTaskPlan(context.Context, int64, string, any) (any, error) {
	return map[string]any{"ok": true}, nil
}
func (s *stubRuntime) RejectTaskPlan(context.Context, int64, string) error { return nil }
func (s *stubRuntime) AbortTaskPlan(context.Context, int64, string) error  { return nil }
func (s *stubRuntime) ResumeTaskPlan(context.Context, int64, string) error { return nil }

func TestHandleAgentAskAccepts(t *testing.T) {
	rt := &stubRuntime{}
	ec := &ExecContext{
		Context: context.Background(),
		Payload: map[string]interface{}{"agent_id": "42", "question": "hello"},
		Runtime: rt,
	}
	body, err := handleAgentAsk(ec)
	if err != nil {
		t.Fatal(err)
	}
	m := body.(map[string]any)
	if m["accepted"] != true || !rt.asked || rt.agent != 42 || rt.q != "hello" {
		t.Fatalf("unexpected: body=%v rt=%+v", body, rt)
	}
}

func TestHandleAgentAskRequiresRuntime(t *testing.T) {
	_, err := handleAgentAsk(&ExecContext{
		Payload: map[string]interface{}{"agent_id": "1", "question": "x"},
	})
	if err == nil {
		t.Fatal("expected error without runtime")
	}
}

func TestHandleSiriAgentAsk(t *testing.T) {
	rt := &stubRuntime{}
	body, err := handleSiriAgentAsk(&ExecContext{
		Context: context.Background(),
		Payload: map[string]interface{}{"question": "  今天有什么安排？  "},
		Runtime: rt,
	})
	if err != nil {
		t.Fatal(err)
	}
	result := body.(map[string]any)
	if rt.q != "今天有什么安排？" || result["answer"] != "reply" {
		t.Fatalf("unexpected body=%v question=%q", body, rt.q)
	}
}

func TestHandleSiriAgentAskRequiresQuestion(t *testing.T) {
	_, err := handleSiriAgentAsk(&ExecContext{
		Context: context.Background(),
		Payload: map[string]interface{}{"question": "  "},
		Runtime: &stubRuntime{},
	})
	if err == nil {
		t.Fatal("expected question validation error")
	}
}

func TestHandleJevosSettingsInstallPassesChinaMirror(t *testing.T) {
	rt := &stubRuntime{}
	_, err := handleJevosSettingsInstall(&ExecContext{
		Payload: map[string]interface{}{"package_id": "macos-arm64", "china_mirror": true},
		Runtime: rt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rt.jevosPkg != "macos-arm64" || !rt.jevosChina {
		t.Fatalf("unexpected install options: pkg=%q china=%v", rt.jevosPkg, rt.jevosChina)
	}
}

func TestHandleAgentStop(t *testing.T) {
	rt := &stubRuntime{stopOK: true}
	body, err := handleAgentStop(&ExecContext{
		Payload: map[string]interface{}{"agent_id": float64(7)},
		Runtime: rt,
	})
	if err != nil {
		t.Fatal(err)
	}
	m := body.(map[string]any)
	if m["stopped"] != true || rt.agent != 7 {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestHandleAgentSetAutoReview(t *testing.T) {
	rt := &stubRuntime{}
	body, err := handleAgentSetAutoReview(&ExecContext{
		Context: context.Background(),
		Payload: map[string]interface{}{"agent_id": "3", "enabled": true},
		Runtime: rt,
	})
	if err != nil {
		t.Fatal(err)
	}
	m := body.(map[string]any)
	if m["enabled"] != true || rt.agent != 3 || rt.autoReview == nil || !*rt.autoReview {
		t.Fatalf("unexpected: %v rt=%+v", body, rt)
	}
}

func TestHandleAgentSetAutoApproveAll(t *testing.T) {
	rt := &stubRuntime{}
	_, err := handleAgentSetAutoApproveAll(&ExecContext{
		Context: context.Background(),
		Payload: map[string]interface{}{"agent_id": "4", "enabled": false},
		Runtime: rt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rt.approveAll == nil || *rt.approveAll {
		t.Fatalf("expected false, got %+v", rt.approveAll)
	}
}

func TestHandlePermissionDecide(t *testing.T) {
	rt := &stubRuntime{}
	body, err := handlePermissionDecide(&ExecContext{
		Payload: map[string]interface{}{"request_id": "abc", "behavior": "allow_session"},
		Runtime: rt,
	})
	if err != nil {
		t.Fatal(err)
	}
	m := body.(map[string]any)
	if m["ok"] != true || rt.decideID != "abc" || rt.decideBeh != "allow_session" {
		t.Fatalf("unexpected: %v rt=%+v", body, rt)
	}
}
