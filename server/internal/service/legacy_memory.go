package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"atolla/server/internal/store"
)

const maxLegacyMountsPerAgent = 5

const (
	legacyMemoryGenerationTimeout = 6 * time.Minute
	legacyMemoryModelTimeout      = 4 * time.Minute
)

// 离职时可能批量解聘多个员工。串行生成可避免多个 CLI 同时抢占内存后被系统杀死。
var legacyMemoryGenerationGate = make(chan struct{}, 1)

// LegacySectionMeta describes a dismiss checklist item for API/UI.
type LegacySectionMeta struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Hint  string `json:"hint"`
}

// LegacyMemorySectionCatalog returns section checklist for dismiss UI.
func LegacyMemorySectionCatalog() []LegacySectionMeta {
	return []LegacySectionMeta{
		{ID: store.LegacySecProfile, Label: "基本档案", Hint: "姓名、岗位、在职概况与主要工作"},
		{ID: store.LegacySecProjects, Label: "项目经历", Hint: "参与/操作过的项目与成果"},
		{ID: store.LegacySecCredentials, Label: "凭据线索", Hint: "账号用途与存放位置（禁止明文密码）"},
		{ID: store.LegacySecDatabase, Label: "数据库知识", Hint: "库表与关键字段含义"},
		{ID: store.LegacySecServers, Label: "服务器与部署", Hint: "环境、服务与发布方式"},
		{ID: store.LegacySecDocs, Label: "文档与原型", Hint: "产品文档与技术原型"},
		{ID: store.LegacySecHabits, Label: "协作习惯", Hint: "工具偏好与流程约定"},
		{ID: store.LegacySecOpenItems, Label: "未竟事项", Hint: "进行中任务、坑点与接手建议"},
		{ID: store.LegacySecSkills, Label: "技能摘要", Hint: "曾安装技能与能力边界"},
	}
}

// DismissManagedInput controls async dismiss + optional memory book.
type DismissManagedInput struct {
	KeepMemory bool
	Sections   []string
	JobTitle   string
}

// DismissManaged removes agent immediately; optionally enqueues legacy memory generation.
func (s *Service) DismissManaged(ctx context.Context, id int64, in DismissManagedInput) (*store.LegacyMemory, error) {
	a, err := s.Store.GetManagedAgent(ctx, id)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, fmt.Errorf("not found")
	}
	if !in.KeepMemory {
		return nil, s.DeleteManaged(ctx, id)
	}
	sections := normalizeLegacySections(in.Sections)
	jobTitle := strings.TrimSpace(in.JobTitle)
	if jobTitle == "" {
		jobTitle = "数字员工"
	}
	materials := s.collectLegacyMaterials(ctx, a, sections)
	matsJSON, _ := json.Marshal(materials)
	secJSON, _ := json.Marshal(sections)
	mem := &store.LegacyMemory{
		SourceAgentID: a.ID,
		AgentName:     a.Name,
		JobTitle:      jobTitle,
		AvatarURL:     strings.TrimSpace(a.AvatarURL),
		Engine:        a.Engine,
		Sections:      sections,
		SectionsJSON:  string(secJSON),
		MaterialsJSON: string(matsJSON),
		Status:        "generating",
		BodyMarkdown:  "（记忆生成中…）",
	}
	memID, err := s.Store.InsertLegacyMemory(ctx, mem)
	if err != nil {
		return nil, err
	}
	mem.ID = memID

	if err := s.DeleteManaged(ctx, id); err != nil {
		_ = s.Store.UpdateLegacyMemoryBodyStatus(ctx, memID, "", "failed", "解聘删库失败: "+err.Error())
		return nil, err
	}

	go s.generateLegacyMemoryAsync(memID)
	return mem, nil
}

func normalizeLegacySections(in []string) []string {
	allow := map[string]bool{}
	for _, id := range store.AllLegacyMemorySections() {
		allow[id] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if !allow[id] || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return store.AllLegacyMemorySections()
	}
	return out
}

