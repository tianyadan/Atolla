package service

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"atolla/server/internal/agent"
	"atolla/server/internal/permission"
	"atolla/server/internal/store"
)

// AskEventSink SSE/进度事件回调。
type AskEventSink func(ev map[string]any)

// InvokeResult 单个被调同事的隔离结果。
type InvokeResult struct {
	AgentID   int64  `json:"agent_id"`
	AgentName string `json:"agent_name"`
	Engine    string `json:"engine"`
	Content   string `json:"content"`
	Err       string `json:"error,omitempty"`
	Ms        int    `json:"reply_ms"`
}

// emitAsk 安全发送事件。
func emitAsk(sink AskEventSink, ev map[string]any) {
	if sink != nil {
		sink(ev)
	}
}

// acquireAgentRun 若目标忙碌则等待；成功后持有 runs[agentID]，调用方须 releaseAgentRun(slot)。
func (s *Service) acquireAgentRun(ctx context.Context, agentID int64, onWaiting func()) (context.Context, *managedRun, error) {
	for {
		s.runMu.Lock()
		if _, busy := s.runs[agentID]; !busy {
			runCtx, cancel := context.WithCancel(ctx)
			slot := &managedRun{cancel: cancel}
			s.runs[agentID] = slot
			s.runMu.Unlock()
			return runCtx, slot, nil
		}
		s.runMu.Unlock()
		if onWaiting != nil {
			onWaiting()
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
}

func (s *Service) releaseAgentRun(agentID int64, slot *managedRun) {
	if slot == nil {
		return
	}
	s.runMu.Lock()
	if s.runs[agentID] == slot {
		delete(s.runs, agentID)
	}
	s.runMu.Unlock()
	slot.cancel()
}

// runManagedEngine 跑引擎。
// sessionConvID：读写 engine_session_id / 拼平台历史（被调方记忆应绑自己的会话）。
// permConvID/policyAgentID：授权路由（委托时弹窗挂调用方，策略取被调方）。
// noHook=true 用于任务拆分等轻量调用,避免再次弹授权。
func (s *Service) runManagedEngine(ctx context.Context, a *store.ManagedAgent, sys, question, history string, onChunk func(string), onActivity agent.ActivityFn, permConvID, policyAgentID, sessionConvID int64, noHook bool, onEvent AskEventSink, atts []ChatAttachment) (out string, ms int, runErr error) {
	engineName := store.RepairEngineName(a.Engine)
	emitPhase := phaseFromSink(onEvent, a.ID)
	var lastPhase agent.AgentPhase
	var onPhase agent.PhaseFn
	if emitPhase != nil {
		onPhase = func(p agent.PhaseEvent) {
			lastPhase = p.Phase
			emitPhase(p)
		}
		onPhase(agent.PhaseEvent{
			Phase: agent.PhaseWorking, Engine: engineName, Source: agent.PhaseSourceDerived,
		})
		defer func() {
			phase, ok := finalAgentPhase(lastPhase, runErr)
			if !ok {
				return
			}
			onPhase(agent.PhaseEvent{
				Phase: phase, Engine: engineName, Source: agent.PhaseSourceDerived,
			})
		}()
	}
	bin := store.ResolveEngineBin(a.Engine, a.BinPath)
	if bin == "" {
		return "", 0, fmt.Errorf("engine binary not configured for %q", engineName)
	}
	dir := s.Cfg.WorkspaceRoot
	workspaceBound := false
	if preferred := strings.TrimSpace(a.PreferredWorkDir); preferred != "" {
		// 常用目录仅确定启动 cwd；不改变 sandbox/权限策略的工作区边界。
		dir = preferred
	}
	if ws := strings.TrimSpace(a.WorkspacePath); ws != "" {
		dir = ws
		workspaceBound = true
	}
	// 临时受限回合不需要加载数字人的 MCP 配置；避免把无关工具元数据带入快速回应。
	if agent.MCPRuntimeFromContext(ctx).LeaderTools {
		// 本轮唯一 MCP 配置由平台签发，禁止叠加数字人的任意工具。
	} else if !(noHook && agent.RestrictedTools(ctx)) {
		mcpRuntime, err := s.prepareAgentMCPRuntime(ctx, a, dir)
		if err != nil {
			return "", 0, fmt.Errorf("应用数字员工 MCP 策略失败: %w", err)
		}
		ctx = agent.WithMCPRuntime(ctx, mcpRuntime)
	}
	atts = NormalizeChatAttachments(atts)
	engineQ := question
	var claudeImages []agent.ImagePart
	if len(atts) > 0 {
		switch strings.ToLower(engineName) {
		case "claude":
			claudeImages = s.AttachmentsToAgentImages(atts)
		default:
			if paths, err := s.StageAttachmentsInWorkspace(dir, atts); err == nil && len(paths) > 0 {
				var b strings.Builder
				b.WriteString(question)
				b.WriteString("\n\n【附图已保存到工作区，请直接查看这些图片文件】\n")
				for _, p := range paths {
					b.WriteString("- ")
					b.WriteString(p)
					b.WriteString("\n")
				}
				engineQ = b.String()
			}
		}
	}
	traceRunID := fmt.Sprintf("%d-%d", a.ID, time.Now().UnixNano())
	traceSource := llmTraceSource(engineName)
	availability := "CLI 未暴露内部真实 API 调用边界、完整隐藏 Prompt 与精确底层模型；本条为 Atolla 可见的 CLI 执行轨迹。"
	timeout := s.Cfg.AskTimeout()
	// 记忆会话：优先显式 sessionConv；否则员工主会话；再不济用授权会话
	metaConv := sessionConvID
	if metaConv == 0 {
		metaConv = a.ConversationID
	}
	if metaConv == 0 {
		metaConv = permConvID
	}
	hookConv := permConvID
	if hookConv == 0 {
		hookConv = metaConv
	}
	// noHook：拆分/摘要等轻量调用，禁止污染主会话 engine_session（否则 Claude resume 会卡在「只输出 JSON」）
	restricted := agent.RestrictedTools(ctx)
	persistSession := !noHook && metaConv > 0
	onMeta := func(m agent.RunMeta) {
		// 规范化为本轮估算（不累计）；窗口缺省时用统一配置
		m = agent.NormalizeRunMetaContext(engineName, m, a.ContextWindowTokens)
		m.ContextWindow = a.ContextWindowTokens
		if persistSession {
			if restricted {
				// 工具回合与旧版 Leader 对话隔离，同时不污染普通员工的 thread。
				if agent.MCPRuntimeFromContext(ctx).LeaderTools {
					_ = s.Store.RememberLeaderToolSession(context.WithoutCancel(ctx), a.ID, metaConv, m.SessionID)
				} else {
					_ = s.Store.RememberLeaderEngineSession(context.WithoutCancel(ctx), a.ID, metaConv, m.SessionID)
				}
			} else {
				s.RememberEngineMeta(context.WithoutCancel(ctx), a.ID, metaConv, m)
			}
		}
		turn := m.InputTokens + m.OutputTokens + m.CacheRead + m.CacheWrite
		emitAsk(onEvent, map[string]any{
			"type":               "usage",
			"trace_run_id":       traceRunID,
			"agent_id":           a.ID,
			"source":             traceSource,
			"model":              "引擎未提供",
			"session_id":         m.SessionID,
			"input_tokens":       m.InputTokens,
			"output_tokens":      m.OutputTokens,
			"cache_read_tokens":  m.CacheRead,
			"cache_write_tokens": m.CacheWrite,
			"used_tokens":        m.UsedTokens,
			"window_tokens":      m.ContextWindow,
			"used_percent":       agent.PercentOf(m.UsedTokens, m.ContextWindow),
			"estimated":          true, // SSE 来自 turn usage，恒为估算；Claude 真值靠 /context 刷新
			"turn_tokens":        turn,
		})
	}
	resume := ""
	if persistSession {
		if restricted {
			var sid string
			var err error
			if agent.MCPRuntimeFromContext(ctx).LeaderTools {
				sid, err = s.Store.GetLeaderToolSession(ctx, a.ID, metaConv)
			} else {
				sid, err = s.Store.GetLeaderEngineSession(ctx, a.ID, metaConv)
			}
			if err == nil {
				resume = strings.TrimSpace(sid)
			}
			if resume != "" {
				// 续聊时历史由 CLI thread 提供，避免重复注入平台历史。
				history = ""
			}
		} else if em, err := s.Store.GetConversationEngineMeta(ctx, metaConv); err == nil {
			resume = strings.TrimSpace(em.SessionID)
		}
		// resume 缺失时才拼平台历史，避免第二轮变成「只有当前问题」的新会话。
		if resume == "" && strings.TrimSpace(history) == "" {
			turns, _ := s.Store.RecentTurns(ctx, metaConv, 12)
			history = FormatResumeHistory(turns, question)
		}
	}
	if restricted && noHook && strings.TrimSpace(history) == "" && metaConv > 0 {
		turns, _ := s.Store.RecentTurns(ctx, metaConv, 12)
		history = FormatResumeHistory(turns, question)
	}
	traceStarted := time.Now()
	emitAsk(onEvent, map[string]any{
		"type": "llm_trace_start", "trace_run_id": traceRunID, "agent_id": a.ID,
		"engine": engineName, "source": traceSource, "model": traceModelLabel(a.Model),
		"input_content":     llmTraceInputContent(sys, engineQ, history, atts),
		"availability_note": availability,
	})
	defer func() {
		status := "success"
		if runErr != nil {
			status = "failed"
		}
		outputPayload, _ := json.MarshalIndent(map[string]any{
			"text":       out,
			"tool_calls": "原始模型工具调用请求不可获取；请查看工具执行明细。",
		}, "", "  ")
		emitAsk(onEvent, map[string]any{
			"type": "llm_trace_end", "trace_run_id": traceRunID, "agent_id": a.ID,
			"status": status, "duration_ms": time.Since(traceStarted).Milliseconds(),
			"output_content": string(outputPayload),
		})
	}()
	switch strings.ToLower(engineName) {
	case "claude":
		r := s.claudeRunner(bin)
		hook := agent.HookSpec{}
		// HookBin 存在即注入：PreToolUse + Pre/PostCompact（压缩同步不依赖 PermissionEnabled）
		if !noHook && !restricted && s.Cfg.HookBin != "" {
			pid := policyAgentID
			if pid == 0 {
				pid = a.ID
			}
			hook = agent.HookSpec{
				Bin: s.Cfg.HookBin, Backend: s.Cfg.BackendURL,
				ConvID: hookConv, PolicyAgentID: pid,
				TimeoutS: s.Cfg.PermissionWaitSeconds() + 30,
			}
		}
		return r.AskStreamWithImagesPhase(ctx, dir, sys, engineQ, history, onChunk, timeout, hook, onActivity, onMeta, onPhase, resume, strings.TrimSpace(a.Model), claudeImages)
	case "codex":
		if !noHook && !restricted && s.Cfg.HookBin != "" && hookConv > 0 {
			agent.EnsureCodexPermissionHook(dir, s.Cfg.HookBin, s.Cfg.BackendURL, hookConv)
		}
		// 不写项目 .codex Compact hooks：Pre/PostCompact 会与 ask 竞态清库。
		// 仅监听 JSONL compaction，并延后到 finishManagedAsk 之后再同步。
		blockedCommand := false
		onCmd := func(ev agent.CodexCommandEvent) {
			if restricted {
				blockedCommand = true // 禁用项被 CLI 忽略时，不能把该回合当作有效的 Leader 结果。
				return
			}
			if !ev.Done {
				if onActivity != nil {
					onActivity(agent.Activity{
						Tool: "Bash", Summary: "执行命令 · " + truncateRunes(ev.Command, 72),
						ItemID: ev.ItemID,
					})
				}
				return
			}
			summary := strings.TrimSpace(ev.Command)
			emitAsk(onEvent, map[string]any{
				"type": "command", "tool_name": "Bash", "summary": summary,
				"decision": "allow", "decided_by": "codex",
				"risk": "low", "meaning": "Codex 已执行命令（未保证执行前拦截）",
				"pre_exec_intercept": false,
				"output":             ev.Output, "exit_code": ev.ExitCode, "duration_ms": ev.DurationMS,
			})
			if hookConv > 0 {
				s.recordCommand(context.WithoutCancel(ctx), hookConv, "Bash", summary, "allow", "codex", "low", "Codex 已执行命令（未保证执行前拦截）", strings.TrimSpace(ev.Output), ev.DurationMS)
			}
		}
		onCompact := func() {
			// 只打标，等回复落库后再 Sync，避免 loadDetail 读到被清空的库
			s.markCompactPending(metaConv)
		}
		// 进程级 AVATAR_CONV_ID：与 Claude 一致，避免同工作区 hook 文件被后写者覆盖导致串台
		hookEnv := agent.ConvRoutingEnv(hookConv, s.Cfg.BackendURL, policyAgentID)
		// 未限制工作区 → danger-full-access；绑定工作区 → workspace-write
		codexSandbox := agent.CodexSandboxMode(workspaceBound)
		if restricted {
			codexSandbox = "read-only"
		}
		model := strings.TrimSpace(a.Model)
		out, ms, err := agent.CodexAskMetaExPhase(ctx, bin, dir, sys, engineQ, history, onChunk, timeout, onActivity, onMeta, onPhase, resume, onCmd, onCompact, codexSandbox, model, hookEnv...)
		if blockedCommand {
			return "", ms, fmt.Errorf("受控 Leader 回合出现了禁止的命令执行")
		}
		// thread 在本机已无 rollout：清掉粘着的 session，拼平台历史后无 resume 重试
		if err != nil && resume != "" && agent.IsCodexResumeGone(err.Error()) {
			if restricted {
				if agent.MCPRuntimeFromContext(ctx).LeaderTools {
					_ = s.Store.ClearLeaderToolSession(context.WithoutCancel(ctx), metaConv)
				} else {
					_ = s.Store.ClearLeaderEngineSession(context.WithoutCancel(ctx), metaConv)
				}
			} else {
				_ = s.Store.ClearConversationEngineMeta(context.WithoutCancel(ctx), metaConv)
			}
			if strings.TrimSpace(history) == "" {
				turns, _ := s.Store.RecentTurns(ctx, metaConv, 12)
				history = FormatResumeHistory(turns, engineQ)
			}
			emitAsk(onEvent, map[string]any{
				"type":    "system_note",
				"content": "⚠️ Codex 旧 thread 已失效（无 rollout），已清空会话绑定并重新开聊",
			})
			return agent.CodexAskMetaExPhase(ctx, bin, dir, sys, engineQ, history, onChunk, timeout, onActivity, onMeta, onPhase, "", onCmd, onCompact, codexSandbox, model, hookEnv...)
		}
		return out, ms, err
	default:
		// Cursor Agent 等：--resume + JSON 解析 session_id
		if !noHook && !restricted && s.Cfg.HookBin != "" && hookConv > 0 {
			agent.EnsureCursorCompactHook(dir, s.Cfg.HookBin, s.Cfg.BackendURL, hookConv)
		}
		hookEnv := agent.ConvRoutingEnv(hookConv, s.Cfg.BackendURL, policyAgentID)
		model := strings.TrimSpace(a.Model)
		var out string
		var ms int
		var err error
		if s.workspaceTrusted(dir) {
			out, ms, err = agent.GenericAskMetaTrustedPhase(ctx, bin, dir, sys, engineQ, history, onChunk, timeout, onActivity, onMeta, onPhase, resume, model, hookEnv...)
		} else {
			out, ms, err = agent.GenericAskMetaPhase(ctx, bin, dir, sys, engineQ, history, onChunk, timeout, onActivity, onMeta, onPhase, resume, model, hookEnv...)
		}
		if err == nil || !agent.IsCursorWorkspaceTrustRequired(err.Error()) || s.workspaceTrusted(dir) {
			return out, ms, err
		}
		// 新机器上 Cursor 会拦住未信任目录。先弹授权卡，用户同意后再带 --trust 重试。
		ok, reason := s.confirmCursorWorkspaceTrust(ctx, hookConv, dir)
		if !ok {
			if reason == "" {
				reason = "已拒绝"
			}
			return "", ms, fmt.Errorf("工作区信任未确认（%s）: %s", reason, dir)
		}
		s.rememberWorkspaceTrust(dir)
		return agent.GenericAskMetaTrustedPhase(ctx, bin, dir, sys, engineQ, history, onChunk, timeout, onActivity, onMeta, onPhase, resume, model, hookEnv...)
	}
}

// traceModelLabel 审计展示用模型名。
func traceModelLabel(model string) string {
	if m := strings.TrimSpace(model); m != "" {
		return m
	}
	return "引擎默认"
}

func llmTraceSource(engine string) string {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "claude":
		return "Claude Stream"
	case "codex":
		return "Codex JSONL"
	case "cursor", "agent":
		return "Cursor Stream"
	default:
		return "Atolla Derived"
	}
}

func llmTraceInputContent(systemPrompt, question, history string, atts []ChatAttachment) string {
	messages := make([]map[string]string, 0, 3)
	if strings.TrimSpace(systemPrompt) != "" {
		messages = append(messages, map[string]string{"role": "system", "content": systemPrompt})
	}
	if strings.TrimSpace(history) != "" {
		messages = append(messages, map[string]string{
			"role": "assistant", "content": history,
			"note": "平台恢复历史；不代表 CLI 最终内部消息结构",
		})
	}
	messages = append(messages, map[string]string{"role": "user", "content": question})
	payload := map[string]any{
		"visibility":  "平台可见输入",
		"messages":    messages,
		"attachments": atts,
		"unavailable": []string{"CLI 内部系统提示", "CLI 工具定义", "压缩后的隐藏上下文", "厂商最终请求体"},
	}
	raw, _ := json.MarshalIndent(payload, "", "  ")
	return string(raw)
}

// workspaceTrusted 该目录是否已经过用户确认。
func (s *Service) workspaceTrusted(dir string) bool {
	key := workspaceTrustKey(dir)
	if key == "" || s == nil {
		return false
	}
	s.trustMu.Lock()
	defer s.trustMu.Unlock()
	_, ok := s.trustedDirs[key]
	return ok
}

// rememberWorkspaceTrust 记下用户已同意信任的目录。
func (s *Service) rememberWorkspaceTrust(dir string) {
	key := workspaceTrustKey(dir)
	if key == "" || s == nil {
		return
	}
	s.trustMu.Lock()
	defer s.trustMu.Unlock()
	if s.trustedDirs == nil {
		s.trustedDirs = map[string]struct{}{}
	}
	s.trustedDirs[key] = struct{}{}
}

func workspaceTrustKey(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	return filepath.Clean(dir)
}

// confirmCursorWorkspaceTrust 挂起一张工作区信任授权卡，等待用户点同意或拒绝。
func (s *Service) confirmCursorWorkspaceTrust(ctx context.Context, convID int64, dir string) (bool, string) {
	if s == nil || s.Perms == nil {
		return false, "授权中枢不可用"
	}
	owner := ""
	agentID := int64(0)
	if convID > 0 && s.Store != nil {
		owner, _ = s.Store.ConversationOwner(ctx, convID)
		agentID, _ = s.Store.ConversationAgentID(ctx, convID)
	}
	note := "Cursor 需要先确认你是否信任该工作区。同意后会以 --trust 启动 Agent；拒绝则不会执行。"
	input := map[string]interface{}{"path": dir, "flag": "--trust"}
	req := s.Perms.Register("WorkspaceTrust", input, dir, note, convID, owner)
	req.Meaning = "信任该目录后，Cursor Agent 可以在其中读取文件并执行代码"
	req.Risk = "high"
	s.Perms.AnnounceRequest(req)
	s.notifyPermissionPending(agentID, req.ID, req.Summary, req.Risk)
	out := s.Perms.Wait(ctx, req.ID)
	if out.Behavior == permission.Allow {
		return true, ""
	}
	if strings.TrimSpace(out.Reason) == "" {
		return false, "已拒绝"
	}
	return false, out.Reason
}

// invokeOne 委托单个同事(不写入其对话正文,只返回结果)。
func (s *Service) invokeOne(ctx context.Context, caller *store.ManagedAgent, m Mention, taskBody string, sink AskEventSink) InvokeResult {
	res := InvokeResult{AgentID: m.ID, AgentName: m.Name}
	emitAsk(sink, map[string]any{
		"type": "invoke_status", "callee_id": m.ID, "callee_name": m.Name, "status": "waiting",
	})
	var waitingOnce sync.Once
	runCtx, slot, err := s.acquireAgentRun(ctx, m.ID, func() {
		waitingOnce.Do(func() {
			_ = s.setManagedAgentStatus(context.WithoutCancel(ctx), m.ID, "waiting", "", 0, 0)
			emitAsk(sink, map[string]any{
				"type": "invoke_status", "callee_id": m.ID, "callee_name": m.Name, "status": "waiting",
			})
		})
	})
	if err != nil {
		res.Err = err.Error()
		emitAsk(sink, map[string]any{
			"type": "invoke_status", "callee_id": m.ID, "callee_name": m.Name, "status": "error", "message": res.Err,
		})
		return res
	}
	defer s.releaseAgentRun(m.ID, slot)

	a, err := s.Store.GetManagedAgent(runCtx, m.ID)
	if err != nil || a == nil {
		res.Err = "agent not found"
		emitAsk(sink, map[string]any{
			"type": "invoke_status", "callee_id": m.ID, "callee_name": m.Name, "status": "error", "message": res.Err,
		})
		return res
	}
	res.AgentName = a.Name
	res.Engine = a.Engine

	if a.ConversationID == 0 {
		cid, e := s.Store.CreateAgentConversation(runCtx, a.ID)
		if e == nil {
			_ = s.Store.SetManagedAgentConversation(runCtx, a.ID, cid)
			a.ConversationID = cid
		}
	}
	_ = s.setManagedAgentStatus(runCtx, a.ID, "running", "", 0, a.ConversationID)
	emitAsk(sink, map[string]any{
		"type": "invoke_status", "callee_id": a.ID, "callee_name": a.Name, "status": "running",
	})

	sys := s.BuildAgentSystemPromptWithSkills(runCtx, a)
	q := fmt.Sprintf("【协作任务】由同事「%s」委托你执行。请直接完成下列任务并给出结果,不要反问调用方。\n\n%s",
		caller.Name, strings.TrimSpace(taskBody))
	// 记忆/resume 绑被调方自己的会话；授权弹窗挂调用方（策略仍用被调方）
	sessionConv := a.ConversationID
	permConv := caller.ConversationID
	if permConv == 0 {
		permConv = sessionConv
	}
	out, ms, runErr := s.runEngineWithRecover(runCtx, a, sessionConv, permConv, sys, q, "", nil, sink, taskBody, nil)
	res.Ms = ms
	if runErr != nil {
		res.Err = runErr.Error()
		if out == "" {
			out = "❌ " + res.Err
		}
		_ = s.setManagedAgentStatus(context.WithoutCancel(runCtx), a.ID, "error", res.Err, ms, a.ConversationID)
		s.notifyAgentTerminal(context.WithoutCancel(runCtx), a.ID)
		emitAsk(sink, map[string]any{
			"type": "invoke_status", "callee_id": a.ID, "callee_name": a.Name, "status": "error", "message": res.Err,
		})
	} else {
		_ = s.setManagedAgentStatus(context.WithoutCancel(runCtx), a.ID, "idle", "", ms, a.ConversationID)
		s.notifyAgentTerminal(context.WithoutCancel(runCtx), a.ID)
		emitAsk(sink, map[string]any{
			"type": "invoke_status", "callee_id": a.ID, "callee_name": a.Name, "status": "done",
		})
	}
	res.Content = strings.TrimSpace(out)
	emitAsk(sink, map[string]any{
		"type": "invoke_result", "callee_id": a.ID, "callee_name": a.Name, "engine": a.Engine,
		"content": res.Content, "error": res.Err, "reply_ms": ms,
	})
	return res
}

// invokeAllParallel 并行委托;busy 时排队。
func (s *Service) invokeAllParallel(ctx context.Context, caller *store.ManagedAgent, mentions []Mention, taskBody string, sink AskEventSink) []InvokeResult {
	out := make([]InvokeResult, len(mentions))
	var wg sync.WaitGroup
	for i, m := range mentions {
		wg.Add(1)
		go func(i int, m Mention) {
			defer wg.Done()
			out[i] = s.invokeOne(ctx, caller, m, taskBody, sink)
		}(i, m)
	}
	wg.Wait()
	return out
}

func formatInvokeQuote(r InvokeResult) string {
	var b strings.Builder
	b.WriteString("引用 · ")
	b.WriteString(r.AgentName)
	if r.Engine != "" {
		b.WriteString("（")
		b.WriteString(r.Engine)
		b.WriteString("）")
	}
	b.WriteString("\n\n")
	if r.Err != "" && r.Content == "" {
		b.WriteString("❌ ")
		b.WriteString(r.Err)
	} else {
		b.WriteString(r.Content)
	}
	return b.String()
}

func buildSummaryQuestion(userTask string, results []InvokeResult) string {
	var b strings.Builder
	b.WriteString("用户原任务：\n")
	b.WriteString(userTask)
	b.WriteString("\n\n你已并行协作其他同事，以下是各自隔离结果（勿混淆归属）。请分别汇总每位同事做了什么、结果如何，并给出总体结论（已完成 / 部分完成 / 失败原因）。用简洁中文。\n\n")
	for i, r := range results {
		b.WriteString(fmt.Sprintf("### [%d] 同事：%s (id=%d)\n", i+1, r.AgentName, r.AgentID))
		if r.Err != "" {
			b.WriteString("错误：")
			b.WriteString(r.Err)
			b.WriteString("\n")
		}
		b.WriteString(r.Content)
		b.WriteString("\n\n")
	}
	return b.String()
}

// writeInvokeDividersAsync 谁调用谁总结：异步写入被调方分割线(不进上下文)。
func (s *Service) writeInvokeDividersAsync(caller *store.ManagedAgent, userTask string, results []InvokeResult) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		for _, r := range results {
			summary := s.summarizeForCallee(ctx, caller, userTask, r)
			a, err := s.Store.GetManagedAgent(ctx, r.AgentID)
			if err != nil || a == nil || a.ConversationID == 0 {
				continue
			}
			meta, _ := json.Marshal(map[string]any{
				"caller_id": caller.ID, "caller_name": caller.Name,
				"callee_id": r.AgentID, "task": truncate(userTask, 200),
			})
			body := fmt.Sprintf("---\n📞 被「%s」调用\n任务：%s\n摘要：%s\n---",
				caller.Name, truncate(userTask, 120), summary)
			_, _ = s.Store.InsertMessage(ctx, &store.Message{
				ConversationID:     a.ConversationID,
				Role:               "invoke_divider",
				Content:            body,
				Status:             "ok",
				ExcludeFromContext: true,
				MetaJSON:           string(meta),
			})
		}
	}()
}

