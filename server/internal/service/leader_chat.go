package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"atolla/server/internal/agent"
	"atolla/server/internal/store"
)

// 只有整条消息是单个任务的只读查询时才走代码直通，混合指令仍交给提案复核。
var leaderTaskQuery = regexp.MustCompile(`^(?:请帮我|帮我|请|麻烦|可以|能否)?\s*(?:查询|查看|查一下|查)?\s*任务\s*[#＃]?\s*(\d+)\s*(?:的)?\s*(?:进度|状态|情况|详情|执行情况)?\s*[？?。！!]*$`)

// 严格识别单个任务编号的只读查询；不猜操作类型或目标，也不跳过服务端身份复核。
func deterministicLeaderTaskQuery(question string) (string, bool) {
	q := strings.TrimSpace(question)
	if !strings.Contains(q, "查询") && !strings.Contains(q, "查看") && !strings.Contains(q, "进度") && !strings.Contains(q, "状态") {
		return "", false
	}
	matches := leaderTaskQuery.FindStringSubmatch(q)
	if len(matches) != 2 {
		return "", false
	}
	id, err := strconv.ParseInt(matches[1], 10, 64)
	if err != nil || id <= 0 {
		return "", false
	}
	b, _ := json.Marshal(map[string]any{"leader_action": map[string]any{"action": "query_task", "task_id": id}})
	return string(b), true
}

func shortLeaderText(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	r := []rune(text)
	if len(r) > limit {
		return string(r[:limit])
	}
	return text
}

func newLeaderChatID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// AskLeaderQuick 仅做小上下文沟通；用户消息先原子落库，后台执行不依赖 HTTP 生命周期。
func (s *Service) AskLeaderQuick(ctx context.Context, agentID, convID int64, id, question string, atts []ChatAttachment, actor, locale string) (string, int64, error) {
	if id == "" {
		var err error
		id, err = newLeaderChatID()
		if err != nil {
			return "", 0, err
		}
	}
	if len(id) > 64 {
		return "", 0, fmt.Errorf("request id too long")
	}
	a, err := s.Store.GetManagedAgent(ctx, agentID)
	if err != nil || a == nil {
		return "", 0, fmt.Errorf("Leader 不存在")
	}
	leaderID, err := s.Store.GetLeaderAgentID(ctx)
	if err != nil || leaderID != agentID {
		return "", 0, fmt.Errorf("当前数字人不是 Leader")
	}
	if err := GuardAgentUsable(a); err != nil {
		return "", 0, err
	}
	if actor == "" {
		actor = "admin"
	}
	q := strings.TrimSpace(question)
	if q == "" && len(atts) > 0 {
		q = "请处理我发的附件"
	}
	if q == "" {
		return "", 0, fmt.Errorf("question required")
	}
	r := &store.LeaderChatRequest{ID: id, LeaderID: agentID, ConversationID: convID, Question: q,
		Attachments: AttachmentsMetaJSON(atts), Actor: actor, Locale: locale}
	if r.Attachments == "" {
		r.Attachments = "null"
	}
	_, err = s.Store.BeginLeaderChatRequest(ctx, r)
	if err != nil {
		return "", 0, err
	}
	if r.State == "queued" || r.State == "running" || r.State == "done" || r.State == "tool_replied" {
		s.wakeLeaderChatWorker()
		return r.QuickText, r.MessageID, nil
	}
	if r.State == "failed" {
		if r.QuickText != "" {
			return r.QuickText, r.MessageID, nil
		}
		return "", r.MessageID, fmt.Errorf("Leader 回应失败，请查看失败气泡")
	}
	// 首条回应不设固定等待上限；重复 request_id 只抢占一次，调用方断开也不取消后台模型。
	claimed, err := s.Store.ClaimLeaderQuickRequest(ctx, id)
	if err != nil {
		return "", r.MessageID, err
	}
	if claimed {
		go s.runLeaderQuickReply(r, a)
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", r.MessageID, ctx.Err()
		case <-ticker.C:
			state, e := s.Store.LeaderChatRequestState(ctx, id)
			if e != nil {
				return "", r.MessageID, e
			}
			switch state {
			case "failed":
				if text, textErr := s.Store.LeaderQuickText(ctx, id); textErr == nil && text != "" {
					return text, r.MessageID, nil
				}
				return "", r.MessageID, fmt.Errorf("Leader 回应失败，请查看失败气泡")
			case "queued", "running", "done", "tool_replied":
				text, e := s.Store.LeaderQuickText(ctx, id)
				return text, r.MessageID, e
			}
		}
	}
}

