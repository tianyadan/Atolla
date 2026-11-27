package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"atolla/server/internal/store"
)

// LeaderProposalResult 只包含平台核实后的结果，模型不能自行声明动作成功。
type LeaderProposalResult struct {
	Text           string                     `json:"text"`
	TaskID         int64                      `json:"task_id,omitempty"`
	AgentID        int64                      `json:"agent_id,omitempty"`
	ConversationID int64                      `json:"conversation_id,omitempty"`
	Action         *store.LeaderActionRequest `json:"action,omitempty"`
}

type leaderProposal struct {
	Action        string `json:"action"`
	Name          string `json:"name"`
	Role          string `json:"role"`
	Engine        string `json:"engine"`
	Prompt        string `json:"prompt"`
	AgentID       int64  `json:"agent_id"`
	TaskID        int64  `json:"task_id"`
	Task          string `json:"task"`
	Project       string `json:"project"`
	Direction     string `json:"direction"`
	Path          string `json:"path"`
	IncludePaused bool   `json:"include_paused"`
}

type leaderActionParams struct {
	AgentID       int64   `json:"agent_id"`
	AgentName     string  `json:"agent_name,omitempty"`
	TaskID        int64   `json:"task_id,omitempty"`
	RunningTaskID int64   `json:"running_task_id,omitempty"`
	QueueIDs      []int64 `json:"queue_ids,omitempty"`
	IncludePaused bool    `json:"include_paused,omitempty"`
}

