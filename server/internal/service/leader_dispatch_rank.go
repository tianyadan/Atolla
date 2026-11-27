package service

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"atolla/server/internal/store"
)

type leaderDispatchCandidate struct {
	Agent     store.ManagedAgent
	History   []string
	Completed []store.LeaderWorkEvidence
	Active    int
	Busy      bool
}

// rankLeaderDispatch 先比较任务归属证据，再比较可用性；平分时按 ID 稳定决胜。
func rankLeaderDispatch(candidates []leaderDispatchCandidate, task, project, path, direction, role string) store.ManagedAgent {
	best, _ := explainLeaderDispatch(candidates, task, project, path, direction, role)
	return best
}

func explainLeaderDispatch(candidates []leaderDispatchCandidate, task, project, path, direction, role string) (store.ManagedAgent, []store.LeaderDispatchScore) {
	best, bestScore := store.ManagedAgent{}, -1<<30
	var scores []store.LeaderDispatchScore
	text := strings.ToLower(task)
	project = strings.ToLower(strings.TrimSpace(project))
	path = strings.TrimSpace(path)
	for _, candidate := range candidates {
		a := candidate.Agent
		score := -candidate.Active * 4
		reasons := []string{}
		if candidate.Active > 0 {
			reasons = append(reasons, "队列负载")
		}
		if candidate.Busy {
			score -= 14
			reasons = append(reasons, "执行中")
		}
		configured := strings.ToLower(a.PreferredWorkDir)
		if project != "" && configured != "" && leaderPathContainsSegment(configured, project) {
			score += 48
			reasons = append(reasons, "配置目录匹配项目")
		}
		if path != "" && configured != "" {
			if filepath.IsAbs(path) && leaderPathOverlaps(configured, path) || !filepath.IsAbs(path) && leaderRelativePathMatches(configured, path) {
				score += 65
				reasons = append(reasons, "配置目录匹配路径")
			}
		}
		// 模型未抽出项目名时，仍可从用户原文和已配置路径的目录段获得弱证据。
		if project == "" && configured != "" {
			for _, part := range strings.Split(configured, string(filepath.Separator)) {
				if len(part) >= 4 && strings.Contains(text, part) {
					score += 10
					reasons = append(reasons, "原文匹配配置目录")
					break
				}
			}
		}
		if leaderRoleMatches(a.JobRole, direction, role) {
			score += 26
			reasons = append(reasons, "岗位匹配")
		}
		// 已完成任务是强证据；7 天一个衰减档，最多计三条，旧记录不会压倒近期实践。
		completedHits := 0
		for _, work := range candidate.Completed {
			if work.Result != "completed" || work.FinishedAt.IsZero() || work.FinishedAt.After(time.Now().Add(time.Minute)) {
				continue
			}
			previous := strings.ToLower(work.Question)
			matched := project != "" && strings.Contains(previous, project) || path != "" && strings.Contains(previous, strings.ToLower(path))
			changedMatch := ""
			for _, changed := range work.ChangedPaths {
				if path != "" && (filepath.IsAbs(path) && leaderPathOverlaps(filepath.Dir(changed), path) || !filepath.IsAbs(path) && strings.Contains(strings.ToLower(changed), strings.ToLower(path))) || project != "" && leaderPathContainsSegment(changed, project) {
					changedMatch = changed
					matched = true
					break
				}
			}
			// workspace_path 是运行时工作目录，不把它误称为实际修改的文件路径。
			if !matched && work.WorkspacePath != "" {
				matched = project != "" && leaderPathContainsSegment(work.WorkspacePath, project) || path != "" && filepath.IsAbs(path) && leaderPathOverlaps(work.WorkspacePath, path)
			}
			if !matched && project == "" && path == "" {
				matched = leaderRoleInText(previous, direction, role)
			}
			if !matched {
				continue
			}
			age := int(time.Since(work.FinishedAt).Hours() / (24 * 7))
			weight := 42 / (1 + age)
			if weight < 1 {
				continue
			}
			score += weight
			reasons = append(reasons, "已完成"+work.Source+" #"+strconv.FormatInt(work.TaskID, 10)+"（"+strconv.Itoa(weight)+"分，随时间衰减；工作目录："+work.WorkspacePath+"）")
			if changedMatch != "" {
				score += weight / 2
				reasons = append(reasons, "已确认修改路径："+changedMatch)
			}
			completedHits++
			if completedHits == 3 {
				break
			}
		}
		// 最近三次相似工作足够说明长期负责，避免某位数字人的大量历史淹没当前负载。
		historyHits := 0
		for _, previous := range candidate.History {
			previous = strings.ToLower(previous)
			hit := project != "" && strings.Contains(previous, project) || path != "" && strings.Contains(previous, strings.ToLower(path))
			if !hit && project == "" && path == "" && configured != "" {
				for _, part := range strings.Split(configured, string(filepath.Separator)) {
					if len(part) >= 4 && strings.Contains(text, part) && strings.Contains(previous, part) {
						hit = true
						break
					}
				}
			}
			if hit {
				score += 12
				reasons = append(reasons, "用户指令提及项目/路径（非完成证明）")
				historyHits++
			} else if leaderRoleInText(previous, direction, role) {
				score += 4
				reasons = append(reasons, "用户指令提及岗位（非完成证明）")
				historyHits++
			}
			if historyHits >= 3 {
				break
			}
		}
		if score > bestScore || score == bestScore && (best.ID == 0 || a.ID < best.ID) {
			best, bestScore = a, score
		}
		scores = append(scores, store.LeaderDispatchScore{AgentID: a.ID, AgentName: a.Name, Score: score, Reasons: reasons, Active: candidate.Active, Busy: candidate.Busy})
	}
	for i := range scores {
		if scores[i].AgentID == best.ID {
			continue
		}
		if scores[i].Score == bestScore {
			scores[i].Reasons = append(scores[i].Reasons, "未选：同分时按数字人 ID 稳定决胜")
		} else {
			scores[i].Reasons = append(scores[i].Reasons, "未选：总分低于最终候选人")
		}
	}
	return best, scores
}

func leaderRoleMatches(configured, direction, role string) bool {
	configured = strings.ToLower(configured)
	if role != "" && role != "ambiguous" && strings.Contains(configured, strings.ToLower(role)) {
		return true
	}
	if direction == "frontend" {
		return strings.Contains(configured, "前端") || strings.Contains(configured, "frontend") || strings.Contains(configured, "全栈") || strings.Contains(configured, "fullstack")
	}
	if direction == "backend" {
		return strings.Contains(configured, "后端") || strings.Contains(configured, "backend") || strings.Contains(configured, "全栈") || strings.Contains(configured, "fullstack")
	}
	return false
}

func leaderRoleInText(text, direction, role string) bool {
	if role != "" && role != "ambiguous" && strings.Contains(text, strings.ToLower(role)) {
		return true
	}
	if direction == "frontend" {
		return strings.Contains(text, "前端") || strings.Contains(text, "frontend")
	}
	if direction == "backend" {
		return strings.Contains(text, "后端") || strings.Contains(text, "backend")
	}
	return false
}

func leaderRoleContradicts(configured, direction string) bool {
	role := strings.ToLower(configured)
	if direction == "frontend" {
		return leaderRoleMatches(role, "backend", "") && !leaderRoleMatches(role, "frontend", "")
	}
	if direction == "backend" {
		return leaderRoleMatches(role, "frontend", "") && !leaderRoleMatches(role, "backend", "")
	}
	return false
}