func (s *Service) summarizeForCallee(ctx context.Context, caller *store.ManagedAgent, userTask string, r InvokeResult) string {
	prompt := fmt.Sprintf("用一两句中文总结：同事「%s」委托「%s」完成了什么、结果如何。只输出摘要正文。\n任务：%s\n结果：%s\n错误：%s",
		caller.Name, r.AgentName, truncate(userTask, 300), truncate(r.Content, 1500), r.Err)
	out, _, err := s.runManagedEngine(ctx, caller, "你是摘要助手,只输出一两句中文摘要。", prompt, "", nil, nil, 0, 0, 0, true, nil, nil)
	out = strings.TrimSpace(out)
	if err != nil || out == "" {
		if r.Err != "" {
			return "执行失败：" + truncate(r.Err, 160)
		}
		return truncate(r.Content, 200)
	}
	return truncate(out, 300)
}

// FormatResumeHistory 仅在引擎 session 丢失时把平台轮次拼进 prompt。
// 当前问题已作为 question 传入，末尾无回复的同一句用户消息不重复。
func FormatResumeHistory(turns []store.Turn, currentQuestion string) string {
	currentQuestion = strings.TrimSpace(currentQuestion)
	var b strings.Builder
	for _, t := range turns {
		u := strings.TrimSpace(t.User)
		a := strings.TrimSpace(t.Assistant)
		if u == "" {
			continue
		}
		if a == "" && currentQuestion != "" && u == currentQuestion {
			continue
		}
		b.WriteString("用户：")
		b.WriteString(u)
		if a != "" {
			b.WriteString("\n助手：")
			b.WriteString(a)
		}
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String())
}