// ProcessLeaderProposal 对模型的结构化提案执行独立鉴权与确定性复核。
// nil 表示普通聊天；未被白名单接受的提案不能产生写操作。
func (s *Service) ProcessLeaderProposal(ctx context.Context, leaderID, convID, messageID int64, actor, raw string) (*LeaderProposalResult, error) {
	var envelope struct {
		LeaderAction *leaderProposal `json:"leader_action"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &envelope) != nil || envelope.LeaderAction == nil {
		return nil, nil
	}
	if leaderID <= 0 || messageID <= 0 || convID <= 0 || strings.TrimSpace(actor) == "" {
		return nil, fmt.Errorf("Leader 身份或消息无效")
	}
	current, err := s.Store.GetLeaderAgentID(ctx)
	if err != nil || current != leaderID {
		return nil, fmt.Errorf("Leader 身份已变化")
	}
	belongs, err := s.Store.LeaderConversationBelongsTo(ctx, convID, leaderID)
	if err != nil || !belongs {
		return nil, fmt.Errorf("Leader 会话无效")
	}
	userText, err := s.Store.LeaderUserMessageText(ctx, messageID, convID)
	if err != nil {
		return nil, fmt.Errorf("Leader 用户消息无效")
	}
	if old, err := s.Store.GetLeaderActionByMessage(ctx, messageID); err != nil {
		return nil, err
	} else if old != nil {
		if old.Actor != actor {
			return nil, fmt.Errorf("动作不属于当前用户")
		}
		return leaderActionResult(old), nil
	}
	p := envelope.LeaderAction
	// 派发可承接紧邻上文和本轮截图；其他管理动作仍须本轮原文单独授权。
	dispatchEvidence := userText
	if p.Action == "dispatch_task" {
		groundedTask, evidence, groundErr := s.groundedLeaderDispatch(ctx, convID, messageID, p)
		if groundErr != nil {
			return nil, groundErr
		}
		p.Task, dispatchEvidence = groundedTask, evidence
	}
	// 提案只允许提取用户明说的信号，不能通过伪造项目/路径/目标扩大权限。
	for _, signal := range []string{p.Project, p.Path} {
		if signal != "" && !strings.Contains(strings.ToLower(dispatchEvidence), strings.ToLower(strings.TrimSpace(signal))) {
			return nil, fmt.Errorf("匹配条件必须来自用户原话")
		}
	}
	// 方向过滤会改变候选集合，因此不能由模型凭空补上前端/后端标签。
	directionText := strings.ToLower(dispatchEvidence)
	frontExplicit := strings.Contains(directionText, "前端") || strings.Contains(directionText, "frontend")
	backExplicit := strings.Contains(directionText, "后端") || strings.Contains(directionText, "backend")
	if p.Direction != "" && ((p.Direction == "frontend" && !frontExplicit) || (p.Direction == "backend" && !backExplicit) || (p.Direction != "frontend" && p.Direction != "backend")) {
		return nil, fmt.Errorf("方向条件必须来自用户原话")
	}
	// 模型漏填方向也不能把用户明确的前端任务交给纯后端数字人。
	requestedDirection := p.Direction
	if requestedDirection == "" && frontExplicit != backExplicit {
		if frontExplicit {
			requestedDirection = "frontend"
		} else {
			requestedDirection = "backend"
		}
	}
	// 岗位标签只能来自用户原话。多个岗位同时出现时不猜单一负责人。
	requestedRole := ""
	for _, role := range []string{"移动端", "测试", "运维", "设计", "文档"} {
		if strings.Contains(dispatchEvidence, role) {
			if requestedRole != "" {
				requestedRole = "ambiguous"
				break
			}
			requestedRole = role
		}
	}
	// UI / QA 是用户常用的口述岗位别名，不依赖模型额外补标签。
	if requestedRole == "" {
		switch {
		case strings.Contains(directionText, "ui"), strings.Contains(directionText, "ux"), strings.Contains(directionText, "design"):
			requestedRole = "设计"
		case strings.Contains(directionText, "qa"), strings.Contains(directionText, "test"):
			requestedRole = "测试"
		}
	}
	if requestedDirection != "" {
		requestedRole = ""
	}
	if p.Action != "dispatch_task" && p.Action != "create_agent" && p.Action != "query_task" {
		if p.AgentID <= 0 {
			return nil, fmt.Errorf("操作必须明确指定数字人")
		}
		agent, err := s.Store.GetManagedAgent(ctx, p.AgentID)
		if err != nil {
			return nil, err
		}
		if agent == nil || (!strings.Contains(userText, agent.Name) && !strings.Contains(userText, fmt.Sprintf("#%d", p.AgentID))) {
			return nil, fmt.Errorf("目标数字人必须来自用户原话")
		}
	}
	if (p.Action == "prioritize_next" || p.Action == "force_run" || p.Action == "cancel_task") && !strings.Contains(userText, fmt.Sprintf("%d", p.TaskID)) {
		return nil, fmt.Errorf("目标任务编号必须来自用户原话")
	}
	if p.IncludePaused && !strings.Contains(userText, "待续") && !strings.Contains(userText, "暂停") && !strings.Contains(strings.ToLower(userText), "paused") {
		return nil, fmt.Errorf("用户未明确要求包含待续任务")
	}
	if p.Action == "force_run" && !strings.Contains(userText, "强制") && !strings.Contains(userText, "打断") {
		return nil, fmt.Errorf("用户未明确要求强制打断")
	}
	if p.Action == "pause_current" && !strings.Contains(userText, "打断") && !strings.Contains(userText, "暂停") && !strings.Contains(userText, "停止") {
		return nil, fmt.Errorf("用户未明确要求打断当前任务")
	}
	if p.Action == "query_task" {
		if p.TaskID <= 0 || !leaderUserMentionedTaskID(userText, p.TaskID) {
			return nil, fmt.Errorf("任务编号必须来自用户原话")
		}
		item, err := s.Store.GetAgentTaskQueueItem(ctx, p.TaskID)
		if err != nil {
			return nil, err
		}
		if item == nil || item.AgentID == leaderID {
			return &LeaderProposalResult{Text: "没有找到该任务。"}, nil
		}
		a, err := s.Store.GetManagedAgent(ctx, item.AgentID)
		if err != nil {
			return nil, err
		}
		if a == nil {
			return &LeaderProposalResult{Text: "该任务所属数字人已不存在。"}, nil
		}
		text := fmt.Sprintf("任务 #%d · %s · %s。", item.ID, a.Name, item.Status)
		if item.Status == store.TaskFailed {
			text += "失败原因：" + truncate(item.ErrorText, 120) + "。"
		}
		if item.Status == store.TaskDone {
			text += "已完成；请打开原对话核对具体结果。"
		}
		return &LeaderProposalResult{Text: text, TaskID: item.ID, AgentID: item.AgentID, ConversationID: item.ConversationID}, nil
	}
	if p.Action == "clear_queue" || p.Action == "delete_agent" || p.Action == "force_run" || p.Action == "pause_current" {
		return s.proposeSensitiveLeaderAction(ctx, leaderID, convID, messageID, actor, p)
	}
	if p.Action == "create_agent" || p.Action == "update_prompt" || p.Action == "cancel_task" {
		return s.applyLeaderManagementAction(ctx, leaderID, convID, messageID, actor, userText, p)
	}
	if p.Action == "prioritize_next" {
		if p.AgentID <= 0 || p.AgentID == leaderID || p.TaskID <= 0 {
			return nil, fmt.Errorf("目标任务无效")
		}
		item, err := s.Store.GetAgentTaskQueueItem(ctx, p.TaskID)
		if err != nil {
			return nil, err
		}
		if item == nil || item.AgentID != p.AgentID || (item.Status != store.TaskQueued && item.Status != store.TaskPaused) || IsPlanQueueItem(item) {
			return nil, fmt.Errorf("目标任务不是可调整的待做任务")
		}
		actionID, err := newLeaderActionID()
		if err != nil {
			return nil, err
		}
		action := store.LeaderActionRequest{ID: actionID, MessageID: messageID, ConversationID: convID, LeaderID: leaderID, Actor: actor, Action: p.Action, Payload: raw, Summary: fmt.Sprintf("任务 #%d 调整为下一项", p.TaskID), Status: "executing", ExpiresAt: time.Now().Add(5 * time.Minute)}
		unlock := s.taskQueueLock(p.AgentID)
		err = s.Store.CreateLeaderPrioritize(ctx, action, p.AgentID, p.TaskID)
		unlock()
		if err != nil {
			if old, lookupErr := s.Store.GetLeaderActionByMessage(ctx, messageID); lookupErr == nil && old != nil && old.Actor == actor {
				return leaderActionResult(old), nil
			}
			return &LeaderProposalResult{Text: "未调整：" + err.Error()}, nil
		}
		result := LeaderProposalResult{Text: fmt.Sprintf("任务 #%d 已调整为下一项；当前任务不受影响。", p.TaskID), AgentID: p.AgentID, TaskID: p.TaskID}
		return &result, nil
	}
	if p.Action != "dispatch_task" {
		return &LeaderProposalResult{Text: "该操作尚未接通，请勿将其视为已执行。"}, nil
	}
	if len(strings.TrimSpace(p.Task)) == 0 || len(p.Task) > 16000 {
		return nil, fmt.Errorf("任务内容为空或过长")
	}
	agents, err := s.Store.ListManagedAgents(ctx)
	if err != nil {
		return nil, err
	}
	var candidates []leaderDispatchCandidate
	var excluded []store.LeaderDispatchScore
	workerCount, unavailableCount, minWaiting := 0, 0, int(^uint(0)>>1)
	allBusy := true
	for _, a := range agents {
		if a.ID == leaderID {
			continue
		}
		workerCount++
		if a.Status == AgentStatusInitializing || a.Status == "error" || a.Status == "disabled" {
			unavailableCount++
			excluded = append(excluded, store.LeaderDispatchScore{AgentID: a.ID, AgentName: a.Name, Excluded: "不可用：" + a.Status})
			continue
		}
		if p.AgentID > 0 {
			if a.ID == p.AgentID && (strings.Contains(userText, a.Name) || strings.Contains(userText, fmt.Sprintf("#%d", a.ID))) {
				candidates = append(candidates, leaderDispatchCandidate{Agent: a})
			}
			continue
		}
		active, err := s.Store.CountAgentTaskActive(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		if active >= store.TaskQueueMaxActive {
			unavailableCount++
			excluded = append(excluded, store.LeaderDispatchScore{AgentID: a.ID, AgentName: a.Name, Active: active, Excluded: "队列已满"})
			continue
		}
		items, err := s.Store.ListAgentTaskQueue(ctx, a.ID, 0)
		if err != nil {
			return nil, err
		}
		waiting := 0
		for _, item := range items {
			if item.Status == store.TaskQueued || item.Status == store.TaskPaused {
				waiting++
			}
		}
		history, err := s.Store.RecentAgentUserRequests(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		completed, err := s.Store.RecentCompletedLeaderWork(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		// 明确的前后端任务不派给只做相反方向、且没有相关实践的岗位。
		if p.AgentID == 0 && leaderRoleContradicts(a.JobRole, requestedDirection) {
			practiced := false
			for _, previous := range history {
				if leaderRoleInText(strings.ToLower(previous), requestedDirection, requestedRole) {
					practiced = true
					break
				}
			}
			for _, work := range completed {
				if leaderRoleInText(strings.ToLower(work.Question), requestedDirection, requestedRole) {
					practiced = true
					break
				}
			}
			if !practiced {
				excluded = append(excluded, store.LeaderDispatchScore{AgentID: a.ID, AgentName: a.Name, Excluded: "岗位相反且无相关履历"})
				continue
			}
		}
		// 创建阈值只取真正能承接该岗位的健康候选，不能让无关岗位的空闲状态阻止扩容。
		if waiting < minWaiting {
			minWaiting = waiting
		}
		if a.Status != "running" && a.Status != "waiting" && a.Status != "compressing" {
			allBusy = false
		}
		busy := a.Status == "running" || a.Status == "waiting" || a.Status == "compressing"
		candidates = append(candidates, leaderDispatchCandidate{Agent: a, History: history, Completed: completed, Active: active, Busy: busy})
	}
	if p.AgentID == 0 && leaderShouldAutoCreate(workerCount, unavailableCount, len(candidates), allBusy, minWaiting) {
		count, err := s.Store.CountExistingLeaderAutoAgents(ctx)
		if err != nil {
			return nil, err
		}
		if count < 3 {
			reason := "所有可承担者忙碌，最短待办超过 2 项"
			if len(candidates) == 0 {
				reason = "无健康且岗位匹配的承接者"
			}
			creationScores := append([]store.LeaderDispatchScore{}, excluded...)
			if len(candidates) > 0 {
				_, ranked := explainLeaderDispatch(candidates, p.Task+" "+userText, p.Project, p.Path, requestedDirection, requestedRole)
				creationScores = append(ranked, creationScores...)
			}
			result, err := s.createLeaderAutoWorker(ctx, leaderID, convID, messageID, actor, raw, p, requestedDirection, requestedRole, reason, creationScores)
			if err == nil {
				return result, nil
			}
			// 创建失败不冒充成功，也不能把任务丢给已经报错的数字人。
			if len(candidates) == 0 {
				return s.queueLeaderPending(ctx, leaderID, convID, messageID, actor, raw, p, requestedRole, requestedDirection, "自动创建失败："+err.Error())
			}
		}
	}
	if len(candidates) == 0 {
		if p.AgentID > 0 {
			return nil, fmt.Errorf("指定的数字人不存在或不能接收任务")
		}
		return s.queueLeaderPending(ctx, leaderID, convID, messageID, actor, raw, p, requestedRole, requestedDirection, "当前没有健康且可接收的数字人")
	}
	target := candidates[0].Agent
	var scores []store.LeaderDispatchScore
	if p.AgentID == 0 {
		target, scores = explainLeaderDispatch(candidates, p.Task+" "+userText, p.Project, p.Path, requestedDirection, requestedRole)
		scores = append(scores, excluded...)
	} else {
		scores = []store.LeaderDispatchScore{{AgentID: target.ID, AgentName: target.Name, Reasons: []string{"用户明确指定"}}}
	}
	actionID, err := newLeaderActionID()
	if err != nil {
		return nil, err
	}
	action := store.LeaderActionRequest{ID: actionID, MessageID: messageID, ConversationID: convID, LeaderID: leaderID, Actor: actor,
		Action: p.Action, Payload: raw, Summary: fmt.Sprintf("派发给 %s (#%d)", target.Name, target.ID), Status: "executing", ExpiresAt: time.Now().Add(5 * time.Minute)}
	// 与队列落库及成功回执同一事务；重复消息只读已提交结果。
	estimate, evidence, err := s.estimateLeaderMinutes(ctx, target.JobRole, p.Project, p.Task)
	if err != nil {
		return nil, err
	}
	match := []store.LeaderDispatchMatch{{JobRole: target.JobRole, PreferredWorkDir: target.PreferredWorkDir, Candidates: scores, EstimateMinutes: estimate, EstimateEvidence: evidence}}
	id, err := s.Store.CreateLeaderDispatch(ctx, action, target.ID, target.ConversationID, p.Task, target.Name, match...)
	if err != nil {
		if old, lookupErr := s.Store.GetLeaderActionByMessage(ctx, messageID); lookupErr == nil && old != nil && old.Actor == actor {
			return leaderActionResult(old), nil
		}
		return &LeaderProposalResult{Text: "未派发：" + err.Error()}, nil
	}
	result := LeaderProposalResult{Text: fmt.Sprintf("已交给%s，任务 #%d 已入队；预计执行约 %d 分钟（不含排队）。", target.Name, id, estimate), TaskID: id, AgentID: target.ID, ConversationID: target.ConversationID}
	if saved, readErr := s.Store.GetLeaderActionByMessage(ctx, messageID); readErr == nil && saved != nil {
		result = *leaderActionResult(saved)
	}
	// claim 是提交后的独立步骤；若进程退出，任务仍在持久队列中可继续领取。
	unlock := s.taskQueueLock(target.ID)
	kickoff := s.claimNextIfIdleLocked(ctx, target.ID)
	unlock()
	if kickoff != nil && s.Agent != nil {
		go s.autoRunClaimedTaskQueueItem(target.ID, kickoff)
	}
	return &result, nil
}

func leaderPathContainsSegment(path, segment string) bool {
	for _, part := range strings.Split(filepath.Clean(path), string(filepath.Separator)) {
		if strings.EqualFold(part, segment) {
			return true
		}
	}
	return false
}

func leaderPathOverlaps(configured, requested string) bool {
	rel, err := filepath.Rel(configured, requested)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	rel, err = filepath.Rel(requested, configured)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func leaderRelativePathMatches(configured, relative string) bool {
	parts := strings.Split(filepath.Clean(relative), string(filepath.Separator))
	if len(parts) < 2 || parts[0] == "." {
		return false
	}
	configuredParts := strings.Split(filepath.Clean(configured), string(filepath.Separator))
	for start := 0; start < len(configuredParts); start++ {
		// 相对路径必须完整命中目录片段；不能因配置目录更短而只匹配前缀。
		if start+len(parts) > len(configuredParts) {
			continue
		}
		if !strings.EqualFold(configuredParts[start], parts[0]) {
			continue
		}
		matched := true
		for i := 1; i < len(parts); i++ {
			if !strings.EqualFold(configuredParts[start+i], parts[i]) {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// 避免任务 #12 被消息里的 #123 误当作授权。
func leaderUserMentionedTaskID(text string, id int64) bool {
	needle := fmt.Sprint(id)
	for start := 0; start < len(text); {
		i := strings.Index(text[start:], needle)
		if i < 0 {
			return false
		}
		i += start
		before := i == 0 || text[i-1] < '0' || text[i-1] > '9'
		after := i+len(needle) == len(text) || text[i+len(needle)] < '0' || text[i+len(needle)] > '9'
		if before && after {
			return true
		}
		start = i + len(needle)
	}
	return false
}

// 管理动作同样由用户原话授权，并把变更与回执一起提交；模型 JSON 不直接作为权限。
func (s *Service) applyLeaderManagementAction(ctx context.Context, leaderID, convID, messageID int64, actor, userText string, p *leaderProposal) (*LeaderProposalResult, error) {
	actionID, err := newLeaderActionID()
	if err != nil {
		return nil, err
	}
	a := store.LeaderActionRequest{ID: actionID, MessageID: messageID, ConversationID: convID, LeaderID: leaderID, Actor: actor,
		Action: p.Action, Payload: "{}", Status: "executing", ExpiresAt: time.Now().Add(5 * time.Minute)}
	var agentID, taskID int64
	switch p.Action {
	case "create_agent":
		name := strings.TrimSpace(p.Name)
		role := strings.TrimSpace(p.Role)
		engine := strings.ToLower(strings.TrimSpace(p.Engine))
		if engine == "" {
			engine = "codex"
		}
		if len([]rune(name)) == 0 || len([]rune(name)) > 80 || !strings.Contains(userText, name) ||
			(role != "" && !strings.Contains(userText, role)) || !store.ValidEngine(engine) ||
			(p.AgentID != 0 || p.TaskID != 0) || (p.Path != "" && (!filepath.IsAbs(p.Path) || !strings.Contains(userText, p.Path))) {
			return nil, fmt.Errorf("创建参数必须来自用户原话，名称、岗位和路径需明确")
		}
		a.Summary = "创建数字人 " + name
		agentID, err = s.Store.CreateLeaderManagedAgent(ctx, a, name, role, engine, strings.TrimSpace(p.Path))
		if err == nil {
			s.PushAgentsMirrorNow()
		}
	case "update_prompt":
		prompt := strings.TrimSpace(p.Prompt)
		if len(prompt) > 16000 || (prompt == "" && !strings.Contains(userText, "清空")) || (prompt != "" && !strings.Contains(userText, prompt)) {
			return nil, fmt.Errorf("提示词必须来自用户原话，清空须明确说明")
		}
		target, lookupErr := s.Store.GetManagedAgent(ctx, p.AgentID)
		if lookupErr != nil {
			return nil, lookupErr
		}
		if target == nil || p.AgentID == leaderID {
			return nil, fmt.Errorf("目标数字人无效")
		}
		a.Summary = "修改 " + target.Name + " 的提示词"
		agentID = target.ID
		err = s.Store.UpdateLeaderAgentPrompt(ctx, a, target.ID, target.Name, prompt)
	case "cancel_task":
		item, lookupErr := s.Store.GetAgentTaskQueueItem(ctx, p.TaskID)
		if lookupErr != nil {
			return nil, lookupErr
		}
		if item == nil || item.AgentID != p.AgentID || item.Status != store.TaskQueued || IsPlanQueueItem(item) || p.AgentID == leaderID {
			return nil, fmt.Errorf("只能取消该数字人待做的普通任务")
		}
		a.Summary = fmt.Sprintf("取消任务 #%d", item.ID)
		agentID, taskID = item.AgentID, item.ID
		unlock := s.taskQueueLock(agentID)
		err = s.Store.CancelLeaderTask(ctx, a, agentID, taskID)
		unlock()
	}
	if err != nil {
		if old, lookupErr := s.Store.GetLeaderActionByMessage(ctx, messageID); lookupErr == nil && old != nil && old.Actor == actor {
			return leaderActionResult(old), nil
		}
		return &LeaderProposalResult{Text: "未执行：" + err.Error()}, nil
	}
	old, err := s.Store.GetLeaderActionByMessage(ctx, messageID)
	if err != nil {
		return nil, err
	}
	result := leaderActionResult(old)
	result.AgentID, result.TaskID = agentID, taskID
	return result, nil
}

func leaderActionResult(a *store.LeaderActionRequest) *LeaderProposalResult {
	if a.Status == "uncertain" {
		return &LeaderProposalResult{Text: "操作结果待人工核验，请先查看目标数字人和队列现状；勿直接重试。", Action: a}
	}
	if a.Status == "pending" || a.Status == "expired" || a.Status == "rejected" || a.Status == "stale" {
		return &LeaderProposalResult{Text: a.Summary, Action: a}
	}
	if a.Status == "succeeded" {
		var result LeaderProposalResult
		if json.Unmarshal([]byte(a.Result), &result) == nil {
			return &result
		}
	}
	if a.Status == "failed" {
		return &LeaderProposalResult{Text: "未派发：" + a.Error}
	}
	return &LeaderProposalResult{Text: "该请求正在处理，请稍后查看。"}
}

func newLeaderActionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Service) proposeSensitiveLeaderAction(ctx context.Context, leaderID, convID, messageID int64, actor string, p *leaderProposal) (*LeaderProposalResult, error) {
	if p.AgentID <= 0 || p.AgentID == leaderID {
		return nil, fmt.Errorf("目标数字人无效")
	}
	a, err := s.Store.GetManagedAgent(ctx, p.AgentID)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, fmt.Errorf("目标数字人不存在")
	}
	params := leaderActionParams{AgentID: p.AgentID, AgentName: a.Name, TaskID: p.TaskID, IncludePaused: p.IncludePaused}
	summary := ""
	switch p.Action {
	case "clear_queue":
		items, err := s.Store.ListAgentTaskQueue(ctx, p.AgentID, 0)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if it.Status == store.TaskQueued || p.IncludePaused && it.Status == store.TaskPaused {
				params.QueueIDs = append(params.QueueIDs, it.ID)
			}
		}
		sort.Slice(params.QueueIDs, func(i, j int) bool { return params.QueueIDs[i] < params.QueueIDs[j] })
		if p.IncludePaused {
			summary = fmt.Sprintf("清空 %s 的 %d 项待做及待续任务？运行中和已完成不受影响。", a.Name, len(params.QueueIDs))
		} else {
			summary = fmt.Sprintf("清空 %s 的 %d 项待做任务？待续、运行中和已完成不受影响。", a.Name, len(params.QueueIDs))
		}
	case "delete_agent":
		if cur, err := s.Store.GetRunningAgentTask(ctx, p.AgentID); err != nil {
			return nil, err
		} else if cur != nil {
			return nil, fmt.Errorf("数字人有正在运行的任务，须先单独停止")
		}
		summary = fmt.Sprintf("删除数字人 %s (#%d)？该操作不可撤销。", a.Name, a.ID)
	case "force_run":
		if p.TaskID <= 0 {
			return nil, fmt.Errorf("目标任务无效")
		}
		target, err := s.Store.GetAgentTaskQueueItem(ctx, p.TaskID)
		if err != nil {
			return nil, err
		}
		if target == nil || target.AgentID != p.AgentID || (target.Status != store.TaskQueued && target.Status != store.TaskPaused) {
			return nil, fmt.Errorf("目标任务不是待做或待续")
		}
		cur, err := s.Store.GetRunningAgentTask(ctx, p.AgentID)
		if err != nil {
			return nil, err
		}
		if cur == nil {
			return nil, fmt.Errorf("当前无运行中任务，请使用设为下一项")
		}
		params.RunningTaskID = cur.ID
		summary = fmt.Sprintf("停止 %s 当前任务 #%d，保存进度后强制执行 #%d？", a.Name, cur.ID, target.ID)
	case "pause_current":
		cur, err := s.Store.GetRunningAgentTask(ctx, p.AgentID)
		if err != nil {
			return nil, err
		}
		if cur == nil || p.TaskID > 0 && p.TaskID != cur.ID {
			return nil, fmt.Errorf("目标运行任务已变化")
		}
		params.RunningTaskID = cur.ID
		summary = fmt.Sprintf("打断 %s 当前任务 #%d 并保留待续？不会指定接替任务。", a.Name, cur.ID)
	}
	id, err := newLeaderActionID()
	if err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(params)
	card := store.LeaderActionRequest{ID: id, MessageID: messageID, ConversationID: convID, LeaderID: leaderID, Actor: actor, Action: p.Action, Payload: string(encoded), Summary: summary, Status: "pending", ExpiresAt: time.Now().Add(5 * time.Minute)}
	if err := s.Store.CreateLeaderAction(ctx, card); err != nil {
		if old, lookupErr := s.Store.GetLeaderActionByMessage(ctx, messageID); lookupErr == nil && old != nil {
			return leaderActionResult(old), nil
		}
		return nil, err
	}
	return &LeaderProposalResult{Text: "需要确认：" + summary, Action: &card}, nil
}

// DecideLeaderAction 消费服务端持久卡片；任何终态都不会再执行一次。
func (s *Service) DecideLeaderAction(ctx context.Context, id, actor string, approve bool) (out *store.LeaderActionRequest, decisionErr error) {
	defer func() {
		if decisionErr == nil && out != nil {
			if _, err := s.Store.InsertLeaderDecisionStage(context.WithoutCancel(ctx), out.ID); err != nil {
				// 动作已落库；回执失败不能使前端误以为动作未执行而再次操作。
				log.Printf("leader decision stage %s: %v", out.ID, err)
			}
		}
	}()
	a, err := s.Store.GetLeaderAction(ctx, id)
	if err != nil {
		return nil, err
	}
	if a == nil || a.Actor != actor || actor == "" {
		return nil, fmt.Errorf("无权操作该确认请求")
	}
	leader, err := s.Store.GetLeaderAgentID(ctx)
	if err != nil {
		return nil, err
	}
	if leader != a.LeaderID {
		return nil, fmt.Errorf("Leader 已切换，请重新发起")
	}
	belongs, err := s.Store.LeaderConversationBelongsTo(ctx, a.ConversationID, a.LeaderID)
	if err != nil || !belongs {
		return nil, fmt.Errorf("Leader 会话已失效")
	}
	if _, err := s.Store.LeaderUserMessageText(ctx, a.MessageID, a.ConversationID); err != nil {
		return nil, fmt.Errorf("原始用户消息已失效")
	}
	if a.Status != "pending" {
		if a.Status == "succeeded" || a.Status == "rejected" || a.Status == "failed" || a.Status == "stale" || a.Status == "expired" || a.Status == "uncertain" {
			if approve && a.Status == "rejected" {
				return nil, fmt.Errorf("请求已拒绝")
			}
			return a, nil
		}
		return nil, fmt.Errorf("请求正在执行")
	}
	if time.Now().After(a.ExpiresAt) {
		ok, err := s.Store.TransitionLeaderAction(ctx, id, "pending", "expired")
		if err != nil {
			return nil, err
		}
		if !ok {
			return s.Store.GetLeaderAction(ctx, id)
		}
		return s.Store.GetLeaderAction(ctx, id)
	}
	if !approve {
		ok, err := s.Store.RecordLeaderDecision(ctx, id, actor, "rejected")
		if err != nil {
			return nil, err
		}
		if !ok {
			return s.Store.GetLeaderAction(ctx, id)
		}
		return s.Store.GetLeaderAction(ctx, id)
	}
	ok, err := s.Store.RecordLeaderDecision(ctx, id, actor, "executing")
	if err != nil {
		return nil, err
	}
	if !ok {
		return s.Store.GetLeaderAction(ctx, id)
	}
	var p leaderActionParams
	if err := json.Unmarshal([]byte(a.Payload), &p); err != nil {
		_ = s.Store.FinishLeaderAction(ctx, id, "failed", "", err.Error())
		return s.Store.GetLeaderAction(ctx, id)
	}
	target, err := s.Store.GetManagedAgent(ctx, p.AgentID)
	if err == nil && (target == nil || p.AgentID == leader || target.Name != p.AgentName) {
		err = fmt.Errorf("目标已变化")
	}
	if err == nil {
		switch a.Action {
		case "clear_queue":
			var count int
			count, err = s.Store.CancelLeaderQueuedSnapshot(ctx, p.AgentID, p.QueueIDs, p.IncludePaused)
			if err == nil {
				a.Result = fmt.Sprintf("已取消 %d 项待做任务", count)
			}
		case "delete_agent":
			if cur, lookupErr := s.Store.GetRunningAgentTask(ctx, p.AgentID); lookupErr != nil {
				err = lookupErr
			} else if cur != nil {
				err = fmt.Errorf("目标已开始执行任务")
			} else {
				err = s.Store.DeleteManagedAgent(ctx, p.AgentID)
				if err == nil {
					a.Result = "数字人已删除"
				}
			}
		case "force_run":
			var next *store.AgentTaskQueueItem
			next, err = s.forceLeaderTask(ctx, p.AgentID, p.RunningTaskID, p.TaskID)
			if err == nil {
				a.Result = fmt.Sprintf("已暂停任务 #%d，并开始任务 #%d；正在异步整理进度。", p.RunningTaskID, next.ID)
			} else {
				// 事务已提交但后续领取/启动失败：必须提醒人工检查，不要盲目自动重放。
				old, oldErr := s.Store.GetAgentTaskQueueItem(context.WithoutCancel(ctx), p.RunningTaskID)
				if oldErr == nil && old != nil && (old.Status == store.TaskPaused || old.Status == store.TaskQueued) {
					s.notifyLeaderPartialPreempt(p.AgentID, id, p.RunningTaskID, p.TaskID)
				}
			}
		case "pause_current":
			err = s.pauseLeaderTask(ctx, p.AgentID, p.RunningTaskID)
			if err == nil {
				a.Result = fmt.Sprintf("任务 #%d 已保留待续；进度正在异步整理。", p.RunningTaskID)
			}
		default:
			err = fmt.Errorf("该操作尚不能安全执行")
		}
	}
	status := "succeeded"
	failure := ""
	if err != nil {
		failure = err.Error()
		status = "failed"
		if strings.Contains(failure, "变化") || strings.Contains(failure, "已开始") {
			status = "stale"
		}
	}
	if finishErr := s.Store.FinishLeaderAction(context.WithoutCancel(ctx), id, status, a.Result, failure); finishErr != nil {
		return nil, finishErr
	}
	return s.Store.GetLeaderAction(ctx, id)
}