func (s *Service) runLeaderQuickReply(r *store.LeaderChatRequest, a *store.ManagedAgent) {
	if s.leaderQuickEngine == nil {
		s.runLeaderToolTurn(r, a)
		return
	}
	// CLI 有自己的有限执行时间；即使 HTTP 断开仍继续完成首条回复及后续调度。
	fastCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	quick := ""
	var input, output int64
	started := time.Now()
	var runErr error
	if s.leaderQuickEngine != nil {
		// 测试引擎可能忽略取消，故限时后仍可落错误回执，不阻塞后续队列。
		type result struct {
			text          string
			input, output int64
			err           error
		}
		resultCh := make(chan result, 1)
		go func() {
			text, i, o, e := s.leaderQuickEngine(fastCtx, a, r.Question)
			resultCh <- result{text, i, o, e}
		}()
		select {
		case got := <-resultCh:
			quick, input, output, runErr = got.text, got.input, got.output, got.err
		case <-fastCtx.Done():
			runErr = fastCtx.Err()
		}
	} else {
		turns, _ := s.Store.RecentTurns(fastCtx, r.ConversationID, 4)
		var history strings.Builder
		for _, turn := range turns {
			user := shortLeaderText(turn.User, 220)
			answer := shortLeaderText(turn.Assistant, 180)
			if user == "" || (user == r.Question && answer == "") {
				continue
			}
			fmt.Fprintf(&history, "用户：%s\nLeader：%s\n", user, answer)
		}
		modelAgent := *a
		modelAgent.ConversationID = 0
		prompt := "用简体中文自然回应用户，最多80字。只表达已理解的问题与接下来将核对或处理的事；绝不声称任务已派发、创建或完成。不要执行工具。"
		if strings.HasPrefix(strings.ToLower(r.Locale), "en") {
			prompt = "Reply naturally in at most 60 words. Acknowledge the request and say you will check it. Never claim anything is dispatched, created or completed. No tools."
		}
		quick, _, runErr = s.runManagedEngine(agent.WithRestrictedTools(fastCtx), &modelAgent, prompt, shortLeaderText(r.Question, 1200), history.String(), nil, nil, 0, r.LeaderID, 0, true, func(ev map[string]any) {
			if ev["type"] == "usage" {
				input = toInt64Any(ev["input_tokens"])
				output = toInt64Any(ev["output_tokens"])
			}
		}, nil)
	}
	quick = shortLeaderText(quick, 100)
	// 快速气泡不能提前声称尚未执行的动作已经成功。
	for _, claim := range []string{"已派发", "已交给", "已创建", "已完成", "已经派发", "已经创建", "已经完成"} {
		if strings.Contains(quick, claim) {
			runErr = fmt.Errorf("首条回复声明了未经核验的操作")
			break
		}
	}
	if runErr == nil && quick == "" {
		runErr = fmt.Errorf("模型未返回首条回复")
	}
	if runErr != nil {
		if err := s.Store.FailLeaderQuick(context.Background(), r.ID, "处理未开始："+shortLeaderText(runErr.Error(), 80)); err != nil {
			log.Printf("leader quick request %s: %v", r.ID, err)
		}
		return
	}
	if _, err := s.Store.FinishLeaderQuick(context.Background(), r.ID, quick, input, output, int(time.Since(started).Milliseconds())); err != nil {
		log.Printf("leader quick request %s: %v", r.ID, err)
		return
	}
	s.wakeLeaderChatWorker()
}

