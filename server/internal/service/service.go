package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"atolla/server/config"
	"atolla/server/internal/agent"
	"atolla/server/internal/auth"
	"atolla/server/internal/dbquery"
	"atolla/server/internal/lanrelay"
	"atolla/server/internal/notify"
	"atolla/server/internal/permission"
	"atolla/server/internal/plugin/githubidea"
	"atolla/server/internal/remotebridge"
	"atolla/server/internal/store"
	"atolla/server/internal/testsrv"
)

const (
	ModeSingle = "single"
	ModeChat   = "chat"
)

// QuestionReq 提问请求。
type QuestionReq struct {
	Question       string `json:"question"`
	Workspace      string `json:"workspace"`       // 可选: 指定授权工作区路径
	ConversationID int64  `json:"conversation_id"` // 会话id;0=新建
	Mode           string `json:"mode"`            // single / chat
	UserIP         string `json:"-"`               // 由 handler 注入
}

// Service 顶层业务编排。
type Service struct {
	Cfg          config.Config
	Store        *store.Store
	Agent        *agent.Runner
	runnerMu     sync.Mutex
	agentRunners map[string]*agent.Runner
	DBQuery      *dbquery.Client
	Perms        *permission.Hub
	Reviewer     *permission.Reviewer
	TestHub      *testsrv.Hub
	Notify       *notify.Notifier
	Sched        *Scheduler
	Memory       MemoryService
	WF           *WorkflowEngine
	Gateway      *permission.Gateway
	RemoteBridge *remotebridge.Bridge
	// LanRelay is separate from the desktop admin listener and only serves paired LAN clients.
	LanRelay            *lanrelay.Server
	GitHubIdea          *githubidea.Manager
	fileOpenerGOOS      string
	fileOpenerAvailable func(context.Context, string) bool
	fileOpenerRun       func(context.Context, string, ...string) error
	// DispatchClassifier 仅在规则无法归类时调用；不得直接选择执行者。
	DispatchClassifier DispatchClassificationFallback
	// remoteBridgeParent cancels when StopRemoteBridge/Shutdown runs.
	remoteBridgeParent   context.Context
	remoteBridgeCancel   context.CancelFunc
	remoteBridgeShutdown sync.Once
	// CodexContextCollector 允许测试注入临时 sessions 根目录；生产环境使用 ~/.codex/sessions。
	CodexContextCollector agent.CodexSessionContextCollector

	deployJobOnce sync.Once
	deployJobs    *deployJobHub

	iosBuildJobOnce sync.Once
	iosBuildJobs    *iosBuildJobHub

	runMu sync.Mutex
	runs  map[int64]*managedRun // managed agent 进行中的 Ask

	// trustedDirs 用户已确认信任的工作区（进程内）。同意后后续 Cursor 启动带 --trust。
	trustMu     sync.Mutex
	trustedDirs map[string]struct{}

	pcViewMu    sync.Mutex
	pcViewAgent int64
	pcViewAt    time.Time

	notifyOTPMu sync.Mutex
	notifyOTP   *notifyBarkOTP

	tqLocksOnce sync.Once
	tqLocks     *taskQueueLocks

	cloneJobMap    *sync.Map
	compactPending *sync.Map // convID -> true，Codex JSONL 压缩延后到回复落库后再同步
	liveAssist     *sync.Map // convID -> *liveAssistantBuf，流式思考在命令前落库
}

type managedRun struct {
	cancel context.CancelFunc
}

