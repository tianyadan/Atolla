// Package clihooks 管理外部 Agent CLI 的完成 Hook，并把事件统一交给 Atolla。
package clihooks

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"atolla/server/internal/store"
)

const (
	CapabilityAvailable      = "available"
	CapabilityHealthy        = "healthy"
	CapabilityNeedsAttention = "needs_attention"
	CapabilityUnsupported    = "unsupported"
)

// Event 是各 CLI Stop Hook 的统一事件。
type Event struct {
	EventID         string    `json:"event_id"`
	Provider        string    `json:"provider"`
	Event           string    `json:"event"`
	SessionID       string    `json:"session_id"`
	RunID           string    `json:"run_id,omitempty"`
	CWD             string    `json:"cwd,omitempty"`
	Status          string    `json:"status"`
	Summary         string    `json:"summary,omitempty"`
	DurationMS      int64     `json:"duration_ms,omitempty"`
	OccurredAt      time.Time `json:"occurred_at"`
	ManagedByAtolla bool      `json:"managed_by_atolla"`
	SchemaVersion   string    `json:"raw_schema_version,omitempty"`
}

// Manager 负责检测、配置合并与状态持久化。
type Manager struct {
	Store      *store.Store
	HomeDir    string
	BridgePath string
	BackendURL string
	lookPath   func(string) (string, error)
	command    func(context.Context, string, ...string) ([]byte, error)
}

type providerSpec struct {
	ID         string
	Binaries   []string
	ConfigPath string
	EventName  string
	Nested     bool
}

var providerSpecs = []providerSpec{
	{ID: "codex", Binaries: []string{"codex"}, ConfigPath: ".codex/hooks.json", EventName: "Stop", Nested: true},
	{ID: "claude", Binaries: []string{"claude"}, ConfigPath: ".claude/settings.json", EventName: "Stop", Nested: true},
	{ID: "cursor-agent", Binaries: []string{"agent", "cursor-agent"}, ConfigPath: ".cursor/hooks.json", EventName: "stop", Nested: false},
}

// NewManager 创建 CLI Hook 管理器。
func NewManager(st *store.Store, homeDir, bridgePath, backendURL string) *Manager {
	return &Manager{
		Store: st, HomeDir: strings.TrimSpace(homeDir), BridgePath: strings.TrimSpace(bridgePath),
		BackendURL: strings.TrimRight(strings.TrimSpace(backendURL), "/"),
		lookPath:   exec.LookPath,
		command: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
	}
}

// Providers 返回稳定的 provider 顺序。
func Providers() []string {
	out := make([]string, 0, len(providerSpecs))
	for _, spec := range providerSpecs {
		out = append(out, spec.ID)
	}
	return out
}

func (m *Manager) spec(provider string) (providerSpec, bool) {
	for _, spec := range providerSpecs {
		if spec.ID == strings.TrimSpace(provider) {
			return spec, true
		}
	}
	return providerSpec{}, false
}

func (m *Manager) home() string {
	if m != nil && m.HomeDir != "" {
		return m.HomeDir
	}
	home, _ := os.UserHomeDir()
	return home
}

func (m *Manager) tokenPath() string {
	return filepath.Join(m.home(), ".atolla", "cli-hooks", "token")
}

// EnsureToken 创建仅供本机 Bridge 使用的随机令牌。
func (m *Manager) EnsureToken() (string, error) {
	path := m.tokenPath()
	if raw, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(raw)) != "" {
		return strings.TrimSpace(string(raw)), nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return "", err
	}
	return token, nil
}

// ValidateToken 校验 Bridge 的本机安装令牌。
func (m *Manager) ValidateToken(got string) bool {
	want, err := os.ReadFile(m.tokenPath())
	if err != nil {
		return false
	}
	a := sha256.Sum256([]byte(strings.TrimSpace(got)))
	b := sha256.Sum256([]byte(strings.TrimSpace(string(want))))
	return a == b && strings.TrimSpace(got) != ""
}

// DetectAll 检测并保存所有支持的 CLI 状态。
func (m *Manager) DetectAll(ctx context.Context) ([]store.CLIHookAdapter, error) {
	if m == nil || m.Store == nil {
		return nil, errors.New("CLI Hook 管理器不可用")
	}
	for _, spec := range providerSpecs {
		if _, err := m.detectOne(ctx, spec); err != nil {
			return nil, err
		}
	}
	return m.List(ctx)
}

