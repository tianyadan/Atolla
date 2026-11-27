package engineusage

import (
	"math"
	"testing"
)

func TestMapCursorResponseIncludesAdditionalUsageWindows(t *testing.T) {
	raw := []byte(`{
  "membershipType":"Pro",
  "individualUsage": {
    "plan": {"totalPercentUsed": 0.42, "autoPercentUsed": 0.18},
    "thirdPartyAPI": {"displayName":"第三方 API", "usedPercent":0.27},
    "grokBot": {"label":"Grok Bot", "totalPercentUsed":62}
  }
}`)

	mapped, err := MapCursorResponse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if mapped.Plan != "Pro" {
		t.Fatalf("plan=%q", mapped.Plan)
	}
	if len(mapped.Windows) != 4 {
		t.Fatalf("windows=%+v", mapped.Windows)
	}
	want := map[string]float64{"Auto": 0.18, "全部用量": 0.42, "第三方 API": 0.27, "Grok Bot": 62}
	for _, window := range mapped.Windows {
		if expected, ok := want[window.Label]; !ok || expected != window.UsedPercentExact {
			t.Fatalf("unexpected window=%+v", window)
		}
	}
}

func TestMapCursorResponseKeepsAutoAndTotalWithFractionalPercentages(t *testing.T) {
	raw := []byte(`{
  "membershipType":"pro",
  "billingCycleEnd":"2026-12-23T03:12:13.000Z",
  "individualUsage":{"plan":{
    "autoPercentUsed":0.08,
    "apiPercentUsed":0,
    "totalPercentUsed":0.07804878048780488
  }}
}`)

	mapped, err := MapCursorResponse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(mapped.Windows) != 2 {
		t.Fatalf("windows=%+v", mapped.Windows)
	}
	auto, total := mapped.Windows[0], mapped.Windows[1]
	if auto.Kind != "cursor_auto" || auto.UsedPercentExact != 0.08 {
		t.Fatalf("auto=%+v", auto)
	}
	if total.Kind != "cursor_total" || math.Abs(total.UsedPercentExact-0.07804878048780488) > 1e-12 {
		t.Fatalf("total=%+v", total)
	}
	if auto.UsedPercent != 0 || total.UsedPercent != 0 {
		t.Fatalf("compat percentages must stay rounded: auto=%+v total=%+v", auto, total)
	}
	if auto.ResetsAt == "" || total.ResetsAt != auto.ResetsAt {
		t.Fatalf("reset mismatch: auto=%+v total=%+v", auto, total)
	}
}
