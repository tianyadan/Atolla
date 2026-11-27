package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"atolla/server/internal/agent"
	"atolla/server/internal/permission"
	"atolla/server/internal/remotebridge"
	"atolla/server/internal/store"
)

// AskManagedBackground validates the agent then runs AskManagedWith on a detached goroutine (remote-relay).
// mode: interrupt=打断优先；enqueue 或空=忙碌入队；direct=强制直发（忙碌则报错）。
func (s *Service) AskManagedBackground(ctx context.Context, agentID int64, question string, atts []remotebridge.ChatAtt, mode string) error {
	a, err := s.Store.GetManagedAgent(ctx, agentID)
	if err != nil {
		return err
	}
	if a == nil {
		return fmt.Errorf("agent not found")
	}
	if err := GuardAgentUsable(a); err != nil {
		return err
	}
	q := strings.TrimSpace(question)
	chatAtts := chatAttsFromBridge(atts)
	if q == "" && len(chatAtts) == 0 {
		return fmt.Errorf("question required")
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	// 活跃 Task Plan：待确认须先处理；执行/暂停中插话入队。
	if phase, hasPlan := s.HasBlockingTaskPlan(ctx, agentID); hasPlan {
		if phase == TaskPhaseAwaitingConfirm || phase == TaskPhasePlanning {
			return fmt.Errorf("请先确认或拒绝当前任务计划")
		}
		tqAtts := make([]TaskQueueAttachment, 0, len(chatAtts))
		for _, x := range chatAtts {
			tqAtts = append(tqAtts, TaskQueueAttachment{ID: x.ID, URL: x.URL, Mime: x.Mime, Name: x.Name})
		}
		if mode == "interrupt" {
			return fmt.Errorf("任务计划执行中不可打断，消息请入队或终止计划")
		}
		out, err := s.EnqueueAgentTaskEx(ctx, agentID, q, tqAtts)
		if err != nil {
			return err
		}
		log.Printf("remotebridge agent.ask agent=%d: plan %s -> enqueued", agentID, phase)
		_ = out
		return nil
	}
	s.runMu.Lock()
	_, liveAsk := s.runs[agentID]
	s.runMu.Unlock()
	busyStatus := a.Status == "running" || a.Status == "busy" || a.Status == "waiting" || a.Status == "插话中" || a.Status == "compressing" || a.Status == "initializing"
	if liveAsk || busyStatus {
		tqAtts := make([]TaskQueueAttachment, 0, len(chatAtts))
		for _, x := range chatAtts {
			tqAtts = append(tqAtts, TaskQueueAttachment{ID: x.ID, URL: x.URL, Mime: x.Mime, Name: x.Name})
		}
		switch mode {
		case "interrupt":
			if _, ierr := s.InterruptPreferAgentTask(ctx, agentID, q, tqAtts); ierr != nil {
				return ierr
			}
			go func() {
				bg := context.Background()
				// 打断后直发，不挂 task_id，避免插话写入队列轨。
				_, askErr := s.askManagedUserFacing(bg, agentID, q, chatAtts, store.AgentAskSourceMobile, nil, AskUserFacingOpts{})
				if askErr != nil {
					log.Printf("remotebridge agent.ask interrupt agent=%d: %v", agentID, askErr)
				}
				if s.RemoteBridge != nil {
					s.RemoteBridge.PushAgentMessagesSnapshot(agentID)
				}
			}()
			log.Printf("remotebridge agent.ask agent=%d: busy -> interrupt direct", agentID)
			return nil
		case "direct":
			return fmt.Errorf("agent busy")
		default:
			// enqueue 或旧客户端缺省 mode
			out, err := s.EnqueueAgentTaskEx(ctx, agentID, q, tqAtts)
			if err != nil {
				return err
			}
			// 竞态：入队时刚好变空闲 → 服务端立刻续跑，避免队列挂死
			if out.Kickoff != nil {
				go s.autoRunClaimedTaskQueueItem(agentID, out.Kickoff)
				log.Printf("remotebridge agent.ask agent=%d: enqueued+kickoff task=%d", agentID, out.Kickoff.ID)
				return nil
			}
			log.Printf("remotebridge agent.ask agent=%d: busy -> enqueued", agentID)
			return nil
		}
	}
	go func() {
		bg := context.Background()
		_, askErr := s.askManagedUserFacing(bg, agentID, q, chatAtts, store.AgentAskSourceMobile, nil, AskUserFacingOpts{})
		if askErr != nil {
			log.Printf("remotebridge agent.ask agent=%d: %v", agentID, askErr)
		}
		// 回合结束再推一次：此时状态已回到空闲/错误，手机能收起「忙」。
		if s.RemoteBridge != nil {
			s.RemoteBridge.PushAgentMessagesSnapshot(agentID)
		}
	}()
	return nil
}

// PushAgentsMirrorNow 立刻把数字员工列表和状态推到移动端。
// 周期快照是 20 秒一次，且和心跳挤在同一条循环里；不立刻推的话，手机在整个任务期间都只能看到上一次的「空闲」。
func (s *Service) PushAgentsMirrorNow() {
	if s == nil || s.RemoteBridge == nil {
		return
	}
	go s.RemoteBridge.PushAgentsSnapshotNow()
}

// setManagedAgentStatus 写状态；用户正看着该对话时终态不写未读（从源头避免闪烁）。
func (s *Service) setManagedAgentStatus(ctx context.Context, id int64, status, lastErr string, runMs int, convID int64) error {
	if s == nil || s.Store == nil {
		return nil
	}
	markUnread := true
	if status == "idle" || status == "error" {
		markUnread = !s.agentChatOpen(id)
	}
	return s.Store.SetManagedAgentStatusUnread(ctx, id, status, lastErr, runMs, convID, markUnread)
}

// notifyAgentTerminal 任务终态后立刻推镜像；写状态已按 viewer 跳过未读，这里再兜底清一次。
func (s *Service) notifyAgentTerminal(ctx context.Context, agentID int64) {
	if s == nil || agentID <= 0 {
		return
	}
	if s.agentChatOpen(agentID) && s.Store != nil {
		_ = s.Store.ClearManagedAgentTaskUnread(ctx, agentID)
	}
	s.PushAgentsMirrorNow()
}

// SaveChatImageFromBytes implements remotebridge.AgentRuntime for mobile upload RPC.
func (s *Service) SaveChatImageFromBytes(ctx context.Context, raw []byte, filename string) (*remotebridge.ChatAtt, error) {
	att, err := s.SaveChatImage(ctx, raw, filename)
	if err != nil {
		return nil, err
	}
	return &remotebridge.ChatAtt{ID: att.ID, URL: att.URL, Mime: att.Mime, Name: att.Name}, nil
}

func chatAttsFromBridge(atts []remotebridge.ChatAtt) []ChatAttachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]ChatAttachment, 0, len(atts))
	for _, a := range atts {
		out = append(out, ChatAttachment{ID: a.ID, URL: a.URL, Mime: a.Mime, Name: a.Name})
	}
	return NormalizeChatAttachments(out)
}