func (m *Manager) detectOne(ctx context.Context, spec providerSpec) (store.CLIHookAdapter, error) {
	now := time.Now()
	item := store.CLIHookAdapter{Provider: spec.ID, CapabilityStatus: CapabilityUnsupported, ConfigPath: filepath.Join(m.home(), spec.ConfigPath), LastCheckAt: &now}
	if old, err := m.Store.GetCLIHookAdapter(ctx, spec.ID); err == nil && old != nil {
		item.Enabled = old.Enabled
		item.LastEventAt = old.LastEventAt
	}
	var bin string
	for _, candidate := range spec.Binaries {
		if found, err := m.lookPath(candidate); err == nil {
			bin = found
			break
		}
	}
	if bin == "" {
		item.LastError = "未检测到 CLI"
		return item, m.Store.SaveCLIHookAdapter(ctx, item)
	}
	item.Detected = true
	versionCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	out, _ := m.command(versionCtx, bin, "--version")
	cancel()
	item.CLIVersion = truncate(strings.TrimSpace(string(out)), 128)
	bridgeInfo, bridgeErr := os.Stat(strings.TrimSpace(m.BridgePath))
	if strings.TrimSpace(m.BridgePath) == "" || bridgeErr != nil || bridgeInfo.IsDir() || bridgeInfo.Mode().Perm()&0o111 == 0 {
		item.LastError = "Atolla CLI Hook Bridge 未安装"
		return item, m.Store.SaveCLIHookAdapter(ctx, item)
	}
	item.CapabilityStatus = CapabilityAvailable
	installed, hash, inspectErr := m.inspect(spec)
	item.ManagedEntryHash = hash
	if inspectErr != nil {
		item.CapabilityStatus = CapabilityNeedsAttention
		item.LastError = inspectErr.Error()
	} else if item.Enabled && installed {
		item.CapabilityStatus = CapabilityHealthy
	} else if item.Enabled && !installed {
		item.CapabilityStatus = CapabilityNeedsAttention
		item.LastError = "Atolla Hook 注册项缺失"
	}
	return item, m.Store.SaveCLIHookAdapter(ctx, item)
}

// List 返回三个固定 provider；首次调用会自动检测。
func (m *Manager) List(ctx context.Context) ([]store.CLIHookAdapter, error) {
	items, err := m.Store.ListCLIHookAdapters(ctx)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return m.DetectAll(ctx)
	}
	byID := make(map[string]store.CLIHookAdapter, len(items))
	for _, item := range items {
		byID[item.Provider] = item
	}
	out := make([]store.CLIHookAdapter, 0, len(providerSpecs))
	for _, spec := range providerSpecs {
		if item, ok := byID[spec.ID]; ok {
			out = append(out, item)
		}
	}
	return out, nil
}

// SetEnabled 安装或停用 Atolla 自己的 Hook 注册项。
func (m *Manager) SetEnabled(ctx context.Context, provider string, enabled bool) (*store.CLIHookAdapter, error) {
	spec, ok := m.spec(provider)
	if !ok {
		return nil, errors.New("不支持的 CLI provider")
	}
	item, err := m.detectOne(ctx, spec)
	if err != nil {
		return nil, err
	}
	if enabled && (!item.Detected || item.CapabilityStatus == CapabilityUnsupported) {
		return nil, errors.New(item.LastError)
	}
	if enabled {
		if _, err := m.EnsureToken(); err != nil {
			return nil, err
		}
		err = m.mergeConfig(spec, true)
	} else {
		err = m.mergeConfig(spec, false)
	}
	item.Enabled = enabled
	item.LastError = ""
	if err != nil {
		item.CapabilityStatus = CapabilityNeedsAttention
		item.LastError = err.Error()
	} else if enabled {
		item.CapabilityStatus = CapabilityHealthy
	} else if item.Detected {
		item.CapabilityStatus = CapabilityAvailable
	}
	_, hash, _ := m.inspect(spec)
	item.ManagedEntryHash = hash
	now := time.Now()
	item.LastCheckAt = &now
	if saveErr := m.Store.SaveCLIHookAdapter(ctx, item); saveErr != nil {
		return nil, saveErr
	}
	if err != nil {
		return &item, err
	}
	return &item, nil
}