func New(cfg config.Config, st *store.Store) *Service {
	svc := &Service{
		Cfg:                   cfg,
		Store:                 st,
		Agent:                 agent.NewRunner(cfg.ClaudeBin),
		agentRunners:          map[string]*agent.Runner{},
		DBQuery:               mustDBQuery(cfg.DataDBDSN),
		Perms:                 permission.NewHub(cfg.PermissionWaitSeconds()),
		Reviewer:              newReviewer(cfg),
		TestHub:               testsrv.NewHub(cfg.PermissionWaitSeconds()),
		Notify:                notify.New(cfg.NotifyScript, cfg.BarkNotify),
		runs:                  map[int64]*managedRun{},
		trustedDirs:           map[string]struct{}{},
		cloneJobMap:           &sync.Map{},
		compactPending:        &sync.Map{},
		liveAssist:            &sync.Map{},
		CodexContextCollector: agent.DefaultCodexSessionContextCollector(),
		GitHubIdea:            githubidea.NewManager(cfg.WorkspaceRoot),
		fileOpenerGOOS:        runtime.GOOS,
		fileOpenerAvailable:   defaultFileOpenerAvailable,
	}
	svc.Gateway = permission.NewGateway(st, permission.NewJevosClient(cfg.JevosURL, cfg.JevosTimeoutSec))
	svc.Agent.ConfigureWarmRuntime(time.Duration(cfg.SessionWarmTTLSeconds)*time.Second, cfg.SessionWarmMemoryMB)
	svc.agentRunners[cfg.ClaudeBin] = svc.Agent
	svc.Sched = NewScheduler(svc)
	svc.Memory = NewMemoryService(st)
	svc.WF = newWorkflowEngine(svc)
	svc.Sched.Reload(context.Background())
	// 重启后未完成工作流进入 waiting_recovery，再尝试自动自检续跑（3 分钟窗口）
	if n, err := st.MarkIncompleteRunsWaitingRecovery(context.Background()); err != nil {
		log.Printf("mark waiting_recovery runs: %v", err)
	} else if n > 0 {
		log.Printf("marked %d incomplete workflow runs as waiting_recovery", n)
	}
	if n, err := st.InterruptIncompleteNodeExecutions(context.Background()); err != nil {
		log.Printf("interrupt incomplete node executions: %v", err)
	} else if n > 0 {
		log.Printf("interrupted %d incomplete node executions", n)
	}
	_ = st.ClearAllOccupancy(context.Background())
	svc.ResetStuckManagedAgentsOnBoot(context.Background())
	svc.BeginWorkflowRecoveryWindow()
	svc.RepairAgentTaskQueueOnBoot(context.Background())
	svc.startRemoteBridge(cfg.WorkspaceRoot)
	// 已显式启用过的 LAN Relay 在重启后恢复；失败仅记录，不能阻断主服务启动。
	if err := svc.ApplyLanRelayConfig(context.Background()); err != nil {
		log.Printf("restore LAN relay: %v", err)
	}
	return svc
}

// claudeRunner 按 CLI 路径复用 Runner，确保托管数字员工也进入同一会话保温池。
func (s *Service) claudeRunner(bin string) *agent.Runner {
	bin = strings.TrimSpace(bin)
	if bin == "" {
		bin = strings.TrimSpace(s.Cfg.ClaudeBin)
	}
	s.runnerMu.Lock()
	defer s.runnerMu.Unlock()
	if s.agentRunners == nil {
		s.agentRunners = map[string]*agent.Runner{}
	}
	if r := s.agentRunners[bin]; r != nil {
		return r
	}
	r := agent.NewRunner(bin)
	r.ConfigureWarmRuntime(time.Duration(s.Cfg.SessionWarmTTLSeconds)*time.Second, s.Cfg.SessionWarmMemoryMB)
	s.agentRunners[bin] = r
	return r
}

func (s *Service) closeAgentRunners() {
	s.runnerMu.Lock()
	runners := make([]*agent.Runner, 0, len(s.agentRunners))
	for _, r := range s.agentRunners {
		runners = append(runners, r)
	}
	s.agentRunners = map[string]*agent.Runner{}
	s.runnerMu.Unlock()
	for _, r := range runners {
		r.Close()
	}
}