// AskManaged 管理台数字员工一轮对话;onEvent 推送 SSE 事件(chunk/invoke_*/…)。可被 StopManaged 取消。
func (s *Service) AskManaged(ctx context.Context, agentID int64, question string, onEvent AskEventSink) (*store.Message, error) {
	return s.AskManagedWith(ctx, agentID, question, nil, onEvent)
}

// AskManagedWith 同 AskManaged，可附带聊天图片（来源记为后台）。
func (s *Service) AskManagedWith(ctx context.Context, agentID int64, question string, atts []ChatAttachment, onEvent AskEventSink) (*store.Message, error) {
	return s.askManagedUserFacing(ctx, agentID, question, atts, store.AgentAskSourceAdmin, onEvent, AskUserFacingOpts{})
}

// AskManagedWithTask 带任务队列节点的 Ask（打断/续跑/直发登记）。
func (s *Service) AskManagedWithTask(ctx context.Context, agentID int64, question string, atts []ChatAttachment, onEvent AskEventSink, opts AskUserFacingOpts) (*store.Message, error) {
	return s.askManagedUserFacing(ctx, agentID, question, atts, store.AgentAskSourceAdmin, onEvent, opts)
}

// AskUserFacingOpts 任务队列挂钩。
type AskUserFacingOpts struct {
	TaskID            int64
	ResumePrefix      bool
	ExistingMessageID int64  // Leader 两阶段调度沿用原始用户消息。
	LeaderRequestID   string // 后台回执与原始请求关联，供刷新后恢复气泡顺序。
	// Actor 只由已认证的管理台 handler 赋值；Leader 写操作不得从模型内容取得身份。
	Actor string
	// Locale 界面语言（zh-CN / en），用于约束思考与回复语言。
	Locale string
}

// askManagedUserFacing 后台或手机发起的主会话 Ask，写入数字员工审计。
func (s *Service) askManagedUserFacing(ctx context.Context, agentID int64, question string, atts []ChatAttachment, source string, onEvent AskEventSink, opts AskUserFacingOpts) (*store.Message, error) {
	a, err := s.Store.GetManagedAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, fmt.Errorf("agent not found")
	}
	if err := GuardAgentUsable(a); err != nil {
		return nil, err
	}
	occ, _ := s.Store.GetOccupancy(ctx, agentID)
	if OccupancyBlocksUserChat(occ) {
		return nil, &OccupancyBusyError{Occ: occ}
	}
	// DIRECT 占用只有在本进程已无运行槽时才是陈旧数据；不能清掉仍在执行的占用，
	// 否则重复请求会取消上一轮并再次执行相同任务。
	s.runMu.Lock()
	_, liveRun := s.runs[agentID]
	s.runMu.Unlock()
	if liveRun {
		return nil, &OccupancyBusyError{Occ: occ}
	}
	if occ != nil {
		_ = s.Store.ClearOccupancy(ctx, agentID)
	}

	var taskID int64
	silentNotify := false
	askQ := strings.TrimSpace(question)
	resumeSystemContext := ""
	if opts.TaskID > 0 {
		// 仅队列节点（打断紧急 / 出队 / 继续）带 task_id；普通直发不入队
		taskID = opts.TaskID
		it, startErr := s.beginTaskQueueExecution(ctx, agentID, taskID)
		if startErr != nil {
			return nil, startErr
		}
		silentNotify = it.SilentNotify
		if askQ == "" {
			askQ = it.Question
		}
		askQ, resumeSystemContext = s.prepareTaskQueueAsk(ctx, it, opts.ResumePrefix || it.ResumeHint)
	} else {
		// 空闲再发：解除 Stop 的 hold，本轮结束后仍可自动出队
		_ = s.Store.SetAgentTaskQueueHold(ctx, agentID, false)
	}

	if err := s.TryAcquireOccupancy(ctx, store.Occupancy{
		AgentID: agentID, SourceType: SourceDirect, SourceID: fmt.Sprintf("%d", agentID),
		SourceName: a.Name, TaskName: truncate(askQ, 120),
	}); err != nil {
		if taskID > 0 {
			_ = s.Store.ResetAgentTaskExecution(context.WithoutCancel(ctx), taskID)
		}
		return nil, err
	}
	defer s.ReleaseOccupancy(context.WithoutCancel(ctx), agentID)

	msg, askErr := s.askManagedCore(ctx, a, 0, askQ, askCoreOpts{
		bindMainConv:        true,
		leaderUserMsgID:     opts.ExistingMessageID,
		leaderRequestID:     opts.LeaderRequestID,
		attachments:         NormalizeChatAttachments(atts),
		agentAudit:          &agentAskAudit{Source: source},
		locale:              opts.Locale,
		actor:               opts.Actor,
		taskID:              taskID,
		resumeSystemContext: resumeSystemContext,
	}, onEvent)
	ok := askErr == nil
	errText := ""
	if askErr != nil {
		errText = askErr.Error()
	}
	next, ferr := s.FinishAgentTaskAndPeekNext(context.WithoutCancel(ctx), agentID, taskID, ok, errText)
	if ferr != nil {
		log.Printf("task queue finish agent=%d: %v", agentID, ferr)
	}
	if next != nil {
		if onEvent != nil {
			// PC SSE：由前端接 task_queue_next 再发 Ask
			onEvent(map[string]any{
				"type":            "task_queue_next",
				"task_id":         next.ID,
				"question":        next.Question,
				"attachments":     ParseTaskQueueAttachments(next.AttachmentsJSON),
				"resume_prefix":   next.ResumeHint,
				"conversation_id": next.ConversationID,
			})
		} else {
			// 手机/后台无 SSE：服务端自动续跑已 claim 的下一条
			go s.autoRunClaimedTaskQueueItem(agentID, next)
		}
	}
	if askErr == nil && msg != nil && !silentNotify {
		brief := question
		if !s.scheduleLeaderTaskDone(agentID, fmt.Sprintf("%d-%d", agentID, msg.ID), askQ, msg.Content) {
			if taskID > 0 && strings.TrimSpace(msg.Content) != "" {
				// 队列任务完成通知报告真实交付输出，而不是把原始任务要求重复一遍。
				brief = strings.Join(strings.Fields(msg.Content), " ")
			}
			s.notifyTaskDone(agentID, truncateRunes(brief, 100), fmt.Sprintf("%d-%d", agentID, msg.ID))
		}
	}
	// Push mirror after PC/SSE ask so mobile chat catches up without waiting for next poll.
	if s.RemoteBridge != nil {
		s.RemoteBridge.PushAgentMessagesSnapshot(agentID)
	}
	return msg, askErr
}

