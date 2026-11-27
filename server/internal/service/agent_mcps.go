package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"atolla/server/internal/agent"
	"atolla/server/internal/store"
)

type discoveredMCP struct {
	Name          string
	Engine        string
	Transport     string
	Scope         string
	SourceLabel   string
	SourceEnabled bool
	Definition    map[string]any
}

// AgentMCPView 是数字员工设置页所需的脱敏 MCP 信息。
type AgentMCPView struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Engine      string `json:"engine"`
	Transport   string `json:"transport"`
	Scope       string `json:"scope"`
	SourceLabel string `json:"source_label"`
	State       string `json:"state"`
	Enabled     bool   `json:"enabled"`
	Manageable  bool   `json:"manageable"`
}

func agentMCPKey(engine, name string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(engine) + "\x00" + strings.TrimSpace(name)))
	return hex.EncodeToString(sum[:12])
}

func agentMCPWorkspace(a *store.ManagedAgent, fallback string) string {
	if a != nil {
		if path := strings.TrimSpace(a.WorkspacePath); path != "" {
			return path
		}
		if path := strings.TrimSpace(a.PreferredWorkDir); path != "" {
			return path
		}
	}
	return strings.TrimSpace(fallback)
}

func (s *Service) discoverAgentMCPs(ctx context.Context, a *store.ManagedAgent) ([]discoveredMCP, error) {
	if a == nil {
		return nil, errors.New("数字员工不存在")
	}
	engine := store.RepairEngineName(a.Engine)
	workspace := agentMCPWorkspace(a, s.Cfg.WorkspaceRoot)
	switch engine {
	case "codex":
		return discoverCodexMCPs(ctx, store.ResolveEngineBin(a.Engine, a.BinPath))
	case "claude":
		return discoverJSONMCPs("claude", workspace)
	default:
		return discoverJSONMCPs("agent", workspace)
	}
}

