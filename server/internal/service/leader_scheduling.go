package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"atolla/server/internal/notify"
	"atolla/server/internal/store"
)

// 创建阈值只看健康承接者的待办数；忙碌本身不是能力缺失。
func leaderShouldAutoCreate(total, unavailable, eligible int, allBusy bool, minWaiting int) bool {
	if eligible == 0 {
		return total == 0 || unavailable*2 > total || total-unavailable > 0
	}
	return allBusy && minWaiting > 2
}

func (s *Service) estimateLeaderMinutes(ctx context.Context, role, project, task string) (int, store.LeaderEstimateEvidence, error) {
	evidence := store.LeaderEstimateEvidence{Project: project, Source: "default"}
	minutes, samples, err := s.Store.EstimateLeaderTaskMinutes(ctx, role, project)
	if err != nil {
		return 0, evidence, err
	}
	if samples < 5 && project != "" {
		minutes, samples, err = s.Store.EstimateLeaderTaskMinutes(ctx, role)
		if err != nil {
			return 0, evidence, err
		}
		if samples >= 5 {
			evidence.Source = "role_p75"
		}
	} else if samples >= 5 {
		evidence.Source = "role_project_p75"
	}
	evidence.Samples = samples
	if samples >= 5 && minutes > 0 {
		return minutes, evidence, nil
	}
	// 样本不足时使用保守固定档，不把排队等待算入执行时间。
	text := strings.ToLower(task)
	switch {
	case strings.Contains(text, "重构"), strings.Contains(text, "迁移"), strings.Contains(text, "完整实现"):
		return 60, evidence, nil
	case strings.Contains(text, "修复"), strings.Contains(text, "开发"), strings.Contains(text, "实现"):
		return 30, evidence, nil
	default:
		return 15, evidence, nil
	}
}

func (s *Service) queueLeaderPending(ctx context.Context, leaderID, convID, messageID int64, actor, raw string, p *leaderProposal, role, direction, reason string) (*LeaderProposalResult, error) {
	id, err := newLeaderActionID()
	if err != nil {
		return nil, err
	}
	a := store.LeaderActionRequest{ID: id, MessageID: messageID, ConversationID: convID, LeaderID: leaderID, Actor: actor, Action: "dispatch_task", Payload: raw, Summary: "待分配：" + reason, ExpiresAt: time.Now().Add(5 * time.Minute)}
	err = s.Store.CreateLeaderPendingDispatch(ctx, a, store.LeaderPendingDispatch{ActionID: id, Task: p.Task, Role: role, Project: p.Project, Path: p.Path, Direction: direction, Reason: reason})
	if err != nil {
		if old, lookupErr := s.Store.GetLeaderActionByMessage(ctx, messageID); lookupErr == nil && old != nil && old.Actor == actor {
			return leaderActionResult(old), nil
		}
		return nil, err
	}
	return &LeaderProposalResult{Text: "当前没有可安全承接的数字人，任务已进入 Leader 待分配队列；恢复可用后自动匹配。"}, nil
}