// HandlePermissionRequest 统一 Permission Gateway：Hard Deny → Safe → Session → JEVOS → 人工。
func (s *Service) HandlePermissionRequest(ctx context.Context, tool string, input map[string]interface{}, convID, policyAgentID int64) permission.Decision {
	if !s.Cfg.PermissionEnabled {
		return permission.Decision{Behavior: permission.Deny, Reason: "未启用授权代理"}
	}
	if s.Gateway == nil {
		s.Gateway = permission.NewGateway(s.Store, permission.NewJevosClient(s.Cfg.JevosURL, s.Cfg.JevosTimeoutSec))
	}
	lookupID := policyAgentID
	if lookupID <= 0 {
		lookupID, _ = s.Store.ConversationAgentID(ctx, convID)
	}
	engine := "claude"
	cwd := s.Cfg.WorkspaceRoot
	var agentPolicy *permission.AgentPolicy
	policyAgentName := ""
	rulesPrompt := ""
	policyNote := ""
	autoApproveAll := false
	agentAutoReview := false
	if lookupID > 0 {
		if ag, _ := s.Store.GetManagedAgent(ctx, lookupID); ag != nil {
			engine = ag.Engine
			p := permission.AgentPolicy{
				AllowWrite: ag.AllowWrite, AllowNetwork: ag.AllowNetwork, AllowRm: ag.AllowRm,
				WorkspacePath: ag.WorkspacePath,
			}
			agentPolicy = &p
			policyAgentName = ag.Name
			rulesPrompt = strings.TrimSpace(ag.RulesPrompt)
			autoApproveAll = ag.AutoApproveAll
			agentAutoReview = ag.AutoReview
			policyNote = fmt.Sprintf("name=%s allow_write=%v allow_network=%v allow_rm=%v allow_browser=%v workspace=%s",
				ag.Name, ag.AllowWrite, ag.AllowNetwork, ag.AllowRm, ag.AllowBrowser, strings.TrimSpace(ag.WorkspacePath))
			if ws := strings.TrimSpace(ag.WorkspacePath); ws != "" {
				cwd = ws
			}
		}
	}
	action := permission.FromClaude(engine, convID, lookupID, tool, input, cwd)
	action.PreExec = true
	action.RulesPrompt = rulesPrompt
	action.PolicyNote = policyNote
	action.ContextSnippet = s.permissionContextSnippet(ctx, convID)
	netPatterns, _ := s.Store.ListNetworkAllowlistPatterns(ctx)
	opt := permission.EvaluateOpts{
		Policy:           agentPolicy,
		ServerControl:    s.LoadServerControlPolicy(ctx, lookupID),
		AllowAllExceptRm: s.Perms.IsAllowAllExceptRm(convID),
		NetworkPatterns:  netPatterns,
	}
	pd := s.Gateway.Evaluate(ctx, action, opt)
	// 用归一化后的动作摘要：Cursor 的 Shell 已映射为 Bash，并带上完整 command。
	summary := summarize(action.ToolName, action.Args)
	owner, _ := s.Store.ConversationOwner(ctx, convID)
	by := pd.DecidedBy
	if pd.Decision == permission.DecisionAllow {
		if pd.DecidedBy == permission.DecidedByJevos {
			s.Perms.AutoApprove(tool, summary, pd.Reason, convID, owner)
		}
		s.recordPerm(ctx, convID, action, pd, "allow", by, summary, "")
		return permission.Decision{Behavior: permission.Allow, Reason: pd.Reason}
	}
	if pd.Decision == permission.DecisionDeny {
		s.recordPerm(ctx, convID, action, pd, "deny", by, summary, pd.Reason)
		return permission.Decision{Behavior: permission.Deny, Reason: pd.Reason}
	}
	// 前台访客会话：规则 + JEVOS 之后不再人工，REVIEW 直接拒绝。
	if isVisitor, _ := s.Store.ConversationHasVisitor(ctx, convID); isVisitor {
		reason := pd.Reason
		if reason == "" {
			reason = "前台对话不支持人工授权"
		} else {
			reason = "前台对话不支持人工授权 · " + reason
		}
		s.recordPerm(ctx, convID, action, pd, "deny", "system", summary, reason)
		return permission.Decision{Behavior: permission.Deny, Reason: reason}
	}
	// 命令全部审批通过：Hard Deny 已在 Gateway 拦住；REVIEW 直接放行并写审计。
	if autoApproveAll {
		reason := "命令全部审批通过（策略开启）"
		if pd.Reason != "" {
			reason = reason + " · " + pd.Reason
		}
		pd.DecidedBy = "system"
		pd.Reason = reason
		if pd.RuleID == "network_allowlist_confirm" {
			s.persistNetworkHostAllow(ctx, action, lookupID)
		}
		s.Perms.AutoApprove(tool, summary, reason, convID, owner)
		s.recordPerm(ctx, convID, action, pd, "allow", "system", summary, reason)
		_ = s.Store.InsertAutoApproveAudit(ctx, lookupID, convID, tool, summary, reason)
		return permission.Decision{Behavior: permission.Allow, Reason: reason}
	}
	// AI 自动审核（与管理台「自动审核」一致）：ALLOW 直接放行；失败/拒绝再走人工弹窗。
	autoOn := agentAutoReview || (s.Perms != nil && s.Perms.IsAuto(convID))
	if autoOn && s.Perms != nil && convID > 0 {
		s.Perms.SetAuto(convID, true)
	}
	if autoOn && s.Reviewer != nil {
		allow, reason := s.review(ctx, convID, tool, summary, nil)
		if allow {
			if reason == "" {
				reason = "AI 自动审核放行"
			}
			pd.DecidedBy = "ai"
			pd.Reason = reason
			if pd.RuleID == "network_allowlist_confirm" {
				s.persistNetworkHostAllow(ctx, action, lookupID)
			}
			s.Perms.AutoApprove(tool, summary, reason, convID, owner)
			s.recordPerm(ctx, convID, action, pd, "allow", "ai", summary, reason)
			return permission.Decision{Behavior: permission.Allow, Reason: reason}
		}
	}
	note := pd.Reason
	if policyAgentID > 0 && policyAgentName != "" {
		note = "同事「" + policyAgentName + "」申请授权 · " + pd.Reason
	}
	meaning, risk := pd.Reason, riskFromScore(pd.RiskScore)
	req := s.Perms.Register(tool, input, summary, note, convID, owner)
	req.Meaning = meaning
	req.Risk = risk
	req.Action = action
	s.Perms.AnnounceRequest(req)
	s.notifyPermissionPending(lookupID, req.ID, req.Summary, req.Risk)
	out := s.Perms.Wait(ctx, req.ID)
	hby := "human"
	decision := "allow"
	if out.Behavior != permission.Allow {
		decision = "deny"
		if strings.Contains(out.Reason, "超时") {
			hby = "timeout"
		} else if strings.Contains(out.Reason, "会话已结束") {
			hby = "disconnect"
		}
	} else if out.SessionAllow {
		_ = s.Gateway.RememberSession(action)
		if pd.RuleID == "network_allowlist_confirm" {
			if host := permission.ExtractNetworkHost(action); host != "" {
				_ = s.Gateway.RememberSession(permission.NetworkHostAction(action, host))
			}
		}
	}
	if decision == "allow" && pd.RuleID == "network_allowlist_confirm" {
		s.persistNetworkHostAllow(ctx, action, lookupID)
	}
	pd.DecidedBy = permission.DecidedByHuman
	s.recordPerm(ctx, convID, action, pd, decision, hby, summary, note)
	return out
}

