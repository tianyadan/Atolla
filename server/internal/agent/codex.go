package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// CodexCommandEvent Codex 命令执行事件（用于时间线落库）。
type CodexCommandEvent struct {
	ItemID     string
	Command    string
	Output     string
	ExitCode   int
	Done       bool
	DurationMS int64
}

// CodexCommandFn 命令回调。
type CodexCommandFn func(CodexCommandEvent)

// CodexEvent 一行 JSONL 解析结果。
type CodexEvent struct {
	Activity  *Activity
	Chunk     string
	Reasoning bool // Chunk 来自 reasoning/thought 事件：仅前端折叠展示，不写入正文
	Meta      *RunMeta
	Command   *CodexCommandEvent
}

// CodexSandboxMode 按是否绑定工作区选择 Codex 沙箱：
// 绑定 → workspace-write（仅工作区内写）；未绑定 → danger-full-access（全盘读写，与「限制工作区」关闭语义一致）。
func CodexSandboxMode(workspaceBound bool) string {
	if workspaceBound {
		return "workspace-write"
	}
	return "danger-full-access"
}

// NormalizeCodexSandbox 校验/回落沙箱模式名。
func NormalizeCodexSandbox(s string) string {
	switch strings.TrimSpace(s) {
	case "read-only", "workspace-write", "danger-full-access":
		return strings.TrimSpace(s)
	default:
		return "workspace-write"
	}
}

// CodexArgs 构造非交互 `codex exec` 参数(禁止 -p:那是 profile)。
// sandbox 为空时默认 workspace-write（兼容旧调用）。
// model 非空时追加 -m（resume / 新会话均生效）。
func CodexArgs(dir, prompt string, jsonMode bool, sandbox, model string) []string {
	args := []string{
		"exec",
		"-c", "check_for_update_on_startup=false",
		"--skip-git-repo-check",
		"-s", NormalizeCodexSandbox(sandbox),
	}
	if jsonMode {
		args = append(args, "--json")
	}
	if m := strings.TrimSpace(model); m != "" {
		args = append(args, "-m", m)
	}
	if strings.TrimSpace(dir) != "" {
		args = append(args, "-C", dir)
	}
	args = append(args, prompt)
	return args
}

// codexResumeArgs 构造 `codex exec … resume <thread> <prompt>`（-m 在 resume 子命令前）。
func codexResumeArgs(dir, prompt, sandbox, model, thread string, jsonMode bool) []string {
	args := []string{
		"exec", "-c", "check_for_update_on_startup=false",
		"--skip-git-repo-check", "-s", NormalizeCodexSandbox(sandbox),
	}
	if jsonMode {
		args = append(args, "--json")
	}
	if m := strings.TrimSpace(model); m != "" {
		args = append(args, "-m", m)
	}
	args = append(args, "--dangerously-bypass-hook-trust")
	if strings.TrimSpace(dir) != "" {
		args = append(args, "-C", dir)
	}
	return append(args, "resume", strings.TrimSpace(thread), prompt)
}

// Leader 只允许模型回复及显式注入的平台工具；关闭 shell 与用户配置，不能把 read-only 误当作零工具。
func restrictedCodexArgs(ctx context.Context, args []string) []string {
	if !RestrictedTools(ctx) || len(args) == 0 {
		return args
	}
	guard := []string{"--ignore-user-config", "--disable", "shell_tool", "--disable", "multi_agent", "--disable", "apps", "--disable", "plugins",
		"--disable", "browser_use", "--disable", "computer_use", "--disable", "image_generation"}
	// Leader 的 MCP 工具依赖 code_mode_host；只有未注入平台工具的受限回合才关闭该通道。
	if !MCPRuntimeFromContext(ctx).LeaderTools {
		guard = append(guard, "--disable", "code_mode_host")
	}
	out := make([]string, 0, len(args)+len(guard))
	out = append(out, args[0])
	out = append(out, guard...)
	return append(out, args[1:]...)
}