type legacyMaterials struct {
	AgentName          string   `json:"agent_name"`
	JobTitle           string   `json:"job_title"`
	Engine             string   `json:"engine"`
	RulesPrompt        string   `json:"rules_prompt"`
	Workspace          string   `json:"workspace"`
	Sections           []string `json:"sections"`
	RecentChat         string   `json:"recent_chat"`
	Commands           string   `json:"commands"`
	Skills             string   `json:"skills"`
	DBSources          string   `json:"db_sources"`
	ServerSources      string   `json:"server_sources"`
	CollectionWarnings []string `json:"collection_warnings,omitempty"`
}

func (s *Service) collectLegacyMaterials(ctx context.Context, a *store.ManagedAgent, sections []string) legacyMaterials {
	m := legacyMaterials{
		AgentName:   a.Name,
		Engine:      a.Engine,
		RulesPrompt: TruncateRunes(a.RulesPrompt, 8000),
		Workspace:   a.WorkspacePath,
		Sections:    sections,
	}
	if a.ConversationID > 0 {
		turns, err := s.Store.RecentTurns(ctx, a.ConversationID, 20)
		if err != nil {
			m.CollectionWarnings = append(m.CollectionWarnings, "近期对话读取失败: "+TruncateRunes(err.Error(), 120))
		}
		var b strings.Builder
		for _, t := range turns {
			u := TruncateRunes(strings.TrimSpace(t.User), 600)
			as := TruncateRunes(strings.TrimSpace(t.Assistant), 600)
			if u != "" {
				b.WriteString("用户: " + u + "\n")
			}
			if as != "" {
				b.WriteString("助手: " + as + "\n")
			}
		}
		m.RecentChat = b.String()
	}
	audits, auditErr := s.Store.ListCommandAudits(ctx, a.ConversationID, a.ID, 40)
	if auditErr != nil {
		m.CollectionWarnings = append(m.CollectionWarnings, "命令审计读取失败: "+TruncateRunes(auditErr.Error(), 120))
	}
	if len(audits) > 0 {
		var b strings.Builder
		seen := map[string]bool{}
		for _, c := range audits {
			line := strings.TrimSpace(c.CommandText)
			if line == "" {
				line = c.ToolName
			}
			key := c.Decision + "\x00" + line
			if seen[key] {
				continue
			}
			seen[key] = true
			b.WriteString(fmt.Sprintf("- [%s] %s\n", c.Decision, TruncateRunes(line, 160)))
		}
		m.Commands = b.String()
	}
	skills, skillsErr := s.Store.ListAgentSkills(ctx, a.ID)
	if skillsErr != nil {
		m.CollectionWarnings = append(m.CollectionWarnings, "技能读取失败: "+TruncateRunes(skillsErr.Error(), 120))
	}
	if len(skills) > 0 {
		var b strings.Builder
		for _, sk := range skills {
			if !sk.Installed || !sk.Enabled {
				continue
			}
			b.WriteString(fmt.Sprintf("- %s (%s)\n", sk.Name, sk.ID))
		}
		m.Skills = b.String()
	}
	if dbs, err := s.Store.ListDBSources(ctx, a.ID); err == nil {
		var b strings.Builder
		for _, d := range dbs {
			b.WriteString(fmt.Sprintf("- %s type=%s url=%s db=%s perms=%s\n",
				d.Name, d.DBType, d.URL, d.DatabaseName, store.DBSourcePermCode(d)))
		}
		m.DBSources = b.String()
	} else {
		m.CollectionWarnings = append(m.CollectionWarnings, "数据库配置读取失败: "+TruncateRunes(err.Error(), 120))
	}
	if srvs, err := s.Store.ListServerSources(ctx, a.ID); err == nil {
		var b strings.Builder
		for _, srv := range srvs {
			b.WriteString(fmt.Sprintf("- %s host=%s user=%s allow_delete=%v allow_docker_restart=%v\n",
				srv.Name, srv.Host, srv.Username, srv.AllowDelete, srv.AllowDockerRestart))
		}
		m.ServerSources = b.String()
	} else {
		m.CollectionWarnings = append(m.CollectionWarnings, "服务器配置读取失败: "+TruncateRunes(err.Error(), 120))
	}
	return m
}