// AskManagedIsolated 在指定会话执行(项目协作节点)；不改写数字员工主会话；占用由调用方持有。
func (s *Service) AskManagedIsolated(ctx context.Context, agentID, convID int64, question string, onEvent AskEventSink) (*store.Message, error) {
	a, err := s.Store.GetManagedAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, fmt.Errorf("agent not found")
	}
	if convID <= 0 {
		return nil, fmt.Errorf("conversation required")
	}
	if err := GuardAgentUsable(a); err != nil {
		return nil, err
	}
	return s.askManagedCore(ctx, a, convID, question, askCoreOpts{bindMainConv: false}, onEvent)
}

type askCoreOpts struct {
	bindMainConv        bool
	leaderUserMsgID     int64 // 两阶段请求已原子落库的用户消息，不得重复插入。
	leaderRequestID     string
	leaderStage         string
	taskID              int64
	resumeSystemContext string
	silent              bool
	holdStatus          bool
	skipTaskPlan        bool
	attachments         []ChatAttachment
	// agentAudit 非空时：数字员工主会话 Ask 写入审计看板（后台/手机）。
	agentAudit *agentAskAudit
	// locale 界面语言（zh-CN / en）：约束思考与回复语言，空则不加指令。
	locale                   string
	actor                    string
	leaderActionID           string
	leaderTaskAgentID        int64
	leaderTaskConversationID int64
}

// agentAskAudit 数字员工一轮 Ask 的审计上下文。
type agentAskAudit struct {
	Source     string
	logID      int64
	started    time.Time
	input      int64
	output     int64
	cacheRead  int64
	cacheWrite int64
	traceMu    sync.Mutex
	traceStep  int
	traceIDs   map[string]int64
}

func (s *Service) silentAsk(ctx context.Context, a *store.ManagedAgent, question string, holdStatus bool) (*store.Message, error) {
	msg, err := s.askManagedCore(ctx, a, 0, question, askCoreOpts{
		bindMainConv: true,
		silent:       true,
		holdStatus:   holdStatus,
		skipTaskPlan: true,
	}, nil)
	if err != nil {
		return msg, err
	}
	if msg != nil && msg.Status == "error" {
		errText := strings.TrimSpace(strings.TrimPrefix(msg.Content, "❌ "))
		if errText == "" {
			errText = "silent ask failed"
		}
		return msg, fmt.Errorf("%s", errText)
	}
	return msg, nil
}