// ParseCodexJSONLLine 解析 codex exec --json 的一行。
func ParseCodexJSONLLine(line []byte) (CodexEvent, bool) {
	var raw map[string]interface{}
	if json.Unmarshal(line, &raw) != nil {
		return CodexEvent{}, false
	}
	typ, _ := raw["type"].(string)
	ev := CodexEvent{}
	ok := false

	switch typ {
	case "thread.started":
		sid := ExtractSessionID(raw)
		if sid == "" {
			sid, _ = raw["thread_id"].(string)
		}
		if sid != "" {
			ev.Meta = &RunMeta{SessionID: sid}
			ok = true
		}
	case "turn.started":
		ev.Activity = &Activity{Tool: "codex", Summary: "Codex 回合开始…"}
		ok = true
	case "item.started", "item.completed":
		item, _ := raw["item"].(map[string]interface{})
		if item == nil {
			return ev, false
		}
		it, _ := item["type"].(string)
		itemID := strAny(item["id"])
		done := typ == "item.completed"
		switch it {
		case "command_execution":
			cmd := strAny(item["command"])
			status := strAny(item["status"])
			out := strings.TrimSpace(strAny(item["aggregated_output"]))
			exit := 0
			if v, ok := item["exit_code"]; ok && v != nil {
				exit = int(jsonInt64(v))
			}
			ev.Command = &CodexCommandEvent{ItemID: itemID, Command: cmd, Output: out, ExitCode: exit, Done: done}
			summary := "执行命令 · " + truncateRunes(cmd, 72)
			if done {
				summary = "命令完成 · " + truncateRunes(cmd, 56)
				if out != "" {
					summary += " → " + truncateRunes(strings.ReplaceAll(out, "\n", " "), 40)
				}
			} else if status != "" && status != "in_progress" {
				summary = "命令 " + status + " · " + truncateRunes(cmd, 56)
			}
			ev.Activity = &Activity{Tool: "Bash", Summary: summary, ItemID: itemID, Done: done}
			ok = true
		case "agent_message":
			text := strAny(item["text"])
			if text != "" && typ == "item.completed" {
				// 时间线：每条消息以 · 分隔，便于阅读
				ev.Chunk = text
				ok = true
			}
		case "file_change", "patch", "apply_patch":
			ev.Activity = &Activity{Tool: "Edit", Summary: "正在编辑…", ItemID: itemID, Done: done}
			if typ == "item.completed" && strAny(item["status"]) == "completed" {
				if changes, yes := item["changes"].([]interface{}); yes {
					for _, change := range changes {
						entry, yes := change.(map[string]interface{})
						if yes && strAny(entry["path"]) != "" {
							ev.Activity.ChangedPaths = append(ev.Activity.ChangedPaths, strAny(entry["path"]))
						}
					}
				}
			}
			ok = true
		case "mcp_tool_call", "tool_call", "function_call":
			name := strAny(item["name"])
			if name == "" {
				name = strAny(item["tool"])
			}
			if name == "" {
				name = "Tool"
			}
			phase := "调用"
			if typ == "item.completed" {
				phase = "完成"
			}
			ev.Activity = &Activity{Tool: name, Summary: phase + " " + name + "…", ItemID: itemID, Done: done}
			ok = true
		case "error":
			msg := strAny(item["message"])
			if msg != "" {
				ev.Activity = &Activity{Tool: "codex", Summary: "提示 · " + truncateRunes(msg, 72)}
				ok = true
			}
		case "reasoning", "thought":
			// 思考正文及时进时间线；无正文时仅提示状态
			text := strAny(item["text"])
			if text == "" {
				text = strAny(item["content"])
			}
			if text == "" {
				text = strAny(item["reasoning"])
			}
			if strings.TrimSpace(text) != "" && (typ == "item.completed" || typ == "item.started") {
				ev.Chunk = text
				ev.Reasoning = true
				ok = true
			} else if typ == "item.started" {
				ev.Activity = &Activity{Tool: "codex", Summary: "思考中…"}
				ok = true
			}
		}
	case "turn.completed":
		usage, _ := raw["usage"].(map[string]interface{})
		if usage != nil {
			// 本轮 turn usage，不是真实 context occupancy；Estimated 由 NormalizeRunMetaContext 统一标记。
			m := RunMeta{
				InputTokens:  jsonInt64(usage["input_tokens"]),
				OutputTokens: jsonInt64(usage["output_tokens"]),
				CacheRead:    jsonInt64(usage["cached_input_tokens"]),
				CacheWrite:   jsonInt64(usage["cache_write_input_tokens"]),
				Estimated:    true,
			}
			m.UsedTokens = m.InputTokens
			if m.UsedTokens == 0 {
				m.UsedTokens = m.InputTokens + m.CacheRead
			}
			ev.Meta = &m
			ok = true
		}
	}
	return ev, ok
}

