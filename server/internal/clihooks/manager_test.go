package clihooks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"atolla/server/internal/store"
)

func testManager(t *testing.T) *Manager {
	t.Helper()
	home := t.TempDir()
	bridge := filepath.Join(home, "atolla-cli-hook")
	if err := os.WriteFile(bridge, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(home, "atolla.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.SQLDB().Close() })
	m := NewManager(st, home, bridge, "http://127.0.0.1:8080")
	m.lookPath = func(name string) (string, error) { return "/usr/local/bin/" + name, nil }
	m.command = func(context.Context, string, ...string) ([]byte, error) { return []byte("1.2.3"), nil }
	return m
}

func TestSetEnabledPreservesExistingHooksAndIsIdempotent(t *testing.T) {
	m := testManager(t)
	path := filepath.Join(m.home(), ".codex", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := `{"description":"keep","hooks":{"Stop":[{"hooks":[{"type":"command","command":"/usr/bin/existing"}]}]}}`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetEnabled(context.Background(), "codex", true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetEnabled(context.Background(), "codex", true); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "/usr/bin/existing") || strings.Count(string(raw), "--provider codex") != 1 {
		t.Fatalf("unexpected merged config: %s", raw)
	}
	var root map[string]interface{}
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	if root["description"] != "keep" {
		t.Fatal("unknown field was not preserved")
	}
}

func TestDisableRemovesOnlyManagedHook(t *testing.T) {
	m := testManager(t)
	if _, err := m.SetEnabled(context.Background(), "claude", true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(m.home(), ".claude", "settings.json")
	var root map[string]interface{}
	raw, _ := os.ReadFile(path)
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	hooks := root["hooks"].(map[string]interface{})
	stop := hooks["Stop"].([]interface{})
	stop = append(stop, map[string]interface{}{"hooks": []interface{}{map[string]interface{}{"type": "command", "command": "/keep/me"}}})
	hooks["Stop"] = stop
	out, _ := json.Marshal(root)
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetEnabled(context.Background(), "claude", false); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), "--provider claude") || !strings.Contains(string(raw), "/keep/me") {
		t.Fatalf("unexpected disabled config: %s", raw)
	}
}

func TestInvalidJSONIsNeverOverwritten(t *testing.T) {
	m := testManager(t)
	path := filepath.Join(m.home(), ".cursor", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetEnabled(context.Background(), "cursor-agent", true); err == nil {
		t.Fatal("expected invalid JSON error")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "{invalid" {
		t.Fatalf("invalid config was overwritten: %q", raw)
	}
}