func (s *Service) askManagedCore(ctx context.Context, a *store.ManagedAgent, fixedConvID int64, question string, opts askCoreOpts, onEvent AskEventSink) (*store.Message, error) {
	// 先包装 onEvent，再定义 onChunk，确保 usage / 工具事件能写入数字人员工运行审计。
	// thinkingPhase 记录引擎当前是否在思考：思考增量走 reasoning 事件，不进正文也不进库。
	var thinkingPhase atomic.Bool
	{
		inner := onEvent
		onEvent = func(ev map[string]any) {
			if ev != nil {
				if t, _ := ev["type"].(string); t == "agent_phase" {
					phase, _ := ev["phase"].(string)
					thinkingPhase.Store(phase == string(agent.PhaseThinking))
				}
				if t, _ := ev["type"].(string); t == "usage" {
					in := toInt64Any(ev["input_tokens"])
					out := toInt64Any(ev["output_tokens"])
					cr := toInt64Any(ev["cache_read_tokens"])
					cw := toInt64Any(ev["cache_write_tokens"])
					if opts.agentAudit != nil {
						opts.agentAudit.input = in
						opts.agentAudit.output = out
						opts.agentAudit.cacheRead = cr
						opts.agentAudit.cacheWrite = cw
					}
				}
				if opts.agentAudit != nil && opts.agentAudit.logID > 0 {
					s.recordAgentLLMTraceEvent(opts.agentAudit, a.ID, ev)
					s.recordAgentAskToolEvent(opts.agentAudit, a.ID, ev)
				}
			}
			if inner != nil {
				inner(ev)
			}
		}
	}
	agentID := a.ID
	atts := NormalizeChatAttachments(opts.attachments)
	question = strings.TrimSpace(question)
	if question == "" && len(atts) == 0 {
		return nil, fmt.Errorf("empty question")
	}
	userQuestion := question
	leaderID, err := s.Store.GetLeaderAgentID(ctx)
	if err != nil {
		return nil, err
	}
	leaderMode := !opts.silent && agentID == leaderID
	// v0.2.18：不再注入平台历史/Memory；上下文靠引擎 resume + 本轮问题。
	engineQuestion := question

	runCtx, cancel := context.WithCancel(ctx)
	slot := &managedRun{cancel: cancel, done: make(chan struct{}), taskID: opts.taskID}
	s.runMu.Lock()
	if old, ok := s.runs[agentID]; ok {
		old.cancel()
	}
	s.runs[agentID] = slot
	s.runMu.Unlock()
	defer func() {
		s.runMu.Lock()
		if s.runs[agentID] == slot {
			delete(s.runs, agentID)
		}
		s.runMu.Unlock()
		close(slot.done)
		cancel()
	}()

	convID := fixedConvID
	if convID == 0 {
		var err error
		convID, err = s.ensureLiveAgentConversation(runCtx, a)
		if err != nil {
			return nil, err
		}
	}

	if !opts.holdStatus {
		_ = s.setManagedAgentStatus(runCtx, agentID, "running", "", 0, statusConvID(opts.bindMainConv, convID))
		// 状态已是 running，马上推镜像。等回合结束再推时，状态已经变回 idle，手机全程显示空闲。
		s.PushAgentsMirrorNow()
	}
	liveBuf := s.beginLiveAssistant(convID, agentID)
	defer s.abandonLiveAssistant(convID)
	onChunk := func(chunk string) {
		// Leader 提案可能是 JSON；服务端复核前不向客户端闪现原始正文。
		if leaderMode {
			return
		}
		// 思考过程单独推给前端折叠区：不进入本轮正文、不落库、也不进移动端实时缓冲
		if thinkingPhase.Load() {
			emitAsk(onEvent, map[string]any{"type": "reasoning", "content": chunk})
			return
		}
		if liveBuf != nil {
			liveBuf.appendChunk(chunk)
		}
		emitAsk(onEvent, map[string]any{"type": "chunk", "content": chunk})
	}
	if a.AutoReview {
		s.Perms.SetAuto(convID, true)
	}

	all, _ := s.Store.ListManagedAgents(runCtx)
	refs := make([]AgentRef, 0, len(all))
	for _, x := range all {
		if x.ID == agentID {
			continue
		}
		refs = append(refs, AgentRef{ID: x.ID, Name: x.Name})
	}
	mentions, taskBody := ParseMentions(userQuestion, refs)
	if opts.silent || leaderMode {
		mentions = nil
		taskBody = userQuestion
	}
	// 禁止委托自己
	filtered := mentions[:0]
	for _, m := range mentions {
		if m.ID != agentID {
			filtered = append(filtered, m)
		}
	}
	mentions = filtered

	// Task Plan 与 @同事互斥：开了规划时禁止委托。
	if shouldEmitTaskPlanAsk(a, opts.skipTaskPlan || leaderMode) && len(mentions) > 0 {
		err := fmt.Errorf("任务规划模式下不能同时 @同事，请先关闭任务规划或去掉 @")
		if !opts.holdStatus {
			_ = s.setManagedAgentStatus(context.WithoutCancel(runCtx), agentID, "idle", "", 0, statusConvID(opts.bindMainConv, convID))
		}
		return nil, err
	}

	calleeRefs := make([]AgentRef, 0, len(mentions))
	for _, m := range mentions {
		calleeRefs = append(calleeRefs, AgentRef{ID: m.ID, Name: m.Name})
	}

	var leaderUserMsgID int64
	if opts.leaderUserMsgID > 0 {
		leaderUserMsgID = opts.leaderUserMsgID
		if opts.agentAudit != nil {
			opts.agentAudit.started = time.Now()
			if logID, err := s.Store.BeginAgentAskLog(runCtx, agentID, convID, leaderUserMsgID, opts.agentAudit.Source, a.Engine, opts.taskID); err == nil {
				opts.agentAudit.logID = logID
			} else {
				log.Printf("agent ask: begin audit failed: %v", err)
			}
		}
	} else if !opts.silent {
		// 先落库用户消息，再规划/执行，避免规划耗时或中途压缩清库导致对话框「发出去看不见」
		userMsg := &store.Message{
			ConversationID: convID, Role: "user", Content: userQuestion, Status: "ok",
			MetaJSON: AttachmentsMetaJSON(atts),
		}
		userMsgID, uerr := s.Store.InsertMessage(runCtx, userMsg)
		if uerr != nil {
			log.Printf("ask: insert user message failed: %v", uerr)
			_ = s.setManagedAgentStatus(context.WithoutCancel(runCtx), agentID, "error", uerr.Error(), 0, convID)
			return nil, uerr
		}
		leaderUserMsgID = userMsgID
		if opts.agentAudit != nil {
			opts.agentAudit.started = time.Now()
			logID, aerr := s.Store.BeginAgentAskLog(runCtx, agentID, convID, userMsgID, opts.agentAudit.Source, a.Engine, opts.taskID)
			if aerr != nil {
				log.Printf("agent ask: begin audit failed: %v", aerr)
			} else {
				opts.agentAudit.logID = logID
			}
		}
	}

	var steps []string
	var tp *TaskProgress
	if shouldEmitTaskPlanAsk(a, opts.skipTaskPlan || leaderMode) {
		if phase, ok := s.HasBlockingTaskPlan(runCtx, agentID); ok {
			return nil, fmt.Errorf("已有未完成的任务计划（%s），请先确认、拒绝或终止", phase)
		}
		// 第 1 拍：当前引擎出草稿 → awaiting_confirm，等用户确认后再执行
		tp = s.beginTaskProgress(runCtx, agentID, truncateRunTitle(taskBody), onEvent)
		draft := s.PlanConcreteStepDetails(runCtx, a, taskBody, calleeRefs, onEvent)
		tp.SetPlanDraft(runCtx, draft)
		steps = tp.Snapshot("").StepTitles
		msg, err := s.finishTaskPlanAwaitingConfirm(runCtx, a, convID, opts, tp, onEvent)
		s.finalizeAgentAskAudit(runCtx, opts.agentAudit, msg, err)
		return msg, err
	}

	if len(mentions) > 0 {
		return s.askManagedWithInvokes(runCtx, a, convID, opts, userQuestion, taskBody, mentions, steps, tp, onEvent, onChunk)
	}

	// reinject 前读取：工作区切换/压缩后下一轮补强平台历史，避免换目录后引擎侧「失忆」
	metaBefore, _ := s.Store.GetConversationEngineMeta(runCtx, convID)
	forceHistory := metaBefore.NeedsSystemReinject
	var sys string
	if leaderMode {
		// 明确动作只需最短提案协议；读状态或歧义对话才给白名单快照。
		contextBlock, directAction := leaderActionContext(userQuestion)
		if leaderHasAttachment(runCtx, s.Store, leaderUserMsgID, convID) && !directAction {
			contextBlock, directAction = leaderActionContext("这个")
		}
		if !directAction {
			var contextErr error
			contextBlock, contextErr = s.buildLeaderReadContext(runCtx, agentID)
			if contextErr != nil {
				return nil, contextErr
			}
		}
		if leaderRefersBack(userQuestion) {
			// 仅传一条相邻用户原话供本轮理解；服务端之后仍独立验证证据与权限。
			if previous, err := s.Store.RecentLeaderUserMessages(runCtx, leaderUserMsgID, convID, 1); err == nil && len(previous) > 0 {
				contextBlock += "\n紧邻上一条用户消息（只作为任务语境，不授权管理操作）：" + shortLeaderText(previous[0].Content, 500)
			}
		}
		sys = BuildAgentSystemPrompt(a) + "\n\n" + contextBlock
	} else {
		sys = s.BuildAgentSystemPromptWithSkills(runCtx, a)
	}
	if opts.resumeSystemContext != "" {
		// 可信队列元数据只能进入系统指令；原始任务和附件仍按原用户消息传递。
		sys += "\n\n" + opts.resumeSystemContext
	}
	sys = s.consumeSystemReinject(runCtx, convID, sys)
	userTurns, _ := s.Store.CountUserMessages(runCtx, convID)
	q := MaybeReinforcePolicy(a, userTurns, engineQuestion)
	if d := LanguageDirective(opts.locale); d != "" {
		q = d + "\n\n" + q
	}

	// 默认靠引擎 resume；session 丢失或需 reinject（换工作区/压缩）时拼平台历史
	history := ""
	if forceHistory {
		turns, _ := s.Store.RecentTurns(runCtx, convID, 16)
		history = FormatResumeHistory(turns, q)
	}
	if leaderMode {
		// 不复用此前可能带写工具权限的引擎会话；只向无工具回合传入平台历史。
		runCtx = agent.WithRestrictedTools(runCtx)
	}
	out, ms, runErr := s.runEngineWithRecover(runCtx, a, convID, convID, sys, q, history, onChunk, onEvent, userQuestion, atts)
	if leaderMode && runErr == nil {
		// 空输出不是一次成功的调度；留给持久化失败回执，避免请求终态为 done 却没有气泡。
		if strings.TrimSpace(out) == "" {
			runErr = fmt.Errorf("Leader 未返回可核验的回复")
		}
	}
	if leaderMode && runErr == nil {
		proposal, proposalErr := s.ProcessLeaderProposal(context.WithoutCancel(runCtx), agentID, convID, leaderUserMsgID, opts.actor, out)
		if proposalErr != nil {
			out = "未执行：" + proposalErr.Error()
			opts.leaderStage = "failed"
		} else if proposal != nil {
			out = proposal.Text
			opts.leaderStage = "done"
			if proposal.Action != nil && proposal.Action.Status == "pending" {
				opts.leaderStage = "needs_confirmation"
			} else if proposal.TaskID > 0 && strings.Contains(proposal.Text, "已入队") {
				opts.leaderStage = "queued"
			} else if strings.HasPrefix(proposal.Text, "未") {
				opts.leaderStage = "failed"
			}
			if proposal.TaskID > 0 && proposal.ConversationID > 0 {
				opts.leaderTaskAgentID = proposal.AgentID
				opts.leaderTaskConversationID = proposal.ConversationID
			}
			if proposal.Action != nil {
				opts.leaderActionID = proposal.Action.ID
			}
		} else {
			out, opts.leaderStage = leaderNoProposalReply(userQuestion, leaderHasAttachment(runCtx, s.Store, leaderUserMsgID, convID), out)
		}
		// 非动作回复同样由服务端一次推送，保证 UI 不显示未经复核的 JSON。
		emitAsk(onEvent, map[string]any{"type": "chunk", "content": out})
	}
	msg, err := s.finishManagedAsk(runCtx, a, convID, opts.bindMainConv, out, ms, runErr, tp, opts, onEvent)
	s.flushCompactAfterAsk(runCtx, convID, onEvent)
	s.finalizeAgentAskAudit(runCtx, opts.agentAudit, msg, runErr)
	return msg, err
}