// codexLineType 读取 JSONL 行顶层 type（失败返回空）。
func codexLineType(line []byte) string {
	var raw map[string]interface{}
	if json.Unmarshal(line, &raw) != nil {
		return ""
	}
	return strAny(raw["type"])
}

func strAny(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	default:
		return ""
	}
}

// CodexAsk 用本机 Codex CLI 非交互跑一轮问答（优先 --json 流式）。
func CodexAsk(ctx context.Context, bin, dir, systemPrompt, question, history string, onChunk func(string), timeout time.Duration, onActivity ActivityFn) (string, int, error) {
	return CodexAskMeta(ctx, bin, dir, systemPrompt, question, history, onChunk, timeout, onActivity, nil, "", nil)
}

// CodexAskMeta 同 CodexAsk，额外支持用量/会话回调、resume 与命令时间线。
func CodexAskMeta(ctx context.Context, bin, dir, systemPrompt, question, history string, onChunk func(string), timeout time.Duration, onActivity ActivityFn, onMeta MetaFn, resumeThread string, onCommand CodexCommandFn) (string, int, error) {
	return CodexAskMetaEx(ctx, bin, dir, systemPrompt, question, history, onChunk, timeout, onActivity, onMeta, resumeThread, onCommand, nil, "workspace-write")
}

// CodexAskMetaEx 增加 onCompact：JSONL 出现压缩事件时回调（用于平台清库同步）。
// sandbox：Codex -s 模式；未限制工作区时应传 danger-full-access。
// extraEnv：授权路由 AVATAR_CONV_ID 等，挂到引擎进程供 hook 继承。
func CodexAskMetaEx(ctx context.Context, bin, dir, systemPrompt, question, history string, onChunk func(string), timeout time.Duration, onActivity ActivityFn, onMeta MetaFn, resumeThread string, onCommand CodexCommandFn, onCompact func(), sandbox string, extraEnv ...string) (string, int, error) {
	return CodexAskMetaExPhase(ctx, bin, dir, systemPrompt, question, history, onChunk, timeout, onActivity, onMeta, nil, resumeThread, onCommand, onCompact, sandbox, "", extraEnv...)
}

