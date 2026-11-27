package main

import (
	"strings"
	"testing"
)

func TestNormalizeEventRedactsAndMarksManagedRun(t *testing.T) {
	t.Setenv("ATOLLA_MANAGED_RUN", "1")
	t.Setenv("ATOLLA_RUN_ID", "run-7")
	event := normalizeEvent("codex", "stop", []byte(`{"session_id":"s1","cwd":"/tmp/project","last_assistant_message":"  done   now  "}`))
	if event.Provider != "codex" || event.SessionID != "s1" || event.Summary != "done now" || !event.ManagedByAtolla || event.RunID != "run-7" {
		t.Fatalf("unexpected event: %+v", event)
	}
	if !strings.HasPrefix(event.EventID, "codex:") {
		t.Fatalf("event id=%q", event.EventID)
	}
}

func TestNormalizeEventDoesNotExposeLongSummary(t *testing.T) {
	message := strings.Repeat("长", 220)
	event := normalizeEvent("claude", "stop", []byte(`{"summary":"`+message+`"}`))
	if len([]rune(event.Summary)) != 181 || !strings.HasSuffix(event.Summary, "…") {
		t.Fatalf("summary was not bounded: %d", len([]rune(event.Summary)))
	}
}

func TestLoopbackURL(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1:8080", "http://localhost:8080", "http://[::1]:8080"} {
		if !isLoopbackURL(raw) {
			t.Fatalf("want loopback: %s", raw)
		}
	}
	if isLoopbackURL("https://example.com") || isLoopbackURL("http://192.168.1.8:8080") {
		t.Fatal("non-loopback accepted")
	}
}