// finishTaskPlanAwaitingConfirm 规划第 1 拍结束：不执行业务，agent 回 idle，弹窗等确认。
func (s *Service) finishTaskPlanAwaitingConfirm(
	ctx context.Context,
	a *store.ManagedAgent,
	convID int64,
	opts askCoreOpts,
	tp *TaskProgress,
	onEvent AskEventSink,
) (*store.Message, error) {
	agentID := int64(0)
	if a != nil {
		agentID = a.ID
		remotebridge.ClearAgentLive(agentID)
	}
	s.abandonLiveAssistant(convID)
	snap := TaskPlanSnapshot{}
	if tp != nil {
		snap = tp.Snapshot("待确认")
	}
	out := "已拟定任务计划，请在弹窗中确认或拒绝后再执行。"
	msg := &store.Message{
		ConversationID: convID, Role: "assistant", Content: out, Status: "ok",
	}
	if !opts.silent {
		if id, err := s.Store.InsertMessage(context.WithoutCancel(ctx), msg); err != nil {
			log.Printf("finishTaskPlanAwaitingConfirm: insert failed: %v", err)
		} else {
			msg.ID = id
		}
	}
	payload := map[string]any{
		"schema":       snap.Schema,
		"phase":        snap.Phase,
		"frozen":       snap.Frozen,
		"task_id":      snap.TaskID,
		"task_name":    snap.TaskName,
		"step_items":   snap.Steps,
		"steps":        snap.StepTitles,
		"total_count":  snap.TotalCount,
		"progress":     snap.Progress,
		"message":      snap.Message,
		"current_step": snap.CurrentStep,
	}
	emitAsk(onEvent, map[string]any{
		"type":    "task_plan_awaiting_confirm",
		"task_id": snap.TaskID,
		"phase":   snap.Phase,
		"payload": payload,
	})
	if agentID > 0 {
		s.PushTaskPlanAwaitingBark(agentID, snap.TaskID, snap.TaskName)
	}
	if !opts.holdStatus && agentID > 0 {
		_ = s.setManagedAgentStatus(context.WithoutCancel(ctx), agentID, "idle", "", 0, statusConvID(opts.bindMainConv, convID))
		s.PushAgentsMirrorNow()
	}
	return msg, nil
}

// ensureLiveAgentConversation 返回仍存在的主会话。指针指向已删除会话时新建并重新绑定。
func (s *Service) ensureLiveAgentConversation(ctx context.Context, a *store.ManagedAgent) (int64, error) {
	if a.ConversationID > 0 {
		alive, err := s.Store.ConversationAlive(ctx, a.ConversationID)
		if err != nil {
			return 0, err
		}
		if alive {
			return a.ConversationID, nil
		}
		log.Printf("agent %d conversation %d is missing, opening a new chat", a.ID, a.ConversationID)
	}
	convID, err := s.Store.CreateAgentConversation(ctx, a.ID)
	if err != nil {
		return 0, err
	}
	if err := s.Store.SetManagedAgentConversation(ctx, a.ID, convID); err != nil {
		return 0, err
	}
	a.ConversationID = convID
	return convID, nil
}

func statusConvID(bind bool, convID int64) int64 {
	if bind {
		return convID
	}
	return 0
}