func (s *Service) createLeaderAutoWorker(ctx context.Context, leaderID, convID, messageID int64, actor, raw string, p *leaderProposal, direction, role, reason string, candidates []store.LeaderDispatchScore) (*LeaderProposalResult, error) {
	leader, err := s.Store.GetManagedAgent(ctx, leaderID)
	if err != nil || leader == nil {
		return nil, fmt.Errorf("Leader 配置不可用")
	}
	job := role
	if direction == "frontend" {
		job = "前端"
	}
	if direction == "backend" {
		job = "后端"
	}
	if job == "" || job == "ambiguous" {
		job = "全栈"
	}
	workDir := strings.TrimSpace(s.Cfg.WorkspaceRoot)
	if workDir == "" {
		workDir = leader.WorkspacePath
	}
	// 用户原话中的项目/路径只用于评分；不直接作为新人的权限边界。
	engine := leader.Engine
	if !store.ValidEngine(engine) {
		engine = "codex"
	}
	count, err := s.Store.CountExistingLeaderAutoAgents(ctx)
	if err != nil {
		return nil, err
	}
	id, err := newLeaderActionID()
	if err != nil {
		return nil, err
	}
	// 名额释放后 count 会回退，使用动作 ID 保证再次创建不会与现存名称冲突。
	name := fmt.Sprintf("Leader-%s-%d-%s", job, count+1, id[:8])
	a := store.LeaderActionRequest{ID: id, MessageID: messageID, ConversationID: convID, LeaderID: leaderID, Actor: actor, Action: "dispatch_task", Payload: raw, Summary: "自主创建并派发：" + job, ExpiresAt: time.Now().Add(5 * time.Minute)}
	agentID, err := s.Store.CreateLeaderAutoAgentPending(ctx, a, name, job, engine, workDir, store.LeaderPendingDispatch{
		ActionID: id, Task: p.Task, Role: job, Project: p.Project, Path: p.Path, Direction: direction,
		Reason: reason,
	}, candidates...)
	if err != nil {
		if old, lookupErr := s.Store.GetLeaderActionByMessage(ctx, messageID); lookupErr == nil && old != nil && old.Actor == actor {
			return leaderActionResult(old), nil
		}
		return nil, err
	}
	// 后台检查通过才会把待分配任务派给健康数字人；请求回执不冒充已执行。
	created, err := s.Store.GetManagedAgent(ctx, agentID)
	if err != nil || created == nil {
		return &LeaderProposalResult{Text: "数字人已创建，正在检查运行条件；任务仍在待分配池。", AgentID: agentID}, nil
	}
	return &LeaderProposalResult{Text: fmt.Sprintf("已创建 %s，正在检查运行条件；任务仍在待分配池，尚未执行。", name), AgentID: agentID, ConversationID: created.ConversationID}, nil
}

// 本地运行前置检查验证目录与 CLI 可启动；不执行用户任务，认证和首轮执行仍以实际任务结果为准。
func checkLeaderAutoWorkerPrerequisites(ctx context.Context, a store.LeaderAutoInitialization) string {
	if a.WorkDir == "" {
		return "工作目录未配置"
	}
	info, err := os.Stat(a.WorkDir)
	if err != nil || !info.IsDir() {
		return "工作目录不可用"
	}
	bin := store.ResolveEngineBin(a.Engine, a.BinPath)
	if bin == "" {
		return "执行引擎未配置"
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return "执行引擎不可用"
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "--version")
	cmd.Dir = a.WorkDir
	cmd.Env = append(os.Environ(), "NO_UPDATE_NOTIFIER=1", "DISABLE_AUTOUPDATER=1", "DISABLE_UPDATES=1", "CURSOR_AGENT_DISABLE_UPDATE=1")
	if err := cmd.Run(); err != nil {
		return "执行引擎启动检查失败"
	}
	return ""
}

func (s *Service) reconcileLeaderAutoInitializations(ctx context.Context) error {
	if s.Agent == nil {
		return nil
	}
	items, err := s.Store.ListLeaderAutoInitializations(ctx)
	if err != nil {
		return err
	}
	for _, a := range items {
		checkErr := checkLeaderAutoWorkerPrerequisites(ctx, a)
		if a.Status == "error" && checkErr != "" {
			continue
		} // 仅在条件恢复时再次变更状态。
		if _, err := s.Store.FinishLeaderAutoInitialization(ctx, a.AgentID, checkErr); err != nil {
			return err
		}
	}
	return nil
}