// persistNetworkHostAllow writes confirmed host into allowlist and syncs home CLI configs.
func (s *Service) persistNetworkHostAllow(ctx context.Context, action permission.ToolAction, agentID int64) {
	host := permission.ExtractNetworkHost(action)
	if host == "" {
		return
	}
	pat, err := permission.NormalizeAllowlistPattern(host)
	if err != nil {
		return
	}
	_ = s.Store.UpsertNetworkAllowlistPattern(ctx, pat, "agent", agentID)
	s.SyncNetworkAllowlistToHome(ctx)
}

// SyncNetworkAllowlistToHome writes current DB patterns into Cursor/Claude/Codex home configs.
func (s *Service) SyncNetworkAllowlistToHome(ctx context.Context) agent.HomeSyncResult {
	patterns, err := s.Store.ListNetworkAllowlistPatterns(ctx)
	if err != nil {
		return agent.HomeSyncResult{Errors: []string{err.Error()}}
	}
	return agent.SyncHomeNetworkAllowlist(patterns)
}

// ListNetworkAllowlistPatterns exposes patterns for gateway/tests.
func (s *Service) ReplaceNetworkAllowlistAndSync(ctx context.Context, patterns []string) (agent.HomeSyncResult, error) {
	clean := make([]string, 0, len(patterns))
	for _, p := range patterns {
		n, err := permission.NormalizeAllowlistPattern(p)
		if err != nil {
			return agent.HomeSyncResult{}, err
		}
		clean = append(clean, n)
	}
	if err := s.Store.ReplaceNetworkAllowlist(ctx, clean); err != nil {
		return agent.HomeSyncResult{}, err
	}
	return s.SyncNetworkAllowlistToHome(ctx), nil
}

func riskFromScore(score float64) string {
	if score <= 0.45 {
		return "low"
	}
	if score >= 0.60 {
		return "high"
	}
	return "mid"
}