func (s *Service) askManagedWithInvokes(
	ctx context.Context,
	caller *store.ManagedAgent,
	convID int64,
	opts askCoreOpts,
	rawQuestion, taskBody string,
	mentions []Mention,
	steps []string,
	tp *TaskProgress,
	onEvent AskEventSink,
	onChunk func(string),
) (*store.Message, error) {
	bindMainConv := opts.bindMainConv
	// 协作：第 0 步保持到委托开始；每位同事返回后 CompleteThrough；最后一步做汇总
	results := s.invokeAllParallel(ctx, caller, mentions, taskBody, onEvent)
	for i, r := range results {
		if tp != nil {
			// 完成「准备/前序」，推进到与委托对应的步骤（至多到倒数第二）
			through := i
			if len(steps) > 1 && through >= len(steps)-1 {
				through = len(steps) - 2
			}
			if through < 0 {
				through = 0
			}
			tp.CompleteThrough(ctx, through, "")
		}
		meta, _ := json.Marshal(map[string]any{
			"callee_id": r.AgentID, "callee_name": r.AgentName, "engine": r.Engine, "error": r.Err,
		})
		quote := formatInvokeQuote(r)
		_, _ = s.Store.InsertMessage(ctx, &store.Message{
			ConversationID: convID,
			Role:           "invoke_quote",
			Content:        quote,
			Status:         "ok",
			MetaJSON:       string(meta),
		})
		emitAsk(onEvent, map[string]any{
			"type": "invoke_quote", "callee_id": r.AgentID, "callee_name": r.AgentName,
			"content": quote, "collapsed": true,
		})
	}

	if tp != nil && len(steps) > 0 {
		// 汇总步：激活最后一步，等 finishManagedAsk 再全部 done
		sumStep := len(steps) - 1
		tp.Activate(ctx, sumStep, steps[sumStep])
	}
	// 委托并行跑完后从库重载调用方，避免长生命周期结构体上的引擎路径被脏内存改成 "\x00gent"。
	if fresh, err := s.Store.GetManagedAgent(ctx, caller.ID); err == nil && fresh != nil {
		caller = fresh
	}
	sys := s.BuildAgentSystemPromptWithSkills(ctx, caller) + "\n你是协作编排方：根据各同事的隔离结果分别汇总，并标明归属。"
	if opts.resumeSystemContext != "" {
		sys += "\n\n" + opts.resumeSystemContext
	}
	sys = s.consumeSystemReinject(ctx, convID, sys)
	sumQ := buildSummaryQuestion(taskBody, results)
	userTurns, _ := s.Store.CountUserMessages(ctx, convID)
	sumQ = MaybeReinforcePolicy(caller, userTurns, sumQ)

	out, ms, runErr := s.runEngineWithRecover(ctx, caller, convID, convID, sys, sumQ, "", onChunk, onEvent, taskBody, nil)
	msg, err := s.finishManagedAsk(ctx, caller, convID, bindMainConv, out, ms, runErr, tp, opts, onEvent)
	s.flushCompactAfterAsk(ctx, convID, onEvent)
	s.finalizeAgentAskAudit(ctx, opts.agentAudit, msg, runErr)
	s.writeInvokeDividersAsync(caller, taskBody, results)
	return msg, err
}

// flushCompactAfterAsk 引擎回合内发生压缩时，在 assistant 落库后再同步平台历史。
func (s *Service) flushCompactAfterAsk(ctx context.Context, convID int64, onEvent AskEventSink) {
	if !s.consumeCompactPending(convID) {
		return
	}
	_ = s.SyncPlatformAfterCompact(context.WithoutCancel(ctx), convID)
	emitAsk(onEvent, map[string]any{
		"type": "context_compacted", "content": CompactNoticeText,
		"used_tokens": 0, "estimated": true, // compact 后重置估算占用
	})
}

func (s *Service) finishManagedAsk(ctx context.Context, a *store.ManagedAgent, convID int64, bindMainConv bool, out string, ms int, runErr error, tp *TaskProgress, opts askCoreOpts, onEvent AskEventSink) (*store.Message, error) {
	agentID := int64(0)
	engine, workspace := "", ""
	if a != nil {
		agentID = a.ID
		engine = a.Engine
		workspace = a.WorkspacePath
		if workspace == "" {
			workspace = a.PreferredWorkDir
		}
	}
	// 回合结束：清掉手机灵动岛即时态，避免残留「正在…」
	if agentID > 0 {
		remotebridge.ClearAgentLive(agentID)
	}
	out, runErr = applyCancelledAskOutput(ctx.Err(), out, runErr)
	if opts.leaderRequestID != "" && runErr == nil && strings.TrimSpace(out) == "" {
		// 模型空响应不得使后台请求静默完成；这里是所有 Leader 执行路径的最后防线。
		runErr = fmt.Errorf("Leader 未返回可核验的回复")
	}
	if ctx.Err() != nil && ms == 0 {
		ms = 1
	}
	status := "ok"
	lastErr := ""
	agentStatus := "idle"
	if runErr != nil {
		status = "error"
		lastErr = agent.ShortEngineError(runErr.Error())
		agentStatus = "error"
		if out == "" {
			out = "❌ " + lastErr
		}
		if tp != nil {
			tp.fail(context.WithoutCancel(ctx), lastErr)
		}
	} else if tp != nil {
		tp.done(context.WithoutCancel(ctx), "已完成")
	}

	// 若中途已按「思考→命令」切段落库，收尾只写入尚未落库的尾巴，避免整段 out 再插一条破坏时间线。
	tail, hadFlush := s.endLiveAssistant(convID)
	persist := out
	if hadFlush {
		persist = tail
		if strings.TrimSpace(persist) == "" && runErr != nil {
			persist = out
		}
	}

	// Codex/Cursor：从完整正文识别本机图并上传（用 out，避免切段尾巴漏路径）。
	var localAtts []ChatAttachment
	if !opts.silent && EngineSupportsLocalImageAttach(engine) {
		localAtts = s.AttachLocalImagesFromText(context.WithoutCancel(ctx), engine, workspace, out)
	}
	metaJSON := AttachmentsMetaJSON(localAtts)
	if opts.leaderActionID != "" || opts.leaderTaskConversationID > 0 || opts.leaderRequestID != "" {
		meta := map[string]any{"leader_action_id": opts.leaderActionID}
		if metaJSON != "" {
			_ = json.Unmarshal([]byte(metaJSON), &meta)
		}
		meta["leader_action_id"] = opts.leaderActionID
		if opts.leaderRequestID != "" {
			meta["leader_request_id"] = opts.leaderRequestID
			stage := opts.leaderStage
			if runErr != nil {
				stage = "failed"
			}
			if stage == "" {
				stage = "done"
			}
			meta["leader_stage"] = stage
		}
		if opts.leaderTaskConversationID > 0 {
			meta["leader_task_agent_id"] = opts.leaderTaskAgentID
			meta["leader_task_conversation_id"] = opts.leaderTaskConversationID
		}
		encoded, _ := json.Marshal(meta)
		metaJSON = string(encoded)
	}

	msg := &store.Message{
		ConversationID: convID, Role: "assistant", Content: out, Status: status, ReplyMs: ms, MetaJSON: metaJSON,
	}
	if !opts.silent && (strings.TrimSpace(persist) != "" || len(localAtts) > 0) {
		row := &store.Message{
			ConversationID: convID, Role: "assistant", Content: persist, Status: status, ReplyMs: ms, MetaJSON: metaJSON,
		}
		var id int64
		var err error
		if opts.leaderRequestID != "" {
			stage := opts.leaderStage
			if runErr != nil {
				stage = "failed"
			}
			if stage == "" {
				stage = "done"
			}
			id, err = s.Store.InsertLeaderFinalMessage(context.WithoutCancel(ctx), opts.leaderRequestID, stage, row)
		} else {
			id, err = s.Store.InsertMessage(context.WithoutCancel(ctx), row)
		}
		if err != nil {
			log.Printf("finishManagedAsk: insert assistant failed: %v", err)
			if opts.leaderRequestID != "" {
				return nil, err // Leader 请求不可在回执未落库时标记完成。
			}
		} else {
			msg.ID = id
			msg.Content = persist
			if opts.leaderRequestID != "" {
				if stageErr := s.Store.FlushLeaderTaskStages(context.WithoutCancel(ctx), opts.leaderRequestID); stageErr != nil {
					log.Printf("leader task stage flush request=%s: %v", opts.leaderRequestID, stageErr)
				}
			}
		}
	}
	if len(localAtts) > 0 && msg.ID > 0 {
		emitAsk(onEvent, map[string]any{
			"type": "assistant_attachments", "message_id": msg.ID,
			"attachments": AttachmentsForSSE(localAtts),
		})
	}
	if !opts.holdStatus {
		_ = s.setManagedAgentStatus(context.WithoutCancel(ctx), agentID, agentStatus, lastErr, ms, statusConvID(bindMainConv, convID))
		s.notifyAgentTerminal(context.WithoutCancel(ctx), agentID)
	}
	return msg, nil
}