// reconcileLeaderTaskHealth 以持久队列和实际工具活动为准，心跳不能单独算有效进展。
func (s *Service) reconcileLeaderTaskHealth(ctx context.Context, now time.Time) error {
	health, err := s.Store.ListLeaderTaskHealth(ctx)
	if err != nil {
		return err
	}
	for _, previous := range health {
		item, err := s.Store.GetAgentTaskQueueItem(ctx, previous.TaskID)
		if err != nil {
			return err
		}
		next := previous
		switch {
		case item == nil:
			next.State = "attention"
			next.Reason = "队列任务记录缺失"
		case item.Status == store.TaskDone || item.Status == store.TaskFailed || item.Status == store.TaskCancelled:
			next.State = item.Status
			next.Reason = item.ErrorText
		case item.Status == store.TaskQueued || item.Status == store.TaskPaused:
			// 队列等待和暂停不计入运行估时。
			continue
		case item.StartedAt != nil:
			worker, err := s.Store.GetManagedAgent(ctx, previous.AgentID)
			if err != nil {
				return err
			}
			if worker == nil || worker.Status == "error" || worker.Status == "disabled" {
				next.State = "attention"
				next.Reason = "执行者不可用或已失联"
				break
			}
			// 真实服务中的执行者已回到空闲而队列仍显示执行中，属于状态失配；
			// 不根据心跳或历史工具输出继续延期，也不擅自重派。
			if s.Agent != nil && worker.Status == "idle" && !now.Before(item.StartedAt.Add(time.Duration(next.EstimateMinutes)*time.Minute)) {
				next.State = "attention"
				next.Reason = "执行者已空闲，但任务仍标记执行中"
				break
			}
			if next.StartedAt.IsZero() || item.StartedAt.After(next.StartedAt) {
				next.StartedAt = *item.StartedAt
				next.NextCheckAt = next.StartedAt.Add(time.Duration(next.EstimateMinutes) * time.Minute)
				next.LastProgressAt = next.StartedAt
				next.Rounds = 0
				next.State = "running"
				next.Reason = ""
			}
			if now.Before(next.NextCheckAt) {
				break
			}
			if next.Rounds >= 3 {
				next.State = "attention"
				next.Reason = "三轮延期后仍未完成"
				break
			}
			progress, err := s.Store.LatestLeaderTaskToolProgress(ctx, next.TaskID)
			if err != nil {
				return err
			}
			if progress.After(next.LastProgressAt) {
				next.LastProgressAt = progress
				next.State = "running"
				next.Reason = ""
			} else {
				next.State = "stale"
				next.Reason = "仍在运行，但最近一轮没有可验证的新进展"
			}
			next.Rounds++
			next.NextCheckAt = now.Add(15 * time.Minute)
		default:
			next.State = "attention"
			next.Reason = "队列状态与执行起点不一致"
		}
		if next != previous {
			changed, err := s.Store.UpdateLeaderTaskHealthCAS(ctx, previous, next)
			if err != nil {
				return err
			}
			if changed && next.State == "running" && next.Rounds > previous.Rounds && next.LastProgressAt.After(previous.LastProgressAt) && next.LastProgressAt.After(next.StartedAt) {
				// 有实际工具进展才产生低优先级阶段候选；全局通知闸门决定是否发送。
				body := fmt.Sprintf("任务 #%d 仍在执行，最近可信进展：%s；已延期 %d/3 轮。", next.TaskID, next.LastProgressAt.Local().Format("15:04"), next.Rounds)
				_, _ = s.Store.QueueLeaderNotification(ctx, store.LeaderNotificationCandidate{Key: fmt.Sprintf("health-progress:%d:%d", next.TaskID, next.Rounds), AgentID: next.AgentID, Title: "Atolla · 执行进展", Body: body, Priority: 10}, now)
			}
			if changed && next.State == "attention" && item != nil && item.Status != store.TaskDone {
				// 超时或失联只标需关注，不擅自取消正在执行的任务。
				body := fmt.Sprintf("任务 #%d 需关注：%s；请查看数字人会话。", next.TaskID, next.Reason)
				priority := 80
				if worker, err := s.Store.GetManagedAgent(ctx, next.AgentID); err == nil && (worker == nil || worker.Status == "error" || worker.Status == "disabled") {
					priority = 90
				}
				_, _ = s.Store.QueueLeaderNotification(ctx, store.LeaderNotificationCandidate{Key: fmt.Sprintf("health:%d", next.TaskID), AgentID: next.AgentID, Title: "Atolla · 任务需关注", Body: body, Priority: priority}, now)
			}
			if changed && next.State == store.TaskFailed {
				body := fmt.Sprintf("任务 #%d 执行失败；请查看数字人会话及错误记录。", next.TaskID)
				_, _ = s.Store.QueueLeaderNotification(ctx, store.LeaderNotificationCandidate{Key: fmt.Sprintf("health-failed:%d", next.TaskID), AgentID: next.AgentID, Title: "Atolla · 任务失败", Body: body, Priority: 90}, now)
			}
		}
	}
	return nil
}