// Leader 单回合由模型决定直接回答或调用平台工具；不强制生成占位回复。
// 页面等待首条回应不施加 10 秒上限。
func (s *Service) runLeaderToolTurn(r *store.LeaderChatRequest, a *store.ManagedAgent) {
	// 与普通 Agent 一样使用配置的 CLI 超时，避免恢复会话被 Leader 独有的 3 分钟外层截止打断。
	ctx, cancel := context.WithTimeout(context.Background(), s.Cfg.AskTimeout())
	defer cancel()
	engine := store.RepairEngineName(a.Engine)
	if engine != "codex" && engine != "claude" {
		_ = s.Store.FailLeaderQuick(context.Background(), r.ID, "当前引擎不支持逐轮工具白名单，Leader 工具调度不可用")
		return
	}
	// Leader 会话沿用同一 CLI thread；同一数字人的多条消息必须串行，避免 resume 竞争和回执串台。
	runCtx, slot, err := s.acquireAgentRun(ctx, r.LeaderID, nil)
	if err != nil {
		_ = s.Store.FailLeaderQuick(context.Background(), r.ID, "处理未开始：Leader 会话排队超时")
		return
	}
	defer s.releaseAgentRun(r.LeaderID, slot)
	t := &leaderToolTurn{svc: s, req: r}
	cfg, closeBridge, err := t.start(runCtx)
	if err != nil {
		_ = s.Store.FailLeaderQuick(context.Background(), r.ID, "工具桥启动失败："+shortLeaderText(err.Error(), 80))
		return
	}
	defer closeBridge()
	var atts struct {
		Attachments []ChatAttachment `json:"attachments"`
	}
	_ = json.Unmarshal([]byte(r.Attachments), &atts)
	modelAgent := *a
	modelAgent.ConversationID = r.ConversationID
	modelCtx := agent.WithMCPRuntime(agent.WithRestrictedTools(runCtx), cfg)
	system := "你是 Leader，只管理数字人与任务，不亲自执行代码。默认简短、自然地回答，不主动展开复杂解释；用户明确要求细节时再详细说明。纯对话直接回答；平台事实或操作必须调用 Atolla 工具并根据回执回答。可按需要多次调用 send_user_message 发送简短进度、结果或通知，但不强制先发消息，最终回复仍正常输出。Codex 内置 spawn_agent、wait_agent 不能代替 Atolla 平台工具。不要追问、虚报完成或暴露内部转发；禁止使用 shell、文件或其它工具。"
	if strings.HasPrefix(strings.ToLower(r.Locale), "en") {
		system = "You are Leader. Reply naturally and briefly by default; explain details only when explicitly asked. Answer simple conversation directly. For platform facts or actions use Atolla tools and report their receipts. You may call send_user_message multiple times for brief progress, results, or notifications, but it is not a required first step and you still provide a normal final reply. Built-in spawn_agent and wait_agent must not replace Atolla tools. Never claim unverified actions, execute code, ask follow-up questions, or expose delegation."
	}
	out, _, runErr := s.runManagedEngine(modelCtx, &modelAgent, system, shortLeaderText(r.Question, 1200), "", nil, nil,
		r.ConversationID, r.LeaderID, r.ConversationID, false, nil, atts.Attachments)
	state, stateErr := s.Store.LeaderChatRequestState(context.Background(), r.ID)
	if stateErr != nil {
		log.Printf("leader tool state %s: %v", r.ID, stateErr)
		return
	}
	if state != "tool_replied" && state != "tool_active" {
		t.mu.Lock()
		usedTool := t.used
		t.mu.Unlock()
		// 平台工具回执仍是任务/查询的唯一事实来源；只有无工具的纯对话才可直接落气泡。
		if runErr == nil && !usedTool && leaderDirectReplyAllowed(r, out) {
			// 简短回复交给模型控制；不因正文长度截断已完成的纯对话。
			text := strings.TrimSpace(out)
			if _, err := s.Store.FinishLeaderToolReply(context.Background(), r.ID, text, 0, 0, 0); err != nil {
				log.Printf("leader direct reply %s: %v", r.ID, err)
				return
			}
			if err := s.Store.FinishLeaderToolRequest(context.Background(), r.ID, "done"); err != nil {
				log.Printf("leader direct finish %s: %v", r.ID, err)
			}
			return
		}
		if runErr == nil {
			runErr = fmt.Errorf("模型直接回答，未调用平台工具")
		}
		// 未建立工具协议的 thread 不能继续复用；下一轮从平台会话历史重建上下文。
		if err := s.Store.ClearLeaderToolSession(context.Background(), r.ConversationID); err != nil {
			log.Printf("leader tool reset %s: %v", r.ID, err)
		}
		if err := s.Store.FailLeaderQuick(context.Background(), r.ID, "处理未开始："+shortLeaderText(runErr.Error(), 80)); err != nil {
			log.Printf("leader tool fail %s: %v", r.ID, err)
		}
		return
	}
	if err := s.finishLeaderToolTurn(r, t, runErr, out); err != nil {
		log.Printf("leader tool settle %s: %v", r.ID, err)
	}
}