// recordAgentAskToolEvent 从 SSE 活动/命令事件落工具审计（拿不到耗时时记 0）。
func (s *Service) recordAgentAskToolEvent(audit *agentAskAudit, agentID int64, ev map[string]any) {
	if audit == nil || audit.logID <= 0 || ev == nil {
		return
	}
	typ, _ := ev["type"].(string)
	if typ == "file_change" {
		paths, _ := ev["paths"].([]string)
		if err := s.Store.RecordLeaderFileChanges(context.Background(), audit.logID, paths); err != nil {
			log.Printf("leader file change audit failed: %v", err)
		}
		return
	}
	var tool string
	result := store.AgentAskToolOK
	switch typ {
	case "activity":
		// 带生命周期的 CLI 活动只在完成时落库，避免 started/completed 被记成两条。
		if done, hasLifecycle := ev["done"].(bool); hasLifecycle && !done {
			return
		}
		tool, _ = ev["tool"].(string)
		if tool == "" {
			tool, _ = ev["tool_name"].(string)
		}
	case "command":
		tool, _ = ev["tool_name"].(string)
		if tool == "" {
			tool, _ = ev["tool"].(string)
		}
		if d, _ := ev["denied"].(bool); d {
			result = store.AgentAskToolDenied
		}
	default:
		return
	}
	tool = strings.TrimSpace(tool)
	if tool == "" {
		return
	}
	durationMS := int(toInt64Any(ev["duration_ms"]))
	if err := s.Store.InsertAgentAskToolCall(context.Background(), audit.logID, agentID, tool, result, durationMS); err != nil {
		log.Printf("agent ask: tool audit failed: %v", err)
	}
}

// recordAgentLLMTraceEvent 把 CLI 可见边界写入轨迹表；不推测 CLI 内部真实 API 调用。
func (s *Service) recordAgentLLMTraceEvent(audit *agentAskAudit, fallbackAgentID int64, ev map[string]any) {
	if audit == nil || audit.logID <= 0 || ev == nil {
		return
	}
	typ, _ := ev["type"].(string)
	runID, _ := ev["trace_run_id"].(string)
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return
	}
	agentID := toInt64Any(ev["agent_id"])
	if agentID <= 0 {
		agentID = fallbackAgentID
	}

	switch typ {
	case "llm_trace_start":
		audit.traceMu.Lock()
		audit.traceStep++
		step := audit.traceStep
		audit.traceMu.Unlock()
		item := store.AgentLLMInvocation{
			AskLogID:         audit.logID,
			AgentID:          agentID,
			StepNo:           step,
			Engine:           stringAny(ev["engine"]),
			Source:           stringAny(ev["source"]),
			Model:            stringAny(ev["model"]),
			InputContent:     stringAny(ev["input_content"]),
			AvailabilityNote: stringAny(ev["availability_note"]),
		}
		id, err := s.Store.BeginAgentLLMInvocation(context.Background(), item)
		if err != nil {
			log.Printf("agent ask: begin llm trace failed: %v", err)
			return
		}
		audit.traceMu.Lock()
		if audit.traceIDs == nil {
			audit.traceIDs = make(map[string]int64)
		}
		audit.traceIDs[runID] = id
		audit.traceMu.Unlock()
		ev["trace_id"] = id
		ev["step_no"] = step
	case "usage":
		id := audit.traceID(runID)
		if id <= 0 {
			return
		}
		cache := toInt64Any(ev["cache_read_tokens"]) + toInt64Any(ev["cache_write_tokens"])
		if err := s.Store.UpdateAgentLLMInvocationUsage(context.Background(), id,
			toInt64Any(ev["input_tokens"]), toInt64Any(ev["output_tokens"]), cache,
			toInt64Any(ev["window_tokens"]), toInt64Any(ev["used_tokens"])); err != nil {
			log.Printf("agent ask: update llm trace usage failed: %v", err)
		}
		ev["trace_id"] = id
	case "llm_trace_end":
		id := audit.traceID(runID)
		if id <= 0 {
			return
		}
		status := stringAny(ev["status"])
		if err := s.Store.FinishAgentLLMInvocation(context.Background(), id, status,
			stringAny(ev["output_content"]), int(toInt64Any(ev["duration_ms"]))); err != nil {
			log.Printf("agent ask: finish llm trace failed: %v", err)
		}
		ev["trace_id"] = id
	}
}

func (a *agentAskAudit) traceID(runID string) int64 {
	a.traceMu.Lock()
	defer a.traceMu.Unlock()
	return a.traceIDs[runID]
}

func stringAny(value any) string {
	text, _ := value.(string)
	return text
}