// permissionContextSnippet 取会话最近几轮问答摘要，供 JEVOS 结合意图判断。
func (s *Service) permissionContextSnippet(ctx context.Context, convID int64) string {
	if convID <= 0 || s.Store == nil {
		return ""
	}
	turns, err := s.Store.RecentTurns(ctx, convID, 3)
	if err != nil || len(turns) == 0 {
		return ""
	}
	var b strings.Builder
	for i, t := range turns {
		u := strings.TrimSpace(t.User)
		a := strings.TrimSpace(t.Assistant)
		if len(u) > 240 {
			u = u[:240] + "…"
		}
		if len(a) > 240 {
			a = a[:240] + "…"
		}
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("用户: ")
		b.WriteString(u)
		if a != "" {
			b.WriteString("\n助手: ")
			b.WriteString(a)
		}
	}
	return b.String()
}

func (s *Service) recordPerm(ctx context.Context, convID int64, a permission.ToolAction, pd permission.PermissionDecision, decision, by, summary, note string) {
	if by == "" {
		by = pd.DecidedBy
	}
	s.recordCommandEx(ctx, convID, a.ToolName, summary, decision, by, riskFromScore(pd.RiskScore), pd.Reason, note, a, pd.RiskScore)
}

// recordCommand 写入审计表 + 对话消息 + SSE 广播(允许与拒绝均记录)。
func (s *Service) recordCommand(ctx context.Context, convID int64, tool, cmd, decision, by, risk, meaning, note string) {
	s.recordCommandEx(ctx, convID, tool, cmd, decision, by, risk, meaning, note, permission.ToolAction{}, 0)
}

func (s *Service) recordCommandEx(ctx context.Context, convID int64, tool, cmd, decision, by, risk, meaning, note string, a permission.ToolAction, riskScore float64) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" && tool != "Bash" {
		cmd = tool
	}
	if cmd == "" {
		return
	}
	agentID, _ := s.Store.ConversationAgentID(ctx, convID)
	if a.AgentID > 0 {
		agentID = a.AgentID
	}
	_, _ = s.Store.InsertCommandAudit(ctx, &store.CommandAudit{
		ConversationID: convID,
		AgentID:        agentID,
		ToolName:       tool,
		CommandText:    cmd,
		Decision:       decision,
		DecidedBy:      by,
		Risk:           risk,
		Meaning:        meaning,
		Note:           note,
		Engine:         a.Engine,
		ActionType:     a.ActionType,
		Environment:    a.Environment,
		RiskScore:      riskScore,
	})
	status := "ok"
	if decision != "allow" {
		status = "denied"
	}
	payload, _ := json.Marshal(map[string]string{
		"command": cmd, "decision": decision, "by": by, "risk": risk, "meaning": meaning, "note": note, "tool": tool,
	})
	var messageID int64
	if convID > 0 {
		// 先落库已缓冲的思考/正文，再写命令，避免移动端时间线「命令在前、思考在后」
		s.flushLiveAssistantBeforeCommand(ctx, convID)
		messageID, _ = s.Store.InsertMessage(ctx, &store.Message{
			ConversationID: convID,
			Role:           "command",
			Content:        string(payload),
			Status:         status,
		})
	}
	if tool == "Bash" && decision == "allow" {
		s.Perms.AppendCommand(cmd)
	}
	s.Perms.BroadcastCommand(tool, cmd, decision, by, risk, meaning, convID, messageID)
}

// persistCommandMessage 兼容旧调用(已由 recordCommand 替代)。
func (s *Service) persistCommandMessage(ctx context.Context, convID int64, cmd string) {
	s.recordCommand(ctx, convID, "Bash", cmd, "allow", "system", "", "", "")
}

// review 走缓存,未命中才真正调用审核器。返回 (是否放行, 理由)。
func (s *Service) review(ctx context.Context, convID int64, tool, summary string, roots []string) (bool, string) {
	v := s.reviewVerdict(ctx, convID, tool, summary, roots)
	if v.Err != nil {
		log.Printf("AI 审核失败 conv=%d tool=%s: %v", convID, tool, v.Err)
		return false, ""
	}
	return v.Allow, v.Reason
}

// reviewVerdict 调用审核器并返回完整结论(含含义/风险)。结果写入审核缓存。
func (s *Service) reviewVerdict(ctx context.Context, convID int64, tool, summary string, roots []string) permission.Verdict {
	key := permission.ReviewKey(convID, tool, map[string]interface{}{"s": summary})
	if allow, reason, ok := s.Perms.CachedVerdict(key); ok {
		return permission.Verdict{Allow: allow, Reason: reason}
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(s.Cfg.ReviewTimeout())*time.Second)
	defer cancel()
	v := s.Reviewer.Review(rctx, permission.ReviewRequest{ToolName: tool, Summary: summary, Roots: roots})
	if v.Err == nil {
		s.Perms.PutCached(key, v.Allow, v.Reason)
	}
	return v
}