func (s *Service) flushLeaderNotification(ctx context.Context, now time.Time) error {
	if s.Notify == nil {
		return nil
	}
	// 长时间停留在 sending 的回执可能已送达，记录为未知而非重复发送。
	if _, err := s.Store.RecoverUncertainLeaderNotifications(ctx, now); err != nil {
		return err
	}
	c, err := s.Store.ClaimLeaderNotificationCandidate(ctx, now)
	if err != nil || c == nil {
		return err
	}
	stale, err := s.leaderNotificationSuperseded(ctx, c.Key)
	if err != nil {
		_ = s.Store.ReturnLeaderNotificationCandidate(ctx, c.Key)
		return err
	}
	if stale {
		return s.Store.SuppressLeaderNotificationCandidate(ctx, c.Key, "任务状态已更新，旧通知不再发送")
	}
	prefs, err := s.Store.GetNotifyPrefs(ctx)
	if err != nil {
		_ = s.Store.ReturnLeaderNotificationCandidate(ctx, c.Key)
		return err
	}
	if !prefs.BarkVerified || !prefs.TaskDone || s.agentChatOpen(c.AgentID) {
		reason := "通知开关或 Bark 验证未启用"
		if s.agentChatOpen(c.AgentID) {
			reason = "用户正在查看数字人会话"
		}
		return s.Store.SuppressLeaderNotificationCandidate(ctx, c.Key, reason)
	}
	claimed, err := s.Store.ClaimLeaderNotification(ctx, c.Key, now)
	if err != nil {
		_ = s.Store.ReturnLeaderNotificationCandidate(ctx, c.Key)
		return err
	}
	if !claimed {
		return s.Store.ReturnLeaderNotificationCandidate(ctx, c.Key)
	}
	card := notify.Card{DedupeKey: c.Key, Title: c.Title, Body: c.Body, Icon: s.barkAppIconURL(), Group: notify.AtollaGroup, URL: s.barkDeepLink("agent", c.AgentID, "")}
	if err = s.Notify.PushSync(card); err != nil {
		_ = s.Store.ReleaseLeaderNotification(ctx, c.Key)
		return s.Store.FinishLeaderNotificationCandidate(ctx, c.Key, false, now)
	}
	return s.Store.FinishLeaderNotificationCandidate(ctx, c.Key, true, now)
}