// CodexAskMetaExPhase 同 CodexAskMetaEx，并转发 Codex JSONL 原生运行阶段。
// model 非空时传 -m（含 resume）。
func CodexAskMetaExPhase(ctx context.Context, bin, dir, systemPrompt, question, history string, onChunk func(string), timeout time.Duration, onActivity ActivityFn, onMeta MetaFn, onPhase PhaseFn, resumeThread string, onCommand CodexCommandFn, onCompact func(), sandbox, model string, extraEnv ...string) (string, int, error) {
	if timeout <= 0 {
		timeout = 300 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	userInput := history
	if userInput != "" {
		userInput += "\n\n"
	}
	userInput += question
	prompt := userInput
	if systemPrompt != "" {
		prompt = "【系统规则】\n" + systemPrompt + "\n\n【用户】\n" + userInput
	}

	if bin == "" {
		bin = "codex"
	}
	start := time.Now()
	sb := NormalizeCodexSandbox(sandbox)

	// resume：codex exec --json … resume <thread_id> <prompt>
	var args []string
	if rs := strings.TrimSpace(resumeThread); rs != "" {
		args = codexResumeArgs(dir, prompt, sb, model, rs, true)
	} else {
		args = CodexArgs(dir, prompt, true, sb, model)
	}
	args = appendCodexMCPArgs(ctx, restrictedCodexArgs(ctx, args))

	text, meta, err := runCodexJSONStream(cctx, bin, dir, args, onChunk, onActivity, onMeta, onPhase, onCommand, onCompact, extraEnv)
	if err == nil {
		return text, int(time.Since(start).Milliseconds()), nil
	}
	if RestrictedTools(ctx) {
		// Leader 的工具动作可能已在流式回合中提交；不能再启动一次 CLI 重放本轮请求。
		return text, int(time.Since(start).Milliseconds()), err
	}
	// 回退：无 --json 的旧模式
	if onActivity != nil {
		onActivity(Activity{Tool: "codex", Summary: "Codex 执行中…"})
	}
	fallbackArgs := CodexArgs(dir, prompt, false, sb, model)
	if rs := strings.TrimSpace(resumeThread); rs != "" {
		fallbackArgs = codexResumeArgs(dir, prompt, sb, model, rs, false)
	}
	fallbackArgs = appendCodexMCPArgs(ctx, restrictedCodexArgs(ctx, fallbackArgs))
	cmd := exec.CommandContext(cctx, bin, fallbackArgs...)
	AttachKillable(cmd)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = CLIChildEnv(CleanEnv(os.Environ()), "codex")
	if len(extraEnv) > 0 {
		cmd.Env = append(cmd.Env, extraEnv...)
	}
	cmd.Stdin = bytes.NewReader(nil)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if out == "" {
		out = strings.TrimSpace(stderr.String())
	}
	if runErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = runErr.Error()
		}
		if text != "" {
			out = text
		}
		return out, int(time.Since(start).Milliseconds()), fmt.Errorf("codex: %s", ShortEngineError(msg))
	}
	if onChunk != nil && out != "" {
		onChunk(out)
	}
	_ = meta
	return out, int(time.Since(start).Milliseconds()), nil
}

