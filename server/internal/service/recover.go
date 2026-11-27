package service

import (
	"context"
	"strings"

	"atolla/server/internal/agent"
	"atolla/server/internal/remotebridge"
	"atolla/server/internal/store"
)

const maxTerminalRecover = 2

// activityFromSink 把引擎 Activity 转成 SSE，并写入手机镜像用的即时态。
func activityFromSink(sink AskEventSink, agentID int64) agent.ActivityFn {
	return func(a agent.Activity) {
		remotebridge.SetAgentLive(agentID, "", a.Tool, a.Summary)
		if sink == nil {
			return
		}
		if len(a.ChangedPaths) > 0 {
			emitAsk(sink, map[string]any{"type": "file_change", "paths": a.ChangedPaths})
		}
		event := map[string]any{
			"type": "activity", "tool": a.Tool, "summary": a.Summary,
		}
		if a.ItemID != "" {
			event["item_id"] = a.ItemID
			event["done"] = a.Done
			event["duration_ms"] = a.DurationMS
		}
		emitAsk(sink, event)
	}
}

// phaseFromSink 把各 CLI 的统一阶段转成前端可直接消费的 SSE，并同步手机即时态。
func phaseFromSink(sink AskEventSink, agentID int64) agent.PhaseFn {
	return func(p agent.PhaseEvent) {
		phase := string(p.Phase)
		if p.Phase == agent.PhaseIdle || p.Phase == agent.PhaseError {
			remotebridge.ClearAgentLive(agentID)
		} else {
			remotebridge.SetAgentLive(agentID, phase, p.Tool, "")
		}
		if sink == nil {
			return
		}
		emitAsk(sink, map[string]any{
			"type": "agent_phase", "agent_id": agentID,
			"phase": phase, "engine": p.Engine,
			"source": p.Source, "tool": p.Tool,
		})
	}
}

// finalAgentPhase 只为缺失终态的旧 CLI/fallback 补事件，不覆盖真实终态。
func finalAgentPhase(last agent.AgentPhase, runErr error) (agent.AgentPhase, bool) {
	if runErr != nil {
		if last == agent.PhaseError {
			return "", false
		}
		return agent.PhaseError, true
	}
	if last == agent.PhaseIdle || last == agent.PhaseError {
		return "", false
	}
	return agent.PhaseIdle, true
}

// isTerminalKillErr 进程被超时/信号杀掉。
func isTerminalKillErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "signal: killed") ||
		strings.Contains(msg, "killed") ||
		strings.Contains(msg, "deadline exceeded") ||
		strings.Contains(msg, "context deadline")
}

// runEngineWithRecover 终端被杀后自检并续跑(有限次)。
// sessionConv：引擎 resume 绑定；permConv：授权弹窗归属（@委托时二者可不同）。
func (s *Service) runEngineWithRecover(
	ctx context.Context,
	a *store.ManagedAgent,
	sessionConv, permConv int64,
	sys, question, history string,
	onChunk func(string),
	onEvent AskEventSink,
	userTask string,
	atts []ChatAttachment,
) (out string, ms int, err error) {
	if permConv == 0 {
		permConv = sessionConv
	}
	out, ms, err = s.runManagedEngine(ctx, a, sys, question, history, onChunk, activityFromSink(onEvent, a.ID), permConv, a.ID, sessionConv, false, onEvent, atts)
	if err == nil || !isTerminalKillErr(err) || ctx.Err() != nil {
		return out, ms, err
	}

	partial := strings.TrimSpace(out)
	for attempt := 1; attempt <= maxTerminalRecover; attempt++ {
		msg := "⚠️ 数字员工任务中断（进程被中断），正在自检任务状态…（失败重试 " + itoa(attempt) + "/" + itoa(maxTerminalRecover) + "）"
		emitAsk(onEvent, map[string]any{"type": "system_note", "content": msg})
		noteConv := sessionConv
		if noteConv == 0 {
			noteConv = permConv
		}
		_, _ = s.Store.InsertMessage(context.WithoutCancel(ctx), &store.Message{
			ConversationID: noteConv, Role: "system", Content: msg, Status: "ok",
		})
		if onChunk != nil {
			onChunk("\n\n" + msg + "\n\n")
		}

		checkQ := buildRecoverPrompt(userTask, partial, err.Error())
		// 恢复轮不再重复塞图，避免重复烧多模态 tokens
		out2, ms2, err2 := s.runManagedEngine(ctx, a, sys, checkQ, history, onChunk, activityFromSink(onEvent, a.ID), permConv, a.ID, sessionConv, false, onEvent, nil)
		ms += ms2
		if err2 == nil {
			joined := strings.TrimSpace(partial)
			if joined != "" && out2 != "" {
				joined += "\n\n"
			}
			joined += strings.TrimSpace(out2)
			return joined, ms, nil
		}
		if !isTerminalKillErr(err2) {
			return strings.TrimSpace(partial + "\n\n" + out2), ms, err2
		}
		partial = strings.TrimSpace(partial + "\n\n" + out2)
		err = err2
	}
	return partial, ms, err
}

func buildRecoverPrompt(userTask, partial, killErr string) string {
	var b strings.Builder
	b.WriteString("【系统：任务终端自检】上一次执行被中断（")
	b.WriteString(truncate(killErr, 120))
	b.WriteString("）。请先检查工作区与已有改动，判断用户任务是否已经完成。\n")
	b.WriteString("- 若已完成：简要说明完成证据，然后正常结束，不要重复无意义操作。\n")
	b.WriteString("- 若未完成：从中断处继续完成剩余工作，不要从头无差别重做。\n\n")
	b.WriteString("用户原任务：\n")
	b.WriteString(userTask)
	if strings.TrimSpace(partial) != "" {
		b.WriteString("\n\n中断前已有输出摘要：\n")
		b.WriteString(truncate(partial, 2000))
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d [12]byte
	i := len(d)
	for n > 0 {
		i--
		d[i] = byte('0' + n%10)
		n /= 10
	}
	return string(d[i:])
}
