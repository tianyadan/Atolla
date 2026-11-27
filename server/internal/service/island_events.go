package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"atolla/server/internal/store"
)

const (
	IslandEventError     = "error"
	IslandEventApproval  = "approval"
	IslandEventRunning   = "running"
	IslandEventCompleted = "completed"
)

// IslandEvent 是 macOS 灵动岛消费的统一事件，终态仅包含每位数字人的最新未读快照。
type IslandEvent struct {
	ID                string `json:"id"`
	Kind              string `json:"kind"`
	AgentID           int64  `json:"agent_id"`
	AgentName         string `json:"agent_name"`
	JellyColor        string `json:"jelly_color,omitempty"`
	AvatarPackID      string `json:"avatar_pack_id,omitempty"`
	AvatarPackVersion int    `json:"avatar_pack_version,omitempty"`
	GroupName         string `json:"group_name"`
	Status            string `json:"status"`
	OccurredAt        string `json:"occurred_at"`
	DurationMs        int    `json:"duration_ms,omitempty"`
	Summary           string `json:"summary,omitempty"`
	RequestID         string `json:"request_id,omitempty"`
	// 任务规划 v1（running 时可选）：与 agent_tasks.payload 同源，供小岛展示步骤摘要
	Progress  int    `json:"progress,omitempty"`
	PlanPhase string `json:"plan_phase,omitempty"`
}

// IslandPresentation 只返回当前最高优先级类别，避免不同状态在小岛里互相争抢。
type IslandPresentation struct {
	ActiveKind string        `json:"active_kind,omitempty"`
	Count      int           `json:"count"`
	Items      []IslandEvent `json:"items"`
}

type islandApproval struct {
	RequestID string
	AgentID   int64
	Summary   string
	CreatedAt time.Time
}

// ListIslandEvents 聚合报错、审批、运行中、已完成，并按固定优先级选择当前展示类别。
func (s *Service) ListIslandEvents(ctx context.Context) (IslandPresentation, error) {
	agents, err := s.Store.ListManagedAgents(ctx)
	if err != nil {
		return IslandPresentation{}, err
	}
	agents = s.EnrichAgentsFolderNames(ctx, agents)
	occupancy, _ := s.Store.ListOccupancyMap(ctx)

	approvals := make([]islandApproval, 0)
	if s.Perms != nil {
		for _, p := range s.Perms.Pending(0) {
			agentID, lookupErr := s.Store.ConversationAgentID(ctx, p.ConvID)
			if lookupErr != nil || agentID <= 0 {
				continue
			}
			createdAt, _ := time.Parse(time.RFC3339, p.CreatedAt)
			summary := strings.TrimSpace(p.Summary)
			if summary == "" {
				summary = strings.TrimSpace(p.Meaning)
			}
			if summary == "" {
				summary = strings.TrimSpace(p.ToolName)
			}
			approvals = append(approvals, islandApproval{
				RequestID: p.ID, AgentID: agentID, Summary: summary, CreatedAt: createdAt,
			})
		}
	}
	// 运行中任务规划：一次查出，按 agent 取最新 running
	planByAgent := map[string]store.AgentTask{}
	if tasks, terr := s.Store.AgentTasks(ctx, "managed", "running"); terr == nil {
		for _, t := range tasks {
			if _, ok := planByAgent[t.AgentID]; ok {
				continue
			}
			planByAgent[t.AgentID] = t
		}
	}
	events := buildIslandEvents(agents, occupancy, approvals, planByAgent, time.Now())
	// 正在查看的对话不展示 completed/error 未读终态（用户已在看）
	filtered := make([]IslandEvent, 0, len(events))
	for _, ev := range events {
		if (ev.Kind == IslandEventCompleted || ev.Kind == IslandEventError) && s.agentChatOpen(ev.AgentID) {
			continue
		}
		filtered = append(filtered, ev)
	}
	return selectIslandPresentation(filtered, 5), nil
}