func runCodexJSONStream(
	ctx context.Context, bin, dir string, args []string,
	onChunk func(string), onActivity ActivityFn, onMeta MetaFn, onPhase PhaseFn, onCommand CodexCommandFn, onCompact func(),
	extraEnv []string,
) (string, RunMeta, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	AttachKillable(cmd)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = CLIChildEnv(CleanEnv(os.Environ()), "codex")
	if len(extraEnv) > 0 {
		cmd.Env = append(cmd.Env, extraEnv...)
	}
	// 避免 CLI 再从 stdin 读「Reading additional input」
	cmd.Stdin = bytes.NewReader(nil)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", RunMeta{}, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", RunMeta{}, err
	}

	var full strings.Builder
	var lastMeta RunMeta
	lastAct := ""
	sawJSON := false
	compacted := false
	// pendingAgent：尚未确认是否为终稿的 agent_message；新消息到来时把旧的降为思考过程。
	pendingAgent := ""
	emitReasoning := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" || onChunk == nil {
			return
		}
		if onPhase != nil {
			onPhase(exactPhase("codex", PhaseThinking, ""))
		}
		onChunk(text)
	}
	flushFinalAgent := func() {
		text := strings.TrimSpace(pendingAgent)
		pendingAgent = ""
		if text == "" {
			return
		}
		if onPhase != nil {
			onPhase(exactPhase("codex", PhaseResponding, ""))
		}
		// 终稿不再加 · 前缀，避免落库正文像过程流水账
		if cursorAlreadyStreamed(full.String(), text) {
			return
		}
		if full.Len() > 0 {
			full.WriteByte('\n')
		}
		full.WriteString(text)
		if onChunk != nil {
			onChunk(text)
		}
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	itemStarted := make(map[string]time.Time)
	for sc.Scan() {
		line := sc.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if onPhase != nil {
			if phase, ok := ParseCodexPhase(line); ok {
				onPhase(phase)
			}
		}
		if IsCodexCompactionLine(line) {
			sawJSON = true
			compacted = true
			// 延后到流结束后再 Sync，避免压缩事件夹在 agent_message 之后把 UI/库清掉
		}
		ev, ok := ParseCodexJSONLLine(line)
		if !ok {
			continue
		}
		sawJSON = true
		ev = applyCodexItemTiming(ev, itemStarted, time.Now())
		if ev.Meta != nil {
			if ev.Meta.SessionID != "" {
				lastMeta.SessionID = StickySessionID(lastMeta.SessionID, ev.Meta.SessionID)
			}
			if ev.Meta.InputTokens > 0 || ev.Meta.OutputTokens > 0 {
				lastMeta.InputTokens = ev.Meta.InputTokens
				lastMeta.OutputTokens = ev.Meta.OutputTokens
				lastMeta.CacheRead = ev.Meta.CacheRead
				lastMeta.CacheWrite = ev.Meta.CacheWrite
				lastMeta.UsedTokens = ev.Meta.UsedTokens
			}
			if onMeta != nil {
				onMeta(lastMeta)
			}
		}
		if ev.Command != nil && onCommand != nil {
			onCommand(*ev.Command)
		}
		if ev.Activity != nil && onActivity != nil && !(ev.Command != nil && onCommand != nil) {
			key := ev.Activity.Tool + "|" + ev.Activity.Summary
			if key != lastAct || ev.Activity.Done || len(ev.Activity.ChangedPaths) > 0 {
				lastAct = key
				onActivity(*ev.Activity)
			}
		}
		if ev.Chunk != "" && ev.Reasoning {
			// 思考正文只给前端折叠展示，不进入本轮正文（否则会写进数据库）
			if onChunk != nil {
				onChunk(ev.Chunk)
			}
			continue
		}
		if ev.Chunk != "" {
			raw := strings.TrimSpace(ev.Chunk)
			if raw == "" {
				continue
			}
			// 中间 agent_message → 思考折叠；仅保留最后一条作为终稿
			if pendingAgent != "" {
				emitReasoning(pendingAgent)
			}
			pendingAgent = raw
		}
		// turn 结束：立刻落终稿，避免等进程退出才出最终气泡
		if typ := codexLineType(line); typ == "turn.completed" || typ == "turn.failed" {
			flushFinalAgent()
		}
	}
	_ = sc.Err()
	flushFinalAgent()
	waitErr := cmd.Wait()
	if !sawJSON {
		tail := ShortEngineError(stderr.String())
		if tail == "未知错误" {
			tail = "无 JSON 事件"
		}
		return "", lastMeta, fmt.Errorf("codex: %s", tail)
	}
	if waitErr != nil && full.Len() == 0 {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return full.String(), lastMeta, fmt.Errorf("codex: %s", ShortEngineError(msg))
	}
	if onMeta != nil && (lastMeta.SessionID != "" || lastMeta.InputTokens > 0) {
		onMeta(lastMeta)
	}
	if compacted && onCompact != nil {
		onCompact()
	}
	return full.String(), lastMeta, nil
}

// applyCodexItemTiming 用稳定 item ID 配对 started/completed，避免用相邻事件猜测命令耗时。
func applyCodexItemTiming(ev CodexEvent, started map[string]time.Time, now time.Time) CodexEvent {
	itemID := ""
	done := false
	if ev.Command != nil {
		itemID, done = ev.Command.ItemID, ev.Command.Done
	} else if ev.Activity != nil {
		itemID, done = ev.Activity.ItemID, ev.Activity.Done
	}
	if itemID == "" {
		return ev
	}
	if !done {
		started[itemID] = now
		return ev
	}
	begin, ok := started[itemID]
	if !ok {
		return ev
	}
	duration := now.Sub(begin).Milliseconds()
	if duration < 1 {
		duration = 1
	}
	delete(started, itemID)
	if ev.Command != nil {
		ev.Command.DurationMS = duration
	}
	if ev.Activity != nil {
		ev.Activity.DurationMS = duration
	}
	return ev
}