// Reconcile 恢复已开启但被 CLI 升级清掉的 Atolla Hook 项。
func (m *Manager) Reconcile(ctx context.Context) {
	items, err := m.DetectAll(ctx)
	if err != nil {
		return
	}
	for _, item := range items {
		if item.Enabled && item.CapabilityStatus == CapabilityNeedsAttention {
			_, _ = m.SetEnabled(ctx, item.Provider, true)
		}
	}
}

func (m *Manager) hookCommand(spec providerSpec) string {
	backend := m.BackendURL
	if backend == "" {
		backend = "http://127.0.0.1:8080"
	}
	return shellQuote(m.BridgePath) + " --provider " + spec.ID + " --event stop --backend " + shellQuote(backend) + " --token-file " + shellQuote(m.tokenPath())
}

func (m *Manager) inspect(spec providerSpec) (bool, string, error) {
	path := filepath.Join(m.home(), spec.ConfigPath)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	var root map[string]interface{}
	if err := json.Unmarshal(raw, &root); err != nil {
		return false, "", fmt.Errorf("配置 JSON 无效：%w", err)
	}
	marker := "--provider " + spec.ID
	installed := containsManagedCommand(root, marker)
	hash := ""
	if installed {
		sum := sha256.Sum256([]byte(m.hookCommand(spec)))
		hash = hex.EncodeToString(sum[:])
	}
	return installed, hash, nil
}

func (m *Manager) mergeConfig(spec providerSpec, enable bool) error {
	path := filepath.Join(m.home(), spec.ConfigPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	root := map[string]interface{}{}
	mode := os.FileMode(0o600)
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &root); err != nil {
			return fmt.Errorf("配置 JSON 无效，未修改：%w", err)
		}
		if info, statErr := os.Stat(path); statErr == nil {
			mode = info.Mode().Perm()
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if !enable {
			return nil
		}
	} else {
		return err
	}
	hooks, _ := root["hooks"].(map[string]interface{})
	if hooks == nil {
		hooks = map[string]interface{}{}
		root["hooks"] = hooks
	}
	marker := "--provider " + spec.ID
	list, _ := hooks[spec.EventName].([]interface{})
	list = removeManagedEntries(list, marker, spec.Nested)
	if enable {
		command := m.hookCommand(spec)
		if spec.Nested {
			list = append(list, map[string]interface{}{"hooks": []interface{}{map[string]interface{}{"type": "command", "command": command, "timeout": 10}}})
		} else {
			list = append(list, map[string]interface{}{"command": command, "timeout": 10})
		}
	}
	if len(list) == 0 {
		delete(hooks, spec.EventName)
	} else {
		hooks[spec.EventName] = list
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".atolla.tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func removeManagedEntries(list []interface{}, marker string, nested bool) []interface{} {
	out := make([]interface{}, 0, len(list))
	for _, value := range list {
		entry, _ := value.(map[string]interface{})
		if entry == nil {
			out = append(out, value)
			continue
		}
		if !nested {
			if command, _ := entry["command"].(string); strings.Contains(command, marker) {
				continue
			}
			out = append(out, value)
			continue
		}
		children, _ := entry["hooks"].([]interface{})
		kept := make([]interface{}, 0, len(children))
		for _, child := range children {
			m, _ := child.(map[string]interface{})
			command, _ := m["command"].(string)
			if strings.Contains(command, marker) {
				continue
			}
			kept = append(kept, child)
		}
		if len(kept) > 0 || len(children) == 0 {
			entry["hooks"] = kept
			out = append(out, entry)
		}
	}
	return out
}

func containsManagedCommand(value interface{}, marker string) bool {
	switch v := value.(type) {
	case map[string]interface{}:
		for key, child := range v {
			if key == "command" {
				if command, ok := child.(string); ok && strings.Contains(command, marker) {
					return true
				}
			}
			if containsManagedCommand(child, marker) {
				return true
			}
		}
	case []interface{}:
		for _, child := range v {
			if containsManagedCommand(child, marker) {
				return true
			}
		}
	}
	return false
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
