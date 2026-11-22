package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestProfileTokenUsageMonthStatsFiltersEngineAndIgnoresProcessingRuns(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "profile-token-usage.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.db.Close() })

	rows := []struct {
		id       int
		engine   string
		status   string
		duration int
		tokens   int
		started  string
	}{
		{1, "codex", AgentAskStatusCompleted, 62_000, 12_000, "2026-11-03 08:15:00"},
		{2, "codex", AgentAskStatusFailed, 125_000, 8_000, "2026-11-18 23:42:00"},
		{3, "claude", AgentAskStatusCompleted, 300_000, 40_000, "2026-11-20 07:00:00"},
		{4, "codex", AgentAskStatusProcessing, 900_000, 0, "2026-11-21 01:10:00"},
	}
	for _, item := range rows {
		if _, err := st.db.ExecContext(ctx, `
			INSERT INTO agent_ask_logs
			  (id, agent_id, engine, status, duration_ms, total_tokens, started_at)
			VALUES (?,?,?,?,?,?,?)`, item.id, 1, item.engine, item.status, item.duration, item.tokens, item.started); err != nil {
			t.Fatalf("insert ask log: %v", err)
		}
		if item.status != AgentAskStatusProcessing {
			if _, err := st.db.ExecContext(ctx, `
				INSERT INTO agent_token_usage_records
				  (ask_log_id, usage_date, engine, total_tokens)
				VALUES (?,?,?,?)`, item.id, item.started[:10], item.engine, item.tokens); err != nil {
				t.Fatalf("insert usage: %v", err)
			}
		}
	}

	from := time.Date(2026, time.November, 1, 0, 0, 0, 0, time.Local)
	to := from.AddDate(0, 1, 0)
	got, err := st.ProfileTokenUsageMonthStats(ctx, from, to, "codex")
	if err != nil {
		t.Fatalf("month stats: %v", err)
	}
	if got.MonthTotalTokens != 20_000 || got.LongestTaskMs != 125_000 {
		t.Fatalf("unexpected totals: %+v", got)
	}
	if got.EarliestWorkTime != "08:15" || got.LatestWorkTime != "23:42" {
		t.Fatalf("unexpected work times: %+v", got)
	}
}
