package permission

import "testing"

func TestExtractNetworkHost(t *testing.T) {
	a := FromClaude("claude", 1, 2, "WebFetch", map[string]any{"url": "https://RestAPI.amap.com/v3/x"}, "/tmp")
	if got := ExtractNetworkHost(a); got != "restapi.amap.com" {
		t.Fatalf("got %q", got)
	}
	b := FromClaude("claude", 1, 2, "Bash", map[string]any{"command": `curl -s 'https://api.example.com/path'`}, "/tmp")
	if got := ExtractNetworkHost(b); got != "api.example.com" {
		t.Fatalf("bash got %q", got)
	}
}

// 工具名 / 纯命令词不得被当成 hostname（否则 AllowNetwork 会误放行全部 Cursor 工具）。
func TestExtractNetworkHostRejectsBareWords(t *testing.T) {
	for _, tool := range []string{"Shell", "StrReplace", "CallDynamicTool"} {
		a := FromClaude("cursor", 1, 2, tool, map[string]any{"command": "ls", "path": "/tmp/x"}, "/tmp")
		if got := ExtractNetworkHost(a); got != "" {
			t.Fatalf("%s: want empty host, got %q (action=%s cmd=%q)", tool, got, a.ActionType, a.Command)
		}
		if IsNetworkToolAction(a) {
			t.Fatalf("%s: must not be network tool action", tool)
		}
	}
	ls := FromClaude("claude", 1, 2, "Bash", map[string]any{"command": "ls"}, "/tmp")
	if got := ExtractNetworkHost(ls); got != "" {
		t.Fatalf("Bash ls: want empty host, got %q", got)
	}
}

func TestGatewayAllowsNetworkWhenAgentPolicyEnabled(t *testing.T) {
	g := NewGateway(nil, nil)
	a := FromClaude("claude", 1, 9, "WebFetch", map[string]any{"url": "https://new.example.com/x"}, "/tmp")
	pd := g.Evaluate(nil, a, EvaluateOpts{
		Policy: &AgentPolicy{AllowNetwork: true},
	})
	if pd.Decision != DecisionAllow || pd.RuleID != "agent_policy_network" {
		t.Fatalf("want allow when AllowNetwork, got %+v", pd)
	}
}
