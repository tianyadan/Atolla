package service

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"atolla/server/internal/store"
)

// forceLeaderTask 等待旧引擎真正退出后才在事务中暂停并领取新任务。
// 运行 slot 只存在于本进程；跨进程无法证明停稳时拒绝，不猜测取消已成功。
func (s *Service) forceLeaderTask(ctx context.Context, agentID, runningID, targetID int64) (*store.AgentTaskQueueItem, error) {
	unlock := s.taskQueueLock(agentID)
	defer unlock()
	running, err := s.Store.GetRunningAgentTask(ctx, agentID)
	if err != nil {
		return nil, err
	}
	target, err := s.Store.GetAgentTaskQueueItem(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if running == nil || running.ID != runningID || target == nil || target.AgentID != agentID || (target.Status != store.TaskQueued && target.Status != store.TaskPaused) {
		return nil, fmt.Errorf("任务状态已变化，请重新发起")
	}
	if IsPlanQueueItem(running) || IsPlanQueueItem(target) {
		return nil, fmt.Errorf("任务计划不可强制插队")
	}
	if target.Status == store.TaskPaused {
		progress, err := s.Store.GetLeaderProgress(ctx, targetID)
		if err != nil {
			return nil, err
		}
		if progress != nil && progress.Status != "ready" && progress.Status != "manual_ready" {
			return nil, fmt.Errorf("目标任务进度尚未核实，不可盲目续做")
		}
	}
	paused, err := s.Store.CountAgentTaskPaused(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if running.Status == store.TaskExecuting && paused >= store.TaskQueueMaxPaused {
		return nil, ErrTaskQueuePauseFull
	}
	s.runMu.Lock()
	slot := s.runs[agentID]
	s.runMu.Unlock()
	if running.Status == store.TaskRunning && slot == nil {
		// 仅 DB 领取、尚未进入引擎时，不制造虚假的进度摘要。
		if err := s.Store.SetAgentTaskQueueHold(ctx, agentID, true); err != nil {
			return nil, err
		}
		if err := s.Store.CommitLeaderUnstarted(ctx, agentID, runningID, targetID); err != nil {
			return nil, err
		}
		return s.startLeaderPreemptTarget(context.WithoutCancel(ctx), agentID, targetID)
	}
	if slot == nil || slot.done == nil || slot.taskID != runningID {
		return nil, fmt.Errorf("无法确认当前执行引擎，未执行强制插队")
	}
	select {
	case <-slot.done:
		return nil, fmt.Errorf("运行任务已结束，请重新发起")
	default:
	}
	wasHeld, err := s.Store.GetAgentTaskQueueHold(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if err := s.Store.SetAgentTaskQueueHold(ctx, agentID, true); err != nil {
		return nil, err
	}
	if err := s.Store.BeginLeaderPreempt(ctx, agentID, runningID); err != nil {
		_ = s.Store.SetAgentTaskQueueHold(context.WithoutCancel(ctx), agentID, wasHeld)
		return nil, err
	}
	slot.cancel()
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case <-slot.done:
	case <-stopCtx.Done():
		// 不解除屏障，绝不在旧引擎仍可能运行时启动新任务。
		return nil, fmt.Errorf("等待当前任务停稳超时，队列已暂挂：%w", stopCtx.Err())
	}
	stableCtx := context.WithoutCancel(ctx)
	if err := s.Store.CommitLeaderPreempt(stableCtx, agentID, runningID, targetID); err != nil {
		return nil, err
	}
	// 进度采集走后台，不等待模型；未 ready 的待续项由领取条件隔离。
	go s.collectLeaderProgress(context.Background(), runningID)
	return s.startLeaderPreemptTarget(stableCtx, agentID, targetID)
}

// pauseLeaderTask 单独停止当前任务；停稳前保持领取屏障，防止同一数字人双开。
func (s *Service) pauseLeaderTask(ctx context.Context, agentID, runningID int64) error {
	unlock := s.taskQueueLock(agentID)
	defer unlock()
	running, err := s.Store.GetRunningAgentTask(ctx, agentID)
	if err != nil {
		return err
	}
	if running == nil || running.ID != runningID {
		return fmt.Errorf("运行任务已变化")
	}
	if IsPlanQueueItem(running) {
		return fmt.Errorf("任务计划不可由 Leader 单独打断")
	}
	if running.Status == store.TaskExecuting {
		paused, err := s.Store.CountAgentTaskPaused(ctx, agentID)
		if err != nil {
			return err
		}
		if paused >= store.TaskQueueMaxPaused {
			return ErrTaskQueuePauseFull
		}
	}
	s.runMu.Lock()
	slot := s.runs[agentID]
	s.runMu.Unlock()
	if running.Status == store.TaskRunning && slot == nil {
		if err := s.Store.SetAgentTaskQueueHold(ctx, agentID, true); err != nil {
			return err
		}
		if err := s.Store.ReturnLeaderUnstartedOnly(ctx, agentID, runningID); err != nil {
			return err
		}
		// 单独打断保留领取屏障，明确“继续”前不能立刻重新领取同一任务。
		return nil
	}
	if slot == nil || slot.done == nil || slot.taskID != runningID {
		return fmt.Errorf("无法确认当前执行引擎，未打断")
	}
	select {
	case <-slot.done:
		return fmt.Errorf("运行任务已结束，请重新发起")
	default:
	}
	if err := s.Store.SetAgentTaskQueueHold(ctx, agentID, true); err != nil {
		return err
	}
	if err := s.Store.BeginLeaderPreempt(ctx, agentID, runningID); err != nil {
		_ = s.Store.SetAgentTaskQueueHold(context.WithoutCancel(ctx), agentID, false)
		return err
	}
	slot.cancel()
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case <-slot.done:
	case <-stopCtx.Done():
		return fmt.Errorf("等待当前任务停稳超时，队列已暂挂：%w", stopCtx.Err())
	}
	stableCtx := context.WithoutCancel(ctx)
	if err := s.Store.CommitLeaderPauseOnly(stableCtx, agentID, runningID); err != nil {
		return err
	}
	go s.collectLeaderProgress(context.Background(), runningID)
	// 进度变为 ready 后仍等用户继续；强制插队则由另一条路径显式解除屏障。
	return nil
}

func (s *Service) startLeaderPreemptTarget(ctx context.Context, agentID, targetID int64) (*store.AgentTaskQueueItem, error) {
	if err := s.Store.SetAgentTaskQueueHold(ctx, agentID, false); err != nil {
		return nil, err
	}
	next, err := s.Store.ClaimPausedAgentTask(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if next == nil || next.ID != targetID {
		return nil, fmt.Errorf("目标未能安全领取，需人工检查队列")
	}
	if s.Agent != nil {
		go s.autoRunClaimedTaskQueueItem(agentID, next)
	}
	return next, nil
}

func (s *Service) collectLeaderProgress(ctx context.Context, taskID int64) {
	evidence, err := s.Store.ReadLeaderProgressEvidence(ctx, taskID)
	if err != nil {
		_ = s.Store.FailLeaderProgress(ctx, taskID, truncate(err.Error(), 160))
		log.Printf("leader progress task=%d: %v", taskID, err)
		return
	}
	if len(evidence) == 0 {
		_ = s.Store.FailLeaderProgress(ctx, taskID, "缺少本轮可核验输出，请人工核对原会话后续做")
		return
	}
	// 原始输出可能包含密钥和指令；持久进度只记录来源 ID 与核验边界。
	summary := summarizeLeaderEvidence(evidence)
	if err := s.Store.CompleteLeaderProgress(ctx, taskID, summary); err != nil {
		log.Printf("leader progress save task=%d: %v", taskID, err)
	}
}

func summarizeLeaderEvidence(evidence []string) string {
	ids := make([]string, 0, len(evidence))
	for _, ref := range evidence {
		if id, err := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); err == nil && id > 0 {
			ids = append(ids, fmt.Sprintf("#%d", id))
		}
	}
	return fmt.Sprintf("已完成且有记录：尚无可独立核实的完成项；旧任务有 %d 条助手输出（消息 %s，仅供定位，不代表完成）。\n未完成/待验证：逐项核对原目标、命令结果和实际文件。\n已产生的副作用：未知；核对文件、提交和外部写入后再续做。", len(evidence), strings.Join(ids, "、"))
}

func (s *Service) leaderResumeContext(ctx context.Context, taskID int64, original string) string {
	p, err := s.Store.GetLeaderProgress(ctx, taskID)
	if err != nil || p == nil || (p.Status != "ready" && p.Status != "manual_ready") {
		return ""
	}
	item, err := s.Store.GetAgentTaskQueueItem(ctx, taskID)
	if err != nil || item == nil || item.ResumeCount <= 0 {
		return ""
	}
	progress := p.Summary
	if p.Status == "manual_ready" {
		progress = "进度采集失败；用户已明确选择基于原对话继续。没有可靠的已完成事项摘要，所有步骤与副作用均须重新核对。"
	}
	return fmt.Sprintf("（系统队列续做，第 %d 次续做；进度记录第 %d 版）这是执行到一半的任务 #%d，不是新任务或进程断点恢复。\n原始目标：%s\n%s\n先核对实际文件、任务状态和外部写入；不要重复提交、发送或删除。若记录与现状不符，停止高风险写入并向用户说明。", item.ResumeCount, p.Generation, taskID, original, progress)
}

func (s *Service) prepareTaskQueueAsk(ctx context.Context, it *store.AgentTaskQueueItem, resume bool) (string, string) {
	if it == nil {
		return "", ""
	}
	if !resume {
		return it.Question, ""
	}
	if contextText := s.leaderResumeContext(ctx, it.ID, it.Question); contextText != "" {
		return it.Question, contextText
	}
	return it.Question, taskQueueResumePrefix
}