func (s *Service) generateLegacyMemoryAsync(memID int64) {
	legacyMemoryGenerationGate <- struct{}{}
	defer func() { <-legacyMemoryGenerationGate }()

	ctx, cancel := context.WithTimeout(context.Background(), legacyMemoryGenerationTimeout)
	defer cancel()
	mem, err := s.Store.GetLegacyMemory(ctx, memID)
	if err != nil || mem == nil {
		return
	}
	body, genErr := s.generateLegacyMemoryBody(ctx, mem)
	storedBody, status, message := legacyMemoryGenerationOutcome(mem, body, genErr)
	if err := s.Store.UpdateLegacyMemoryBodyStatus(ctx, memID, storedBody, status, message); err != nil {
		log.Printf("legacy memory %d persist result: %v", memID, err)
		return
	}
	if status == "failed" {
		log.Printf("legacy memory %d generate warn: %s", memID, message)
	}
}

func (s *Service) generateLegacyMemoryBody(ctx context.Context, mem *store.LegacyMemory) (string, error) {
	bin := strings.TrimSpace(s.Cfg.ClaudeBin)
	if bin == "" {
		return "", fmt.Errorf("未配置 claude")
	}
	var mats legacyMaterials
	_ = json.Unmarshal([]byte(mem.MaterialsJSON), &mats)
	if mats.AgentName == "" {
		mats.AgentName = mem.AgentName
	}
	sys, user := buildLegacyMemoryPrompts(mem, mats)

	cctx, cancel := context.WithTimeout(ctx, legacyMemoryModelTimeout)
	defer cancel()
	// 新版 Claude CLI 用 --permission-mode，已无 --permission-prompts
	cmd := exec.CommandContext(cctx, bin, "-p",
		"--output-format", "text",
		"--system-prompt", sys,
		"--tools", "",
		"--permission-mode", "dontAsk",
		"--no-session-persistence",
	)
	cmd.Stdin = strings.NewReader(user)
	if s.Reviewer != nil && len(s.Reviewer.Env) > 0 {
		cmd.Env = s.Reviewer.Env
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(cctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("离职记忆生成超时（%s）", legacyMemoryModelTimeout)
		}
		return "", fmt.Errorf("claude: %w (%s)", err, TruncateRunes(stderr.String(), 160))
	}
	out := strings.TrimSpace(stdout.String())
	if out == "" {
		return "", fmt.Errorf("empty model output")
	}
	return out, nil
}

func buildLegacyMemoryPrompts(mem *store.LegacyMemory, mats legacyMaterials) (string, string) {
	labels := legacySectionLabels()
	var want strings.Builder
	for _, id := range mem.Sections {
		want.WriteString("- " + labels[id] + " (" + id + ")\n")
	}
	systemPrompt := `你是「数字员工离职交接」秘书。根据平台保存的素材写一份中文 Markdown 离职记忆书。
要求：
1. 只写用户勾选的章节；每章必须使用清单中的中文名称作为二级标题。
2. 只允许写素材原文能够直接支持的事实，禁止补全、推测、合理化任何项目、成果、职责、进度或技术结论。
3. 近期对话中的讨论、建议、计划不代表已经完成；AI 曾经声称“已完成”也不能单独作为成果证据。
4. 命令审计只能证明列出的命令或文件操作发生过，不代表业务目标已经达成。
5. 信息不足的章节必须写「素材不足，待接手人补充」，不能用常识生成内容。
6. 凭据章节只写用途、账号名或存放位置线索，严禁输出任何明文密码、token、私钥。
7. 开头使用一级标题：# 离职记忆 · {姓名}（{岗位}）。不要输出前言或代码围栏。`

	userPrompt := fmt.Sprintf(`姓名：%s
岗位：%s
引擎：%s
需要章节：
%s
【素材采集告警】
%s
【规则摘要】
%s
【工作区】%s
【近期对话（仅表示讨论记录）】
%s
【命令审计（仅表示操作记录）】
%s
【技能】
%s
【数据源（无密码）】
%s
【服务器（无密码）】
%s

请严格按证据边界输出完整 Markdown。`,
		mem.AgentName, mem.JobTitle, mem.Engine, want.String(),
		strings.Join(mats.CollectionWarnings, "\n"), mats.RulesPrompt, mats.Workspace,
		mats.RecentChat, mats.Commands, mats.Skills, mats.DBSources, mats.ServerSources)
	return systemPrompt, userPrompt
}