func buildIslandEvents(
	agents []store.ManagedAgent,
	occupancy map[int64]store.Occupancy,
	approvals []islandApproval,
	planByAgent map[string]store.AgentTask,
	now time.Time,
) []IslandEvent {
	byID := make(map[int64]store.ManagedAgent, len(agents))
	events := make([]IslandEvent, 0, len(agents)+len(approvals))
	for _, agent := range agents {
		byID[agent.ID] = agent
		group := islandGroupName(agent.FolderName)
		kind := strings.ToLower(strings.TrimSpace(agent.TaskUnreadKind))
		if agent.TaskUnread && agent.TaskUnreadAt != nil && !agent.TaskUnreadAt.IsZero() && (kind == IslandEventError || kind == IslandEventCompleted) {
			events = append(events, IslandEvent{
				ID: fmt.Sprintf("%s:%d", kind, agent.ID), Kind: kind,
				AgentID: agent.ID, AgentName: agent.Name, JellyColor: agent.JellyColor, AvatarPackID: agent.AvatarPackID, AvatarPackVersion: agent.AvatarPackVersion,
				GroupName: group, Status: agent.Status, OccurredAt: agent.TaskUnreadAt.UTC().Format(time.RFC3339),
				DurationMs: agent.TaskUnreadDurationMs, Summary: strings.TrimSpace(agent.TaskUnreadSummary),
			})
		}

		occ, occupied := occupancy[agent.ID]
		status := strings.ToLower(strings.TrimSpace(agent.Status))
		running := occupied && (strings.EqualFold(occ.SourceType, "WORKFLOW") || occ.WorkflowRunID > 0)
		running = running || status == "running" || status == "busy" || status == "插话中" || status == "initializing" || status == "compressing" || status == "waiting"
		if running {
			started := now
			if agent.RunStartedAt != nil && !agent.RunStartedAt.IsZero() {
				started = *agent.RunStartedAt
			} else if occupied && !occ.StartedAt.IsZero() {
				started = occ.StartedAt
			}
			ev := IslandEvent{
				ID: fmt.Sprintf("running:%d", agent.ID), Kind: IslandEventRunning,
				AgentID: agent.ID, AgentName: agent.Name, JellyColor: agent.JellyColor, AvatarPackID: agent.AvatarPackID, AvatarPackVersion: agent.AvatarPackVersion,
				GroupName: group, Status: agent.Status, OccurredAt: started.UTC().Format(time.RFC3339),
			}
			if planByAgent != nil {
				if t, ok := planByAgent[fmt.Sprintf("%d", agent.ID)]; ok {
					snap := ParseTaskPlanSnapshot(t.Payload, t.Status, t.Progress, t.Message)
					ev.Summary = formatIslandTaskPlanSummary(snap)
					ev.Progress = snap.Progress
					ev.PlanPhase = snap.Phase
				}
			}
			events = append(events, ev)
		}
	}

	for _, approval := range approvals {
		agent, ok := byID[approval.AgentID]
		if !ok || strings.TrimSpace(approval.RequestID) == "" {
			continue
		}
		createdAt := approval.CreatedAt
		if createdAt.IsZero() {
			createdAt = now
		}
		events = append(events, IslandEvent{
			ID: "approval:" + approval.RequestID, Kind: IslandEventApproval,
			AgentID: agent.ID, AgentName: agent.Name, JellyColor: agent.JellyColor, AvatarPackID: agent.AvatarPackID, AvatarPackVersion: agent.AvatarPackVersion,
			GroupName: islandGroupName(agent.FolderName), Status: agent.Status,
			OccurredAt: createdAt.UTC().Format(time.RFC3339), Summary: strings.TrimSpace(approval.Summary),
			RequestID: approval.RequestID,
		})
	}
	return events
}

func selectIslandPresentation(events []IslandEvent, limit int) IslandPresentation {
	result := IslandPresentation{Items: []IslandEvent{}}
	for _, kind := range []string{IslandEventError, IslandEventApproval, IslandEventRunning, IslandEventCompleted} {
		items := make([]IslandEvent, 0)
		for _, event := range events {
			if event.Kind == kind {
				items = append(items, event)
			}
		}
		if len(items) == 0 {
			continue
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].OccurredAt > items[j].OccurredAt })
		result.ActiveKind = kind
		result.Count = len(items)
		if limit > 0 && len(items) > limit {
			items = items[:limit]
		}
		result.Items = items
		break
	}
	return result
}

func islandGroupName(raw string) string {
	if group := strings.TrimSpace(raw); group != "" {
		return group
	}
	return "未分组"
}

/** 灵动岛一行摘要：复用 task_plan.v1，短且稳定 */
func formatIslandTaskPlanSummary(snap TaskPlanSnapshot) string {
	switch snap.Phase {
	case TaskPhasePlanning:
		return "正在拆分任务"
	case TaskPhaseDone:
		return "已完成"
	case TaskPhaseFailed:
		if msg := strings.TrimSpace(snap.Message); msg != "" {
			return "失败 · " + truncateRunes(msg, 24)
		}
		return "执行失败"
	default:
		parts := make([]string, 0, 3)
		if snap.TotalCount > 0 {
			cur := snap.CurrentStep + 1
			if cur < 1 {
				cur = 1
			}
			if cur > snap.TotalCount {
				cur = snap.TotalCount
			}
			parts = append(parts, fmt.Sprintf("%d/%d", cur, snap.TotalCount))
		}
		if msg := strings.TrimSpace(snap.Message); msg != "" {
			parts = append(parts, truncateRunes(msg, 28))
		}
		if snap.Progress > 0 && snap.Progress < 100 {
			parts = append(parts, fmt.Sprintf("%d%%", snap.Progress))
		}
		return strings.Join(parts, " · ")
	}
}