// explain 让另一个 AI(审核器同款)解释命令含义并评估风险,随权限弹窗展示。
// 命中审核缓存时直接复用其中已解析的含义/风险,避免重复调用。
func (s *Service) explain(ctx context.Context, tool, summary string, roots []string) (meaning, risk string) {
	if s.Reviewer == nil {
		return "", ""
	}
	// 弹窗命令通常非只读;审核器会给出含义+风险。这里取缓存优先,再回退新调用。
	v := s.reviewVerdict(ctx, 0, tool, summary, roots)
	if v.Err != nil {
		return "", ""
	}
	return v.Meaning, v.Risk
}

// summarize 生成给用户看的工具摘要(截断 + 去敏感)。
// Shell 与 Bash 同等处理：展示 command，缺省再看 cmd，不退回工具名。
func summarize(tool string, input map[string]interface{}) string {
	switch tool {
	case "Bash", "Shell", "bash", "shell":
		cmd := str(input, "command")
		if strings.TrimSpace(cmd) == "" {
			cmd = str(input, "cmd")
		}
		return clip(cmd)
	case "Read", "Grep", "Glob", "LS":
		if p := str(input, "file_path"); p != "" {
			return clip(p)
		}
		if p := str(input, "path"); p != "" {
			return clip(p)
		}
		return tool
	default:
		if p := str(input, "file_path"); p != "" {
			return clip(p)
		}
	}
	return tool
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return s
}