func legacySectionLabels() map[string]string {
	labels := make(map[string]string, len(LegacyMemorySectionCatalog()))
	for _, item := range LegacyMemorySectionCatalog() {
		labels[item.ID] = item.Label
	}
	return labels
}

func validateLegacyMemoryBody(mem *store.LegacyMemory, body string) error {
	body = strings.TrimSpace(body)
	if !strings.HasPrefix(body, "# 离职记忆") {
		return fmt.Errorf("模型输出缺少离职记忆标题")
	}
	labels := legacySectionLabels()
	for _, section := range mem.Sections {
		label := labels[section]
		if label != "" && !strings.Contains(body, "## "+label) {
			return fmt.Errorf("模型输出缺少章节: %s", label)
		}
	}
	return nil
}

func legacyMemoryGenerationOutcome(mem *store.LegacyMemory, body string, genErr error) (string, string, string) {
	if genErr == nil && strings.TrimSpace(body) == "" {
		genErr = fmt.Errorf("模型返回空内容")
	}
	if genErr == nil {
		genErr = validateLegacyMemoryBody(mem, body)
	}
	if genErr != nil {
		return legacyMemoryFailureBody(mem), "failed", TruncateRunes(genErr.Error(), 200)
	}
	return strings.TrimSpace(body), "ready", ""
}

func legacyMemoryFailureBody(mem *store.LegacyMemory) string {
	var mats legacyMaterials
	_ = json.Unmarshal([]byte(mem.MaterialsJSON), &mats)
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# 离职记忆 · %s（%s）\n\n", mem.AgentName, mem.JobTitle))
	b.WriteString("> AI 生成失败。以下仅保存系统采集的原始素材快照，未经过推断；请修复错误后重新生成。\n\n")
	labels := legacySectionLabels()
	for _, section := range mem.Sections {
		b.WriteString("## " + labels[section] + "\n\n")
		content := ""
		switch section {
		case store.LegacySecProfile:
			content = fmt.Sprintf("- 姓名：%s\n- 岗位：%s\n- 引擎：%s\n- 工作区：%s", mem.AgentName, mem.JobTitle, mem.Engine, mats.Workspace)
		case store.LegacySecProjects, store.LegacySecDocs, store.LegacySecHabits, store.LegacySecOpenItems:
			content = rawLegacyEvidence(mats.RecentChat, mats.Commands)
		case store.LegacySecCredentials:
			content = rawLegacyEvidence(mats.DBSources, mats.ServerSources)
		case store.LegacySecDatabase:
			content = mats.DBSources
		case store.LegacySecServers:
			content = mats.ServerSources
		case store.LegacySecSkills:
			content = mats.Skills
		}
		if strings.TrimSpace(content) == "" {
			content = "素材不足，待接手人补充"
		}
		b.WriteString(TruncateRunes(strings.TrimSpace(content), 4000) + "\n\n")
	}
	return b.String()
}

func rawLegacyEvidence(parts ...string) string {
	var nonEmpty []string
	for _, part := range parts {
		if text := strings.TrimSpace(part); text != "" {
			nonEmpty = append(nonEmpty, text)
		}
	}
	return strings.Join(nonEmpty, "\n\n")
}

// ListLegacyMemoryShelf returns books for the memory library.
func (s *Service) ListLegacyMemoryShelf(ctx context.Context) ([]store.LegacyMemory, error) {
	items, err := s.Store.ListLegacyMemoriesShelf(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].MaterialsJSON = "" // hide bulky materials on list
	}
	return items, nil
}

// GetLegacyMemory returns one book (materials omitted).
func (s *Service) GetLegacyMemory(ctx context.Context, id int64) (*store.LegacyMemory, error) {
	m, err := s.Store.GetLegacyMemory(ctx, id)
	if err != nil || m == nil {
		return m, err
	}
	m.MaterialsJSON = ""
	return m, nil
}