func leaderDirectReplyAllowed(r *store.LeaderChatRequest, out string) bool {
	text := strings.TrimSpace(out)
	if text == "" || strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") || strings.HasPrefix(text, "```") || leaderClaimsUnverifiedAction(text) {
		return false
	}
	for _, claim := range []string{"已完成", "已经完成", "已修复", "已经修复", "已处理", "已经处理", "已检查", "已经检查"} {
		if strings.Contains(text, claim) {
			return false
		}
	}
	// 附件、指代上文及可能需要平台事实的请求必须走工具，不能把口头回答视作已处理。
	if r.Attachments != "" && r.Attachments != "null" || leaderRefersBack(r.Question) || leaderNeedsAction(r.Question, false) || leaderNeedsRead(r.Question) || leaderExplicitAssignmentWithoutReceipt(r.Question) {
		return false
	}
	for _, cue := range []string{"写代码", "写一个", "做一个", "帮我做", "新建", "部署", "提交", "发布", "测试", "查一下", "查询", "查看"} {
		if strings.Contains(r.Question, cue) {
			return false
		}
	}
	return true
}

// 工具动作的持久回执独立于 CLI 回合结果：已经提交的任务不能因后续对话断线变成失败。
func (s *Service) reconcileLeaderCommittedAction(r *store.LeaderChatRequest) (bool, error) {
	ctx := context.Background()
	a, err := s.Store.GetLeaderActionByMessage(ctx, r.MessageID)
	if err != nil || a == nil {
		return false, err
	}
	if a.LeaderID != r.LeaderID || a.ConversationID != r.ConversationID || a.Actor != r.Actor {
		return false, fmt.Errorf("Leader 动作与原始请求不匹配")
	}
	result := leaderActionResult(a)
	stage, state := "done", "done"
	switch a.Status {
	case "succeeded":
		if a.Action == "dispatch_task" {
			if result.TaskID > 0 {
				stage = "queued"
			} else {
				stage = "pending_dispatch"
			}
		}
	case "pending":
		stage = "needs_confirmation"
	case "executing", "uncertain", "failed", "stale", "expired", "rejected":
		stage, state = "failed", "failed"
	default:
		return false, fmt.Errorf("未知的 Leader 动作状态 %q", a.Status)
	}
	text := strings.TrimSpace(result.Text)
	if text == "" {
		text = a.Summary
	}
	if stage == "failed" {
		text = "操作未确认完成，请核对任务和审计记录，勿直接重试。" + shortLeaderText(a.Error, 70)
	}
	if _, err := s.Store.InsertLeaderStage(ctx, r.ConversationID, r.ID, stage, text); err != nil {
		return true, err
	}
	if stage == "queued" {
		if err := s.Store.FlushLeaderTaskStages(ctx, r.ID); err != nil {
			return true, err
		}
	}
	return true, s.Store.FinishLeaderToolRequest(ctx, r.ID, state)
}

func (s *Service) finishLeaderToolTurn(r *store.LeaderChatRequest, t *leaderToolTurn, runErr error, out string) error {
	// 即使调用方在写入回执后收到错误，也先按 message_id 查询已提交动作，禁止二次派发。
	if found, err := s.reconcileLeaderCommittedAction(r); err != nil || found {
		return err
	}
	if runErr != nil && !t.acted {
		_, _ = s.Store.InsertLeaderStage(context.Background(), r.ConversationID, r.ID, "failed", "处理未完成："+shortLeaderText(runErr.Error(), 85))
		return s.Store.FinishLeaderToolRequest(context.Background(), r.ID, "failed")
	}
	if t.acted {
		// 工具层声称成功但平台没有动作记录，不可按成功处理。
		_, _ = s.Store.InsertLeaderStage(context.Background(), r.ConversationID, r.ID, "failed", "操作结果缺少平台记录，请核对审计，勿直接重试。")
		return s.Store.FinishLeaderToolRequest(context.Background(), r.ID, "failed")
	}
	if t.lastError != "" {
		// 工具已明确拒绝本轮操作时，不能依赖用户措辞关键词把请求误判为完成。
		_, _ = s.Store.InsertLeaderStage(context.Background(), r.ConversationID, r.ID, "failed", "处理未完成："+shortLeaderText(t.lastError, 85))
		return s.Store.FinishLeaderToolRequest(context.Background(), r.ID, "failed")
	}
	var atts struct {
		Attachments []ChatAttachment `json:"attachments"`
	}
	_ = json.Unmarshal([]byte(r.Attachments), &atts)
	if leaderNeedsAction(r.Question, len(atts.Attachments) > 0) || leaderExplicitAssignmentWithoutReceipt(r.Question) {
		reason := t.lastError
		if reason == "" {
			reason = "没有完成任务安排"
		}
		_, _ = s.Store.InsertLeaderStage(context.Background(), r.ConversationID, r.ID, "failed", "处理未完成："+shortLeaderText(reason, 85))
		return s.Store.FinishLeaderToolRequest(context.Background(), r.ID, "failed")
	}
	if !t.read && leaderNeedsRead(r.Question) {
		_, _ = s.Store.InsertLeaderStage(context.Background(), r.ConversationID, r.ID, "failed", "查询未完成：未取得平台状态，请稍后重试。")
		return s.Store.FinishLeaderToolRequest(context.Background(), r.ID, "failed")
	}
	if t.read {
		answer := strings.TrimSpace(out)
		if answer == "" || strings.HasPrefix(answer, "{") || leaderClaimsUnverifiedAction(answer) {
			answer = t.readFact
		}
		if answer != "" {
			if _, err := s.Store.InsertLeaderStage(context.Background(), r.ConversationID, r.ID, "done", shortLeaderText(answer, 180)); err != nil {
				return err
			}
		}
	}
	if t.sentMessages > 0 && !t.read {
		answer := strings.TrimSpace(out)
		if answer != "" && !strings.HasPrefix(answer, "{") && !leaderClaimsUnverifiedAction(answer) {
			if _, err := s.Store.InsertLeaderStage(context.Background(), r.ConversationID, r.ID, "done", answer); err != nil {
				return err
			}
		}
	}
	return s.Store.FinishLeaderToolRequest(context.Background(), r.ID, "done")
}

func (s *Service) wakeLeaderChatWorker() {
	if s.leaderChatWake != nil {
		select {
		case s.leaderChatWake <- struct{}{}:
		default:
		}
	}
}

func (s *Service) startLeaderChatWorker() {
	if err := s.Store.RecoverLeaderChatRequests(context.Background()); err != nil {
		log.Printf("leader chat recovery: %v", err)
	}
	if stranded, err := s.Store.RecoverLeaderToolRequests(context.Background()); err == nil {
		for _, r := range stranded {
			if found, settleErr := s.reconcileLeaderCommittedAction(&r); settleErr != nil {
				log.Printf("leader tool recovery %s: %v", r.ID, settleErr)
			} else if !found {
				_, _ = s.Store.InsertLeaderStage(context.Background(), r.ConversationID, r.ID, "failed", "工具回合中断，未发现已提交动作；请核对审计记录后重试。")
				_ = s.Store.FinishLeaderToolRequest(context.Background(), r.ID, "failed")
			}
		}
	} else {
		log.Printf("leader tool recovery: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.leaderChatCancel = cancel
	s.leaderChatWake = make(chan struct{}, 1)
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-s.leaderChatWake:
			}
			// 重启遗留的 pending_reply 先补首条模型回复，再进入调度队列。
			for ctx.Err() == nil {
				r, err := s.Store.ClaimPendingLeaderQuick(ctx)
				if err != nil {
					log.Printf("leader quick claim: %v", err)
					break
				}
				if r == nil {
					break
				}
				a, err := s.Store.GetManagedAgent(ctx, r.LeaderID)
				if err != nil || a == nil {
					_ = s.Store.FailLeaderQuick(ctx, r.ID, "处理未开始：Leader 不存在")
					continue
				}
				go s.runLeaderQuickReply(r, a)
			}
			for ctx.Err() == nil {
				r, err := s.Store.ClaimLeaderChatRequest(ctx)
				if err != nil {
					log.Printf("leader chat claim: %v", err)
					break
				}
				if r == nil {
					break
				}
				if err := s.executeLeaderChatRequest(ctx, r); err != nil {
					log.Printf("leader chat request %s: %v", r.ID, err)
				}
			}
		}
	}()
}

func (s *Service) executeLeaderChatRequest(ctx context.Context, r *store.LeaderChatRequest) error {
	// 单 worker 串行调度；已写入的 action 使用原 message_id 幂等复核。
	if r.QuickText == "" {
		return s.failLeaderChatRequest(ctx, r, fmt.Errorf("缺少首条模型回应"))
	}
	// 处理过程留在诊断而非聊天时间线；只有实际回复与平台回执才形成气泡。
	if proposal, ok := deterministicLeaderTaskQuery(r.Question); ok {
		result, err := s.ProcessLeaderProposal(ctx, r.LeaderID, r.ConversationID, r.MessageID, r.Actor, proposal)
		if err == nil && result != nil {
			if _, err = s.Store.InsertLeaderStage(ctx, r.ConversationID, r.ID, "done", result.Text); err == nil {
				return s.Store.FinishLeaderChatRequest(ctx, r.ID, "done")
			}
		}
		if err != nil {
			return s.failLeaderChatRequest(ctx, r, err)
		}
	}
	var atts struct {
		Attachments []ChatAttachment `json:"attachments"`
	}
	_ = json.Unmarshal([]byte(r.Attachments), &atts)
	var err error
	if s.leaderChatDispatch != nil {
		err = s.leaderChatDispatch(ctx, r)
	} else {
		var reply *store.Message
		reply, err = s.askManagedUserFacing(ctx, r.LeaderID, r.Question, atts.Attachments, store.AgentAskSourceAdmin, nil,
			AskUserFacingOpts{ExistingMessageID: r.MessageID, LeaderRequestID: r.ID, Actor: r.Actor, Locale: r.Locale})
		if err == nil && reply != nil {
			var meta struct {
				LeaderStage string `json:"leader_stage"`
			}
			_ = json.Unmarshal([]byte(reply.MetaJSON), &meta)
			if meta.LeaderStage == "failed" {
				return s.Store.FinishLeaderChatRequest(ctx, r.ID, "failed")
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return err
		} // 进程关闭后由启动恢复；不宣布失败。
		var busy *OccupancyBusyError
		if errors.As(err, &busy) {
			_ = s.Store.RequeueLeaderChatRequest(ctx, r.ID)
			return nil
		}
		return s.failLeaderChatRequest(ctx, r, err)
	}
	return s.Store.FinishLeaderChatRequest(ctx, r.ID, "done")
}

func (s *Service) failLeaderChatRequest(ctx context.Context, r *store.LeaderChatRequest, err error) error {
	if _, stageErr := s.Store.InsertLeaderStage(ctx, r.ConversationID, r.ID, "failed", "处理未完成："+shortLeaderText(err.Error(), 85)); stageErr != nil {
		return stageErr // 留在 running，启动后恢复并重试，不能静默丢失失败回执。
	}
	if finishErr := s.Store.FinishLeaderChatRequest(ctx, r.ID, "failed"); finishErr != nil {
		return finishErr
	}
	return err
}
