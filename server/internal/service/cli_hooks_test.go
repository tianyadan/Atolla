package service

import (
	"context"
	"testing"
	"time"

	"atolla/server/internal/clihooks"
	"atolla/server/internal/store"
)

func TestHandleCLIHookEventSuppressesManagedRunAndDedupes(t *testing.T) {
	st := openNotifyPrefsTestStore(t)
	now := time.Now()
	if err := st.SaveCLIHookAdapter(context.Background(), store.CLIHookAdapter{
		Provider: "codex", Enabled: true, Detected: true,
		CapabilityStatus: clihooks.CapabilityHealthy, LastCheckAt: &now,
	}); err != nil {
		t.Fatal(err)
	}
	s := &Service{Store: st, CLIHooks: clihooks.NewManager(st, t.TempDir(), "", "")}
	event := clihooks.Event{
		EventID: "codex:event-1", Provider: "codex", Event: "run.completed",
		Status: "success", ManagedByAtolla: true, OccurredAt: now,
	}
	got, err := s.HandleCLIHookEvent(context.Background(), event)
	if err != nil || got != "managed_suppressed" {
		t.Fatalf("got=%q err=%v", got, err)
	}
	got, err = s.HandleCLIHookEvent(context.Background(), event)
	if err != nil || got != "deduped" {
		t.Fatalf("duplicate got=%q err=%v", got, err)
	}
}

func TestHandleCLIHookEventHonorsGlobalPreference(t *testing.T) {
	st := openNotifyPrefsTestStore(t)
	now := time.Now()
	if err := st.SaveCLIHookAdapter(context.Background(), store.CLIHookAdapter{
		Provider: "claude", Enabled: true, Detected: true,
		CapabilityStatus: clihooks.CapabilityHealthy, LastCheckAt: &now,
	}); err != nil {
		t.Fatal(err)
	}
	s := &Service{Store: st, CLIHooks: clihooks.NewManager(st, t.TempDir(), "", "")}
	got, err := s.HandleCLIHookEvent(context.Background(), clihooks.Event{
		EventID: "claude:event-1", Provider: "claude", Event: "run.completed",
		Status: "success", OccurredAt: now,
	})
	if err != nil || got != "preference_disabled" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}
