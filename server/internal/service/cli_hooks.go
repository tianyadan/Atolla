package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"atolla/server/internal/clihooks"
	"atolla/server/internal/notify"
	"atolla/server/internal/store"
)

var errCLIHookUnavailable = errors.New("CLI Hook 管理器不可用")

// ListCLIHooks 返回全部受支持 CLI 的检测和启用状态。
func (s *Service) ListCLIHooks(ctx context.Context) ([]store.CLIHookAdapter, error) {
	if s == nil || s.CLIHooks == nil {
		return nil, errCLIHookUnavailable
	}
	return s.CLIHooks.List(ctx)
}

// DetectCLIHooks 重新检测本机 CLI 与 Hook 注册状态。
func (s *Service) DetectCLIHooks(ctx context.Context) ([]store.CLIHookAdapter, error) {
	if s == nil || s.CLIHooks == nil {
		return nil, errCLIHookUnavailable
	}
	return s.CLIHooks.DetectAll(ctx)
}

// SetCLIHookEnabled 开启或关闭一个 CLI 的 Atolla Hook 项。
func (s *Service) SetCLIHookEnabled(ctx context.Context, provider string, enabled bool) (*store.CLIHookAdapter, error) {
	if s == nil || s.CLIHooks == nil {
		return nil, errCLIHookUnavailable
	}
	return s.CLIHooks.SetEnabled(ctx, provider, enabled)
}

// RepairCLIHook 对已启用 provider 重新执行安全合并。
func (s *Service) RepairCLIHook(ctx context.Context, provider string) (*store.CLIHookAdapter, error) {
	if s == nil || s.CLIHooks == nil || s.Store == nil {
		return nil, errCLIHookUnavailable
	}
	current, err := s.Store.GetCLIHookAdapter(ctx, provider)
	if err != nil || current == nil || !current.Enabled {
		return nil, errors.New("请先开启该 CLI 通知")
	}
	return s.CLIHooks.SetEnabled(ctx, provider, true)
}

// HandleCLIHookEvent 校验、持久化去重并按通知偏好发送外部 CLI 完成通知。
func (s *Service) HandleCLIHookEvent(ctx context.Context, event clihooks.Event) (string, error) {
	if s == nil || s.Store == nil || s.CLIHooks == nil {
		return "unavailable", errCLIHookUnavailable
	}
	event.EventID = strings.TrimSpace(event.EventID)
	event.Provider = strings.TrimSpace(event.Provider)
	event.Status = strings.ToLower(strings.TrimSpace(event.Status))
	if event.EventID == "" || len(event.EventID) > 191 || !knownCLIProvider(event.Provider) {
		return "invalid", errors.New("CLI Hook 事件无效")
	}
	if event.Event != "run.completed" || (event.Status != "success" && event.Status != "failed" && event.Status != "cancelled") {
		return "ignored", nil
	}
	if event.OccurredAt.IsZero() {
		event.OccurredAt = time.Now()
	}
	claimed, err := s.Store.ClaimCLIHookEvent(ctx, event.EventID, event.Provider, event.Event, event.Status)
	if err != nil {
		return "failed", err
	}
	if !claimed {
		return "deduped", nil
	}
	_ = s.Store.TouchCLIHookEvent(ctx, event.Provider, event.OccurredAt)
	finish := func(result string) (string, error) {
		_ = s.Store.FinishCLIHookEvent(ctx, event.EventID, result)
		return result, nil
	}
	if event.ManagedByAtolla {
		return finish("managed_suppressed")
	}
	adapter, err := s.Store.GetCLIHookAdapter(ctx, event.Provider)
	if err != nil || adapter == nil || !adapter.Enabled || adapter.CapabilityStatus != clihooks.CapabilityHealthy {
		return finish("adapter_disabled")
	}
	prefs, err := s.Store.GetNotifyPrefs(ctx)
	if err != nil {
		return "failed", err
	}
	if !prefs.BarkVerified || !prefs.CLICompleted || s.Notify == nil {
		return finish("preference_disabled")
	}
	project := filepath.Base(strings.TrimSpace(event.CWD))
	if project == "." || project == string(filepath.Separator) || project == "" {
		project = "本机任务"
	}
	summary := strings.TrimSpace(event.Summary)
	if summary == "" {
		summary = "Agent CLI 已结束本轮任务"
	}
	title := cliProviderName(event.Provider) + " · 任务完成"
	if event.Status != "success" {
		title = cliProviderName(event.Provider) + " · 任务未完成"
	}
	ok := s.Notify.Push(notify.Card{
		DedupeKey: "cli:" + event.EventID,
		Title:     title, Body: project + "\n" + summary,
		Icon: s.barkAppIconURL(), Group: "Atolla CLI",
	})
	if !ok {
		return finish("notify_failed")
	}
	return finish("notified")
}

func knownCLIProvider(provider string) bool {
	for _, item := range clihooks.Providers() {
		if item == provider {
			return true
		}
	}
	return false
}

func cliProviderName(provider string) string {
	switch provider {
	case "codex":
		return "Codex"
	case "claude":
		return "Claude Code"
	case "cursor-agent":
		return "Cursor Agent"
	default:
		return "Agent CLI"
	}
}