// 冷却期间任务可能已完成、失败或恢复；发送前按真实队列状态淘汰过期内容。
func (s *Service) leaderNotificationSuperseded(ctx context.Context, key string) (bool, error) {
	parts := strings.Split(key, ":")
	if len(parts) < 2 || (parts[0] != "health" && parts[0] != "health-progress" && parts[0] != "health-failed") {
		return false, nil
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || id <= 0 {
		return false, nil
	}
	item, err := s.Store.GetAgentTaskQueueItem(ctx, id)
	if err != nil {
		return false, err
	}
	if item == nil {
		return false, nil // 任务记录缺失本身仍是需要关注的异常。
	}
	switch parts[0] {
	case "health-progress":
		return item.Status != store.TaskRunning && item.Status != store.TaskExecuting, nil
	case "health-failed":
		return item.Status != store.TaskFailed, nil
	default:
		return item.Status == store.TaskDone || item.Status == store.TaskCancelled || item.Status == store.TaskFailed, nil
	}
}

// 待分配池只交给健康且未满队列的数字人，重新使用同一评分器。
func (s *Service) reconcileLeaderPendingDispatch(ctx context.Context) error {
	pending, err := s.Store.ListLeaderPendingDispatch(ctx)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}
	leaderID, err := s.Store.GetLeaderAgentID(ctx)
	if err != nil || leaderID <= 0 {
		return err
	}
	agents, err := s.Store.ListManagedAgents(ctx)
	if err != nil {
		return err
	}
	for _, p := range pending {
		var candidates []leaderDispatchCandidate
		for _, a := range agents {
			if a.ID == leaderID || a.Status == AgentStatusInitializing || a.Status == "error" || a.Status == "disabled" {
				continue
			}
			active, err := s.Store.CountAgentTaskActive(ctx, a.ID)
			if err != nil {
				return err
			}
			if active >= store.TaskQueueMaxActive {
				continue
			}
			if leaderRoleContradicts(a.JobRole, p.Direction) {
				continue
			}
			history, err := s.Store.RecentAgentUserRequests(ctx, a.ID)
			if err != nil {
				return err
			}
			completed, err := s.Store.RecentCompletedLeaderWork(ctx, a.ID)
			if err != nil {
				return err
			}
			candidates = append(candidates, leaderDispatchCandidate{Agent: a, Active: active, History: history, Completed: completed, Busy: a.Status == "running" || a.Status == "waiting" || a.Status == "compressing"})
		}
		if len(candidates) == 0 {
			continue
		}
		target, scores := explainLeaderDispatch(candidates, p.Task, p.Project, p.Path, p.Direction, p.Role)
		estimate, evidence, err := s.estimateLeaderMinutes(ctx, target.JobRole, p.Project, p.Task)
		if err != nil {
			return err
		}
		_, err = s.Store.AssignLeaderPendingDispatch(ctx, p, target.ID, target.ConversationID, target.Name, estimate, scores, evidence)
		if err != nil {
			continue
		} // 另一检查器可能已认领；保留本轮其他待分配项。
		if s.Agent != nil {
			unlock := s.taskQueueLock(target.ID)
			kickoff := s.claimNextIfIdleLocked(ctx, target.ID)
			unlock()
			if kickoff != nil {
				go s.autoRunClaimedTaskQueueItem(target.ID, kickoff)
			}
		}
	}
	return nil
}

// 已入队的 Leader 任务可能在事务提交后、启动执行前遭遇进程退出；定期重查并领取。
// 领取器会复核 hold、进程内执行和数据库运行态，人工暂停后不会自行续做。
func (s *Service) reconcileLeaderQueuedDispatch(ctx context.Context) error {
	if s.Agent == nil {
		return nil
	}
	ids, err := s.Store.ListLeaderQueuedAgentIDs(ctx)
	if err != nil {
		return err
	}
	for _, agentID := range ids {
		worker, err := s.Store.GetManagedAgent(ctx, agentID)
		if err != nil {
			return err
		}
		if worker == nil || worker.Status != "idle" {
			continue
		}
		unlock := s.taskQueueLock(agentID)
		kickoff := s.claimNextIfIdleLocked(ctx, agentID)
		unlock()
		if kickoff != nil {
			go s.autoRunClaimedTaskQueueItem(agentID, kickoff)
		}
	}
	return nil
}

// 修复旧记录或异常中断前的阶段缺口，随后依据真实队列状态补发执行/终态回执。
func (s *Service) reconcileLeaderAssignedStages(ctx context.Context) error {
	requests, err := s.Store.ListLeaderAssignedRequestsMissingQueued(ctx)
	if err != nil {
		return err
	}
	for i := range requests {
		if _, err := s.reconcileLeaderCommittedAction(&requests[i]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) startLeaderScheduling() {
	ctx, cancel := context.WithCancel(context.Background())
	s.leaderSchedulingCancel = cancel
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			checkCtx, stop := context.WithTimeout(ctx, 20*time.Second)
			_ = s.reconcileLeaderAutoInitializations(checkCtx)
			_ = s.reconcileLeaderTaskHealth(checkCtx, time.Now().UTC())
			_ = s.reconcileLeaderPendingDispatch(checkCtx)
			_ = s.reconcileLeaderAssignedStages(checkCtx)
			_ = s.reconcileLeaderQueuedDispatch(checkCtx)
			_ = s.flushLeaderNotification(checkCtx, time.Now().UTC())
			stop()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