func discoverCodexMCPs(ctx context.Context, bin string) ([]discoveredMCP, error) {
	if strings.TrimSpace(bin) == "" {
		bin = "codex"
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "mcp", "list", "--json")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("读取 Codex MCP 失败: %w", err)
	}
	var raw []struct {
		Name      string         `json:"name"`
		Enabled   bool           `json:"enabled"`
		Transport map[string]any `json:"transport"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("解析 Codex MCP 失败: %w", err)
	}
	items := make([]discoveredMCP, 0, len(raw))
	for _, item := range raw {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		transport, _ := item.Transport["type"].(string)
		if strings.TrimSpace(transport) == "" {
			transport = "stdio"
		}
		items = append(items, discoveredMCP{
			Name: name, Engine: "codex", Transport: transport, Scope: "user",
			SourceLabel: "Codex 用户配置", SourceEnabled: item.Enabled,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

func discoverJSONMCPs(engine, workspace string) ([]discoveredMCP, error) {
	home, _ := os.UserHomeDir()
	type source struct {
		path, scope, label string
	}
	var sources []source
	if engine == "claude" {
		sources = append(sources, source{filepath.Join(home, ".claude.json"), "user", "Claude 用户配置"})
		if workspace != "" {
			sources = append(sources, source{filepath.Join(workspace, ".mcp.json"), "project", "Claude 项目配置"})
		}
	} else {
		sources = append(sources, source{filepath.Join(home, ".cursor", "mcp.json"), "user", "Cursor 用户配置"})
		if workspace != "" {
			sources = append(sources, source{filepath.Join(workspace, ".cursor", "mcp.json"), "project", "Cursor 项目配置"})
		}
	}
	merged := map[string]discoveredMCP{}
	for _, src := range sources {
		raw, err := os.ReadFile(src.path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		var root struct {
			MCPServers map[string]map[string]any `json:"mcpServers"`
		}
		if json.Unmarshal(raw, &root) != nil {
			continue
		}
		for name, definition := range root.MCPServers {
			name = strings.TrimSpace(name)
			if name == "" || definition == nil {
				continue
			}
			enabled := true
			if value, ok := definition["enabled"].(bool); ok {
				enabled = value
			}
			if value, ok := definition["disabled"].(bool); ok && value {
				enabled = false
			}
			transport, _ := definition["type"].(string)
			if strings.TrimSpace(transport) == "" {
				if _, ok := definition["url"]; ok {
					transport = "http"
				} else {
					transport = "stdio"
				}
			}
			merged[name] = discoveredMCP{
				Name: name, Engine: engine, Transport: transport, Scope: src.scope,
				SourceLabel: src.label, SourceEnabled: enabled, Definition: definition,
			}
		}
	}
	items := make([]discoveredMCP, 0, len(merged))
	for _, item := range merged {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

func policyMap(items []store.AgentMCPPolicy) map[string]string {
	out := make(map[string]string, len(items))
	for _, item := range items {
		out[item.MCPName] = item.State
	}
	return out
}

func effectiveMCPState(item discoveredMCP, policies map[string]string) string {
	if state := policies[item.Name]; state != "" {
		return state
	}
	if item.SourceEnabled {
		return store.AgentMCPStateEnabled
	}
	return store.AgentMCPStateDisabled
}

func (s *Service) ListAgentMCPs(ctx context.Context, agentID int64) ([]AgentMCPView, error) {
	a, err := s.Store.GetManagedAgent(ctx, agentID)
	if err != nil || a == nil {
		return nil, errors.New("数字员工不存在")
	}
	engine := store.RepairEngineName(a.Engine)
	discovered, err := s.discoverAgentMCPs(ctx, a)
	if err != nil {
		return nil, err
	}
	policies, err := s.Store.ListAgentMCPPolicies(ctx, agentID, engine)
	if err != nil {
		return nil, err
	}
	states := policyMap(policies)
	out := make([]AgentMCPView, 0, len(discovered))
	manageable := engine == "codex" || engine == "claude"
	for _, item := range discovered {
		state := effectiveMCPState(item, states)
		if state == store.AgentMCPStateRemoved {
			continue
		}
		out = append(out, AgentMCPView{
			Key: agentMCPKey(engine, item.Name), Name: item.Name, Engine: engine,
			Transport: item.Transport, Scope: item.Scope, SourceLabel: item.SourceLabel,
			State: state, Enabled: state == store.AgentMCPStateEnabled, Manageable: manageable,
		})
	}
	return out, nil
}

func (s *Service) SetAgentMCPEnabled(ctx context.Context, agentID int64, key string, enabled bool) error {
	return s.setAgentMCPStateByKey(ctx, agentID, key, map[bool]string{true: store.AgentMCPStateEnabled, false: store.AgentMCPStateDisabled}[enabled])
}

func (s *Service) RemoveAgentMCP(ctx context.Context, agentID int64, key string) error {
	return s.setAgentMCPStateByKey(ctx, agentID, key, store.AgentMCPStateRemoved)
}

func (s *Service) setAgentMCPStateByKey(ctx context.Context, agentID int64, key, state string) error {
	a, err := s.Store.GetManagedAgent(ctx, agentID)
	if err != nil || a == nil {
		return errors.New("数字员工不存在")
	}
	engine := store.RepairEngineName(a.Engine)
	if engine != "codex" && engine != "claude" {
		return errors.New("当前 Cursor CLI 不支持单次运行级 MCP 覆盖，暂不能按数字员工切换")
	}
	items, err := s.discoverAgentMCPs(ctx, a)
	if err != nil {
		return err
	}
	for _, item := range items {
		if agentMCPKey(engine, item.Name) == strings.TrimSpace(key) {
			return s.Store.SetAgentMCPPolicy(ctx, agentID, engine, item.Name, state)
		}
	}
	return errors.New("MCP 不存在或配置已变化")
}

// prepareAgentMCPRuntime 把 Agent 策略编译为 CLI 进程配置，不产生任何提示词。
func (s *Service) prepareAgentMCPRuntime(ctx context.Context, a *store.ManagedAgent, workspace string) (agent.MCPRuntimeConfig, error) {
	if a == nil {
		return agent.MCPRuntimeConfig{}, nil
	}
	engine := store.RepairEngineName(a.Engine)
	policies, err := s.Store.ListAgentMCPPolicies(ctx, a.ID, engine)
	if err != nil || len(policies) == 0 {
		return agent.MCPRuntimeConfig{}, err
	}
	states := policyMap(policies)
	if engine != "codex" && engine != "claude" {
		return agent.MCPRuntimeConfig{}, errors.New("当前 CLI 不支持单次运行级 MCP 覆盖")
	}
	discovered, err := s.discoverAgentMCPs(ctx, a)
	if err != nil {
		return agent.MCPRuntimeConfig{}, err
	}
	cfg := agent.MCPRuntimeConfig{}
	if engine == "codex" {
		discoveredNames := make(map[string]struct{}, len(discovered))
		for _, item := range discovered {
			discoveredNames[item.Name] = struct{}{}
		}
		for _, policy := range policies {
			if _, exists := discoveredNames[policy.MCPName]; !exists {
				continue
			}
			enabled := policy.State == store.AgentMCPStateEnabled
			cfg.CodexOverrides = append(cfg.CodexOverrides,
				"mcp_servers."+strconv.Quote(policy.MCPName)+".enabled="+strconv.FormatBool(enabled))
		}
	} else {
		definitions := map[string]map[string]any{}
		for _, item := range discovered {
			if effectiveMCPState(item, states) == store.AgentMCPStateEnabled && item.Definition != nil {
				definitions[item.Name] = runnableMCPDefinition(item.Definition)
			}
		}
		root := map[string]any{"mcpServers": definitions}
		payload, err := json.MarshalIndent(root, "", "  ")
		if err != nil {
			return cfg, err
		}
		home, _ := os.UserHomeDir()
		base := filepath.Join(home, ".atolla", "mcp", "agents", strconv.FormatInt(a.ID, 10))
		if engine == "claude" {
			path := filepath.Join(base, "claude.mcp.json")
			if err := writePrivateFile(path, payload); err != nil {
				return cfg, err
			}
			cfg.ClaudeConfig = path
		}
	}
	fingerprintPayload, _ := json.Marshal(struct {
		AgentID  int64
		Engine   string
		Policies []store.AgentMCPPolicy
	}{a.ID, engine, policies})
	sum := sha256.Sum256(fingerprintPayload)
	cfg.Fingerprint = hex.EncodeToString(sum[:])
	_ = workspace // 预留给后续项目级配置诊断；配置发现已使用 Agent 工作目录。
	return cfg, nil
}

func runnableMCPDefinition(source map[string]any) map[string]any {
	out := make(map[string]any, len(source))
	for key, value := range source {
		if key == "enabled" || key == "disabled" {
			continue
		}
		out[key] = value
	}
	return out
}

func writePrivateFile(path string, payload []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