func str(input map[string]interface{}, key string) string {
	if v, ok := input[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// newReviewer 构造 AI 权限审核器。环境沿用分身那套清洗逻辑,
// 避免审核子进程继承父会话变量。
func newReviewer(cfg config.Config) *permission.Reviewer {
	if !cfg.PermissionEnabled {
		return nil
	}
	rv := permission.NewReviewer(cfg.ClaudeBin, cfg.ReviewTimeoutSec)
	rv.Env = agent.CleanEnv(os.Environ())
	return rv
}

func mustDBQuery(dsn string) *dbquery.Client {
	c, err := dbquery.New(dsn)
	if err != nil {
		// 若未配置数据查询,置 nil(数据查询不可用但不阻塞主流程)
		return nil
	}
	return c
}

// Ask 处理一次提问(单次或长对话),SSE 流式 onChunk 回调。
// 返回最终保存的 assistant Message。
func (s *Service) Ask(ctx context.Context, req QuestionReq, onChunk func(string)) (*store.Message, error) {
	mode := req.Mode
	if mode == "" {
		mode = ModeSingle
	}
	if mode != ModeSingle && mode != ModeChat {
		return nil, fmt.Errorf("invalid mode: %s", mode)
	}

	// 确定会话 id: 有则校验归属;无则新建
	convID := req.ConversationID
	if convID == 0 {
		id, err := s.Store.CreateConversation(ctx, req.UserIP, mode)
		if err != nil {
			return nil, err
		}
		convID = id
	} else {
		ok, err := s.Store.ConversationExists(ctx, convID, req.UserIP)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("conversation not found or not owned")
		}
	}

	workspaces, err := s.Store.Workspaces(ctx)
	if err != nil {
		return nil, err
	}
	roots := make([]string, 0, len(workspaces))
	for _, w := range workspaces {
		if w.Type == "db" {
			continue // 数据查询项目无文件系统路径,跳过授权校验
		}
		roots = append(roots, w.Path)
	}

	// 授权校验: code 工作区走文件系统授权; db 数据查询项目(path 形如 db://xxx)直接放行
	wsPath := ""
	if req.Workspace != "" {
		var matched string
		var ok bool
		if isDataWorkspace(req.Workspace, workspaces) {
			ok = true
			matched = req.Workspace
		} else {
			matched, ok = auth.Authorized(req.Workspace, roots)
		}
		if !ok {
			// 写一条 user + assistant(rejected) 消息
			s.storeRejected(ctx, convID, req.Question, req.Workspace)
			return &store.Message{ConversationID: convID, Role: "assistant", Status: "rejected", Content: "⚠️ 该工作区未授权,无法读取。"}, nil
		}
		wsPath = matched
	}

	// 有 engine_session 时 history 留空，靠 resume；丢失时回退平台轮次。
	history := ""
	resume := ""
	if em, err := s.Store.GetConversationEngineMeta(ctx, convID); err == nil {
		resume = strings.TrimSpace(em.SessionID)
	}
	if resume == "" {
		turns, _ := s.Store.RecentTurns(ctx, convID, 12)
		history = FormatResumeHistory(turns, req.Question)
	}

	// 工作目录: 仅取真实文件系统路径。db 数据查询项目(db://...)无对应目录,
	// 回退到第一个 code 工作区作为 cwd;数据检索由 Agent 通过后端只读接口完成。
	dir := wsPath
	if strings.HasPrefix(dir, "db://") {
		dir = ""
	}
	if dir == "" && len(roots) > 0 {
		dir = roots[0]
	}

	sysPrompt := s.SystemPrompt(ctx)
	sysPrompt = s.consumeSystemReinject(ctx, convID, sysPrompt)
	timeout := s.Cfg.AskTimeout()
	// Ask 结束务必清理本会话残留的挂起授权(唤醒 hook,通知前端出队)
	defer s.Perms.DropByConv(convID)
	hook := agent.HookSpec{}
	if s.Cfg.HookBin != "" {
		hook = agent.HookSpec{
			Bin:      s.Cfg.HookBin,
			Backend:  s.Cfg.BackendURL,
			ConvID:   convID,
			TimeoutS: s.Cfg.PermissionWaitSeconds() + 30,
		}
	}
	onMeta := func(m agent.RunMeta) {
		s.RememberEngineMeta(context.WithoutCancel(ctx), 0, convID, m)
	}
	// 对外接待不展示思考：按运行阶段丢 thinking 增量（正文本身已不含思考）
	var thinkingPhase atomic.Bool
	onPhase := func(p agent.PhaseEvent) {
		thinkingPhase.Store(p.Phase == agent.PhaseThinking)
	}
	streamChunk := onChunk
	if onChunk != nil {
		streamChunk = func(chunk string) {
			if thinkingPhase.Load() {
				return
			}
			onChunk(chunk)
		}
	}
	full, ms, aerr := s.Agent.AskStreamWithImagesPhase(ctx, dir, sysPrompt, req.Question, history, streamChunk, timeout, hook, nil, onMeta, onPhase, resume, "", nil)

	status := "ok"
	content := full
	aborted := ctx.Err() != nil && aerr != nil
	switch {
	case aborted:
		// 用户点了「终止」:保留已产出的部分答案
		status = "aborted"
		content = strings.TrimSpace(full)
		if content != "" {
			content += "\n\n_[已终止]_"
		} else {
			content = "_[已终止]_"
		}
	case aerr != nil:
		status = "error"
		content = full + "\n[agent error] " + aerr.Error()
	}

	// 落库必须脱离请求上下文:前端终止会取消 ctx,直接用 ctx 写库会失败并丢答案。
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	userMsg := &store.Message{ConversationID: convID, Role: "user", Content: req.Question, Status: status, WorkspacePath: wsPath}
	s.Store.InsertMessage(saveCtx, userMsg)
	asstMsg := &store.Message{ConversationID: convID, Role: "assistant", Content: content, Status: status, WorkspacePath: wsPath, ReplyMs: ms}
	asstID, err := s.Store.InsertMessage(saveCtx, asstMsg)
	if err != nil {
		log.Printf("落库失败 conv=%d: %v", convID, err)
		return asstMsg, nil
	}
	asstMsg.ID = asstID
	return asstMsg, nil
}

func isDataWorkspace(candidate string, workspaces []store.Workspace) bool {
	for _, w := range workspaces {
		if w.Type == "db" && w.Path == candidate {
			return true
		}
	}
	return false
}

// storeRejected 未授权时写入 user + assistant(rejected)。
func (s *Service) storeRejected(ctx context.Context, convID int64, q, ws string) {
	s.Store.InsertMessage(ctx, &store.Message{ConversationID: convID, Role: "user", Content: q, Status: "rejected", WorkspacePath: ws})
	s.Store.InsertMessage(ctx, &store.Message{ConversationID: convID, Role: "assistant", Status: "rejected", Content: "⚠️ 该工作区未授权,无法读取。", WorkspacePath: ws})
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