// UpdateLegacyMemory edits ready/failed book body.
func (s *Service) UpdateLegacyMemory(ctx context.Context, id int64, body, jobTitle string) (*store.LegacyMemory, error) {
	m, err := s.Store.GetLegacyMemory(ctx, id)
	if err != nil || m == nil {
		return nil, fmt.Errorf("not found")
	}
	if m.Status != "ready" && m.Status != "failed" {
		return nil, fmt.Errorf("memory not editable in status %s", m.Status)
	}
	if err := s.Store.UpdateLegacyMemoryBody(ctx, id, body, jobTitle); err != nil {
		return nil, err
	}
	return s.GetLegacyMemory(ctx, id)
}

// RetryLegacyMemoryGeneration re-runs AI for failed/generating books.
func (s *Service) RetryLegacyMemoryGeneration(ctx context.Context, id int64) error {
	m, err := s.Store.GetLegacyMemory(ctx, id)
	if err != nil || m == nil {
		return fmt.Errorf("not found")
	}
	if m.Status == "claimed" {
		return fmt.Errorf("already claimed")
	}
	_ = s.Store.UpdateLegacyMemoryBodyStatus(ctx, id, m.BodyMarkdown, "generating", "")
	go s.generateLegacyMemoryAsync(id)
	return nil
}

// DeleteLegacyMemory 永久删除尚未认领的离职记忆。
func (s *Service) DeleteLegacyMemory(ctx context.Context, id int64) error {
	memory, err := s.Store.GetLegacyMemory(ctx, id)
	if err != nil {
		return err
	}
	if memory == nil {
		return fmt.Errorf("memory not found")
	}
	return s.Store.DeleteUnclaimedLegacyMemory(ctx, id)
}

// ClaimLegacyMemory mounts a book onto an agent once (max 5).
func (s *Service) ClaimLegacyMemory(ctx context.Context, memoryID, agentID int64) error {
	a, err := s.Store.GetManagedAgent(ctx, agentID)
	if err != nil || a == nil {
		return fmt.Errorf("agent not found")
	}
	m, err := s.Store.GetLegacyMemory(ctx, memoryID)
	if err != nil || m == nil {
		return fmt.Errorf("memory not found")
	}
	if m.Status != "ready" {
		return fmt.Errorf("memory not ready")
	}
	n, err := s.Store.CountAgentLegacyMounts(ctx, agentID)
	if err != nil {
		return err
	}
	if n >= maxLegacyMountsPerAgent {
		return fmt.Errorf("每位数字员工最多挂载 %d 本记忆", maxLegacyMountsPerAgent)
	}
	block := formatLegacyMountBlock(m)
	if err := s.Store.AppendManagedAgentRulesPrompt(ctx, agentID, block); err != nil {
		return err
	}
	if err := s.Store.MarkLegacyMemoryClaimed(ctx, memoryID, agentID); err != nil {
		return err
	}
	_, err = s.Store.InsertAgentLegacyMemoryMount(ctx, store.AgentLegacyMemoryMount{
		AgentID:         agentID,
		LegacyMemoryID:  memoryID,
		SourceAgentName: m.AgentName,
		SourceJobTitle:  m.JobTitle,
		SourceAvatarURL: m.AvatarURL,
	})
	return err
}

func formatLegacyMountBlock(m *store.LegacyMemory) string {
	body := strings.TrimSpace(m.BodyMarkdown)
	if utf8.RuneCountInString(body) > 12000 {
		body = TruncateRunes(body, 12000) + "\n…（已截断）"
	}
	return fmt.Sprintf("\n\n---\n## 继承记忆 · %s（%s）\n\n%s\n", m.AgentName, m.JobTitle, body)
}

// ListAgentLegacyMounts returns mounts for settings UI.
func (s *Service) ListAgentLegacyMounts(ctx context.Context, agentID int64) ([]store.AgentLegacyMemoryMount, error) {
	return s.Store.ListAgentLegacyMemoryMounts(ctx, agentID)
}