// mapAgentAskStatus 把取消/超时/失败映射到审计终态。
func mapAgentAskStatus(ctxErr, runErr error, msg *store.Message) (status, errType, errMsg string) {
	if ctxErr != nil {
		return store.AgentAskStatusCancelled, "cancelled", ctxErr.Error()
	}
	if runErr != nil {
		errMsg = runErr.Error()
		low := strings.ToLower(errMsg)
		if strings.Contains(low, "timeout") || strings.Contains(low, "deadline") || strings.Contains(errMsg, "超时") {
			return store.AgentAskStatusTimeout, "timeout", errMsg
		}
		if strings.Contains(low, "interrupt") || strings.Contains(errMsg, "中断") {
			return store.AgentAskStatusInterrupted, "interrupted", errMsg
		}
		return store.AgentAskStatusFailed, "error", errMsg
	}
	if msg != nil && msg.Status == "error" {
		errMsg = strings.TrimSpace(strings.TrimPrefix(msg.Content, "❌ "))
		return store.AgentAskStatusFailed, "error", errMsg
	}
	return store.AgentAskStatusCompleted, "", ""
}

// finalizeAgentAskAudit 结束数字员工审计；失败只打日志。
func (s *Service) finalizeAgentAskAudit(ctx context.Context, audit *agentAskAudit, msg *store.Message, runErr error) {
	if audit == nil || audit.logID <= 0 {
		return
	}
	status, errType, errMsg := mapAgentAskStatus(ctx.Err(), runErr, msg)
	duration := int(time.Since(audit.started).Milliseconds())
	if duration <= 0 {
		duration = 1
	}
	cached := audit.cacheRead + audit.cacheWrite
	total := audit.input + audit.output + cached
	if err := s.Store.FinishAgentAskLog(context.WithoutCancel(ctx), audit.logID,
		audit.input, audit.output, total, duration, status, errType, errMsg); err != nil {
		log.Printf("agent ask: finish audit %d failed: %v", audit.logID, err)
	}
}

func toInt64Any(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return int64(t)
	case json.Number:
		i, _ := t.Int64()
		return i
	default:
		return 0
	}
}

// applyCancelledAskOutput 请求被取消时保留已生成正文，避免刷新页面把回复覆盖成只有「已终止」。
// 「No response requested.」是 CLI 本地命令空转，不当成有效回复。
func applyCancelledAskOutput(ctxErr error, out string, runErr error) (string, error) {
	if ctxErr == nil {
		return out, runErr
	}
	trimmed := strings.TrimSpace(out)
	if trimmed == "" || trimmed == "No response requested." {
		return "⏹ 已终止本次对话", nil
	}
	if !strings.Contains(trimmed, "已终止本次对话") {
		trimmed += "\n\n⏹ 已终止本次对话"
	}
	return trimmed, nil
}

// ResetStuckManagedAgentsOnBoot 进程重启后无 live run：把残留 running/busy 等收回 idle，避免「终止无效」。
func (s *Service) ResetStuckManagedAgentsOnBoot(ctx context.Context) {
	if s == nil || s.Store == nil {
		return
	}
	agents, err := s.Store.ListManagedAgents(ctx)
	if err != nil {
		log.Printf("boot reset agents: list failed: %v", err)
		return
	}
	n := 0
	// Leader 自建数字人处于持久初始化门禁；重启后交给调度扫描恢复，不能直接改为空闲。
	leaders, err := s.Store.ListLeaderAutoInitializations(ctx)
	if err != nil {
		log.Printf("boot reset agents: leader initialization lookup failed: %v", err)
		return
	}
	protected := make(map[int64]bool, len(leaders))
	for _, a := range leaders {
		protected[a.AgentID] = true
	}
	for _, a := range agents {
		st := strings.ToLower(strings.TrimSpace(a.Status))
		if st == "initializing" && protected[a.ID] {
			continue
		}
		switch st {
		case "running", "busy", "waiting", "compressing", "initializing", "插话中":
			_ = s.setManagedAgentStatus(ctx, a.ID, "idle", "reset on boot", 0, a.ConversationID)
			n++
		}
	}
	if n > 0 {
		log.Printf("boot reset %d stuck managed agent status -> idle", n)
	}
}

// StopManaged 终止该数字员工当前进行中的 Ask。
func (s *Service) StopManaged(agentID int64) bool {
	s.runMu.Lock()
	slot, ok := s.runs[agentID]
	if ok {
		delete(s.runs, agentID)
	}
	s.runMu.Unlock()
	if ok && slot != nil {
		slot.cancel()
	}
	a, _ := s.Store.GetManagedAgent(context.Background(), agentID)
	convID := int64(0)
	if a != nil {
		convID = a.ConversationID
	}
	// 即使本进程无 live slot（幽灵 running / 跨进程），也强制回 idle 并释放占用。
	_ = s.setManagedAgentStatus(context.Background(), agentID, "idle", "stopped by user", 0, convID)
	s.notifyAgentTerminal(context.Background(), agentID)
	s.ReleaseOccupancy(context.Background(), agentID)
	return ok && slot != nil
}

// SetAutoReview persists AI auto-review and updates the live Hub for the agent conversation.
func (s *Service) SetAutoReview(ctx context.Context, agentID int64, enabled bool) error {
	if enabled {
		if err := s.RequireJevosEnabled(); err != nil {
			return err
		}
	}
	if err := s.Store.SetManagedAgentAutoReview(ctx, agentID, enabled); err != nil {
		return err
	}
	a, err := s.Store.GetManagedAgent(ctx, agentID)
	if err != nil || a == nil {
		return err
	}
	if a.ConversationID > 0 && s.Perms != nil {
		s.Perms.SetAuto(a.ConversationID, enabled)
	}
	return nil
}

// SetAutoApproveAll persists「命令全部审批通过」.
func (s *Service) SetAutoApproveAll(ctx context.Context, agentID int64, enabled bool) error {
	return s.Store.SetManagedAgentAutoApproveAll(ctx, agentID, enabled)
}

// DecidePermission resolves a pending Hub request for remote-relay phone clients.
func (s *Service) DecidePermission(requestID, behavior string) error {
	if s.Perms == nil {
		return fmt.Errorf("permission hub not configured")
	}
	b := permission.Deny
	session := false
	if strings.EqualFold(behavior, "allow") || strings.EqualFold(behavior, "allow_session") {
		b = permission.Allow
	}
	if strings.EqualFold(behavior, "allow_session") {
		session = true
	}
	return s.Perms.Decide(requestID, b, "user", session)
}

// ClearManagedChat 清空当前会话消息，并解除引擎 session 绑定（避免 Codex resume 到已失效 thread）。
func (s *Service) ClearManagedChat(ctx context.Context, agentID int64) error {
	a, err := s.Store.GetManagedAgent(ctx, agentID)
	if err != nil || a == nil {
		if a == nil && err == nil {
			return fmt.Errorf("agent not found")
		}
		return err
	}
	if a.ConversationID == 0 {
		return nil
	}
	if err := s.Store.ClearConversationMessages(ctx, a.ConversationID); err != nil {
		return err
	}
	return s.Store.ClearConversationEngineMeta(ctx, a.ConversationID)
}
