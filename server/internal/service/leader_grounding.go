package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"atolla/server/internal/store"
)

// 只对任务派发使用同会话的最近一条用户原文；管理/打断等授权始终只看本轮。
func (s *Service) groundedLeaderDispatch(ctx context.Context, convID, messageID int64, p *leaderProposal) (string, string, error) {
	current, err := s.Store.LeaderUserMessageEvidence(ctx, messageID, convID)
	if err != nil {
		return "", "", err
	}
	text := strings.TrimSpace(current.Content)
	if text == "" || strings.TrimSpace(p.Task) == "" {
		return "", "", fmt.Errorf("无法确定具体改动")
	}
	ground := text
	var priorMeta string
	// 指代词本身不是任务说明；只能从同会话紧邻的用户发言补齐，不能引用助手的猜测。
	refersBack := leaderRefersBack(text)
	if refersBack {
		previous, readErr := s.Store.RecentLeaderUserMessages(ctx, messageID, convID, 1)
		if readErr != nil {
			return "", "", readErr
		}
		if len(previous) > 0 && (len([]rune(strings.TrimSpace(previous[0].Content))) >= 6 || strings.Contains(previous[0].MetaJSON, `"attachments"`)) {
			ground = strings.TrimSpace(previous[0].Content) + "\n" + text
			priorMeta = previous[0].MetaJSON
		}
	}
	var images []string
	for _, raw := range []string{current.MetaJSON, priorMeta} {
		var meta struct {
			Attachments []ChatAttachment `json:"attachments"`
		}
		_ = json.Unmarshal([]byte(raw), &meta)
		for _, attachment := range meta.Attachments {
			if path := s.ResolveChatImagePath(attachment); path != "" {
				images = append(images, path)
			}
		}
	}
	if refersBack && ground == text && len(images) == 0 {
		return "", "", fmt.Errorf("无法确定具体改动：缺少可关联的上文或截图")
	}
	if refersBack && len(images) == 0 && !leaderConcreteWorkContext(ground) {
		return "", "", fmt.Errorf("无法确定具体改动：上文未指明可执行的目标")
	}
	// 优先沿用原文片段；其余情况传用户原话及原始截图，不能把模型改写当成用户授权。
	task := strings.TrimSpace(p.Task)
	if !strings.Contains(ground, task) {
		task = ground
	}
	if len(images) > 0 {
		task += "\n用户本轮截图（请据图核对具体改动）：" + strings.Join(images, "、")
	}
	if len(task) > 16000 {
		return "", "", fmt.Errorf("任务内容过长")
	}
	return task, ground, nil
}

func leaderConcreteWorkContext(text string) bool {
	for _, cue := range []string{"项目", "工作区", "路径", "按钮", "页面", "界面", "接口", "代码", "文件", "登录", "注册", "布局", "动画", "任务", "队列", "前端", "后端", "测试", "报错", "异常", "错误", "失败", "功能", "服务", "数据库", "脚本", "配置", "性能", "速度", "响应", "不显示", "不对", "卡顿", "bug", "Bug"} {
		if strings.Contains(text, cue) {
			return true
		}
	}
	return false
}

func leaderRefersBack(text string) bool {
	for _, object := range []string{"按钮", "页面", "界面", "接口", "代码", "报错", "登录", "注册", "队列", "任务 #", "文件", "布局", "动画", "表单", "前端", "后端"} {
		if strings.Contains(text, object) {
			return false
		}
	}
	for _, word := range []string{"这个", "那个", "刚才", "上面", "前面", "之前", "修复一下", "改一下", "处理一下", "继续"} {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

func leaderNeedsAction(question string, hasAttachment bool) bool {
	if hasAttachment && (leaderRefersBack(question) || strings.Contains(question, "修")) {
		return true
	}
	for _, word := range []string{"修复", "优化", "修改", "开发", "实现", "派给", "派任务", "安排任务", "分配任务", "创建数字人", "删除数字人", "清空队列", "打断", "强制执行", "插队", "取消任务", "改一下", "修一下", "处理一下"} {
		if strings.Contains(question, word) {
			return true
		}
	}
	return false
}

// 只用于无平台回执时拒绝落 done，不据此派发任务或推断用户授权。
// 保留假设性提问的正常聊天路径，明确的「让某 Agent 检查」则必须有真实动作记录。
func leaderExplicitAssignmentWithoutReceipt(question string) bool {
	q := strings.ToLower(strings.TrimSpace(question))
	if strings.Contains(q, "如果") || strings.Contains(q, "假设") || strings.Contains(q, "不要执行") || strings.Contains(q, "会怎么") {
		return false
	}
	if !strings.Contains(q, "agent") && !strings.Contains(q, "数字人") {
		return false
	}
	if !strings.Contains(q, "请让") && !strings.Contains(q, "让") && !strings.Contains(q, "交给") {
		return false
	}
	for _, verb := range []string{"检查", "处理", "排查", "测试", "修复", "实现", "开发", "执行"} {
		if strings.Contains(q, verb) {
			return true
		}
	}
	return false
}

// 只读诉求也必须有平台事实支撑，不能仅凭模型的聊天语句声称查到了任务状态。
func leaderNeedsRead(question string) bool {
	if leaderNeedsAction(question, false) {
		return false
	}
	for _, word := range []string{"查任务", "任务进度", "任务状态", "队列", "数字人状态", "谁在忙", "执行时长", "预计多久"} {
		if strings.Contains(question, word) {
			return true
		}
	}
	return false
}

func leaderHasAttachment(ctx context.Context, st *store.Store, messageID, convID int64) bool {
	m, err := st.LeaderUserMessageEvidence(ctx, messageID, convID)
	if err != nil {
		return false
	}
	var meta struct {
		Attachments []ChatAttachment `json:"attachments"`
	}
	return json.Unmarshal([]byte(m.MetaJSON), &meta) == nil && len(meta.Attachments) > 0
}

func leaderClaimsUnverifiedAction(text string) bool {
	for _, claim := range []string{"已派发", "已交给", "已创建", "已安排", "已经派发", "已经安排", "任务已入队"} {
		if strings.Contains(text, claim) {
			return true
		}
	}
	return false
}

func leaderNoProposalReply(question string, hasAttachment bool, reply string) (string, string) {
	if leaderNeedsAction(question, hasAttachment) || leaderRefersBack(question) && strings.Contains(reply, "无法确定") || leaderClaimsUnverifiedAction(reply) {
		return "未执行：无法确定具体改动或未收到可核验的操作提案。", "failed"
	}
	return reply, "done"
}
