import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { hasBearerToken, shouldForceLogout } from './authRequest.js'
import AgentMarkdown from './agentMarkdown.jsx'
import StaticHtml from './staticHtml.jsx'
import { hasTextSelection, isSelectingText } from './selectionGuard.js'
import JellyAvatar from './JellyAvatar.jsx'
import AvatarPicker from './AvatarPicker.jsx'
import SettingsSelect from './SettingsSelect.jsx'
import {
  assignJellyColor,
  jellyColorPayload,
  jellyStateFromAgent,
  jellyStateFromRunningPhase,
  resolveJellyColor,
} from './jellyColor.js'
import {
  allPendingPerms,
  anyAgentLoading,
  clearAgentCelebration,
  clearAgentSession,
  getAgentSession,
  patchAgentSession,
  setAgentChatLog,
  startAgentCelebration,
  subscribeAgentSessions,
} from './managedAgentSessions.js'
import { coalesceChatLog, shouldAppendAssistantChunk, stripRepeatedAssistantTail } from './coalesceChatLog.js'
import AgentSkillsPanel from './AgentSkillsPanel.jsx'
import AgentMCPPanel from './AgentMCPPanel.jsx'
import TalentMarket from './TalentMarket.jsx'
import DismissAgentModal from './DismissAgentModal.jsx'
import {
  MAX_CHAT_IMAGES,
  appendPendingImages,
  ensureUploadedAttachments,
  imageFilesFromDataTransfer,
  pendingImagesFromAttachments,
  revokePendingImages,
} from './chatImages.js'
import { ChatAttachPreview, ChatLightbox, ChatMessageImages } from './ChatImageUI.jsx'
import ImageAnnotationEditor from './ImageAnnotationEditor.jsx'
import { canEditPendingImage, replacePendingAnnotation } from './imageAnnotation.js'
import { MobileViewerIcon } from './MobileViewerIcon.jsx'
import GroupChatOfferSheet, { buildGroupMemberSet } from './GroupChatOfferSheet.jsx'
import { ModernIcon } from './modernWorkspaceIcons.jsx'
import EngineUsageChip from './EngineUsageChip.jsx'
import { runningElapsedSec } from './taskTiming.js'
import { useLocale } from './i18n/useLocale.js'
import { sameChatTranscriptProps } from './chatTranscriptMemo.js'
import {
  readComposerDraft,
  readComposerImages,
  writeComposerDraft,
  writeComposerImages,
} from './composerDrafts.js'
import { buildChatDisplayRows, getEnteringLiveCommandKeys, interruptedUserMessageKeys, messageKey } from './chatDisplayRows.js'
import { shouldPrefetchHistory } from './chatHistoryPaging.js'
import { boundChatLog, nextHistoryWheelState } from './chatTimelineWindow.js'
import TaskQueueRail from './TaskQueueRail.jsx'
import TaskQueueChoiceSheet from './TaskQueueChoiceSheet.jsx'
import TaskPlanConfirmSheet from './TaskPlanConfirmSheet.jsx'
import AgentRuntimeDetail from './AgentRuntimeDetail.jsx'
import {
  beginAgentRuntime,
  finishAgentRuntime,
  recordRuntimeLLMTrace,
  recordRuntimeTool,
  recordRuntimeUsage,
  runtimeFromActiveAgent,
  runtimeFromAudit,
  selectRuntimeDetail,
} from './agentRuntime.js'
import {
  PC_VIEWER_HIDDEN_MS,
  PC_VIEWER_VISIBLE_MS,
  POLL_BUSY_MS,
  POLL_IDLE_MS,
  POLL_SSE_BACKUP_MS,
  POLL_TASK_PLAN_AWAITING_MS,
  POLL_TASK_PLAN_IDLE_MS,
  createSingleFlight,
  subscribePageVisible,
} from './pollScheduler.js'

const API = '/api'
const PAGE_SIZE = 20
const INITIAL_TIMELINE_SIZE = 40
const MAX_RESIDENT_MESSAGES = 200
const PROCESS_PAGE_SIZE = 50
const ENGINES = [
  { id: 'claude', label: 'Claude', color: '#D97757' },
  { id: 'codex', label: 'Codex', color: '#10a37f' },
  { id: 'agent', label: 'Cursor', color: '#6366f1' },
]
/** Stored values stay Chinese for API compatibility; labels come from i18n. */
const JOB_ROLES = [
  { value: '前端', key: 'frontend' },
  { value: '后端', key: 'backend' },
  { value: '移动端', key: 'mobile' },
  { value: '测试', key: 'qa' },
  { value: '运维', key: 'ops' },
  { value: '设计', key: 'design' },
  { value: '文档', key: 'docs' },
]

function mapStoredMessages(items) {
  return (items || []).map((m) => {
    let meta = null
    if (m.meta_json) {
      try { meta = typeof m.meta_json === 'string' ? JSON.parse(m.meta_json) : m.meta_json } catch { /* ignore */ }
    }
    const base = {
      id: m.id,
      cursorId: Number(m.cursor_id) || Number(m.id) || 0,
      turnId: Number(m.turn_id) || 0,
      role: m.role,
      content: m.content,
      status: m.status,
      time: m.created_at ? new Date(m.created_at).getTime() : 0,
      replySec: m.reply_ms ? Math.round(m.reply_ms / 1000) : null,
      note: m.note,
      calleeId: meta?.callee_id,
      calleeName: meta?.callee_name,
      callerName: meta?.caller_name,
      attachments: Array.isArray(meta?.attachments) ? meta.attachments : [],
      leaderActionId: meta?.leader_action_id || '',
	  leaderStage: meta?.leader_stage || '',
	  leaderRequestId: meta?.leader_request_id || '',
      leaderTaskAgentId: Number(meta?.leader_task_agent_id) || 0,
      leaderTaskConversationId: Number(meta?.leader_task_conversation_id) || 0,
      collapsed: m.role === 'invoke_quote',
    }
    if (m.role === 'process') {
      return {
        ...base,
        commandCount: Number(m.command_count) || 0,
        firstCommandId: Number(m.first_command_id) || 0,
        lastCommandId: Number(m.last_command_id) || 0,
      }
    }
    if (m.role === 'command' && typeof m.content === 'string' && m.content.trim().startsWith('{')) {
      try {
        const cmd = JSON.parse(m.content)
        return {
          ...base,
          content: cmd.command || m.content,
          decision: cmd.decision || (m.status === 'denied' ? 'deny' : 'allow'),
          decidedBy: cmd.by || '',
          risk: cmd.risk || '',
          meaning: cmd.meaning || '',
          note: cmd.note || m.note,
        }
      } catch { /* plain text */ }
    }
    if (m.role === 'command' && m.status === 'denied') {
      return { ...base, decision: 'deny' }
    }
    return base
  })
}

function timelineCursor(message) {
  return Number(message?.cursorId) || Number(message?.id) || 0
}

/**
 * 模型目录的 label 可能是“名称 — 功能说明”。下拉框只承担选择职责，
 * 不应把说明挤进原生 select；实际提交仍使用完整且稳定的 model id。
 */
function compactModelOptionLabel(item) {
  const label = String(item?.label || item?.id || '').trim()
  const separator = label.indexOf(' — ')
  return separator >= 0 ? label.slice(0, separator) : label
}

function composerModelLabel(agent, defaultModelLabel) {
  const engine = String(agent?.engine || '').trim().toLowerCase()
  const engineLabel = engine === 'codex' ? 'Codex' : engine === 'claude' ? 'Claude' : engine === 'agent' ? 'Cursor' : (agent?.engine || 'Engine')
  const model = String(agent?.model || '').trim()
  return `${engineLabel} · ${model || defaultModelLabel}`
}

/** 本地消息稳定 key：无 DB id 的流式/乐观消息在数组重排后也不能重新挂载。 */
let localMsgSeq = 0
function localMsgUid() {
  localMsgSeq += 1
  return `u${localMsgSeq}-${Date.now().toString(36)}`
}

/** 思考流式节流：约 60ms 合并一次，避免每个 delta 都触发整页重渲染 */
const THINKING_FLUSH_MS = 60
const thinkingBuf = new Map()
const thinkingTimers = new Map()

function flushThinking(agentId) {
  const timer = thinkingTimers.get(agentId)
  if (timer) {
    clearTimeout(timer)
    thinkingTimers.delete(agentId)
  }
  const piece = thinkingBuf.get(agentId) || ''
  thinkingBuf.delete(agentId)
  if (!piece) return
  const sess = getAgentSession(agentId)
  patchAgentSession(agentId, { liveThinking: `${sess.liveThinking || ''}${piece}` })
}

function queueThinking(agentId, piece) {
  if (!piece) return
  thinkingBuf.set(agentId, (thinkingBuf.get(agentId) || '') + piece)
  if (thinkingTimers.has(agentId)) return
  thinkingTimers.set(agentId, setTimeout(() => flushThinking(agentId), THINKING_FLUSH_MS))
}

function resetThinking(agentId) {
  const timer = thinkingTimers.get(agentId)
  if (timer) clearTimeout(timer)
  thinkingTimers.delete(agentId)
  thinkingBuf.delete(agentId)
}

/** 引擎错误展示压成约 1～2 行，完整内容放 title。 */
function shortErrorText(raw, max = 140) {
  let t = String(raw || '').trim()
  if (!t) return ''
  const low = t.toLowerCase()
  if (low.includes('reading additional input from stdin')) {
    return 'CLI 异常：等待 stdin 输入失败，请重试'
  }
  t = t.split('\n').map((l) => l.trim()).filter(Boolean).slice(0, 2).join(' · ')
  t = t.replace(/\s+/g, ' ')
  if (t.length <= max) return t
  return `${t.slice(0, max)}…`
}

/** 运行中轮换文案（参考 Claude thinking，夹杂一点幽默）；跟随系统语言 */
const THINKING_PHRASES = {
  'zh-CN': [
    '琢磨中',
    '构思中',
    '翻找线索',
    '整理思路',
    '推敲细节',
    '核对上下文',
    '权衡方案',
    '理顺逻辑',
    '逐条排查',
    '准备动手',
    '酝酿灵感',
  ],
  en: [
    'pondering',
    'brewing ideas',
    'consulting the rubber duck',
    'untangling spaghetti',
    'asking the void politely',
    'compiling vibes',
    'negotiating with reality',
    'warming up neurons',
    'reading tea leaves',
    'sharpening virtual pencils',
    'counting token sheep',
    'channeling inner Claude',
    'politely poking the model',
    'assembling coherent thoughts',
  ],
}

const SCHEDULE_PRESETS = [
  { id: '', labelKey: 'custom', cron: '' },
  { id: 'daily9', labelKey: 'daily9', cron: '0 9 * * *' },
  { id: 'daily18', labelKey: 'daily18', cron: '0 18 * * *' },
  { id: 'weekday9', labelKey: 'weekday9', cron: '0 9 * * 1-5' },
  { id: 'weekly1', labelKey: 'weekly1', cron: '0 9 * * 1' },
  { id: 'monthly1', labelKey: 'monthly1', cron: '0 9 1 * *' },
  { id: 'hourly', labelKey: 'hourly', cron: '0 * * * *' },
]

function engineMeta(id) {
  return ENGINES.find((e) => e.id === id) || { id, label: id, color: '#94a3b8' }
}

/** 引擎标签旁：已安装技能数量（浅紫粉半透明） */
function SkillCountBadge({ count }) {
  const n = Number(count) || 0
  if (n <= 0) return null
  return (
    <SkillCountBadgeInner count={n} />
  )
}

function SkillCountBadgeInner({ count }) {
  const { t } = useLocale()
  return (
    <span className="skill-count-badge" title={t('agentSettings.skillsInstalled', { n: count })}>
      {count}
    </span>
  )
}

/** 引擎标签 + 技能数量角标 */
function EngineTagWithSkills({ engine, skillCount }) {
  return (
    <span className="engine-tag-wrap">
      <span className="tag engine-tag" style={{ '--eng': engineMeta(engine).color }}>
        {engineMeta(engine).label}
      </span>
      <SkillCountBadge count={skillCount} />
    </span>
  )
}

function emptyPolicy() {
  return {
    allow_write: true,
    allow_network: true,
    allow_rm: false,
    workspace_bound: false,
    workspace_path: '',
    schedule_enabled: false,
    schedule_cron: '',
    schedule_label: '',
    schedule_preset: '',
  }
}

/** 状态码 → 本地化展示文案 */
function statusZh(st, t) {
  const s = String(st || 'idle')
  if (s === 'initializing') return t('status.initializing')
  if (s === 'compressing') return t('status.compressing')
  if (s === 'running' || s === 'busy' || s === '插话中') return t('status.busy')
  if (s === 'waiting') return t('status.waiting')
  if (s === 'error') return t('status.error')
  if (s === 'done') return t('status.idle')
  return t('status.idle')
}

/** 是否被项目协作占用 */
function isWorkflowBusy(a) {
  const o = a?.occupancy
  if (!o) return false
  return o.source_type === 'WORKFLOW' || Number(o.workflow_run_id) > 0
}

/** 源员工正在为副本做静默总结：禁止提问 */
function isCloneInitBusy(a) {
  return a?.occupancy?.source_type === 'CLONE_INIT'
}

/** 对话输入应锁定 */
function isChatLocked(a) {
  return isWorkflowBusy(a) || isCloneInitBusy(a)
}

/** 忙碌来源一行文案 */
function occupancyLine(a) {
  const o = a?.occupancy
  if (!o) return ''
  const team = o.source_name || o.source_type || ''
  const task = o.task_name || ''
  return `${team}${task ? ` · ${task}` : ''}`
}

function statusClass(st) {
  const s = String(st || 'idle')
  if (s === 'initializing') return 'initializing'
  if (s === 'compressing') return 'compressing'
  if (s === 'running' || s === 'busy' || s === '插话中') return 'running'
  if (s === 'waiting') return 'waiting'
  if (s === 'error') return 'error'
  return 'idle'
}

/** 未选择数字员工时的 Atolla 水母员工标志：统一轮廓，避免头像几何图形拼接感。 */
function DigitalEmployeeEmptyMark() {
  return (
    <svg className="ma-agent-empty-mark" viewBox="0 0 120 120" fill="none" aria-hidden="true">
      <path className="ma-agent-empty-corner" d="M29 18H18v11M91 18h11v11M29 102H18V91M91 102h11V91" />
      <path className="ma-agent-empty-body" d="M35 59c0-17.1 10.8-30 25-30s25 12.9 25 30v4H35v-4Z" />
      <path className="ma-agent-empty-tentacle" d="M41 65v12c0 5 3.5 8 8 8s8-3 8-8V65m6 0v12c0 5 3.5 8 8 8s8-3 8-8V65" />
      <path className="ma-agent-empty-face" d="M48 52h.1M72 52h.1" />
      <path className="ma-agent-empty-signal" d="M60 29V20m-5 0h10" />
    </svg>
  )
}

/**
 * 管理台「数字人 · 对话」：授权弹窗、自动审核、分页、插话、设置。
 */
export default function ManagedAgentsPanel({
  authHeaders, onUnauthorized, active = true, onOpenWorkflowRun, onOpenGroupChat,
  focusAgentId = 0, focusEpoch = 0, onFocusConsumed, focusApprovalRequestId = '', onApprovalFocusConsumed,
  leaderAgentId = 0,
  openHire = false, onHireConsumed, openSettings = false,
  conversationRefreshKey = 0, onAgentHired,
  onAgentUpdated,
  onInitialReady,
  onOpenTaskConversation,
}) {
  const { locale, t } = useLocale()
  const [agents, setAgents] = useState([])
  const [selectedId, setSelectedId] = useState(0)
  /** 忙碌发送二选一弹层：{ question, attachments, hideEnqueue } */
  const [tqChoice, setTqChoice] = useState(null)
  const [tqChoiceBusy, setTqChoiceBusy] = useState(false)
  const [tqRefreshKey, setTqRefreshKey] = useState(0)
  const [taskQueueOpen, setTaskQueueOpen] = useState(false)
  const [taskQueueBadge, setTaskQueueBadge] = useState(0)
  const [runtimeDetailOpen, setRuntimeDetailOpen] = useState(false)
  const pendingQueueNextRef = useRef(null)
  // 输入草稿只保存在当前页面内，并按数字人隔离；切换后不会串到其他对话。
  const [composerDrafts, setComposerDrafts] = useState({})
  const question = readComposerDraft(composerDrafts, selectedId)
  function setQuestionForAgent(agentId, nextValue) {
    setComposerDrafts((drafts) => writeComposerDraft(drafts, agentId, nextValue))
  }
  function setQuestion(nextValue) {
    setQuestionForAgent(selectedId, nextValue)
  }
  const [createOpen, setCreateOpen] = useState(false)
  const [talentMarketOpen, setTalentMarketOpen] = useState(false)
  const [copyOpen, setCopyOpen] = useState(false)
  const [copyName, setCopyName] = useState('')
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [settingsTab, setSettingsTab] = useState('basic') // basic | approval | skills | mcp | legacy
  const [detailMoreOpen, setDetailMoreOpen] = useState(false)
  const [skillsSubTab, setSkillsSubTab] = useState('installed') // installed | store
  const [dismissTarget, setDismissTarget] = useState(null) // agent | null
  const [legacyMounts, setLegacyMounts] = useState([])
  const [newName, setNewName] = useState('新同事')
  const [newEngine, setNewEngine] = useState('claude')
  const [newJobRole, setNewJobRole] = useState('')
  const [newPreferredWorkDir, setNewPreferredWorkDir] = useState('')
  const [newContextWindow, setNewContextWindow] = useState(1000000)
  const [contextWindowDraft, setContextWindowDraft] = useState(1000000)
  /** 引擎模型 id；空=CLI 默认 */
  const [modelDraft, setModelDraft] = useState('')
  /** '' | catalog id | '__custom__' */
  const [modelPick, setModelPick] = useState('')
  const [modelCatalog, setModelCatalog] = useState({ items: [], allow_custom: true, source: '', detail: '' })
  const [modelCatalogLoading, setModelCatalogLoading] = useState(false)
  const [newRules, setNewRules] = useState('')
  const [newJellyColor, setNewJellyColor] = useState(() => assignJellyColor('new'))
  const [jellyColorDraft, setJellyColorDraft] = useState('blue')
  const [copyJellyColor, setCopyJellyColor] = useState('blue')
  const [newAvatarPack, setNewAvatarPack] = useState({ id: '', version: 0 })
  const [copyAvatarPack, setCopyAvatarPack] = useState({ id: '', version: 0 })
  const [avatarPackDraft, setAvatarPackDraft] = useState({ id: '', version: 0 })
  const [createErr, setCreateErr] = useState('')
  const [newPolicy, setNewPolicy] = useState(() => emptyPolicy())
  const [policyDraft, setPolicyDraft] = useState(() => emptyPolicy())
  const [workspaces, setWorkspaces] = useState([])
  const [mentionOpen, setMentionOpen] = useState(false)
  const [mentionIdx, setMentionIdx] = useState(0)
  /** @ 3～5 人时的「生成群聊」岔路；null=未弹出 */
  const [groupOffer, setGroupOffer] = useState(null) // { memberIds, question, attachments }
  const [groupCreating, setGroupCreating] = useState(false)
  const [composerImageDrafts, setComposerImageDrafts] = useState({})
  const composerImageDraftsRef = useRef(composerImageDrafts)
  composerImageDraftsRef.current = composerImageDrafts
  const pendingImages = readComposerImages(composerImageDrafts, selectedId)
  function setPendingImagesForAgent(agentId, nextValue) {
    setComposerImageDrafts((drafts) => writeComposerImages(drafts, agentId, nextValue))
  }
  const [lightboxSrc, setLightboxSrc] = useState('')
  const [lightboxImages, setLightboxImages] = useState([])
  const [lightboxPendingId, setLightboxPendingId] = useState('')
  const [annotationTargetId, setAnnotationTargetId] = useState('')
  const [attachBusy, setAttachBusy] = useState(false)
  const composerRef = useRef(null)
  const composerDropRef = useRef(null)
  const composerFileRef = useRef(null)
  const restoreMessageLockRef = useRef(false)
  const [restoredMessageKeys, setRestoredMessageKeys] = useState(() => new Set())
  const [busy, setBusy] = useState(false)
  const [renameDraft, setRenameDraft] = useState('')
  const [jobRoleDraft, setJobRoleDraft] = useState('')
  const [preferredWorkDirDraft, setPreferredWorkDirDraft] = useState('')
  const [rulesDraft, setRulesDraft] = useState('')
  const [permBusy, setPermBusy] = useState(false)
  const [autoSaving, setAutoSaving] = useState(false)
  const [approveAllSaving, setApproveAllSaving] = useState(false)
  /** JEV 胶囊开启且健康：自动审核前置 */
  const [jevReady, setJevReady] = useState(false)
  const [jevHint, setJevHint] = useState('')
  const [taskPlanSaving, setTaskPlanSaving] = useState(false)
  const [taskPlanDecisionBusy, setTaskPlanDecisionBusy] = useState(false)
  const [, setTick] = useState(0)
  const [sessVer, setSessVer] = useState(0)
  const boxRef = useRef(null)
  /** 列表请求序号：慢返回的旧轮询不能盖掉刚创建出来的员工。 */
  const agentsLoadGen = useRef(0)
  const stickBottomRef = useRef(true)
  const scrollLogRef = useRef({ selectedId, chatLog: [] })
  const smoothScrollTimerRef = useRef(null)
  /** 程序性滚底期间忽略 onScroll，避免把 stickBottom 误判为 false */
  const pinningScrollRef = useRef(false)
  /** 选字期间被推迟落盘的聊天快照，选区结束后补上 */
  const pendingChatLogRef = useRef(null)
  /** 上次滚底时的高度，内容没变就不重复滚 */
  const lastPinnedHeightRef = useRef(-1)
  const historyLoadingRef = useRef(new Set())
  const historyWheelRef = useRef(0)
  const initialHistoryRef = useRef(new Set())
  const initialHistoryDoneRef = useRef(new Set())
  const historyErrorRef = useRef(new Set())
  const prependAnchorRef = useRef(null)
  const viewRef = useRef({ active, selectedId, agents })
  viewRef.current = { active, selectedId: selectedId, agents }

  const selected = agents.find((a) => a.id === selectedId) || null
  const leaderMode = !!selected && Number(selected.id) === Number(leaderAgentId)

  /** 中断后的提问只恢复为草稿，不自动再次发送；同一按钮本次页面内只允许成功一次。 */
  const restoreInterruptedMessage = useCallback((message, key) => {
    if (!selectedId || restoreMessageLockRef.current || restoredMessageKeys.has(key)) return
    restoreMessageLockRef.current = true
    setQuestionForAgent(selectedId, String(message?.content || ''))
    setPendingImagesForAgent(
      selectedId,
      pendingImagesFromAttachments(message?.attachments, `restore-${key}`),
    )
    setRestoredMessageKeys((current) => new Set(current).add(key))
    window.setTimeout(() => {
      restoreMessageLockRef.current = false
      composerRef.current?.focus()
      autosizeComposer()
    }, 420)
  }, [restoredMessageKeys, selectedId])
  const initializing = selected?.status === 'initializing'
  // sessVer：外部 session patch 必须驱动重渲染，否则 permQueue 更新不刷新审批卡
  void sessVer
  const sess = getAgentSession(selectedId)
  const activeTaskPlan = sess.activeTaskPlan
  const loading = !!sess.loading
  const compressing = !!sess.compressing
  // 只用 chatLog 引用做依赖：sessVer 每 2~5 秒被轮询顶一次，会让数组换引用并触发多余的滚底
  const chatLog = useMemo(() => sess.chatLog || [], [sess.chatLog])
  // 思考过程：仅本轮流式可见（不落库），在消息流末尾折叠展示
  const liveThinking = sess.liveThinking || ''
  const interrupting = !!sess.interrupting
  const permQueue = sess.permQueue || []
  const autoOn = !!sess.autoOn
  const approveAllOn = !!selected?.auto_approve_all
  // 缺省 true：兼容尚未返回字段的旧响应
  const taskPlanOn = selected ? selected.task_plan_enabled !== false : true
  const invokeMap = sess.invokes || {}
  const localRuntimeStreamActive = loading && !!sess.abort
  const runtimeForDetail = selectRuntimeDetail(sess.runtimeDetail, sess.lastRuntimeDetail, localRuntimeStreamActive)
  const mentionCandidates = agents.filter((a) => a.id !== selectedId)

  useEffect(() => subscribeAgentSessions(() => setSessVer((v) => v + 1)), [])
  useEffect(() => {
    const t = setInterval(() => setTick((x) => x + 1), 1000)
    return () => clearInterval(t)
  }, [])

  // 当前页面实时数据优先；刷新或外部任务结束后，用审计表恢复最近一轮。
  useEffect(() => {
    if (!selectedId || !active) return undefined
    // 当前 fetch SSE 会直接更新 runtimeDetail；此时读取数据库 processing 快照会覆盖实时轨迹。
    if (getAgentSession(selectedId).loading && getAgentSession(selectedId).abort) return undefined
    let stopped = false
    let timer = 0
    let visible = document.visibilityState === 'visible'
    const pull = () => {
      if (stopped || !visible) return
      void deskFlightRef.current('runtime', async () => {
        try { await loadLatestRuntime(selectedId) } catch { /* ignore */ }
      })
    }
    pull()
    const serverRunning = ['running', 'busy', 'waiting', '插话中'].includes(selected?.status)
    const arm = () => {
      window.clearTimeout(timer)
      if (stopped || !serverRunning || loading) return
      const sse = !!getAgentSession(selectedId).abort
      const ms = sse ? POLL_SSE_BACKUP_MS : 3000
      timer = window.setTimeout(() => {
        pull()
        arm()
      }, ms)
    }
    arm()
    const unsub = subscribePageVisible((v) => {
      visible = v
      if (v) pull()
    })
    return () => {
      stopped = true
      window.clearTimeout(timer)
      unsub()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedId, active, selected?.status, loading])

  // 上下文圆环：空闲时刷新真实占用；隐藏窗口暂停
  useEffect(() => {
    if (!selectedId || !active) return undefined
    let stopped = false
    let visible = document.visibilityState === 'visible'
    // 对话进行中不要探测 /context：会 resume 同一 session，把本地命令插进当前回合
    const poll = () => {
      if (!visible || stopped) return
      if (getAgentSession(selectedId).loading) return
      refreshAgentContext(selectedId, false)
    }
    poll()
    const t = setInterval(poll, POLL_IDLE_MS)
    const unsub = subscribePageVisible((v) => {
      visible = v
      if (v) poll()
    })
    return () => {
      stopped = true
      clearInterval(t)
      unsub()
    }
  }, [selectedId, active])

  // 授权倒计时本地出队
  useEffect(() => {
    if (permQueue.length === 0) return
    const t = setInterval(() => {
      patchAgentSession(selectedId, {
        permQueue: (getAgentSession(selectedId).permQueue || []).filter((p) => remainSec(p) > 0),
      })
    }, 1000)
    return () => clearInterval(t)
  }, [selectedId, permQueue.length])

  /**
   * 从后端补齐某数字人挂起的命令审批（灵动岛深链 / 页签重入 / SSE 漏推）。
   * @returns {Promise<object[]>} 合并后的队列快照
   */
  async function pullPendingForAgent(agentId, { promoteRequestId = '' } = {}) {
    const id = Number(agentId) || 0
    if (!id) return []
    let conv = getAgentSession(id).convId
      || viewRef.current.agents.find((a) => a.id === id)?.conversation_id
      || 0
    // 会话 id 尚未进本地：用 messages 接口拿 conversation_id
    if (!conv) {
      try {
        const res = await fetch(`${API}/admin/agents/${id}/messages?limit=1`, { headers: authHeaders() })
        if (res.status === 401) { onUnauthorized?.(); return [] }
        if (res.ok) {
          const d = await res.json().catch(() => ({}))
          conv = Number(d.conversation_id) || 0
          if (conv) patchAgentSession(id, { convId: conv })
        }
      } catch { /* ignore */ }
    }
    if (!conv) return getAgentSession(id).permQueue || []
    try {
      const res = await fetch(`${API}/permissions/pending?conversation_id=${conv}`, { headers: authHeaders() })
      if (res.status === 401) { onUnauthorized?.(); return [] }
      if (!res.ok) return getAgentSession(id).permQueue || []
      const d = await res.json().catch(() => ({}))
      const items = d?.items || []
      let queue = dedupPerm([...(getAgentSession(id).permQueue || []), ...items])
        .filter((p) => remainSec(p) > 0)
      const want = String(promoteRequestId || '').trim()
      if (want) {
        const index = queue.findIndex((item) => item.request_id === want)
        if (index > 0) {
          queue = [queue[index], ...queue.slice(0, index), ...queue.slice(index + 1)]
        }
      }
      patchAgentSession(id, { permQueue: queue })
      return queue
    } catch {
      return getAgentSession(id).permQueue || []
    }
  }

  // 运行中 / 等待审批 / 灵动岛深链：轮询挂起授权（不依赖 SSE loading，避免岛跳入后弹窗丢失）
  useEffect(() => {
    if (!selectedId || !active) return undefined
    const agentId = selectedId
    const st = String(viewRef.current.agents.find((a) => a.id === agentId)?.status || '').toLowerCase()
    const waitingLike = st === 'waiting' || st === 'running' || st === 'busy' || st === '插话中'
    const needPull = loading || waitingLike || !!focusApprovalRequestId
    if (!needPull) return undefined
    let stopped = false
    let visible = document.visibilityState === 'visible'
    const pull = () => {
      if (stopped || !visible || viewRef.current.selectedId !== agentId) return
      void deskFlightRef.current('pending', async () => {
        try {
          await pullPendingForAgent(agentId, { promoteRequestId: focusApprovalRequestId })
        } catch { /* ignore */ }
      })
    }
    pull()
    const sse = !!getAgentSession(agentId).abort
    const t = window.setInterval(pull, sse ? POLL_SSE_BACKUP_MS : 2000)
    const unsub = subscribePageVisible((v) => {
      visible = v
      if (v) pull()
    })
    return () => {
      stopped = true
      window.clearInterval(t)
      unsub()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loading, selectedId, active, selected?.conversation_id, selected?.status, focusApprovalRequestId])

  // Task Plan 由 PC 与移动端共用后端状态；轮询负责跨端确认后及时收起弹层。
  useEffect(() => {
    if (!selectedId || !active) return undefined
    const agentId = selectedId
    let stopped = false
    let timer = 0
    let visible = document.visibilityState === 'visible'
    let awaiting = !!getAgentSession(agentId).activeTaskPlan

    const pull = async () => {
      if (stopped || !visible) return
      await deskFlightRef.current('task-plan', async () => {
        try {
          const res = await fetch(`${API}/admin/agents/${agentId}/task-plan/active`, {
            headers: authHeaders(),
          })
          if (res.status === 401) {
            onUnauthorized?.()
            return
          }
          if (!res.ok) return
          const data = await res.json().catch(() => ({}))
          if (stopped || viewRef.current.selectedId !== agentId) return
          const plan = data?.plan
          awaiting = plan?.phase === 'awaiting_confirm' && !plan?.frozen
          patchAgentSession(agentId, { activeTaskPlan: awaiting ? plan : null })
          if (awaiting) setTqChoice(null)
        } catch {
          // 临时离线时保留当前编辑内容，恢复连接后再同步服务端状态。
        }
      })
    }

    const arm = () => {
      window.clearTimeout(timer)
      if (stopped) return
      const ms = awaiting ? POLL_TASK_PLAN_AWAITING_MS : POLL_TASK_PLAN_IDLE_MS
      timer = window.setTimeout(() => {
        void pull().finally(arm)
      }, ms)
    }
    void pull().finally(arm)
    const unsub = subscribePageVisible((v) => {
      visible = v
      if (v) void pull()
    })
    return () => {
      stopped = true
      window.clearTimeout(timer)
      unsub()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedId, active])

  // 窗口重新可见时补拉审批（岛点进来若未整页刷新，也能恢复弹窗）
  useEffect(() => {
    if (!active) return undefined
    const onVisible = () => {
      if (document.visibilityState !== 'visible') return
      const id = viewRef.current.selectedId
      if (id) void pullPendingForAgent(id, { promoteRequestId: focusApprovalRequestId })
    }
    document.addEventListener('visibilitychange', onVisible)
    window.addEventListener('focus', onVisible)
    return () => {
      document.removeEventListener('visibilitychange', onVisible)
      window.removeEventListener('focus', onVisible)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, focusApprovalRequestId])

  /**
   * 刷新数字员工列表。
   * 默认保留当前选中：轮询/状态变更不得把对话窗拽到别人。
   * forceSelect + preferId：创建/复制/招聘后主动跳到新同事。
   */
  async function loadAgents(preferId, opts = {}) {
    const forceSelect = !!opts.forceSelect
    const headers = authHeaders()
    // 首页未登录也会挂着本面板轮询。没令牌时接口必然 401，不能当成登录过期。
    if (!hasBearerToken(headers)) return
    const gen = ++agentsLoadGen.current
    const res = await fetch(`${API}/admin/agents`, { headers })
    if (gen !== agentsLoadGen.current) return
    if (shouldForceLogout(res.status, headers)) {
      onUnauthorized?.()
      return
    }
    if (!res.ok) return
    const d = await res.json()
    if (gen !== agentsLoadGen.current) return
    let items = d.items || []
    // 正停留在某数字人对话时，终态不应进「未读」：本地立刻去掉并补一次 mark-read（防服务端竞态闪烁）
    const viewingId = viewRef.current.selectedId
    const viewing = viewingId ? items.find((a) => a.id === viewingId) : null
    if (viewing && viewing.task_unread && !isAgentBusy(viewing)) {
      items = items.map((a) => (
        a.id === viewingId
          ? {
              ...a,
              task_unread: false,
              task_unread_kind: '',
              task_unread_at: null,
              task_unread_duration_ms: 0,
              task_unread_summary: '',
            }
          : a
      ))
      fetch(`${API}/admin/agents/${viewingId}/mark-read`, {
        method: 'POST',
        headers: authHeadersRef.current(),
      }).catch(() => {})
    }
    setAgents(items)
    // 从服务端恢复自动审核开关(刷新不丢)
    items.forEach((a) => {
      if (a && a.id) patchAgentSession(a.id, { autoOn: !!a.auto_review })
    })
    // 刷新后服务端仍 running：恢复本地 loading，避免误以为已中断
    syncLoadingFromAgentStatus(items)
    setSelectedId((cur) => {
      if (forceSelect && preferId && items.some((a) => a.id === preferId)) {
        return preferId
      }
      // 用户正在看的人还在名单里：绝不因过期轮询/状态刷新改选中
      if (cur && items.some((a) => a.id === cur)) return cur
      if (preferId && items.some((a) => a.id === preferId)) return preferId
      return items[0]?.id || 0
    })
  }

  const authHeadersRef = useRef(authHeaders)
  authHeadersRef.current = authHeaders
  /** runtime / pending / task-plan 单飞；主名单轮询在自己的 effect 里另建一把 */
  const deskFlightRef = useRef(null)
  if (!deskFlightRef.current) deskFlightRef.current = createSingleFlight()
  /** 操作后立刻补拉名单/详情（由主轮询 effect 赋值） */
  const deskKickRef = useRef(() => {})
  /** 告诉后端电脑是否正打开这个数字人的对话（含挂机未关页面）；仅存在感，不清未读 */
  useEffect(() => {
    const send = (agentId) => {
      fetch(`${API}/admin/agents/pc-viewer`, {
        method: 'POST',
        headers: authHeadersRef.current({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ agent_id: agentId }),
      }).catch(() => {})
    }
    if (!active || !selectedId) {
      send(0)
      return undefined
    }
    send(selectedId)
    let timer = 0
    /** 可见 8s；文档隐藏改为 30s 慢心跳，不跟主轮询一起停 */
    const arm = (visible) => {
      window.clearTimeout(timer)
      const ms = visible ? PC_VIEWER_VISIBLE_MS : PC_VIEWER_HIDDEN_MS
      timer = window.setTimeout(() => {
        send(selectedId)
        arm(document.visibilityState === 'visible')
      }, ms)
    }
    const unsub = subscribePageVisible(arm)
    return () => {
      window.clearTimeout(timer)
      unsub()
      send(0)
    }
  }, [active, selectedId])

  /** 主动点选数字人时标记已读（切换选中才触发，非心跳） */
  useEffect(() => {
    if (!active || !selectedId) return undefined
    fetch(`${API}/admin/agents/${selectedId}/mark-read`, {
      method: 'POST',
      headers: authHeadersRef.current(),
    }).catch(() => {})
  }, [active, selectedId])

  /** 切换正在看的数字人：立刻补拉，不等空闲 8s */
  useEffect(() => {
    if (!active || !selectedId) return
    deskKickRef.current()
  }, [active, selectedId])

  /** 对话骨架不携带命令正文，历史执行过程由用户展开后再单独分页。 */
  async function fetchTimelinePage(id, beforeId = 0, limit = PAGE_SIZE) {
    const query = new URLSearchParams({ limit: String(limit) })
    if (beforeId) query.set('before_id', String(beforeId))
    const res = await fetch(`${API}/admin/agents/${id}/timeline?${query}`, { headers: authHeaders() })
    if (res.status === 401) { onUnauthorized?.(); return null }
    if (!res.ok) throw new Error(`加载历史消息失败 (${res.status})`)
    return res.json()
  }

  /** 拉取会话详情；preferDb 在 Ask 结束后用 DB 校准，避免 SSE 无 id 命令挂尾。 */
  async function loadDetail(id, { force = false, preferDb = false, initial = false } = {}) {
    if (!id) return
    const local = getAgentSession(id)
    let msgData
    if (initial) {
      initialHistoryRef.current.add(id)
      try {
        msgData = await fetchTimelinePage(id, 0, INITIAL_TIMELINE_SIZE)
      } finally {
        initialHistoryRef.current.delete(id)
      }
      if (!msgData) return
      initialHistoryDoneRef.current.add(id)
    } else {
      const msgLimit = preferDb ? 100 : PAGE_SIZE
      msgData = await fetchTimelinePage(id, 0, msgLimit)
      if (!msgData) return
    }
    // 选中对话时 pc-viewer 已 mark-read；本地同步去掉蓝徽标 / 「未读」区
    setAgents((list) => list.map((a) => (a.id === id && a.task_unread ? { ...a, task_unread: false } : a)))
    // force:结束后用 DB 校准全文;若 DB 被延迟 compact 清短则保留本地流式正文
    if (force || preferDb || initial || !getAgentSession(id).loading) {
      const fromDb = mapStoredMessages(msgData.items)
      const current = getAgentSession(id)
      const oldestLocal = current.chatLog.find((m) => m.id)
      const oldestLocalCursor = timelineCursor(oldestLocal)
      const oldestDbCursor = timelineCursor(fromDb[0])
      const hasOlderLocal = oldestLocalCursor && oldestDbCursor && oldestLocalCursor < oldestDbCursor
      let next
      if (preferDb || fromDb.some((m) => m.role === 'process')) {
        // 保留已加载的更早骨架；SSE 命令由 process 摘要替换并释放。
        const olderLocal = (getAgentSession(id).chatLog || []).filter(
          (m) => m?.id != null && m.role !== 'command'
            && oldestDbCursor > 0 && timelineCursor(m) < oldestDbCursor,
        )
        const pendingLocal = (getAgentSession(id).chatLog || []).filter(
		  (m) => m?.id == null && m.role !== 'command' && !(
			m.leaderRequestId && fromDb.some((db) => db.leaderRequestId === m.leaderRequestId &&
				(db.leaderStage === m.leaderStage || (m.leaderStage === 'pending' && ['quick', 'failed'].includes(db.leaderStage))))
		  ),
        )
        next = coalesceChatLog([...olderLocal, ...pendingLocal], fromDb)
      } else if (force || (initial && current.chatLog.length)) {
        next = coalesceChatLog(getAgentSession(id).chatLog, fromDb)
      } else {
        next = fromDb
      }
      // 划选/拖选中不要整表替换聊天 DOM；先把最新快照存起来，等选区结束再落盘
      const skipDom = viewRef.current.selectedId === id && isSelectingText()
      if (skipDom) {
        pendingChatLogRef.current = { id, next }
      } else {
        pendingChatLogRef.current = null
        setAgentChatLog(id, next)
      }
      patchAgentSession(id, {
        totalMessages: msgData.total || 0,
        hasMore: hasOlderLocal ? current.hasMore : !!msgData.has_more,
        convId: msgData.conversation_id || 0,
      })
    }
    // 补齐挂起授权（始终写回请求的 id，不跟当前选中走）
    const conv = msgData.conversation_id || local.convId
    if (conv) {
      fetch(`${API}/permissions/pending?conversation_id=${conv}`)
        .then((r) => r.json())
        .then((d) => {
          const items = d.items || []
          if (items.length) {
            patchAgentSession(id, {
              permQueue: dedupPerm([...(getAgentSession(id).permQueue || []), ...items]),
            })
          }
        })
        .catch(() => {})
    }
  }

  async function loadOlder() {
    if (!selectedId || sess.loadingMore || !sess.hasMore || loading || historyLoadingRef.current.has(selectedId) || initialHistoryRef.current.has(selectedId)) return
    // 有选区时插历史会挪动选中的文字
    if (hasTextSelection()) return
    const agentId = selectedId
    const oldest = chatLog.find((m) => m.id)
    const oldestId = timelineCursor(oldest)
    if (!oldestId) return
    const el = boxRef.current
    historyLoadingRef.current.add(agentId)
    patchAgentSession(agentId, { loadingMore: true })
    try {
      const d = await fetchTimelinePage(agentId, oldestId, PAGE_SIZE)
      if (!d) return
      const older = mapStoredMessages(d.items).map((m) => ({ ...m, historyEntering: true }))
      if (viewRef.current.selectedId === agentId && el && older.length) {
        // React 提交 DOM 后再恢复锚点；请求返回时的 rAF 可能早于实际渲染。
        prependAnchorRef.current = { agentId, el, height: el.scrollHeight, top: el.scrollTop }
        if (el.scrollHeight > el.clientHeight) stickBottomRef.current = false
      }
      // 始终写回发起加载的 agentId，切换选中也不会串到别人会话
      setAgentChatLog(agentId, (prev) => {
        const ids = new Set(prev.map((m) => m.id).filter(Boolean))
        const merged = [...older.filter((m) => !ids.has(m.id)), ...prev]
        if (merged.length === prev.length) prependAnchorRef.current = null
        return merged
      })
      patchAgentSession(agentId, {
        hasMore: !!d.has_more,
        totalMessages: d.total || getAgentSession(agentId).totalMessages,
      })
      historyErrorRef.current.delete(agentId)
    } catch {
      // 滚动触发的请求失败后保留旧消息，下次滚动可重试。
      prependAnchorRef.current = null
      historyErrorRef.current.add(agentId)
    } finally {
      patchAgentSession(agentId, { loadingMore: false })
      historyLoadingRef.current.delete(agentId)
    }
  }

  useEffect(() => {
    // 文档隐藏时不打首屏名单；回到前台由主轮询 kick 补拉
    if (document.visibilityState !== 'visible') {
      onInitialReady?.()
      return
    }
    // 成功时等待名单落入状态；失败时也必须结束启动页，避免界面永久停留。
    loadAgents().then(
      () => onInitialReady?.(),
      () => onInitialReady?.(),
    )
    /* eslint-disable-next-line */
  }, [])

  // 切换数字人时先清理旧队列徽标，等待新队列状态回传。
  useEffect(() => {
    setTaskQueueBadge(0)
    setMentionOpen(false)
  }, [selectedId])

  // 从「数字人管理」卡片 / 灵动岛跳转：选中并打开设置 / 招聘；顺带补拉审批
  useEffect(() => {
    if (!focusAgentId) return
    setSelectedId(focusAgentId)
    void pullPendingForAgent(focusAgentId, { promoteRequestId: focusApprovalRequestId })
    if (openSettings) {
      const a = agents.find((x) => x.id === focusAgentId)
      if (a) {
        setRenameDraft(a.name || '')
        setRulesDraft(a.rules_prompt || '')
        setPolicyDraft(policyFromAgent(a))
        setContextWindowDraft(a.context_window_tokens || 1000000)
        setJellyColorDraft(resolveJellyColor(a))
        setAvatarPackDraft({ id: a.avatar_pack_id || '', version: Number(a.avatar_pack_version) || 0 })
      }
      setSettingsTab('basic')
      setSettingsOpen(true)
    }
    onFocusConsumed?.()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusAgentId, focusEpoch, openSettings])

  // 灵动岛审批深链：主动拉取 pending 并把指定命令提到首位（不依赖内存里是否还有旧队列）
  useEffect(() => {
    if (!focusApprovalRequestId || !selectedId) return undefined
    // 若 App 仍带着 focusAgentId 且尚未切到目标人，先等选中对齐
    if (focusAgentId && selectedId !== focusAgentId) return undefined
    let cancelled = false
    const want = focusApprovalRequestId
    const agentId = selectedId
    ;(async () => {
      // 最多重试几次：agents / conversation_id 可能稍晚才就绪
      for (let i = 0; i < 8 && !cancelled; i += 1) {
        const queue = await pullPendingForAgent(agentId, { promoteRequestId: want })
        if (cancelled) return
        const index = (queue || []).findIndex((item) => item.request_id === want)
        if (index >= 0) {
          requestAnimationFrame(() => boxRef.current?.scrollTo({ top: boxRef.current.scrollHeight, behavior: 'smooth' }))
          onApprovalFocusConsumed?.()
          return
        }
        await new Promise((r) => setTimeout(r, 400))
      }
    })()
    return () => { cancelled = true }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusApprovalRequestId, selectedId, focusAgentId])

  useEffect(() => {
    if (!openHire) return
    setTalentMarketOpen(true)
    onHireConsumed?.()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [openHire])

  useEffect(() => {
    fetch(`${API}/workspaces`)
      .then((r) => r.json())
      .then((d) => setWorkspaces((d.items || d || []).filter((w) => (w.type || 'code') === 'code')))
      .catch(() => {})
  }, [])

  useEffect(() => {
    if (!selected) {
      setRenameDraft(''); setRulesDraft('')
      return
    }
    setRenameDraft(selected.name || '')
    setRulesDraft(selected.rules_prompt || '')
    setPolicyDraft(policyFromAgent(selected))
    // 隐藏时不拉详情；回到前台由 kick 补上
    if (document.visibilityState === 'visible') void loadDetail(selected.id, { initial: true }).catch(() => {})
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedId, conversationRefreshKey, selected?.id])

  // Leader 的任务终态回执由其他数字人的后台队列写入，不经当前聊天 SSE。
  // 仅在 Leader 会话可见且空闲时同步，避免后台回报被下一次发送前的旧快照覆盖。
  useEffect(() => {
    if (!active || !selectedId || Number(selectedId) !== Number(leaderAgentId)) return undefined
    let stopped = false
    const pull = () => {
      if (stopped || document.visibilityState !== 'visible' || getAgentSession(selectedId).loading) return
      void deskFlightRef.current(`leader-report-${selectedId}`, () => loadDetail(selectedId, { force: true })).catch(() => {})
    }
    const timer = window.setInterval(pull, POLL_IDLE_MS)
    const onVisible = () => pull()
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      stopped = true
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, selectedId, leaderAgentId])

  // 切换数字人只更换图片草稿桶；预览 URL 留到删除、发送或页面卸载时释放。
  useEffect(() => {
    setLightboxSrc('')
    historyWheelRef.current = 0
    // 换人后高度缓存作废，否则可能跳过首次贴底
    lastPinnedHeightRef.current = -1
    stickBottomRef.current = true
  }, [selectedId])

  useEffect(() => () => {
    Object.values(composerImageDraftsRef.current).forEach((items) => revokePendingImages(items))
  }, [])

  useLayoutEffect(() => {
    const anchor = prependAnchorRef.current
    if (!anchor) return
    prependAnchorRef.current = null
    if (anchor.agentId !== selectedId || anchor.el !== boxRef.current) return
    pinningScrollRef.current = true
    anchor.el.scrollTop = anchor.top + anchor.el.scrollHeight - anchor.height
    requestAnimationFrame(() => { pinningScrollRef.current = false })
  }, [chatLog, selectedId])

  /** 新命令柔和跟随；其他更新仍用双 rAF 等用户气泡 / RunStatus 布局完成。 */
  function scrollChatToBottom(smooth = false) {
    stickBottomRef.current = true
    const el = boxRef.current
    // 按住鼠标（可能正要拖选）或有选区时都不许滚，滚底会把锚点带走
    if (!el || isSelectingText()) return
    // 高度没变说明没有新内容，不必重复滚动
    if (el.scrollHeight === lastPinnedHeightRef.current) return
    lastPinnedHeightRef.current = el.scrollHeight
    pinningScrollRef.current = true
    window.clearTimeout(smoothScrollTimerRef.current)
    if (smooth && !window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' })
      smoothScrollTimerRef.current = window.setTimeout(() => { pinningScrollRef.current = false }, 360)
      return
    }
    const pin = () => { el.scrollTop = el.scrollHeight }
    pin()
    requestAnimationFrame(() => {
      pin()
      requestAnimationFrame(() => {
        pin()
        pinningScrollRef.current = false
      })
    })
  }

  useEffect(() => {
    const previous = scrollLogRef.current
    scrollLogRef.current = { selectedId, chatLog }
    if (!active || !stickBottomRef.current) return
    const hasNewCommand = previous.selectedId === selectedId
      && getEnteringLiveCommandKeys(previous.chatLog, chatLog, loading).length > 0
    scrollChatToBottom(hasNewCommand)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [chatLog, loading, active, selectedId, permQueue.length])

  useEffect(() => () => window.clearTimeout(smoothScrollTimerRef.current), [])

  // 选区结束（或松手且没有选区）时，把选字期间攒下的聊天快照补进去
  useEffect(() => {
    const flush = () => {
      if (isSelectingText()) return
      const pending = pendingChatLogRef.current
      if (!pending) return
      pendingChatLogRef.current = null
      // 选字期间 SSE 仍在往本地追加，直接覆盖会丢新内容；按 id 与最新本地状态合并
      setAgentChatLog(pending.id, (prev) => coalesceChatLog(prev, pending.next))
    }
    document.addEventListener('selectionchange', flush)
    document.addEventListener('pointerup', flush)
    return () => {
      document.removeEventListener('selectionchange', flush)
      document.removeEventListener('pointerup', flush)
    }
  }, [])

  /** 刷新后无本地 SSE：按服务端 running 恢复 loading，并在终态清掉「幽灵忙碌」 */
  function syncLoadingFromAgentStatus(list) {
    for (const a of list || []) {
      const id = a?.id
      if (!id) continue
      const local = getAgentSession(id)
      const remoteBusy =
        a.status === 'running' ||
        a.status === 'busy' ||
        a.status === 'waiting' ||
        a.status === 'compressing' ||
        a.status === '插话中' ||
        a.status === 'initializing'
      // 本页正挂着 Ask SSE（有 abort）时不干涉
      if (local.abort) continue
      // 用户刚点终止：保持 userStopped 直到再次发送；勿被轮询拉回「后台运行中」
      if (local.userStopped) {
        if (local.loading || local.liveActivity || local.agentPhase) {
          patchAgentSession(id, {
            loading: false, runStartedAt: 0, liveActivity: null, agentPhase: '', abort: null,
          })
        }
        continue
      }
      if (remoteBusy && (!local.loading || !local.runtimeDetail)) {
        const restoredRuntime = local.runtimeDetail || runtimeFromActiveAgent(a)
        const startedMs = restoredRuntime?.startedAt || Date.now()
        patchAgentSession(id, {
          loading: true,
          runStartedAt: startedMs,
          liveActivity: local.liveActivity || { tool: '', summary: '后台运行中…', at: Date.now() },
          agentPhase: local.agentPhase || 'working',
          // 页面刷新会清空模块内存；从服务端 running 状态补回 Runtime Detail 按钮。
          runtimeDetail: restoredRuntime,
        })
      } else if (!remoteBusy && local.loading && !local.abort) {
        patchAgentSession(id, {
          loading: false, runStartedAt: 0, liveActivity: null, agentPhase: '', interrupting: false,
        })
      }
    }
  }

  useEffect(() => {
    if (!active) return undefined
    let stopped = false
    let timer = 0
    let detailTimer = 0
    let pageVisible = document.visibilityState === 'visible'
    // 主轮询单独单飞：补跑复用本 effect 的稳定闭包，不和 runtime/pending 抢同一把锁
    const flight = createSingleFlight()
    /** 本机 Ask SSE 存活时只备份名单 */
    const sseAgentsMs = 3000
    const pollMs = () => {
      const { selectedId: sid, agents: list } = viewRef.current
      const local = sid ? getAgentSession(sid) : null
      // 本机 SSE 仍在：名单降为 3s 备份，详情由 tick 直接跳过
      if (local?.abort) return sseAgentsMs
      const selectedViewing = list.some((a) => a.id === sid && a.mobile_viewing)
      const busy =
        anyAgentLoading() ||
        selectedViewing ||
        list.some(
          (a) =>
            a.status === 'running' ||
            a.status === 'compressing' ||
            a.status === 'initializing' ||
            a.occupancy?.source_type === 'CLONE_INIT',
        )
      return busy ? POLL_BUSY_MS : POLL_IDLE_MS
    }
    // 稳定闭包：单飞补跑复用这一份，执行时再读 viewRef，不捕获当时的 selectedId
    const runAgents = async () => {
      try {
        if (stopped || !pageVisible) return
        if (!hasBearerToken(authHeaders())) return
        await loadAgents()
        if (stopped || !pageVisible) return
        syncLoadingFromAgentStatus(viewRef.current.agents)
      } catch {
        // 补跑是 void，错误必须留在体内
      }
    }

    const runDetail = async () => {
      try {
        if (stopped || !pageVisible) return
        const sid = viewRef.current.selectedId
        if (!sid) return
        const local = getAgentSession(sid)
        // 用户刚终止：跳过详情，避免 DB 未收尾把「已终止」冲掉
        if (local.userStopped) return
        // SSE 存活（有 abort）禁止 loadDetail；无 abort 的后台恢复仍要校准消息
        if (local.abort) return
        if (!hasBearerToken(authHeaders())) return
        if (initialHistoryRef.current.has(sid)) return
        await loadDetail(sid, initialHistoryDoneRef.current.has(sid) ? { force: true } : { initial: true })
      } catch {
        // 同上：避免 unhandledrejection
      }
    }

    const tick = () => {
      if (stopped || !pageVisible) return
      if (!hasBearerToken(authHeaders())) return
      void flight('agents', runAgents)
      window.clearTimeout(detailTimer)
      // 与名单错开约 400ms，避免同一帧双请求尖峰
      detailTimer = window.setTimeout(() => {
        if (stopped || !pageVisible) return
        void flight('detail', runDetail)
      }, 400)
    }

    const schedule = () => {
      window.clearTimeout(timer)
      if (stopped || !pageVisible) return
      timer = window.setTimeout(() => {
        if (stopped || !pageVisible) return
        tick()
        schedule()
      }, pollMs())
    }

    /** 立刻打一轮，并按当前档位重排下一拍；隐藏时不发 */
    const kick = () => {
      if (stopped || !pageVisible) return
      window.clearTimeout(timer)
      window.clearTimeout(detailTimer)
      tick()
      schedule()
    }
    deskKickRef.current = kick

    const unsub = subscribePageVisible((visible) => {
      pageVisible = visible
      if (!visible) {
        window.clearTimeout(timer)
        window.clearTimeout(detailTimer)
        return
      }
      if (!stopped) kick()
    })

    return () => {
      stopped = true
      deskKickRef.current = () => {}
      window.clearTimeout(timer)
      window.clearTimeout(detailTimer)
      unsub()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active])

  function onChatScroll() {
    const el = boxRef.current
    if (!el) return
    if (pinningScrollRef.current) return
    // 阈值略放宽：亚像素 / RunStatus 增高时仍视为贴底
    stickBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 96
    // 划选时不往光标上方插历史消息，否则选区会被撑大
    if (sess.hasMore && shouldPrefetchHistory(el.scrollTop, el.clientHeight, el.scrollHeight) && !hasTextSelection()) void loadOlder()
  }

  /** 折叠后没有滚动条时，向上滚轮/触控板过滚仍可加载一页历史。 */
  function onChatWheel(event) {
    const el = boxRef.current
    if (!el) return
    const state = nextHistoryWheelState(historyWheelRef.current, event.deltaY, {
      atTop: el.scrollTop <= 1,
      canLoad: !!sess.hasMore && !sess.loadingMore && !loading && !hasTextSelection(),
    })
    historyWheelRef.current = state.accumulated
    if (state.trigger) void loadOlder()
  }

  async function createAgent(e) {
    e?.preventDefault?.()
    if (busy) return
    setBusy(true)
    setCreateErr('')
    try {
      const res = await fetch(`${API}/admin/agents`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({
          name: newName.trim() || '未命名员工',
          job_role: newJobRole,
          preferred_work_dir: newPreferredWorkDir,
          engine: newEngine,
          context_window_tokens: newContextWindow,
          rules_prompt: newRules,
          allow_write: !!newPolicy.allow_write,
          allow_network: !!newPolicy.allow_network,
          allow_rm: !!newPolicy.allow_rm,
          workspace_path: newPolicy.workspace_bound ? (newPolicy.workspace_path || '') : '',
          schedule_enabled: !!newPolicy.schedule_enabled,
          schedule_cron: newPolicy.schedule_enabled ? (newPolicy.schedule_cron || '') : '',
          schedule_label: newPolicy.schedule_enabled ? (newPolicy.schedule_label || '') : '',
          ...jellyColorPayload(newJellyColor),
          avatar_pack_id: newAvatarPack.id,
          avatar_pack_version: newAvatarPack.version,
        }),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) {
        setCreateErr(d.error || '创建失败')
        return
      }
      // 先插进未入组，避免等列表接口时页面像没点上。
      if (d?.id) {
        const created = {
          ...d,
          folder_id: Number(d.folder_id) || 0,
          jelly_color: d.jelly_color || newJellyColor,
        }
        setAgents((prev) => [created, ...prev.filter((a) => a.id !== created.id)])
        setSelectedId(created.id)
      }
      setCreateOpen(false)
      setNewJobRole('')
      setNewPreferredWorkDir('')
      setNewPolicy(emptyPolicy())
      setNewJellyColor(assignJellyColor(String(Date.now())))
      setNewAvatarPack({ id: '', version: 0 })
      await loadAgents(d?.id, { forceSelect: true })
      onAgentHired?.(d)
    } catch (err) {
      setCreateErr(err?.message || '创建失败')
    } finally { setBusy(false) }
  }

  async function copyAgent(e) {
    e?.preventDefault?.()
    if (!selected || busy) return
    const name = copyName.trim()
    if (!name) return
    setBusy(true)
    try {
      const res = await fetch(`${API}/admin/agents/${selected.id}/copy`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({
          name,
          ...jellyColorPayload(copyJellyColor),
          avatar_pack_id: copyAvatarPack.id,
          avatar_pack_version: copyAvatarPack.version,
        }),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json()
      if (!res.ok) { patchAgentSession(selected.id, { error: d.error || '复制失败' }); return }
      setCopyOpen(false)
      await loadAgents(d.id, { forceSelect: true })
    } finally { setBusy(false) }
  }

  async function retryCloneInit() {
    if (!selected || busy) return
    setBusy(true)
    try {
      const res = await fetch(`${API}/admin/agents/${selected.id}/retry-init`, {
        method: 'POST',
        headers: authHeaders(),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) { patchAgentSession(selected.id, { error: d.error || '重试失败' }); return }
      await loadAgents(selected.id)
    } finally { setBusy(false) }
  }

  async function saveRules() {
    if (!selected || busy) return
    setBusy(true)
    try {
      const res = await fetch(`${API}/admin/agents/${selected.id}`, {
        method: 'PATCH',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({
          name: renameDraft.trim() || selected.name,
          job_role: jobRoleDraft,
          preferred_work_dir: preferredWorkDirDraft,
          context_window_tokens: contextWindowDraft,
          model: String(modelDraft || '').trim(),
          rules_prompt: rulesDraft,
          allow_write: !!policyDraft.allow_write,
          allow_network: !!policyDraft.allow_network,
          allow_rm: !!policyDraft.allow_rm,
          workspace_path: policyDraft.workspace_bound ? (policyDraft.workspace_path || '') : '',
          schedule_enabled: !!policyDraft.schedule_enabled,
          schedule_cron: policyDraft.schedule_enabled ? (policyDraft.schedule_cron || '') : '',
          schedule_label: policyDraft.schedule_enabled ? (policyDraft.schedule_label || '') : '',
          ...jellyColorPayload(jellyColorDraft),
          avatar_pack_id: avatarPackDraft.id,
          avatar_pack_version: avatarPackDraft.version,
        }),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      if (!res.ok) {
        const d = await res.json().catch(() => ({}))
        patchAgentSession(selected.id, { error: d.error || '保存失败' })
        return
      }
      setAgents((prev) => prev.map((a) => (
        a.id === selected.id ? { ...a, jelly_color: jellyColorDraft, avatar_pack_id: avatarPackDraft.id, avatar_pack_version: avatarPackDraft.version, job_role: jobRoleDraft } : a
      )))
      setSettingsOpen(false)
      await loadAgents(selected.id)
      // 换工作区后可能写入系统提示，刷新对话区
      await loadDetail(selected.id, { force: true })
      // 头像、名称等摘要字段也用于最近对话列表，保存后立即同步侧栏。
      await onAgentUpdated?.()
    } finally { setBusy(false) }
  }

  async function fetchStatusSnapshot() {
    if (!selected || loading) return
    const res = await fetch(`${API}/admin/agents/${selected.id}/status`, { headers: authHeaders() })
    if (res.status === 401) { onUnauthorized?.(); return }
    const d = await res.json()
    if (!res.ok) return
    setAgentChatLog(selected.id, (prev) => [
      ...prev,
      { role: 'status', content: d.text || '', time: Date.now(), uid: localMsgUid() },
    ])
    stickBottomRef.current = true
    await refreshAgentContext(selected.id, true)
  }

  async function deleteAgent() {
    if (!selected || busy) return
    setDismissTarget(selected)
  }

  /** 拉取引擎可选模型（CLI/cache/docs）；失败仍允许手输。 */
  async function loadModelCatalog(engine) {
    const eng = String(engine || '').trim() || 'claude'
    setModelCatalogLoading(true)
    try {
      const res = await fetch(`${API}/admin/engines/${encodeURIComponent(eng)}/models`, { headers: authHeaders() })
      if (res.status === 401) { onUnauthorized?.(); return null }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) {
        setModelCatalog({ items: [], allow_custom: true, source: 'none', detail: d.error || 'load failed' })
        return { items: [], allow_custom: true }
      }
      const cat = {
        items: Array.isArray(d.items) ? d.items : [],
        allow_custom: d.allow_custom !== false,
        source: d.source || '',
        detail: d.detail || '',
      }
      setModelCatalog(cat)
      return cat
    } catch {
      const cat = { items: [], allow_custom: true, source: 'none', detail: 'network error' }
      setModelCatalog(cat)
      return cat
    } finally {
      setModelCatalogLoading(false)
    }
  }

  /** 按 catalog 把当前 modelDraft 映射到下拉选中态。 */
  function syncModelPick(model, catalog) {
    const m = String(model || '').trim()
    const ids = new Set((catalog?.items || []).map((it) => it.id))
    if (!m) setModelPick('')
    else if (ids.has(m)) setModelPick(m)
    else setModelPick('__custom__')
  }

  /** 统一准备员工设置草稿，避免从不同入口打开后残留旧字段。 */
  function openSelectedSettings(tab = 'basic') {
    if (!selected) return
    setRenameDraft(selected.name || '')
    setJobRoleDraft(selected.job_role || '')
    setPreferredWorkDirDraft(selected.preferred_work_dir || '')
    setRulesDraft(selected.rules_prompt || '')
    setPolicyDraft(policyFromAgent(selected))
    setContextWindowDraft(selected.context_window_tokens || 1000000)
    const m = selected.model || ''
    setModelDraft(m)
    setModelPick(m ? '__custom__' : '')
    setJellyColorDraft(resolveJellyColor(selected))
    setAvatarPackDraft({ id: selected.avatar_pack_id || '', version: Number(selected.avatar_pack_version) || 0 })
    setSettingsTab(tab)
    setSettingsOpen(true)
    setDetailMoreOpen(false)
    loadModelCatalog(selected.engine).then((cat) => {
      if (cat) syncModelPick(m, cat)
    })
  }

  /** 加载设置页「继承记忆」 */
  async function loadLegacyMounts(agentId) {
    if (!agentId) { setLegacyMounts([]); return }
    try {
      const res = await fetch(`${API}/admin/agents/${agentId}/legacy-mounts`, { headers: authHeaders() })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json().catch(() => ({}))
      if (res.ok) setLegacyMounts(d.items || [])
    } catch {
      setLegacyMounts([])
    }
  }

  async function compressChat() {
    if (!selected || loading || compressing) return
    const id = selected.id
    patchAgentSession(id, { compressing: true, error: '' })
    setAgents((list) => list.map((a) => (
      a.id === id ? { ...a, status: 'compressing', run_started_at: a.run_started_at || new Date().toISOString() } : a
    )))
    try {
      const res = await fetch(`${API}/admin/agents/${id}/compress`, { method: 'POST', headers: authHeaders() })
      const d = await res.json().catch(() => ({}))
      if (!res.ok) { patchAgentSession(id, { error: d.error || '压缩失败' }); return }
      await loadDetail(id, { force: true })
      await refreshAgentContext(id, true)
    } catch (err) {
      patchAgentSession(id, { error: String(err) })
    } finally {
      patchAgentSession(id, { compressing: false })
      await loadAgents(id)
    }
  }

  async function toggleAuto(v) {
    if (!selected || autoSaving) return
    if (v) {
      const ok = jevReady || (await loadJevReady())
      if (!ok) {
        patchAgentSession(selected.id, { error: '请先在「设置 · JEV」安装并开启 JEV' })
        return
      }
    }
    setAutoSaving(true)
    try {
      let conv = getAgentSession(selected.id).convId || selected.conversation_id
      if (!conv && v) {
        // 尚无会话时补建（不换会话）
        const res = await fetch(`${API}/admin/agents/${selected.id}/ensure-conversation`, { method: 'POST', headers: authHeaders() })
        const d = await res.json()
        if (!res.ok) throw new Error(d.error || '创建会话失败')
        conv = d.conversation_id
        patchAgentSession(selected.id, { convId: conv })
        await loadAgents(selected.id)
      }
      if (!conv) { patchAgentSession(selected.id, { autoOn: false }); return }
      const res = await fetch(`${API}/permissions/auto`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ conversation_id: conv, enabled: v }),
      })
      if (!res.ok) {
        const d = await res.json().catch(() => ({}))
        throw new Error(d.error || `自动审核开关失败(${res.status})`)
      }
      patchAgentSession(selected.id, { autoOn: v })
      if (!v) patchAgentSession(selected.id, { permQueue: [] })
      setAgents((list) => list.map((a) => (
        a.id === selected.id ? { ...a, auto_review: v } : a
      )))
    } catch (e) {
      patchAgentSession(selected.id, { autoOn: false, error: String(e.message || e) })
    } finally { setAutoSaving(false) }
  }

  /** 拉取 JEV 是否已开启（自动审核前置）；返回是否可用 */
  async function loadJevReady() {
    try {
      const res = await fetch(`${API}/admin/jevos/settings?force=1`, { headers: authHeaders() })
      if (res.status === 401) {
        onUnauthorized?.()
        return false
      }
      const d = await res.json().catch(() => ({}))
      const ok = !!d.enabled && !!d.healthy
      setJevReady(ok)
      setJevHint(ok ? '' : (d.detail || '请先在「设置 · JEV」安装并开启'))
      return ok
    } catch {
      setJevReady(false)
      setJevHint('无法检测 JEV 状态')
      return false
    }
  }

  useEffect(() => {
    if (settingsOpen && settingsTab === 'approval') void loadJevReady()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [settingsOpen, settingsTab])

  useEffect(() => {
    setDetailMoreOpen(false)
    setTaskQueueOpen(false)
    setRuntimeDetailOpen(false)
  }, [selectedId])

  /** 开关「命令全部审批通过」并落库 */
  async function toggleApproveAll(v) {
    if (!selected || approveAllSaving) return
    setApproveAllSaving(true)
    try {
      const res = await fetch(`${API}/admin/agents/${selected.id}/auto-approve-all`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ enabled: v }),
      })
      const d = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(d.error || `全部审批通过开关失败(${res.status})`)
      setAgents((list) => list.map((a) => (
        a.id === selected.id ? { ...a, auto_approve_all: v } : a
      )))
      if (v) patchAgentSession(selected.id, { permQueue: [] })
    } catch (e) {
      patchAgentSession(selected.id, { error: String(e.message || e) })
    } finally {
      setApproveAllSaving(false)
    }
  }

  /** 切换任务规划：落库到数字员工配置 */
  async function toggleTaskPlan(v) {
    if (!selected || taskPlanSaving) return
    setTaskPlanSaving(true)
    try {
      const res = await fetch(`${API}/admin/agents/${selected.id}/task-plan`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ enabled: v }),
      })
      const d = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(d.error || `任务规划开关失败(${res.status})`)
      setAgents((list) => list.map((a) => (
        a.id === selected.id ? { ...a, task_plan_enabled: v } : a
      )))
    } catch (e) {
      patchAgentSession(selected.id, { error: String(e.message || e) })
    } finally {
      setTaskPlanSaving(false)
    }
  }

  /** 确认或拒绝当前计划；任一端处理成功后共享状态会让另一端自动收起。 */
  async function decideTaskPlan(action, steps = []) {
    const agentId = selectedId
    const planId = String(getAgentSession(agentId).activeTaskPlan?.plan_id || '')
    if (!agentId || !planId || taskPlanDecisionBusy) return

    setTaskPlanDecisionBusy(true)
    try {
      const res = await fetch(
        `${API}/admin/agents/${agentId}/task-plan/${encodeURIComponent(planId)}/${action}`,
        {
          method: 'POST',
          headers: authHeaders({ 'Content-Type': 'application/json' }),
          body: action === 'confirm' ? JSON.stringify({ steps }) : '{}',
        },
      )
      if (res.status === 401) {
        onUnauthorized?.()
        return
      }

      const data = await res.json().catch(() => ({}))
      if (!res.ok) {
        throw new Error(data.error || `任务计划${action === 'confirm' ? '确认' : '拒绝'}失败`)
      }

      patchAgentSession(agentId, { activeTaskPlan: null, error: '' })
      await loadAgents(agentId)
    } catch (error) {
      patchAgentSession(agentId, { error: String(error?.message || error) })

      // 另一端抢先处理时补拉真实状态，避免 PC 保留已过期的计划弹层。
      try {
        const res = await fetch(`${API}/admin/agents/${agentId}/task-plan/active`, {
          headers: authHeaders(),
        })
        const data = await res.json().catch(() => ({}))
        const plan = data?.plan
        if (res.ok && (plan?.phase !== 'awaiting_confirm' || plan?.frozen)) {
          patchAgentSession(agentId, { activeTaskPlan: null })
        }
      } catch {
        // 离线时保留错误与计划，便于用户恢复连接后重试。
      }
    } finally {
      setTaskPlanDecisionBusy(false)
    }
  }

  async function decide(requestId, behavior) {
    if (permBusy) return
    setPermBusy(true)
    try {
      await fetch(`${API}/permissions/decide`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ request_id: requestId, behavior }),
      })
    } finally {
      const q = (getAgentSession(selectedId).permQueue || []).filter((p) => p.request_id !== requestId)
      patchAgentSession(selectedId, { permQueue: q })
      setPermBusy(false)
    }
  }

  function parseSSE(text) {
    const events = []
    let rest = text
    while (true) {
      const idx = rest.indexOf('\n\n')
      if (idx < 0) break
      const block = rest.slice(0, idx)
      rest = rest.slice(idx + 2)
      const line = block.split('\n').find((l) => l.startsWith('data:'))
      if (!line) continue
      try { events.push(JSON.parse(line.slice(5).trim())) } catch { /* ignore */ }
    }
    return { events, rest }
  }

  function applyEvents(agentId, events) {
    for (const ev of events) {
      // 用户已点终止：忽略活动/正文/队列续跑，避免 UI 又变「忙碌」
      if (getAgentSession(agentId).userStopped) {
        if (ev.type === 'activity' || ev.type === 'chunk' || ev.type === 'reasoning'
          || ev.type === 'agent_phase' || ev.type === 'task_queue_next'
          || ev.type === 'done' || ev.type === 'error') {
          continue
        }
      }
      if (ev.type === 'task_queue_next') {
        pendingQueueNextRef.current = {
          task_id: ev.task_id,
          question: ev.question || '',
          attachments: ev.attachments || [],
          resume_prefix: !!ev.resume_prefix,
        }
        setTqRefreshKey((k) => k + 1)
      } else if (ev.type === 'llm_trace_start' || ev.type === 'llm_trace_end') {
        const local = getAgentSession(agentId)
        patchAgentSession(agentId, {
          runtimeDetail: recordRuntimeLLMTrace(local.runtimeDetail, ev),
        })
      } else if (ev.type === 'activity') {
        const local = getAgentSession(agentId)
        patchAgentSession(agentId, {
          liveActivity: { tool: ev.tool || '', summary: ev.summary || '运行中…', at: Date.now() },
          runtimeDetail: recordRuntimeTool(local.runtimeDetail, ev),
        })
      } else if (ev.type === 'agent_phase') {
        patchAgentSession(agentId, { agentPhase: ev.phase || '' })
	  } else if (ev.type === 'leader_pending') {
		setAgentChatLog(agentId, (prev) => prev.some((m) => m.leaderRequestId === ev.request_id)
			? prev : [...prev, {
				role: 'assistant', content: '…', leaderStage: 'pending', leaderRequestId: ev.request_id,
				time: Date.now(), uid: `leader-pending-${ev.request_id}`, leaderFresh: true,
			}])
	  } else if (ev.type === 'leader_fast') {
		setAgentChatLog(agentId, (prev) => {
			const n = [...prev]
			if (n.some((m) => m.id != null && m.id === ev.message_id)) return n
			const idx = n.findIndex((m) => m.leaderRequestId === ev.request_id && m.leaderStage === 'pending')
			// 沿用占位气泡的 key，正文在原位替换，避免卸载重建造成二次弹出和滚动跳动。
			const row = { id: ev.message_id, role: 'assistant', content: ev.content || '', leaderStage: 'quick',
				leaderRequestId: ev.request_id, time: Date.now(), uid: idx >= 0 ? n[idx].uid : `leader-fast-${ev.request_id}`,
				leaderFresh: idx < 0 }
			if (idx >= 0) n[idx] = row
			else n.push(row)
			return n
		})
	  } else if (ev.type === 'leader_message') {
		setAgentChatLog(agentId, (prev) => {
			if (prev.some((m) => m.id != null && m.id === ev.message_id)) return prev
			const n = [...prev]
			const idx = n.findIndex((m) => m.leaderRequestId === ev.request_id && m.leaderStage === 'pending')
			let meta = {}
			try { meta = JSON.parse(ev.meta_json || '{}') || {} } catch { /* 历史记录仍由时间线校准 */ }
			const row = { id: ev.message_id, role: 'assistant', content: ev.content || '',
				leaderStage: ev.stage, leaderRequestId: ev.request_id, leaderFresh: true,
				leaderActionId: meta.leader_action_id || '', leaderTaskAgentId: Number(meta.leader_task_agent_id) || 0,
				leaderTaskConversationId: Number(meta.leader_task_conversation_id) || 0,
				error: ev.stage === 'failed', time: Date.now(), uid: `leader-stage-${ev.message_id}` }
			if (idx >= 0) n[idx] = row
			else n.push(row)
			return n
		})
	  } else if (ev.type === 'leader_error') {
		setAgentChatLog(agentId, (prev) => {
			const n = [...prev]
			const idx = n.findIndex((m) => m.leaderRequestId === ev.request_id && m.leaderStage === 'pending')
			const row = { role: 'assistant', content: `处理未开始：${ev.message || '模型未返回回复'}`,
				leaderStage: 'failed', leaderRequestId: ev.request_id, error: true,
				time: Date.now(), uid: idx >= 0 ? n[idx].uid : `leader-failed-${ev.request_id}` }
			if (idx >= 0) n[idx] = row
			else n.push(row)
			return n
		})
	  } else if (ev.type === 'leader_waiting') {
		// 幂等重试仍在等待时保留“…”；后台结果由会话时间线轮询原位替换。
	  } else if (ev.type === 'task_plan_awaiting_confirm') {
        const payload = ev.payload || {}
        patchAgentSession(agentId, {
          activeTaskPlan: {
            plan_id: ev.task_id || payload.task_id || '',
            phase: 'awaiting_confirm',
            frozen: !!payload.frozen,
            task_name: payload.task_name || '',
            progress: Number(payload.progress) || 0,
            message: payload.message || '',
            current_step: Number(payload.current_step) || 0,
            total_count: Number(payload.total_count) || 0,
            step_items: Array.isArray(payload.step_items) ? payload.step_items : [],
          },
        })
        setTqChoice(null)
      } else if (ev.type === 'chunk') {
        const piece = (ev.content || '').replace(/\\n/g, '\n')
        if (!piece) continue
        setAgentChatLog(agentId, (prev) => {
          const n = [...prev]
          // 命令/引用事件会插在末尾;后续正文必须接到 assistant
          if (n.length && n[n.length - 1].role === 'assistant') {
            const last = n[n.length - 1]
            const cur = last.content || ''
            // 引擎重放已推送段落时跳过，避免「改动」等章节贴两次
            if (!shouldAppendAssistantChunk(cur, piece)) return n
            const next = stripRepeatedAssistantTail(cur + piece)
            n[n.length - 1] = { ...last, content: next }
          } else {
            n.push({ role: 'assistant', content: stripRepeatedAssistantTail(piece), time: Date.now(), uid: localMsgUid() })
          }
          return n
        })
      } else if (ev.type === 'reasoning') {
        // 思考过程：只进折叠区，不写入 chatLog、不落库；按 ~60ms 合并渲染
        const piece = (ev.content || '').replace(/\\n/g, '\n')
        if (!piece) continue
        queueThinking(agentId, piece)
      } else if (ev.type === 'error') {
        flushThinking(agentId)
        const local = getAgentSession(agentId)
        patchAgentSession(agentId, {
          agentPhase: 'error',
          runtimeDetail: finishAgentRuntime(local.runtimeDetail, 'failed'),
        })
        setAgentChatLog(agentId, (prev) => {
          const n = [...prev]
          if (n.length && n[n.length - 1].role === 'assistant') {
            n[n.length - 1] = { ...n[n.length - 1], content: `❌ ${ev.message || '出错'}`, error: true }
          } else {
            n.push({ role: 'assistant', content: `❌ ${ev.message || '出错'}`, error: true, uid: localMsgUid() })
          }
          return n
        })
      } else if (ev.type === 'assistant_attachments') {
        const atts = Array.isArray(ev.attachments) ? ev.attachments : []
        if (!atts.length) continue
        const mid = ev.message_id
        setAgentChatLog(agentId, (prev) => {
          const n = [...prev]
          for (let i = n.length - 1; i >= 0; i--) {
            if (n[i].role !== 'assistant') continue
            if (mid && n[i].id && n[i].id !== mid) continue
            n[i] = { ...n[i], id: n[i].id || mid, attachments: atts }
            break
          }
          return n
        })
      } else if (ev.type === 'done') {
        flushThinking(agentId)
        const local = getAgentSession(agentId)
        startAgentCelebration(agentId)
        patchAgentSession(agentId, {
          runtimeDetail: finishAgentRuntime(local.runtimeDetail, 'completed'),
        })
        if (ev.conversation_id) patchAgentSession(agentId, { convId: ev.conversation_id })
        if (ev.reply_ms) {
          setAgentChatLog(agentId, (prev) => {
            const n = [...prev]
            for (let i = n.length - 1; i >= 0; i--) {
              if (n[i].role === 'assistant') {
                n[i] = { ...n[i], replySec: Math.round(ev.reply_ms / 1000) }
                break
              }
            }
            return n
          })
        }
        // 折叠所有委托小窗
        const inv = { ...(getAgentSession(agentId).invokes || {}) }
        Object.keys(inv).forEach((k) => { inv[k] = { ...inv[k], collapsed: true } })
        patchAgentSession(agentId, { invokes: inv, liveActivity: null })
		// 回合结束后强制探测：Claude 走 /context 真值；勿用 turn usage 冒充占用。
		void refreshAgentContext(agentId, true)
      } else if (ev.type === 'invoke_status') {
        const id = String(ev.callee_id)
        const inv = { ...(getAgentSession(agentId).invokes || {}) }
        inv[id] = {
          ...(inv[id] || {}),
          calleeId: ev.callee_id,
          name: ev.callee_name || inv[id]?.name || `#${ev.callee_id}`,
          status: ev.status || 'waiting',
          message: ev.message || '',
          collapsed: false,
        }
        patchAgentSession(agentId, { invokes: inv })
      } else if (ev.type === 'invoke_result' || ev.type === 'invoke_quote') {
        const id = String(ev.callee_id)
        const inv = { ...(getAgentSession(agentId).invokes || {}) }
        inv[id] = {
          ...(inv[id] || {}),
          calleeId: ev.callee_id,
          name: ev.callee_name || inv[id]?.name,
          status: ev.error ? 'error' : 'done',
          content: ev.content || inv[id]?.content || '',
          collapsed: !!ev.collapsed || ev.type === 'invoke_quote',
        }
        patchAgentSession(agentId, { invokes: inv })
        if (ev.type === 'invoke_quote' && ev.content) {
          setAgentChatLog(agentId, (prev) => [
            ...prev,
            {
              role: 'invoke_quote',
              content: ev.content,
              calleeId: ev.callee_id,
              calleeName: ev.callee_name,
              collapsed: true,
              time: Date.now(),
              uid: localMsgUid(),
            },
          ])
        }
      } else if (ev.type === 'usage') {
        const turn = Number(ev.turn_tokens) || (
          Number(ev.input_tokens || 0) + Number(ev.output_tokens || 0)
          + Number(ev.cache_read_tokens || 0) + Number(ev.cache_write_tokens || 0)
        )
        const patch = {
          runtimeDetail: recordRuntimeUsage(getAgentSession(agentId).runtimeDetail, ev),
        }
        if (turn > 0) patch.taskTokens = turn
		// SSE usage 是本轮统计，只记录任务消耗；圆环统一由 /context 刷新。
        if (Object.keys(patch).length) patchAgentSession(agentId, patch)
      } else if (ev.type === 'system_note') {
        setAgentChatLog(agentId, (prev) => [
          ...prev,
          { role: 'system', content: ev.content || '系统提示', time: Date.now(), uid: localMsgUid() },
        ])
      } else if (ev.type === 'context_compacted') {
		// 压缩后的真实上下文值以随后 rollout token_count 快照为准。
        // 运行中不拆毁流式气泡（Codex 常在回合末尾发 compact，否则回复会闪现后消失）
        if (getAgentSession(agentId).loading) {
          setAgentChatLog(agentId, (prev) => [
            ...prev,
            { role: 'system', content: ev.content || '📦 上下文已由引擎压缩，会话已保留', time: Date.now(), uid: localMsgUid() },
          ])
        } else {
          setAgentChatLog(agentId, (prev) => {
            let lastUser = null
            let lastAsst = null
            let userIdx = -1
            for (let i = prev.length - 1; i >= 0; i--) {
              if (prev[i].role === 'user' && (prev[i].content || '').trim()) {
                userIdx = i
                lastUser = { role: 'user', content: prev[i].content, time: prev[i].time || Date.now() }
                break
              }
            }
            if (userIdx >= 0) {
              for (let i = prev.length - 1; i > userIdx; i--) {
                if (prev[i].role === 'assistant' && (prev[i].content || '').trim()) {
                  lastAsst = {
                    role: 'assistant',
                    content: prev[i].content,
                    time: prev[i].time || Date.now(),
                    replySec: prev[i].replySec,
                  }
                  break
                }
              }
            }
            const next = [
              {
                role: 'assistant',
                content: ev.content || '📦 上下文已由引擎压缩，会话已保留',
                time: Date.now(),
                uid: localMsgUid(),
              },
            ]
            if (lastUser) next.push(lastUser)
            if (lastAsst) next.push(lastAsst)
            return next
          })
        }
      } else if (ev.type === 'permission_request') {
        patchAgentSession(agentId, {
          permQueue: dedupPerm([...(getAgentSession(agentId).permQueue || []), ev]),
          liveActivity: {
            tool: ev.tool_name || 'Tool',
            summary: `等待授权 · ${(ev.summary || ev.tool_name || '').slice(0, 72)}`,
            at: Date.now(),
          },
        })
      } else if (ev.type === 'permission_auto') {
        setAgentChatLog(agentId, (prev) => [
          ...prev,
          { role: 'auto', content: `${ev.tool_name} · ${(ev.summary || '').slice(0, 80)}`, note: ev.note, uid: localMsgUid() },
        ])
        patchAgentSession(agentId, {
          liveActivity: {
            tool: ev.tool_name || 'Tool',
            summary: `自动放行 · ${(ev.summary || '').slice(0, 64)}`,
            at: Date.now(),
          },
        })
      } else if (ev.type === 'command') {
        const local = getAgentSession(agentId)
        patchAgentSession(agentId, {
          runtimeDetail: recordRuntimeTool(local.runtimeDetail, ev),
        })
        let released = false
        setAgentChatLog(agentId, (prev) => {
          const next = [
            ...prev,
            {
              id: Number(ev.message_id) || undefined,
              cursorId: Number(ev.message_id) || 0,
              role: 'command',
              content: ev.summary || ev.tool_name,
              decision: ev.decision || 'allow',
              decidedBy: ev.decided_by || '',
              risk: ev.risk || '',
              meaning: ev.meaning || '',
              note: ev.note || ev.output || '',
              time: Date.now(),
              uid: localMsgUid(),
            },
          ]
          if (!stickBottomRef.current) return next
          const bounded = boundChatLog(next, MAX_RESIDENT_MESSAGES)
          released = bounded.length < next.length
          return bounded
        })
        if (released) patchAgentSession(agentId, { hasMore: true })
      } else if (ev.type === 'permission_resolved') {
        patchAgentSession(agentId, {
          permQueue: (getAgentSession(agentId).permQueue || []).filter((p) => p.request_id !== ev.request_id),
        })
      }
    }
  }

  async function refreshAgentContext(agentId, fresh = false) {
    if (!agentId) return
    try {
      const q = fresh ? '?fresh=1' : ''
      const res = await fetch(`${API}/admin/agents/${agentId}/context${q}`, { headers: authHeaders() })
      if (res.status === 401) { onUnauthorized?.(); return }
      if (!res.ok) return
      const d = await res.json()
      const src = d.source || ''
      let estimated = !!d.estimated
      // 兼容旧后端无 estimated：仅 Claude probe 视为精确
      if (d.estimated === undefined || d.estimated === null) {
        estimated = src !== 'probe'
      }
      patchAgentSession(agentId, {
        contextUsed: Number(d.used_tokens) || 0,
        contextWindow: Number(d.window_tokens) || 0,
        contextEstimated: estimated,
		contextSource: src,
		contextTotalTokens: Number(d.total_tokens) || 0,
		contextUpdatedAt: Number(d.context_updated_at) || 0,
		contextAnomaly: d.anomaly || '',
      })
    } catch { /* ignore */ }
  }

  async function loadLatestRuntime(agentId) {
    if (!agentId) return null
    try {
      const res = await fetch(`${API}/admin/agent-audit/latest?agent_id=${agentId}`, { headers: authHeaders() })
      if (res.status === 401) { onUnauthorized?.(); return null }
      if (!res.ok) return null
      const data = await res.json().catch(() => ({}))
      const runtime = runtimeFromAudit(data.item)
      patchAgentSession(agentId, { lastRuntimeDetail: runtime })
      return runtime
    } catch {
      return null
    }
  }

  async function sendQuestion(agentId, q, attachments = [], opts = {}) {
    const atts = (attachments || []).filter((a) => a?.url || a?.id)
    const taskId = Number(opts.taskId) || 0
    const resumePrefix = !!opts.resumePrefix
	const leaderRequestId = Number(agentId) === Number(leaderAgentId) && !taskId
		? (globalThis.crypto?.randomUUID?.() || `ask-${Date.now()}-${Math.random().toString(36).slice(2)}`) : ''
    const ac = new AbortController()
    // 先钉底再改会话，避免中间一次 effect 读到旧的 stickBottom=false
    stickBottomRef.current = true
    const startedAt = Date.now()
    clearAgentCelebration(agentId)
    resetThinking(agentId)
    patchAgentSession(agentId, {
      loading: true, error: '', runStartedAt: startedAt, abort: ac, interrupting: false, invokes: {},
      userStopped: false,
      agentPhase: 'working',
      liveThinking: '',
      taskTokens: 0,
      liveActivity: { tool: '', summary: '启动中…', at: Date.now() },
      runtimeDetail: beginAgentRuntime(startedAt),
      lastRuntimeDetail: null,
    })
    // abort 已挂上：kick 只刷名单，SSE 存活时 runDetail 会自己跳过
    deskKickRef.current()
    // pending: 轮询 force 校准时由 coalesce 保留，避免乐观气泡被冲掉
    setAgentChatLog(agentId, (prev) => [
      ...prev,
      { role: 'user', content: q, attachments: atts, time: Date.now(), pending: true, uid: localMsgUid(), leaderFresh: !!leaderRequestId },
    ])
    scrollChatToBottom()
    pendingQueueNextRef.current = null
    try {
      const res = await fetch(`${API}/admin/agents/${agentId}/ask`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({
          question: q,
		  request_id: leaderRequestId || undefined,
          attachments: atts,
          task_id: taskId || undefined,
          resume_prefix: resumePrefix || undefined,
          locale,
        }),
        signal: ac.signal,
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      if (!res.ok) {
        const d = await res.json().catch(() => ({}))
        throw new Error(d.error || `HTTP ${res.status}`)
      }
      const reader = res.body.getReader()
      const decoder = new TextDecoder()
      let buf = ''
      while (true) {
        const { done, value } = await reader.read()
        if (done) break
        buf += decoder.decode(value, { stream: true })
        const parsed = parseSSE(buf)
        buf = parsed.rest
        applyEvents(agentId, parsed.events)
      }
      try {
        await loadAgents(agentId)
        // preferDb：用落库时间线替换 SSE 挂尾命令，保证最终回复出现在视口底部
        await loadDetail(agentId, { force: true, preferDb: true })
      } catch (postErr) {
        // 回合已结束；刷新列表失败不掩盖委托/汇总错误
        console.warn('ask post-refresh failed', postErr)
      }
    } catch (err) {
      // 已被新一轮 Ask 接管时，旧流的 Abort 不写「已停止」、不收尾会话态。
      if (getAgentSession(agentId).abort !== ac) {
        return
      }
      if (err?.name === 'AbortError') {
        patchAgentSession(agentId, {
          runtimeDetail: finishAgentRuntime(getAgentSession(agentId).runtimeDetail, 'interrupted'),
        })
        const sess = getAgentSession(agentId)
        // stopRun 已写入「已终止」；插话/用户终止都不再追加「已停止」
        const isInterrupt = !!sess.pendingInterrupt
        if (!isInterrupt && !sess.userStopped) {
          setAgentChatLog(agentId, (prev) => {
            const n = [...prev]
            const mark = '⏹ 已停止'
            for (let i = n.length - 1; i >= 0; i--) {
              if (n[i].role === 'assistant') {
                const body = String(n[i].content || '')
                if (body.includes('已终止本次对话') || body.includes(mark)) return n
                n[i] = { ...n[i], content: `${body}\n\n${mark}` }
                return n
              }
            }
            n.push({ role: 'assistant', content: mark, error: true, time: Date.now(), uid: localMsgUid() })
            return n
          })
        }
      } else {
        patchAgentSession(agentId, {
          error: String(err),
          runtimeDetail: finishAgentRuntime(getAgentSession(agentId).runtimeDetail, 'failed'),
        })
      }
    } finally {
      const currentSession = getAgentSession(agentId)
      // 打断后立刻发起的新 Ask 会换掉 abort；旧请求不得清掉新一轮 loading / 活动态。
      if (currentSession.abort !== ac) {
        return
      }
      const userStopped = !!currentSession.userStopped
      const pending = userStopped ? '' : currentSession.pendingInterrupt
      const pendingAtts = userStopped ? [] : (currentSession.pendingAttachments || [])
      // 用户终止：丢弃队列续跑，避免「终止」后立刻又开下一轮
      const queueNext = userStopped ? null : pendingQueueNextRef.current
      pendingQueueNextRef.current = null
      const celebrating = !userStopped && currentSession.celebrationEndsAt > Date.now()
      patchAgentSession(agentId, {
        loading: false, abort: null, runStartedAt: 0, pendingInterrupt: '', pendingAttachments: [],
        interrupting: false, liveActivity: null, agentPhase: celebrating ? 'celebrate' : '',
        userStopped: userStopped,
        runtimeDetail: finishAgentRuntime(currentSession.runtimeDetail, userStopped || currentSession.error ? (userStopped ? 'interrupted' : 'failed') : 'completed'),
      })
      setTqRefreshKey((k) => k + 1)
      // fresh=true：空闲时拉 Claude /context 或 Codex session 真值，避免一直停在 turn usage 估算
      await refreshAgentContext(agentId, true)
      await loadLatestRuntime(agentId)
      if (userStopped) return
      // 旧插话路径兼容；优先走服务端 task_queue_next
      if (queueNext?.task_id) {
        const nextAtts = Array.isArray(queueNext.attachments) ? queueNext.attachments : []
        await sendQuestion(agentId, queueNext.question || '', nextAtts, {
          taskId: queueNext.task_id,
          resumePrefix: !!queueNext.resume_prefix,
        })
        return
      }
      if (pending || pendingAtts.length) await sendQuestion(agentId, pending || '', pendingAtts)
    }
  }

  /** 粘贴/拖入图片加入预览 */
  function ingestComposerImages(files) {
    if (!files?.length) return
    const agentId = selectedId
    setPendingImagesForAgent(agentId, (prev) => {
      const { next, overflow } = appendPendingImages(prev, files)
      if (overflow) {
        patchAgentSession(agentId, { error: `最多附带 ${MAX_CHAT_IMAGES} 张图片` })
      }
      return next
    })
  }

  function onComposerPaste(e) {
    const files = imageFilesFromDataTransfer(e.clipboardData)
    if (!files.length) return
    e.preventDefault()
    ingestComposerImages(files)
  }

  function onComposerDragOver(e) {
    if (![...e.dataTransfer.types].includes('Files')) return
    e.preventDefault()
    e.dataTransfer.dropEffect = 'copy'
  }

  function onComposerDrop(e) {
    const files = imageFilesFromDataTransfer(e.dataTransfer)
    if (!files.length) return
    e.preventDefault()
    ingestComposerImages(files)
  }

  function removePendingImage(localId) {
    setPendingImagesForAgent(selectedId, (prev) => {
      const hit = prev.find((x) => x.localId === localId)
      if (hit) revokePendingImages([hit])
      return prev.filter((x) => x.localId !== localId)
    })
  }

  function openPendingImage(src, localId) {
    setLightboxSrc(src)
    setLightboxImages(pendingImages.map((item) => item.previewUrl || item.uploaded?.url).filter(Boolean))
    setLightboxPendingId(localId)
  }

  function openMessageImage(src, _index, images = []) {
    setLightboxPendingId('')
    setLightboxImages(images)
    setLightboxSrc(src)
  }

  function navigateLightbox(src) {
    setLightboxSrc(src)
    const pending = pendingImages.find((item) => (item.previewUrl || item.uploaded?.url) === src)
    setLightboxPendingId(pending?.localId || '')
  }

  function closeLightbox() {
    setLightboxSrc('')
    setLightboxImages([])
    setLightboxPendingId('')
  }

  function saveAnnotatedImage({ file, previewUrl }) {
    const agentId = selectedId
    const result = replacePendingAnnotation(pendingImages, annotationTargetId, file, previewUrl)
    if (!result.replaced) {
      URL.revokeObjectURL(previewUrl)
      throw new Error('待发送图片已发生变化，请重新打开编辑器')
    }
    setPendingImagesForAgent(agentId, result.next)
    if (result.previousPreviewUrl) URL.revokeObjectURL(result.previousPreviewUrl)
    setAnnotationTargetId('')
    closeLightbox()
  }

  /** ChatGPT 式：默认一行，内容增多时向上增高（受 max-height 限制） */
  function autosizeComposer() {
    const el = composerRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${el.scrollHeight}px`
  }

  useEffect(() => {
    autosizeComposer()
  }, [question, selectedId])

  /** 输入 @ 时弹出同事列表 */
  function onComposerChange(e) {
    const v = e.target.value
    setQuestion(v)
    const caret = e.target.selectionStart || v.length
    const before = v.slice(0, caret)
    const at = before.lastIndexOf('@')
    if (at >= 0 && !/\s/.test(before.slice(at + 1)) && !before.slice(at).includes('](')) {
      setMentionOpen(true)
      setMentionIdx(0)
    } else {
      setMentionOpen(false)
    }
  }

  function insertMention(agent) {
    const el = composerRef.current
    const v = question
    const caret = el?.selectionStart ?? v.length
    const before = v.slice(0, caret)
    const after = v.slice(caret)
    const at = before.lastIndexOf('@')
    const token = `@[${agent.name}](#agent:${agent.id}) `
    const next = (at >= 0 ? before.slice(0, at) : before) + token + after
    setQuestion(next)
    setMentionOpen(false)
    requestAnimationFrame(() => {
      if (!el) return
      el.focus()
      const pos = (at >= 0 ? at : caret) + token.length
      el.setSelectionRange(pos, pos)
      autosizeComposer()
    })
  }

  async function ask() {
    if (!selected) return
    if (selected.status === 'initializing' || isCloneInitBusy(selected)) return
    if (groupOffer) return // 岔路面板打开时先别叠发
    if (tqChoice) return
    const q = question.trim()
    const pending = pendingImages
    if (!q && !pending.length) return
    if (attachBusy) return
    const id = selected.id
    const s = getAgentSession(id)
    let atts = []
    if (pending.length) {
      setAttachBusy(true)
      try {
        atts = await ensureUploadedAttachments(
          pending,
          (localId, patch) => {
            setPendingImagesForAgent(id, (prev) => prev.map((x) => (x.localId === localId ? { ...x, ...patch } : x)))
          },
          { endpoint: `${API}/admin/chat-images`, headers: authHeaders() },
        )
      } catch (err) {
        patchAgentSession(id, { error: String(err.message || err) })
        setAttachBusy(false)
        return
      }
      setAttachBusy(false)
    }
    // 忙碌：弹层二选一（与 @ 多人群聊互斥：有群聊资格则不提供入队）
    if (s.loading) {
      const { canOfferGroup } = buildGroupMemberSet(id, q)
      setTqChoice({ question: q, attachments: atts, hideEnqueue: !!canOfferGroup })
      setQuestionForAgent(id, '')
      revokePendingImages(pending)
      setPendingImagesForAgent(id, [])
      return
    }
    setQuestionForAgent(id, '')
    revokePendingImages(pending)
    setPendingImagesForAgent(id, [])
    // 3～5 人（含当前窗口）→ 5s「生成群聊」岔路；队列活跃时不做群聊 offer
    const { memberIds, canOfferGroup } = buildGroupMemberSet(id, q)
    let queueActive = false
    try {
      const res = await fetch(`${API}/admin/agents/${id}/task-queue`, { headers: authHeaders() })
      if (res.ok) {
        const d = await res.json()
        queueActive = Number(d.active) > 0
      }
    } catch { /* ignore */ }
    if (canOfferGroup && !queueActive) {
      setGroupOffer({ memberIds, question: q, attachments: atts })
      return
    }
    await sendQuestion(id, q, atts)
  }

  /** 弹层：打断并优先执行（取消当前、直发，不入队） */
  async function onTqInterrupt() {
    if (!selected || !tqChoice || tqChoiceBusy) return
    const id = selected.id
    const q = tqChoice.question
    const atts = tqChoice.attachments || []
    setTqChoiceBusy(true)
    try {
      const res = await fetch(`${API}/admin/agents/${id}/task-queue/interrupt`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ question: q, attachments: atts }),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(d.error || `打断失败(${res.status})`)
      setTqChoice(null)
      // 先开新 Ask（换掉 abort），再中止旧流，避免旧 finally 清掉第二轮 loading。
      const prevAbort = getAgentSession(id).abort
      const sendPromise = sendQuestion(id, q, atts)
      prevAbort?.abort()
      setTqRefreshKey((k) => k + 1)
      await sendPromise
    } catch (err) {
      patchAgentSession(id, { error: String(err.message || err) })
    } finally {
      setTqChoiceBusy(false)
    }
  }

  /** 弹层：加入队列末尾 */
  async function onTqEnqueue() {
    if (!selected || !tqChoice || tqChoiceBusy) return
    const id = selected.id
    const q = tqChoice.question
    const atts = tqChoice.attachments || []
    setTqChoiceBusy(true)
    try {
      const res = await fetch(`${API}/admin/agents/${id}/task-queue`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ question: q, attachments: atts }),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(d.error || `入队失败(${res.status})`)
      setTqChoice(null)
      setTqRefreshKey((k) => k + 1)
      // 入队时刚好空闲：服务端已 claim，需立刻 Ask，否则会一直挂在队列里
      const kick = d.kickoff || (d.status === 'running' ? d : null)
      if (kick?.id) {
        let kickAtts = atts
        if (kick.attachments_json) {
          try { kickAtts = JSON.parse(kick.attachments_json) } catch { /* keep */ }
        }
        await sendQuestion(id, kick.question || q, kickAtts, {
          taskId: kick.id,
          resumePrefix: !!kick.resume_hint,
        })
      }
    } catch (err) {
      patchAgentSession(id, { error: String(err.message || err) })
    } finally {
      setTqChoiceBusy(false)
    }
  }

  /** 继续被 Stop 挂起的队列 */
  async function onTqContinue() {
    if (!selectedId) return false
    try {
      const res = await fetch(`${API}/admin/agents/${selectedId}/task-queue/continue`, {
        method: 'POST',
        headers: authHeaders(),
      })
      if (res.status === 401) { onUnauthorized?.(); return false }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(d.error || `继续失败(${res.status})`)
      setTqRefreshKey((k) => k + 1)
      const task = d.task
      if (!task?.id) return true
      const atts = (() => {
        try {
          return task.attachments_json ? JSON.parse(task.attachments_json) : []
        } catch {
          return []
        }
      })()
      await sendQuestion(selectedId, task.question || '', atts, {
        taskId: task.id,
        resumePrefix: !!d.resume_prefix || !!task.resume_hint,
      })
      return true
    } catch (err) {
      patchAgentSession(selectedId, { error: String(err.message || err) })
      return false
    }
  }

  /** 岔路超时 / 选并行：关闭面板并走现有 ask SSE */
  async function resolveGroupOfferParallel() {
    const offer = groupOffer
    setGroupOffer(null)
    if (!offer || !selectedId) return
    await sendQuestion(selectedId, offer.question, offer.attachments || [])
  }

  /** 点「生成群聊」：建群并跳转群聊页，本轮不跑并行 invoke */
  async function resolveGroupOfferCreate() {
    const offer = groupOffer
    if (!offer || !selectedId) return
    setGroupCreating(true)
    try {
      const res = await fetch(`${API}/admin/group-chats`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({
          from_agent_id: selectedId,
          member_ids: offer.memberIds.filter((mid) => Number(mid) !== Number(selectedId)),
          seed_question: offer.question,
        }),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(d.error || `HTTP ${res.status}`)
      setGroupOffer(null)
      onOpenGroupChat?.(d.id)
    } catch (err) {
      patchAgentSession(selectedId, { error: String(err.message || err) })
      // 建群失败：回落到并行，避免问题丢了
      setGroupOffer(null)
      await sendQuestion(selectedId, offer.question, offer.attachments || [])
    } finally {
      setGroupCreating(false)
    }
  }

  /** 用户点「终止」：先打 /stop（hold+杀进程），再断 SSE，避免 finally 误续跑队列。 */
  async function stopRun() {
    if (!selected) return
    const id = selected.id
    const prev = getAgentSession(id)
    const alreadyStopped = !!prev.userStopped
    // 禁止本轮 SSE finally 再吃 task_queue_next / 插话续跑
    pendingQueueNextRef.current = null
    patchAgentSession(id, {
      pendingInterrupt: '',
      pendingAttachments: [],
      interrupting: false,
      userStopped: true,
      loading: false,
      liveActivity: null,
      agentPhase: '',
    })
    // userStopped 已置位：立刻补拉名单；详情由 runDetail 跳过
    deskKickRef.current()
    const prevAbort = prev.abort
    try {
      await fetch(`${API}/admin/agents/${id}/stop`, { method: 'POST', headers: authHeaders() })
    } catch { /* ignore */ }
    // 先服务端停稳再 abort，减少「前端以为停了、引擎还在跑」的窗口
    prevAbort?.abort()
    setTqRefreshKey((k) => k + 1)
    patchAgentSession(id, {
      loading: false,
      abort: null,
      runStartedAt: 0,
      liveActivity: null,
      agentPhase: '',
      userStopped: true,
    })
    // 重复点击只打 /stop，不再叠「已终止」
    if (!alreadyStopped) {
      setAgentChatLog(id, (prevLog) => {
        const n = [...prevLog]
        const mark = '⏹ 已终止本次对话'
        const last = n[n.length - 1]
        if (last?.role === 'assistant') {
          const body = String(last.content || '')
          if (body.includes('已终止本次对话')) return n
          n[n.length - 1] = {
            ...last,
            content: `${body.trim() ? `${body.trim()}\n\n` : ''}${mark}`,
            error: true,
          }
        } else {
          n.push({ role: 'assistant', content: mark, error: true, time: Date.now(), uid: localMsgUid() })
        }
        return n
      })
    }
    await loadAgents(id)
    deskKickRef.current()
  }

  function onKeyDown(e) {
    if (mentionOpen && mentionCandidates.length) {
      if (e.key === 'ArrowDown') {
        e.preventDefault()
        setMentionIdx((i) => (i + 1) % mentionCandidates.length)
        return
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault()
        setMentionIdx((i) => (i - 1 + mentionCandidates.length) % mentionCandidates.length)
        return
      }
      if (e.key === 'Enter' && !e.shiftKey && !e.ctrlKey && !e.metaKey) {
        e.preventDefault()
        insertMention(mentionCandidates[mentionIdx])
        return
      }
      if (e.key === 'Escape') {
        setMentionOpen(false)
        return
      }
    }
    // Ctrl/Cmd+Enter 发送；单独 Enter 换行，避免字没打完就发出
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
      if (e.nativeEvent.isComposing) return
      e.preventDefault()
      if (selected?.status === 'initializing' || isCloneInitBusy(selected)) return
      ask()
    }
  }

  function liveRunSec(a) {
    const local = getAgentSession(a.id)
    if (local.loading && local.runStartedAt) return Math.max(1, Math.round((Date.now() - local.runStartedAt) / 1000))
    if ((a.status === 'running' || a.status === 'compressing' || local.compressing) && a.run_started_at) {
      return Math.max(1, runningElapsedSec(a.run_started_at))
    }
    return 0
  }

  const statusLabel = (a) => {
    const local = getAgentSession(a.id)
    if (isCloneInitBusy(a)) return t('status.organizing')
    if (local.compressing || a.status === 'compressing') return t('status.compressing')
    if (a.status === 'initializing') return t('status.initializing')
    if (local.loading) return t('status.busy')
    return statusZh(a.status, t)
  }

  const workflowBusy = isWorkflowBusy(selected)
  const cloneInitBusy = isCloneInitBusy(selected)
  const chatLocked = isChatLocked(selected)

  return (
    <section className={`ma-panel ma-panel-focus${leaderMode ? ' ma-leader-mode' : ''}`}>
      <div className="ma-layout">
        <div className="ma-main ma-main-with-tq">
          {selected && !leaderMode ? (
            <TaskQueueRail
              agentId={selected.id}
              authHeaders={authHeaders}
              onUnauthorized={onUnauthorized}
              active={active && !!selected}
              agentBusy={isAgentBusy(selected)}
              refreshKey={tqRefreshKey}
              onContinue={onTqContinue}
              open={taskQueueOpen}
              onOpenChange={setTaskQueueOpen}
              onBadgeChange={setTaskQueueBadge}
              showToggle={false}
            />
          ) : null}
          {!selected ? (
            <div className="ma-empty ma-empty-hero ma-agent-empty">
              <div className="ma-agent-empty-visual"><DigitalEmployeeEmptyMark /></div>
              <span className="ma-agent-empty-kicker">数字员工工作区</span>
              <h2>当前尚未选择数字员工</h2>
              <p className="ma-empty-sub">从左侧最近对话中选择一位数字员工，或招聘新的数字员工开始工作。</p>
              <button type="button" className="ma-agent-empty-action" onClick={() => setTalentMarketOpen(true)}>
                <span>招聘数字员工</span>
                <span aria-hidden="true">↗</span>
              </button>
            </div>
          ) : (
            <div className="ma-detail">
              <header className="ma-detail-head">
                <div className="ma-detail-title">
                  <JellyAvatar
                    className="ma-avatar ma-avatar-md"
                    color={resolveJellyColor(selected)}
                    packId={selected.avatar_pack_id}
                    packVersion={selected.avatar_pack_version}
                    size={36}
                    state={sess.loading
                      ? jellyStateFromRunningPhase(sess.agentPhase)
                      : sess.celebrationEndsAt > Date.now()
                        ? 'celebrate'
                        : jellyStateFromAgent(selected)}
                  />
                  <h3 className="ma-detail-name">
                    {selected.name}
                    {!leaderMode && selected.mobile_viewing ? <MobileViewerIcon /> : null}
                  </h3>
                  {!leaderMode && <EngineTagWithSkills engine={selected.engine} skillCount={selected.skill_count} />}
                  {!leaderMode && <span className={`ma-status st-${cloneInitBusy ? 'initializing' : statusClass(getAgentSession(selected.id).compressing ? 'compressing' : (getAgentSession(selected.id).loading ? 'running' : selected.status))}`}>
                    {statusLabel(selected)}
                  </span>}
                  {!leaderMode && <EngineUsageChip
                    engine={selected.engine}
                    authHeaders={authHeaders}
                    onUnauthorized={onUnauthorized}
                    active={active}
                  />}
                  {!leaderMode && workflowBusy && selected.occupancy?.workflow_run_id > 0 && onOpenWorkflowRun && (
                    <button
                      type="button"
                      className="ghost"
                      onClick={() => onOpenWorkflowRun(selected.occupancy.workflow_run_id)}
                    >
                      查看团队任务
                    </button>
                  )}
                  {!leaderMode && liveRunSec(selected) > 0 && <span className="ma-runlive">{fmtSec(liveRunSec(selected))}</span>}
                </div>
                <div className="ma-detail-tools">
                  <button
                    type="button"
                    className={`ma-detail-icon-btn${approveAllOn || autoOn ? ' is-on' : ''}`}
                    onClick={() => openSelectedSettings('basic')}
                    title={t('agentSettings.title')}
                    aria-label={t('agentSettings.title')}
                  >
                    <ModernIcon name="settings" />
                    {(approveAllOn || autoOn) && <span className="ma-approve-dot" />}
                  </button>
                  <div
                    className="ma-detail-menu-wrap"
                    onBlur={(event) => {
                      if (!event.currentTarget.contains(event.relatedTarget)) setDetailMoreOpen(false)
                    }}
                    onKeyDown={(event) => {
                      if (event.key === 'Escape') setDetailMoreOpen(false)
                    }}
                  >
                    <button
                      type="button"
                      className="ma-detail-icon-btn"
                      onClick={() => setDetailMoreOpen((value) => !value)}
                      title="更多操作"
                      aria-label="更多操作"
                      aria-expanded={detailMoreOpen}
                    >
                      <ModernIcon name="menu" />
                    </button>
                    {detailMoreOpen && (
                      <div className="ma-detail-more-menu">
                        {selected.status !== 'initializing' && !cloneInitBusy && (
                          <button
                            type="button"
                            disabled={busy || loading}
                            onClick={() => {
                              setCopyName(`${selected.name || '未命名员工'} 副本`)
                              setCopyJellyColor(resolveJellyColor(selected))
                              setCopyAvatarPack({ id: selected.avatar_pack_id || '', version: Number(selected.avatar_pack_version) || 0 })
                              setCopyOpen(true)
                              setDetailMoreOpen(false)
                            }}
                          >复制</button>
                        )}
                        {!workflowBusy && !initializing && !cloneInitBusy && (
                          <>
                            <button type="button" onClick={() => { setDetailMoreOpen(false); fetchStatusSnapshot() }} disabled={loading || compressing}>状态</button>
                            <button type="button" onClick={() => { setDetailMoreOpen(false); compressChat() }} disabled={loading || compressing}>
                              {compressing ? '压缩记忆…' : '压缩'}
                            </button>
                          </>
                        )}
                        {selected.status === 'error' && Number(selected.cloned_from_id) > 0 && (
                          <button type="button" disabled={busy} onClick={() => { setDetailMoreOpen(false); retryCloneInit() }}>重试初始化</button>
                        )}
                        <hr />
                        <button type="button" className="danger-item" onClick={() => { setDetailMoreOpen(false); deleteAgent() }} disabled={busy || loading}>解聘</button>
                      </div>
                    )}
                  </div>
                </div>
              </header>

              <p className="muted ma-age-line ma-age-fixed">已运行 {fmtAge(selected.created_at)}</p>

              {!workflowBusy && initializing && <p className="thinking">正在继承同事记忆…</p>}
              {!workflowBusy && cloneInitBusy && <p className="thinking">正在为副本整理记忆，完成后可继续对话</p>}
              {!workflowBusy && compressing && <p className="thinking ma-compressing">正在压缩记忆…</p>}

              {!workflowBusy && Object.keys(invokeMap).length > 0 && (
                <div className="ma-invoke-dock">
                  {Object.values(invokeMap).map((inv) => (
                    <div key={inv.calleeId} className={`ma-invoke-chip ${inv.collapsed ? 'collapsed' : ''}`}>
                      <div className="ma-invoke-chip-head">
                        <strong>{inv.name}</strong>
                        <span className={`ma-status st-${statusClass(inv.status)}`}>{statusZh(inv.status, t)}</span>
                      </div>
                      {!inv.collapsed && (
                        <p className="ma-invoke-chip-body">{inv.message || inv.content?.slice(0, 80) || '执行中…'}</p>
                      )}
                    </div>
                  ))}
                </div>
              )}

              {!workflowBusy && (
              <div className="chatbox ma-chatbox" ref={boxRef} onScroll={onChatScroll} onWheel={onChatWheel} aria-busy={sess.loadingMore}>
                {chatLog.length === 0 && !loading && (
                  <p className="empty-chat">给同事下达任务后，需授权的命令会在此确认</p>
                )}
                <ChatTranscriptRows
                  key={`${selectedId}-${conversationRefreshKey}`}
                  chatLog={chatLog}
                  loading={loading}
                  selected={selected}
                  selectedId={selectedId}
                  authHeaders={authHeaders}
                  onOpenImage={openMessageImage}
                  onRestoreMessage={restoreInterruptedMessage}
                  restoredMessageKeys={restoredMessageKeys}
                  leaderMode={leaderMode}
                  onOpenTaskConversation={onOpenTaskConversation}
                />
                {permQueue[0] && (
                  <PermCard
                    p={permQueue[0]}
                    more={permQueue.length - 1}
                    busy={permBusy}
                    onDecide={decide}
                  />
                )}
                {!leaderMode && !loading && liveThinking ? <ThinkingFold text={liveThinking} live={false} /> : null}
                {loading && (
                  <RunStatus
                    interrupting={interrupting}
                    runSec={liveRunSec(selected)}
                    taskTokens={leaderMode ? 0 : (sess.taskTokens || 0)}
                    phase={sess.agentPhase}
                    jellyColor={resolveJellyColor(selected)}
                    avatarPackId={selected.avatar_pack_id}
                    avatarPackVersion={selected.avatar_pack_version}
                    thinking={leaderMode ? '' : liveThinking}
                  />
                )}
              </div>
              )}

              {!chatLocked && (
              <div
                className="ma-composer"
                ref={composerDropRef}
                onDragOver={onComposerDragOver}
                onDrop={onComposerDrop}
              >
                <AgentRuntimeDetail
                  open={runtimeDetailOpen && !!runtimeForDetail}
                  runtime={runtimeForDetail}
                  agent={selected}
                  context={{
                    used: sess.contextUsed,
                    window: sess.contextWindow,
                    estimated: sess.contextEstimated,
                    source: sess.contextSource,
                  }}
                  parallelCount={Object.keys(invokeMap).length}
                  onClose={() => setRuntimeDetailOpen(false)}
                />
                <div className="ma-composer-shell">
                  <div className="ma-composer-tools" aria-label="任务工具">
                    <button
                      type="button"
                      className="ma-composer-model"
                      title={composerModelLabel(selected, t('composer.defaultModel'))}
                      aria-label={`${t('composer.model')}：${composerModelLabel(selected, t('composer.defaultModel'))}`}
                      onClick={() => openSelectedSettings('basic')}
                    >
                      {composerModelLabel(selected, t('composer.defaultModel'))}
                    </button>
                    <button
                      type="button"
                      className={`ma-composer-tool${taskPlanOn ? ' is-active' : ''}`}
                      data-tooltip="Task Plan"
                      aria-label={`${t('composer.taskPlan')} · ${taskPlanOn ? '已开启' : '已关闭'}`}
                      aria-pressed={taskPlanOn}
                      disabled={taskPlanSaving || loading}
                      onClick={() => void toggleTaskPlan(!taskPlanOn)}
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                        <circle cx="6" cy="5" r="2" /><circle cx="18" cy="6" r="2" /><circle cx="7" cy="18" r="2" /><path d="M8 5h4a4 4 0 0 1 4 4v1M7 7v9M9 18h5a4 4 0 0 0 4-4v-2" />
                      </svg>
                      <span>Task Plan</span>
                    </button>
                    <button
                      type="button"
                      className={`ma-composer-tool${taskQueueOpen ? ' is-active' : ''}`}
                      data-tooltip="Task Queue"
                      aria-label="Task Queue · 任务队列"
                      aria-pressed={taskQueueOpen}
                      onClick={() => {
                        setRuntimeDetailOpen(false)
                        setTaskQueueOpen((value) => !value)
                      }}
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" aria-hidden="true">
                        <path d="M9 6h10M9 12h10M9 18h10" /><circle cx="5" cy="6" r="1" /><circle cx="5" cy="12" r="1" /><circle cx="5" cy="18" r="1" />
                      </svg>
                      <span>Task Queue</span>
                      {taskQueueBadge > 0 ? (
                        <em className="ma-composer-tool-badge">{taskQueueBadge > 9 ? '9+' : taskQueueBadge}</em>
                      ) : null}
                    </button>
                    {runtimeForDetail ? <button
                      type="button"
                      className={`ma-composer-tool${runtimeDetailOpen ? ' is-active' : ''}`}
                      data-tooltip="Runtime Detail"
                      aria-label="Agent Runtime Detail · 运行明细"
                      aria-pressed={runtimeDetailOpen}
                      onClick={() => {
                        setTaskQueueOpen(false)
                        setRuntimeDetailOpen((value) => !value)
                      }}
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                        <path d="M3 12h3l2-6 4 12 3-9 2 3h4" />
                      </svg>
                      <span>Runtime Detail</span>
                    </button> : null}
                  </div>
                  <div className="ma-composer-wrap">
                    <TaskPlanConfirmSheet
                      open={activeTaskPlan?.phase === 'awaiting_confirm' && !activeTaskPlan?.frozen}
                      plan={activeTaskPlan}
                      busy={taskPlanDecisionBusy}
                      onConfirm={(steps) => void decideTaskPlan('confirm', steps)}
                      onReject={() => void decideTaskPlan('reject')}
                      onError={(message) => patchAgentSession(selectedId, { error: message })}
                    />
                    <GroupChatOfferSheet
                      open={!!groupOffer}
                      agents={agents}
                      memberIds={groupOffer?.memberIds || []}
                      creating={groupCreating}
                      onCreate={resolveGroupOfferCreate}
                      onTimeout={resolveGroupOfferParallel}
                    />
                    <TaskQueueChoiceSheet
                      open={!!tqChoice}
                      busy={tqChoiceBusy}
                      hideEnqueue={!!tqChoice?.hideEnqueue}
                      onInterrupt={() => void onTqInterrupt()}
                      onEnqueue={() => void onTqEnqueue()}
                      onCancel={() => setTqChoice(null)}
                    />
                    {mentionOpen && mentionCandidates.length > 0 && (
                      <ul className="ma-mention-list">
                        {mentionCandidates.map((a, i) => (
                          <li key={a.id}>
                            <button
                              type="button"
                              className={i === mentionIdx ? 'active' : ''}
                              onMouseDown={(e) => { e.preventDefault(); insertMention(a) }}
                            >
                              <EngineTagWithSkills engine={a.engine} skillCount={a.skill_count} />
                              {a.name}
                            </button>
                          </li>
                        ))}
                      </ul>
                    )}
                    <ChatAttachPreview
                      items={pendingImages}
                      onRemove={removePendingImage}
                      onOpen={openPendingImage}
                    />
                    <textarea
                      ref={composerRef}
                      className="ma-composer-input"
                      value={question}
                      onChange={onComposerChange}
                      onKeyDown={onKeyDown}
                      onPaste={onComposerPaste}
                      onInput={autosizeComposer}
                      rows={1}
                      placeholder={
                        initializing
                          ? t('composer.placeholderInit')
                          : (loading
                            ? t('composer.placeholderBusy')
                            : t('composer.placeholder'))
                      }
                      disabled={initializing || !!groupOffer}
                    />
                  </div>
                  <div className="ma-composer-bar">
                    <div className="ma-composer-bar-left">
                      <input
                        ref={composerFileRef}
                        type="file"
                        accept="image/*"
                        multiple
                        hidden
                        onChange={(e) => {
                          ingestComposerImages(e.target.files)
                          e.target.value = ''
                        }}
                      />
                      <button
                        type="button"
                        className="ma-composer-plus"
                        title={t('composer.addImage')}
                        aria-label={t('composer.addImage')}
                        disabled={initializing || !!groupOffer || attachBusy || pendingImages.length >= 6}
                        onClick={() => composerFileRef.current?.click()}
                      >
                        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
                          <path d="M12 5v14M5 12h14" />
                        </svg>
                      </button>
                      <ContextRing
                        used={sess.contextUsed || 0}
                        window={sess.contextWindow || 0}
                        estimated={sess.contextEstimated !== false}
                        source={sess.contextSource || ''}
                        updatedAt={sess.contextUpdatedAt || 0}
                        anomaly={sess.contextAnomaly || ''}
                      />
                      <span className="ma-composer-kbd">{t('composer.kbdSend')}</span>
                      {import.meta.env.DEV && (
                        <div className="ma-composer-dev-mode" aria-label={t('composer.devModeHint')}>
                          <ModernIcon name="monitor" size={14} />
                          <span>{t('composer.devMode')}</span>
                          <strong>DEV</strong>
                          <span className="ma-composer-dev-hint">{t('composer.devModeHint')}</span>
                        </div>
                      )}
                    </div>
                    <div className="ma-composer-actions">
                      {!loading ? (
                        <button
                          type="button"
                          className="primary ma-composer-send"
                          onClick={ask}
                          disabled={!!groupOffer || (!question.trim() && !pendingImages.length) || compressing || initializing || attachBusy}
                        >
                          {attachBusy ? t('composer.uploading') : t('composer.send')}
                        </button>
                      ) : (
                        <>
                          <button
                            type="button"
                            className="ma-composer-interrupt"
                            onClick={ask}
                            disabled={!!groupOffer || (!question.trim() && !pendingImages.length) || compressing || initializing || attachBusy}
                          >
                            {attachBusy ? t('composer.uploading') : (interrupting ? t('composer.interrupting') : t('composer.interrupt'))}
                          </button>
                          <button
                            type="button"
                            className="stop ma-composer-stop"
                            onClick={stopRun}
                            title={t('composer.stop')}
                            aria-label={t('composer.stop')}
                          >
                            <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true"><rect x="1" y="1" width="10" height="10" rx="1.5" fill="currentColor" /></svg>
                            <span>{t('composer.stop')}</span>
                          </button>
                        </>
                      )}
                    </div>
                  </div>
                </div>
              </div>
              )}

              {cloneInitBusy && (
                <p className="muted ma-wf-busy-hint">
                  该同事正在为新复制的同事整理记忆，对话暂不可用；总结完成后将自动恢复。
                </p>
              )}
              {workflowBusy && (
                <p className="muted ma-wf-busy-hint">
                  该同事正在项目协作中执行任务，对话暂不可用；完成后将自动恢复对话窗口。
                  {occupancyLine(selected) ? `（${occupancyLine(selected)}）` : ''}
                </p>
              )}
            </div>
          )}
          {sess.error && <p className="error ma-last-error">{shortErrorText(sess.error)}</p>}
          {selected?.last_error && !loading && (
            <p className="error ma-last-error" title={String(selected.last_error)}>
              上次错误: {shortErrorText(selected.last_error)}
            </p>
          )}
        </div>
      </div>

      <TalentMarket
        open={talentMarketOpen}
        authHeaders={authHeaders}
        onUnauthorized={onUnauthorized}
        onClose={() => setTalentMarketOpen(false)}
        onHired={(a) => {
          if (a?.id) loadAgents(a.id, { forceSelect: true })
          onAgentHired?.(a)
        }}
        onCustomHire={() => {
          setTalentMarketOpen(false)
          setNewPolicy(emptyPolicy())
          setNewJellyColor(assignJellyColor(String(Date.now())))
          setCreateOpen(true)
        }}
      />

      {createOpen && (
        <div className="modal-mask" onClick={() => !busy && setCreateOpen(false)}>
          <form className="modal-card ma-settings" onClick={(e) => e.stopPropagation()} onSubmit={createAgent}>
            <h2>{t('agentSettings.createTitle')}</h2>
            <AvatarPicker
              color={newJellyColor}
              onColorChange={setNewJellyColor}
              packId={newAvatarPack.id}
              packVersion={newAvatarPack.version}
              onPackChange={(id, version) => setNewAvatarPack({ id, version })}
              authHeaders={authHeaders}
              disabled={busy}
              label={t('agentSettings.jellyColor')}
              previewSize={64}
            />
            <label>{t('agentSettings.createName')}<input value={newName} onChange={(e) => setNewName(e.target.value)} disabled={busy} /></label>
            <label>
              {t('agentSettings.jobRole')}
              <SettingsSelect
                value={newJobRole}
                disabled={busy}
                ariaLabel={t('agentSettings.jobRole')}
                options={[{ value: '', label: t('agentSettings.jobRoleNone') }, ...JOB_ROLES.map((role) => ({ value: role.value, label: t(`agentSettings.role.${role.key}`) }))]}
                onChange={setNewJobRole}
              />
            </label>
            <label>{t('agentSettings.preferredWorkDir')}<input value={newPreferredWorkDir} onChange={(e) => setNewPreferredWorkDir(e.target.value)} placeholder="/path/to/project" disabled={busy} /><small>{t('agentSettings.preferredWorkDirHint')}</small></label>
            <label>
              {t('agentSettings.createEngine')}
              <SettingsSelect value={newEngine} disabled={busy} ariaLabel={t('agentSettings.createEngine')} options={ENGINES.map((engine) => ({ value: engine.id, label: engine.label }))} onChange={setNewEngine} />
            </label>
            <label>
              {t('agentSettings.contextWindow')}
              <SettingsSelect value={newContextWindow} disabled={busy} ariaLabel={t('agentSettings.contextWindow')} options={[{ value: 262144, label: '256K' }, { value: 524288, label: '512K' }, { value: 1000000, label: '1M' }]} onChange={(next) => setNewContextWindow(Number(next))} />
            </label>
            <label>{t('agentSettings.createRules')}<textarea rows={4} value={newRules} onChange={(e) => setNewRules(e.target.value)} disabled={busy} /></label>
            <AgentPolicyFields
              value={newPolicy}
              onChange={setNewPolicy}
              workspaces={workspaces}
              disabled={busy}
              authHeaders={authHeaders}
              onUnauthorized={onUnauthorized}
              onWorkspacesChange={setWorkspaces}
            />
            {createErr ? <pre className="error">{createErr}</pre> : null}
            <div className="modal-actions">
              <button type="button" disabled={busy} onClick={() => setCreateOpen(false)}>{t('agentSettings.createCancel')}</button>
              <button type="submit" disabled={busy}>{busy ? t('agentSettings.createBusy') : t('agentSettings.createSubmit')}</button>
            </div>
          </form>
        </div>
      )}

      {copyOpen && selected && (
        <div className="modal-mask" onClick={() => !busy && setCopyOpen(false)}>
          <form className="modal-card ma-settings" onClick={(e) => e.stopPropagation()} onSubmit={copyAgent}>
            <h2>{t('agentSettings.copyTitle')}</h2>
            <p className="muted" style={{ margin: '0 0 8px' }}>{t('agentSettings.copyHintColor')}</p>
            <AvatarPicker
              color={copyJellyColor}
              onColorChange={setCopyJellyColor}
              packId={copyAvatarPack.id}
              packVersion={copyAvatarPack.version}
              onPackChange={(id, version) => setCopyAvatarPack({ id, version })}
              authHeaders={authHeaders}
              disabled={busy}
              label={t('agentSettings.jellyColor')}
              previewSize={56}
            />
            <label>
              {t('agentSettings.copyName')}
              <input value={copyName} onChange={(e) => setCopyName(e.target.value)} disabled={busy} autoFocus />
            </label>
            <p className="muted">{t('agentSettings.copyHint')}</p>
            <div className="modal-actions">
              <button type="button" disabled={busy} onClick={() => setCopyOpen(false)}>{t('agentSettings.cancel')}</button>
              <button type="submit" disabled={busy || !copyName.trim()}>{busy ? t('agentSettings.copyBusy') : t('agentSettings.copySubmit')}</button>
            </div>
          </form>
        </div>
      )}

      {settingsOpen && selected && (
        <div className="modal-mask employee-settings-mask" onClick={() => {
          if (busy) return
          setSettingsOpen(false)
          loadAgents(selected.id)
        }}>
          <div
            className="modal-card ma-settings ma-settings-wide ma-settings-modern"
            onClick={(e) => e.stopPropagation()}
          >
            <header className="ma-settings-head">
              <div>
                <h2>{t('agentSettings.title')}</h2>
                <p className="ma-settings-sub">{t('agentSettings.subtitle', { name: selected.name })}</p>
              </div>
              <button
                type="button"
                className="ma-settings-close"
                disabled={busy}
                aria-label={t('agentSettings.close')}
                onClick={() => { setSettingsOpen(false); loadAgents(selected.id) }}
              >
                ×
              </button>
            </header>
            <div className="ma-settings-tabs" role="tablist">
              <button type="button" className={settingsTab === 'basic' ? 'active' : ''} onClick={() => setSettingsTab('basic')}>{t('agentSettings.tab.basic')}</button>
              <button type="button" className={settingsTab === 'approval' ? 'active' : ''} onClick={() => setSettingsTab('approval')}>{t('agentSettings.tab.approval')}</button>
              <button type="button" className={settingsTab === 'skills' ? 'active' : ''} onClick={() => setSettingsTab('skills')}>{t('agentSettings.tab.skills')}</button>
              <button type="button" className={settingsTab === 'mcp' ? 'active' : ''} onClick={() => setSettingsTab('mcp')}>{t('agentSettings.tab.mcp')}</button>
              <button
                type="button"
                className={settingsTab === 'legacy' ? 'active' : ''}
                onClick={() => { setSettingsTab('legacy'); loadLegacyMounts(selected.id) }}
              >
                {t('agentSettings.tab.legacy')}
              </button>
            </div>
            {settingsTab === 'basic' ? (
              <form className="ma-settings-form" onSubmit={(e) => { e.preventDefault(); saveRules() }}>
                <section className="ma-settings-section">
                  <AvatarPicker
                    color={jellyColorDraft}
                    onColorChange={setJellyColorDraft}
                    packId={avatarPackDraft.id}
                    packVersion={avatarPackDraft.version}
                    onPackChange={(id, version) => setAvatarPackDraft({ id, version })}
                    authHeaders={authHeaders}
                    disabled={busy}
                    label={t('agentSettings.jellyColor')}
                    previewSize={64}
                  />
                  <div className="ma-settings-grid">
                    <label>
                      {t('agentSettings.name')}
                      <input value={renameDraft} onChange={(e) => setRenameDraft(e.target.value)} disabled={busy} />
                    </label>
                    <label>
                      {t('agentSettings.jobRole')}
                      <SettingsSelect
                        value={jobRoleDraft}
                        disabled={busy}
                        ariaLabel={t('agentSettings.jobRole')}
                        options={[{ value: '', label: t('agentSettings.jobRoleNone') }, ...JOB_ROLES.map((role) => ({ value: role.value, label: t(`agentSettings.role.${role.key}`) }))]}
                        onChange={setJobRoleDraft}
                      />
                    </label>
                    <label>{t('agentSettings.preferredWorkDir')}<input value={preferredWorkDirDraft} onChange={(e) => setPreferredWorkDirDraft(e.target.value)} placeholder="/path/to/project" disabled={busy} /><small>{t('agentSettings.preferredWorkDirHint')}</small></label>
                    <label>
                      {t('agentSettings.contextWindow')}
                      <SettingsSelect value={contextWindowDraft} disabled={busy} ariaLabel={t('agentSettings.contextWindow')} options={[{ value: 262144, label: '256K' }, { value: 524288, label: '512K' }, { value: 1000000, label: '1M' }]} onChange={(next) => setContextWindowDraft(Number(next))} />
                    </label>
                    <label>
                      {t('agentSettings.model')}
                      <SettingsSelect
                        value={modelPick}
                        disabled={busy || modelCatalogLoading}
                        ariaLabel={t('agentSettings.model')}
                        options={[
                          { value: '', label: t('agentSettings.modelDefault') },
                          ...(modelCatalog.items || []).map((item) => ({ value: item.id, label: compactModelOptionLabel(item) })),
                          ...((modelCatalog.allow_custom !== false) ? [{ value: '__custom__', label: t('agentSettings.modelCustom') }] : []),
                        ]}
                        onChange={(v) => {
                          setModelPick(v)
                          if (v === '__custom__') return
                          setModelDraft(v)
                        }}
                      />
                    </label>
                    {modelPick === '__custom__' ? (
                      <label>
                        {t('agentSettings.modelCustomId')}
                        <input
                          value={modelDraft}
                          onChange={(e) => setModelDraft(e.target.value)}
                          disabled={busy}
                          placeholder={t('agentSettings.modelCustomPh')}
                          spellCheck={false}
                        />
                      </label>
                    ) : null}
                  </div>
                  {modelCatalog.detail ? (
                    <p className="ma-settings-tip" style={{ marginTop: 8 }}>{modelCatalog.detail}</p>
                  ) : null}
                </section>
                <section className="ma-settings-section">
                  <div className="ma-settings-section-label">
                    <span>{t('agentSettings.systemPrompt')}</span>
                  </div>
                  <div className="ma-settings-prompt">
                    <textarea
                      rows={9}
                      value={rulesDraft}
                      onChange={(e) => setRulesDraft(e.target.value)}
                      disabled={busy}
                      placeholder={t('agentSettings.systemPromptPh')}
                      spellCheck={false}
                    />
                  </div>
                </section>
                <AgentPolicyFields
                  value={policyDraft}
                  onChange={setPolicyDraft}
                  workspaces={workspaces}
                  disabled={busy}
                  authHeaders={authHeaders}
                  onUnauthorized={onUnauthorized}
                  onWorkspacesChange={setWorkspaces}
                />
                <div className="modal-actions">
                  <button type="button" disabled={busy} onClick={() => setSettingsOpen(false)}>{t('agentSettings.cancel')}</button>
                  <button type="submit" disabled={busy}>{busy ? t('agentSettings.saving') : t('agentSettings.save')}</button>
                </div>
              </form>
            ) : settingsTab === 'approval' ? (
              <div className="ma-approval-settings-panel">
                <CapsuleToggle
                  label={t('agentSettings.approveAll')}
                  hint={t('agentSettings.approveAllHint')}
                  checked={approveAllOn}
                  disabled={approveAllSaving || workflowBusy}
                  onChange={toggleApproveAll}
                />
                <CapsuleToggle
                  label={t('agentSettings.autoReview')}
                  hint={
                    jevReady
                      ? t('agentSettings.autoReviewHint')
                      : t('agentSettings.autoReviewNeedJev', { hint: jevHint || 'Settings · JEV' })
                  }
                  checked={autoOn}
                  disabled={autoSaving || approveAllOn || workflowBusy || !jevReady}
                  onChange={toggleAuto}
                />
                <div className="modal-actions">
                  <button type="button" disabled={autoSaving || approveAllSaving} onClick={() => setSettingsOpen(false)}>{t('agentSettings.close')}</button>
                </div>
              </div>
            ) : settingsTab === 'skills' ? (
              <>
                <AgentSkillsPanel
                  agentId={selected.id}
                  authHeaders={authHeaders}
                  onUnauthorized={onUnauthorized}
                  activeTab={skillsSubTab}
                  onTabChange={setSkillsSubTab}
                  disabled={busy}
                />
                <div className="modal-actions">
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => {
                      setSettingsOpen(false)
                      loadAgents(selected.id)
                    }}
                  >
                    {t('agentSettings.close')}
                  </button>
                </div>
              </>
            ) : settingsTab === 'mcp' ? (
              <AgentMCPPanel key={selected.id} agentId={selected.id} authHeaders={authHeaders} onUnauthorized={onUnauthorized} />
            ) : (
              <div className="lm-mounts-panel">
                <p className="ma-settings-tip">{t('agentSettings.legacyTip')}</p>
                {legacyMounts.length === 0 ? (
                  <p className="empty">{t('agentSettings.legacyEmpty')}</p>
                ) : (
                  <ul className="lm-mount-list">
                    {legacyMounts.map((m) => (
                      <li key={m.id} className="lm-mount-item">
                        <JellyAvatar
                          className="lm-mount-avatar"
                          color={resolveJellyColor({ id: m.source_agent_id || m.legacy_memory_id || m.id })}
                          size={28}
                          state="idle"
                        />
                        <div>
                          <strong>{m.source_agent_name}</strong>
                          <span>{m.source_job_title || t('agentSettings.digitalEmployee')}</span>
                        </div>
                      </li>
                    ))}
                  </ul>
                )}
                <div className="modal-actions">
                  <button type="button" className="ghost" disabled={busy} onClick={() => loadLegacyMounts(selected.id)}>{t('agentSettings.refresh')}</button>
                  <button type="button" disabled={busy} onClick={() => setSettingsOpen(false)}>{t('agentSettings.close')}</button>
                </div>
              </div>
            )}
          </div>
        </div>
      )}

      <DismissAgentModal
        open={!!dismissTarget}
        agents={dismissTarget ? [{ id: dismissTarget.id, name: dismissTarget.name }] : []}
        authHeaders={authHeaders}
        onUnauthorized={onUnauthorized}
        onClose={() => setDismissTarget(null)}
        onDone={(ids) => {
          ids.forEach((id) => clearAgentSession(id))
          loadAgents(0)
        }}
      />

      <ChatLightbox
        src={lightboxSrc}
        images={lightboxImages}
        onNavigate={navigateLightbox}
        onClose={closeLightbox}
        onEdit={lightboxPendingId ? () => { setAnnotationTargetId(lightboxPendingId); closeLightbox() } : null}
        editDisabled={lightboxPendingId ? !canEditPendingImage(pendingImages.find((item) => item.localId === lightboxPendingId)).ok || attachBusy : false}
        editTitle={lightboxPendingId ? canEditPendingImage(pendingImages.find((item) => item.localId === lightboxPendingId)).reason : ''}
      />
      {annotationTargetId && (() => {
        const item = pendingImages.find((pending) => pending.localId === annotationTargetId)
        if (!item) return null
        return (
          <ImageAnnotationEditor
            sourceFile={item.file}
            sourceUrl={item.previewUrl}
            onCancel={() => setAnnotationTargetId('')}
            onSave={saveAnnotatedImage}
            onError={(message) => patchAgentSession(selectedId, { error: message })}
          />
        )
      })()}
    </section>
  )
}

function policyFromAgent(a) {
  if (!a) return emptyPolicy()
  const cron = a.schedule_cron || ''
  const preset = SCHEDULE_PRESETS.find((p) => p.cron && p.cron === cron)?.id || ''
  const ws = a.workspace_path || ''
  return {
    allow_write: a.allow_write !== false,
    allow_network: a.allow_network !== false,
    allow_rm: !!a.allow_rm,
    workspace_bound: !!ws,
    workspace_path: ws,
    schedule_enabled: !!a.schedule_enabled,
    schedule_cron: cron,
    schedule_label: a.schedule_label || '',
    schedule_preset: preset,
  }
}

/** Permissions / workspace / schedule form block */
function AgentPolicyFields({ value, onChange, workspaces, disabled, authHeaders, onUnauthorized, onWorkspacesChange }) {
  const { t } = useLocale()
  const v = value || emptyPolicy()
  const [pickingDir, setPickingDir] = useState(false)
  const [pickErr, setPickErr] = useState('')
  function patch(p) {
    onChange({ ...v, ...p })
  }
  /** Open the native macOS folder picker */
  async function pickDirectoryNative() {
    if (disabled || pickingDir || !authHeaders) return
    setPickingDir(true)
    setPickErr('')
    try {
      const res = await fetch(`${API}/admin/pick-directory`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ prompt: t('agentSettings.pickPrompt') }),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) {
        setPickErr(d.error || t('agentSettings.pickFail'))
        return
      }
      if (d.cancelled) return
      const path = String(d.path || '').trim()
      if (!path) {
        setPickErr(t('agentSettings.pickEmpty'))
        return
      }
      patch({ workspace_path: path })
      try {
        const wr = await fetch(`${API}/workspaces`)
        const wd = await wr.json().catch(() => ({}))
        if (Array.isArray(wd.items)) onWorkspacesChange?.(wd.items)
      } catch { /* ignore */ }
    } catch (e) {
      setPickErr(String(e.message || e) || t('agentSettings.pickError'))
    } finally {
      setPickingDir(false)
    }
  }
  return (
    <div className="ma-policy">
      <section className="ma-settings-section">
        <h3 className="ma-policy-title">{t('agentSettings.permissions')}</h3>
        <CapsuleToggle label={t('agentSettings.allowWrite')} checked={!!v.allow_write} disabled={disabled} onChange={(c) => patch({ allow_write: c })} />
        <CapsuleToggle label={t('agentSettings.allowNetwork')} checked={!!v.allow_network} disabled={disabled} onChange={(c) => patch({ allow_network: c })} />
        <CapsuleToggle label={t('agentSettings.allowRm')} checked={!!v.allow_rm} disabled={disabled} onChange={(c) => patch({ allow_rm: c })} />
        <p className="ma-settings-tip">{t('agentSettings.browserTip')}</p>
      </section>

      <section className="ma-settings-section">
        <h3 className="ma-policy-title">{t('agentSettings.workspace')}</h3>
        <CapsuleToggle
          label={t('agentSettings.workspaceBound')}
          hint={t('agentSettings.workspaceBoundHint')}
          checked={!!v.workspace_bound}
          disabled={disabled}
          onChange={(c) => patch({ workspace_bound: c, workspace_path: c ? v.workspace_path : '' })}
        />
        {v.workspace_bound && (
          <div className="ma-policy-sub">
            <div className="ma-ws-pick-row">
              <button
                type="button"
                className="ghost"
                disabled={disabled || pickingDir || !authHeaders}
                onClick={pickDirectoryNative}
                title={t('agentSettings.browseTitle')}
              >
                {pickingDir ? t('agentSettings.browsing') : t('agentSettings.browseDir')}
              </button>
              <span className="ma-ws-pick-hint">{t('agentSettings.macPicker')}</span>
            </div>
            {pickErr ? <p className="ma-ws-pick-err">{pickErr}</p> : null}
            <label>
              {t('agentSettings.authorizedDirs')}
              <SettingsSelect
                value={workspaces.some((w) => w.path === v.workspace_path) ? v.workspace_path : ''}
                disabled={disabled}
                ariaLabel={t('agentSettings.authorizedDirs')}
                options={[
                  { value: '', label: t('agentSettings.selectPlease') },
                  ...(workspaces || []).map((workspace) => ({ value: workspace.path, label: workspace.name || workspace.path })),
                ]}
                onChange={(next) => patch({ workspace_path: next })}
              />
            </label>
            <label>
              {t('agentSettings.absPath')}
              <input
                value={v.workspace_path || ''}
                disabled={disabled}
                placeholder="/Users/.../project"
                onChange={(e) => patch({ workspace_path: e.target.value })}
              />
            </label>
          </div>
        )}
      </section>

      <section className="ma-settings-section">
        <CapsuleToggle
          label={t('agentSettings.schedule')}
          checked={!!v.schedule_enabled}
          disabled={disabled}
          onChange={(c) => patch({ schedule_enabled: c })}
        />
        {v.schedule_enabled && (
          <div className="ma-policy-sub ma-schedule">
            <label>
              {t('agentSettings.schedulePreset')}
              <SettingsSelect
                value={v.schedule_preset || ''}
                disabled={disabled}
                ariaLabel={t('agentSettings.schedulePreset')}
                options={SCHEDULE_PRESETS.map((preset) => ({ value: preset.id, label: t(`agentSettings.preset.${preset.labelKey}`) }))}
                onChange={(id) => {
                  const p = SCHEDULE_PRESETS.find((x) => x.id === id)
                  const label = p ? t(`agentSettings.preset.${p.labelKey}`) : ''
                  patch({
                    schedule_preset: id,
                    schedule_cron: p?.cron || v.schedule_cron,
                    schedule_label: id ? label : v.schedule_label,
                  })
                }}
              />
            </label>
            <label>
              {t('agentSettings.cron')}
              <input
                value={v.schedule_cron || ''}
                disabled={disabled}
                placeholder="0 9 * * 1-5"
                onChange={(e) => patch({ schedule_cron: e.target.value, schedule_preset: '' })}
              />
            </label>
            <label>
              {t('agentSettings.scheduleName')}
              <input
                value={v.schedule_label || ''}
                disabled={disabled}
                placeholder={t('agentSettings.scheduleNamePh')}
                onChange={(e) => patch({ schedule_label: e.target.value })}
              />
            </label>
          </div>
        )}
      </section>
    </div>
  )
}

function CapsuleToggle({ label, checked, disabled, onChange, hint }) {
  return (
    <div className={`ma-capsule-row ${disabled ? 'disabled' : ''}`}>
      <div className="ma-capsule-text">
        <span className="ma-capsule-label">{label}</span>
        {hint && <p className="ma-capsule-hint">{hint}</p>}
      </div>
      <label className={`auto-switch ma-capsule ${disabled ? 'busy' : ''}`}>
        <input type="checkbox" checked={!!checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
        <span className="slider" />
      </label>
    </div>
  )
}

/** 全局授权浮层:面板隐藏/已退到对话页时仍可裁决 */
export function ManagedAgentPermOverlay({ authHeaders, onUnauthorized }) {
  const [, setVer] = useState(0)
  const [busy, setBusy] = useState(false)
  useEffect(() => subscribeAgentSessions(() => setVer((v) => v + 1)), [])
  useEffect(() => {
    const t = setInterval(() => setVer((v) => v + 1), 1000)
    return () => clearInterval(t)
  }, [])
  const pending = allPendingPerms()
  if (pending.length === 0) return null
  const p = pending[0]

  async function decide(behavior) {
    if (busy) return
    setBusy(true)
    try {
      const res = await fetch(`${API}/permissions/decide`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ request_id: p.request_id, behavior }),
      })
      if (res.status === 401) onUnauthorized?.()
    } finally {
      patchAgentSession(p.agentId, {
        permQueue: (getAgentSession(p.agentId).permQueue || []).filter((x) => x.request_id !== p.request_id),
      })
      setBusy(false)
    }
  }

  return (
    <div className="ma-perm-overlay">
      <div className="ma-perm-overlay-card">
        <div className="perm-title">🔐 数字员工 #{p.agentId} 申请授权 · 剩余 {remainSec(p)}s</div>
        <PermCard p={p} more={pending.length - 1} busy={busy} onDecide={(_, b) => decide(b)} />
      </div>
    </div>
  )
}

function PermCard({ p, more, busy, onDecide }) {
  const trust = p?.tool_name === 'WorkspaceTrust'
  return (
    <div className="perm-card">
      <div className="perm-title">
        {trust ? '需要确认是否信任该工作区' : '🔐 申请使用工具,需要你授权'}
        <span className={`perm-count ${remainSec(p) <= 10 ? 'urgent' : ''}`}>剩余 {remainSec(p)}s</span>
      </div>
      {p.note && <div className="perm-note">{p.note}</div>}
      <div className="perm-tool">{p.tool_name}</div>
      <CmdBlock content={p.summary} risk={p.risk} meaning={p.meaning} decision="ask" startExpanded />
      {more > 0 && <div className="perm-more">+{more} 条排队中</div>}
      <div className="perm-actions">
        <button type="button" className="deny" onClick={() => onDecide(p.request_id, 'deny')}>拒绝</button>
        {trust ? (
          <button type="button" className="allow" onClick={() => onDecide(p.request_id, 'allow')} disabled={busy}>信任并继续</button>
        ) : (
          <>
            <button type="button" className="allow" onClick={() => onDecide(p.request_id, 'allow')} disabled={busy}>本次允许</button>
            <button type="button" className="allow" onClick={() => onDecide(p.request_id, 'allow_session')} disabled={busy}>本次会话允许</button>
          </>
        )}
      </div>
      <div className="perm-hint">{trust
        ? '同意后才会带 --trust 启动 Cursor Agent。拒绝或超时都不会执行。'
        : 'Hard Deny 不可绕过。会话允许仅匹配规范化命令签名。超时自动拒绝。'}</div>
    </div>
  )
}

function commandPreview(content, max = 72) {
  const oneLine = String(content || '').replace(/\s+/g, ' ').trim()
  return oneLine.length > max ? `${oneLine.slice(0, max)}…` : oneLine
}

/** 聊天记录只随消息/运行态更新；输入框逐字变化不再重建整段历史 DOM。 */
const ChatTranscriptRows = memo(function ChatTranscriptRows({
  chatLog, loading, selected, selectedId, authHeaders, onOpenImage, onRestoreMessage, restoredMessageKeys, leaderMode = false, onOpenTaskConversation,
}) {
  const { locale } = useLocale()
  const previousLogRef = useRef(chatLog)
  const commandNodesRef = useRef(new Map())
  useLayoutEffect(() => {
    const entering = getEnteringLiveCommandKeys(previousLogRef.current, chatLog, loading)
    previousLogRef.current = chatLog
    if (!entering.length || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
    entering.forEach((key, i) => {
      commandNodesRef.current.get(key)?.animate(
        [{ opacity: 0, transform: 'translateY(12px)' }, { opacity: .95, transform: 'translateY(0)' }],
        { duration: 220, delay: Math.min(i, 5) * 36, easing: 'cubic-bezier(.2,.8,.2,1)', fill: 'backwards' },
      )
    })
  }, [chatLog, loading])
  const interruptedKeys = interruptedUserMessageKeys(chatLog)
  return buildChatDisplayRows(chatLog, loading, { locale }).filter((row) => (
    !leaderMode || row.kind === 'time' || (row.kind !== 'process' && ['user', 'assistant', 'system', 'status'].includes(row.m?.role))
  )).map((row) => (
    row.kind === 'time' ? (
      <div
        className="ma-chat-time-divider"
        key={`${selectedId}-${row.key}`}
        role="separator"
        aria-label={`时间 ${row.label}`}
      >
        <span aria-hidden="true" />
        <time dateTime={new Date(row.time).toISOString()}>{row.label}</time>
        <span aria-hidden="true" />
      </div>
    ) : row.kind === 'process' ? (
      <ProcessFold
        key={`${selectedId}-${row.key}`}
        commands={row.cmds}
        summary={row.summary}
        live={row.live}
        selectedId={selectedId}
        authHeaders={authHeaders}
      />
    ) : (
      <div
        key={`${selectedId}-${row.key}`}
        ref={row.live ? (node) => {
          if (node) commandNodesRef.current.set(row.key, node)
          else commandNodesRef.current.delete(row.key)
        } : undefined}
		className={`msg ${row.m.role} ${row.m.decision === 'deny' ? 'cmd-denied' : ''} ${row.m.role === 'assistant' && !leaderMode ? 'ma-flat' : ''} ${row.m.historyEntering ? 'ma-history-enter' : ''} ${leaderMode && row.m.leaderFresh ? 'ma-leader-fresh' : ''} ${leaderMode && row.m.leaderStage === 'pending' ? 'ma-leader-pending' : ''}`}
      >
        <div className="msg-label">
          <span>
            {(row.m.role === 'assistant' || row.m.role === 'invoke_quote') && (
              <JellyAvatar
                className="ma-msg-jelly"
                color={resolveJellyColor(selected)}
                packId={selected.avatar_pack_id}
                packVersion={selected.avatar_pack_version}
                size={16}
                state={jellyStateFromAgent(selected)}
              />
            )}
            {row.m.role === 'user' ? '你'
              : row.m.role === 'auto' ? '自动审核'
                : row.m.role === 'system' ? '系统'
                  : row.m.role === 'status' ? '状态'
                    : row.m.role === 'command'
                      ? (row.m.decision === 'deny' ? '已拒绝命令' : '已执行命令')
                      : row.m.role === 'invoke_quote' ? `引用 · ${row.m.calleeName || '同事'}`
                        : row.m.role === 'invoke_divider' ? '调用记录'
                          : selected.name}
          </span>
          {row.m.role === 'command' && row.m.decidedBy && (
            <span className="cmd-by">{byLabel(row.m.decidedBy)}</span>
          )}
          {row.m.role === 'assistant' && (row.m.content || '').trim() && (
            <CopyTextButton text={row.m.content} />
          )}
          {row.m.replySec > 0 && <span className="reply-sec">{fmtSec(row.m.replySec)}</span>}
        </div>
        {row.m.role === 'auto' ? (
          <div className="auto-trace">{row.m.note || 'AI 已自动放行'} <code>{row.m.content}</code></div>
        ) : row.m.role === 'command' ? (
          <div className="ma-timeline-item ma-timeline-cmd">
            <span className="ma-tl-mark" aria-hidden="true">·</span>
            <div className="ma-tl-body">
              <CmdBlock
                content={row.m.content}
                decision={row.m.decision}
                risk={row.m.risk}
                meaning={row.m.meaning}
                note={row.m.note}
                live={row.live}
              />
            </div>
          </div>
        ) : row.m.role === 'system' ? (
          leaderMode ? <div className="ma-timeline-assistant"><AgentMarkdown content={row.m.content || ''} agentId={selected.id} authHeaders={authHeaders} /></div>
            : <div className="ma-system-note">{row.m.content}</div>
        ) : row.m.role === 'status' ? (
          leaderMode ? <div className="ma-timeline-assistant"><AgentMarkdown content={row.m.content || ''} agentId={selected.id} authHeaders={authHeaders} /></div>
            : <div className="ma-status-snap"><pre>{row.m.content}</pre></div>
        ) : row.m.role === 'invoke_quote' ? (
          <details className="ma-quote" open={false}>
            <summary>{row.m.calleeName || '同事'} 的结果</summary>
            <AgentMarkdown content={row.m.content || ''} agentId={selected.id} authHeaders={authHeaders} />
            {leaderMode && row.m.leaderActionId ? (
              <LeaderConfirmationCard actionId={row.m.leaderActionId} authHeaders={authHeaders} />
            ) : null}
          </details>
        ) : row.m.role === 'invoke_divider' ? (
          <div className="ma-divider-msg">{row.m.content}</div>
        ) : row.m.role === 'assistant' ? (
          <div className="ma-timeline-assistant">
            {!leaderMode && row.process ? (
              <ProcessFold
                commands={row.process.cmds}
                summary={row.process.summary}
                live={row.process.live}
                selectedId={selectedId}
                authHeaders={authHeaders}
              />
            ) : null}
            <AgentMarkdown content={row.m.content || ''} agentId={selected.id} authHeaders={authHeaders} />
            {leaderMode && row.m.leaderActionId ? (
              <LeaderConfirmationCard actionId={row.m.leaderActionId} authHeaders={authHeaders} />
            ) : null}
            {leaderMode && row.m.leaderTaskConversationId > 0 && row.m.leaderTaskAgentId > 0 && (
              <button type="button" className="ma-leader-task-link" onClick={() => onOpenTaskConversation?.(row.m.leaderTaskAgentId, row.m.leaderTaskConversationId)}>
                查看原对话 ↗
              </button>
            )}
            {leaderMode && import.meta.env.DEV && row.m.leaderRequestId ? (
              <LeaderRequestDiagnosticButton requestId={row.m.leaderRequestId} authHeaders={authHeaders} />
            ) : null}
            {(row.m.attachments || []).length > 0 && (
              <ChatMessageImages attachments={row.m.attachments} onOpen={onOpenImage} />
            )}
          </div>
        ) : (
          <>
            {(row.m.attachments || []).length > 0 && (
              <ChatMessageImages attachments={row.m.attachments} onOpen={onOpenImage} stacked />
            )}
            {row.m.content ? <div className="msg-body"><StaticHtml html={escapeHtml(row.m.content)} /></div> : null}
            {interruptedKeys.has(row.key) && (
              <button
                type="button"
                className="msg-restore-draft"
                disabled={restoredMessageKeys.has(row.key)}
                aria-label={restoredMessageKeys.has(row.key) ? '已恢复到输入框' : '恢复到输入框'}
                title={restoredMessageKeys.has(row.key) ? '已恢复到输入框' : '恢复到输入框'}
                onClick={() => onRestoreMessage(row.m, row.key)}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="M9 7H5V3" />
                  <path d="M5.6 7.3A8 8 0 1 1 4.2 15" />
                </svg>
              </button>
            )}
          </>
        )}
      </div>
    )
  ))
}, sameChatTranscriptProps)

/** 诊断入口只在开发构建显示；按请求读取持久阶段，不展示原始工具入参。 */
function LeaderRequestDiagnosticButton({ requestId, authHeaders }) {
  const [open, setOpen] = useState(false)
  const [revision, setRevision] = useState(0)
  const [diagnostics, setDiagnostics] = useState(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (!open) return undefined
    const controller = new AbortController()
    fetch(`${API}/admin/leader/requests/${encodeURIComponent(requestId)}?diagnostics=1`, {
      headers: authHeaders(), signal: controller.signal,
    })
      .then(async (res) => {
        const data = await res.json()
        if (!res.ok) throw new Error(data.error || `诊断读取失败 (${res.status})`)
        return data
      })
      .then((data) => { if (!controller.signal.aborted) setDiagnostics(data) })
      .catch((err) => { if (!controller.signal.aborted) setError(err.message) })
      .finally(() => { if (!controller.signal.aborted) setBusy(false) })
    return () => controller.abort()
  }, [open, revision, requestId, authHeaders])
  useEffect(() => {
    if (!open) return undefined
    const closeOnEscape = (event) => { if (event.key === 'Escape') setOpen(false) }
    document.addEventListener('keydown', closeOnEscape)
    return () => document.removeEventListener('keydown', closeOnEscape)
  }, [open])
  const openDiagnostic = () => { setDiagnostics(null); setError(''); setBusy(true); setOpen(true) }
  const refreshDiagnostic = () => { setError(''); setBusy(true); setRevision((value) => value + 1) }
  return <>
    <button type="button" className="ma-leader-diagnostic-trigger" onClick={openDiagnostic}>诊断</button>
    {open && createPortal(
      <div className="ma-leader-diagnostic-overlay" onMouseDown={(event) => { if (event.target === event.currentTarget) setOpen(false) }}>
        <section className="ma-leader-diagnostic-dialog" role="dialog" aria-modal="true" aria-label="Leader 请求诊断">
          <header><strong>请求诊断</strong><button type="button" onClick={() => setOpen(false)} aria-label="关闭诊断">×</button></header>
          <p className="ma-leader-diagnostic-id">请求 ID：{requestId}</p>
          {diagnostics && <>
            <dl>
              <div><dt>请求状态</dt><dd>{diagnostics.state || '未知'}</dd></div>
              <div><dt>用户回复</dt><dd>{diagnostics.reply_status || '未知'}</dd></div>
              <div><dt>当前／失败节点</dt><dd>{diagnostics.current_node || '未知'}</dd></div>
              {diagnostics.action_status && <div><dt>调度动作</dt><dd>{diagnostics.action_status}</dd></div>}
              {diagnostics.task_status && <div><dt>任务状态</dt><dd>{diagnostics.task_status}</dd></div>}
            </dl>
            {diagnostics.failure && <p className="ma-leader-diagnostic-failure" role="alert">失败原因：{diagnostics.failure}</p>}
            <h4>工具节点</h4>
            {diagnostics.tools?.length ? <ol>{diagnostics.tools.map((tool, index) => (
              <li key={`${index}-${tool.name}`}><span>{tool.name}</span><span>{tool.status} · {tool.duration_ms}ms</span></li>
            ))}</ol> : <p>暂无工具调用记录</p>}
            {diagnostics.tools_truncated && <p>仅显示前 40 条记录</p>}
          </>}
          {busy && <p role="status">正在读取诊断…</p>}
          {error && <p className="ma-leader-diagnostic-failure" role="alert">{error}</p>}
          <footer><button type="button" onClick={refreshDiagnostic} disabled={busy}>刷新</button></footer>
        </section>
      </div>, document.body,
    )}
  </>
}

function LeaderConfirmationCard({ actionId, authHeaders }) {
  const [card, setCard] = useState(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => {
    let active = true
    fetch(`${API}/admin/leader/confirmations/${encodeURIComponent(actionId)}`, { headers: authHeaders() })
      .then(async (res) => { if (!res.ok) throw new Error('确认请求不可用'); return res.json() })
      .then((data) => { if (active) setCard(data) })
      .catch((err) => { if (active) setError(err.message) })
    return () => { active = false }
  }, [actionId, authHeaders])

  async function decide(approve) {
    if (busy || card?.status !== 'pending') return
    setBusy(true)
    setError('')
    try {
      const res = await fetch(`${API}/admin/leader/confirmations/${encodeURIComponent(actionId)}/decision`, {
        method: 'POST', headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ decision: approve ? 'approve' : 'reject' }),
      })
      const data = await res.json()
      if (data.id) setCard(data)
      if (!res.ok && !data.id) throw new Error(data.error || '操作失败')
    } catch (err) { setError(err.message) }
    finally { setBusy(false) }
  }

  return <div className="ma-leader-confirm" role="group" aria-label="Leader 操作确认">
    <span className="ma-leader-confirm-title">操作确认 · {card?.action || '读取中'}</span>
    <p>{card?.summary || '正在核对当前状态…'}</p>
    {card?.status === 'pending' ? <div className="ma-leader-confirm-actions">
      <button type="button" disabled={busy} onClick={() => decide(false)}>拒绝</button>
      <button type="button" disabled={busy} onClick={() => decide(true)}>确认执行</button>
    </div> : <small role={card?.status === 'uncertain' ? 'alert' : undefined}>{card?.status === 'uncertain' ? `结果待核验：${card.error || '请核对目标状态，勿重复执行'}` : (card?.result || card?.error || (card?.status ? `状态：${card.status}` : ''))}</small>}
    {error && <small role="alert">{error}</small>}
  </div>
}

/** 命令框：运行中展开；回合结束后自动折叠（仍可点开）。审批卡用 startExpanded。 */
function CmdBlock({ content, risk, meaning, decision, note, startExpanded = false, live = false }) {
  const r = risk || (decision === 'deny' ? 'high' : 'mid')
  const riskText = ({ low: '无害', mid: '需注意', high: '高风险' })[r] || '需注意'
  const [open, setOpen] = useState(!!startExpanded || !!live)
  useEffect(() => {
    if (live) setOpen(true)
    else if (!startExpanded) setOpen(false)
  }, [live, startExpanded])
  if (!open) {
    return (
      <button
        type="button"
        className={`cmd-block cmd-block-collapsed risk-${r} ${decision === 'deny' ? 'denied' : ''}`}
        onClick={() => setOpen(true)}
        aria-expanded={false}
        title="点击展开命令"
      >
        <span className="cmd-fold-tri" aria-hidden="true">▶</span>
        <code className="cmd-preview">{commandPreview(content)}</code>
        <span className="cmd-risk-dot">{riskText}</span>
      </button>
    )
  }
  return (
    <div className={`cmd-block risk-${r} ${decision === 'deny' ? 'denied' : ''}`}>
      <button type="button" className="cmd-fold-head" onClick={() => setOpen(false)} aria-expanded={true} title="点击折叠">
        <span className="cmd-fold-tri" aria-hidden="true">▼</span>
        <span className="cmd-fold-hint">命令</span>
      </button>
      <div className="cmd-block-main">
        <code>{content}</code>
        <CopyTextButton text={content} className="cmd-copy" />
      </div>
      {note ? <pre className="ma-tl-out">{note}</pre> : null}
      {(meaning || risk) && (
        <div className="cmd-meaning-bar">
          <span className="cmd-risk-dot">{riskText}</span>
          <span>{meaning || `风险等级：${riskText}`}</span>
        </div>
      )}
    </div>
  )
}

function dedupPerm(list) {
  const seen = new Set()
  return list.filter((p) => (seen.has(p.request_id) ? false : (seen.add(p.request_id), true)))
}

function remainSec(p) {
  if (!p?.deadline) return 999
  const ms = new Date(p.deadline).getTime()
  if (!Number.isFinite(ms)) return 999
  return Math.max(0, Math.floor((ms - Date.now()) / 1000))
}

function byLabel(by) {
  return ({ user: '人工审批', ai: 'AI 审批', system: '系统自动', timeout: '超时拒绝', disconnect: '断连拒绝', codex: 'Codex' })[by] || by
}

/** 一键复制纯文本 */
async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text || '')
  } catch {
    const ta = document.createElement('textarea')
    ta.value = text || ''
    document.body.appendChild(ta)
    ta.select()
    document.execCommand('copy')
    ta.remove()
  }
}

/** 复制按钮：成功后短暂显示「已复制」 */
function CopyTextButton({ text, className = 'ma-copy-btn' }) {
  const [copied, setCopied] = useState(false)
  async function onCopy() {
    await copyText(text)
    setCopied(true)
    window.setTimeout(() => setCopied(false), 1600)
  }
  return (
    <button
      type="button"
      className={`${className}${copied ? ' is-copied' : ''}`}
      onClick={onCopy}
      title={copied ? '已复制' : '复制回复'}
    >
      {copied ? '已复制' : '复制'}
    </button>
  )
}

/** 思考过程折叠区：默认收起，点击展开；内容仅来自本轮 SSE，不落库 */
function ThinkingFold({ text, live }) {
  const { t } = useLocale()
  const bodyRef = useRef(null)
  const [open, setOpen] = useState(false)
  const chars = (text || '').length
  // 展开时跟到底部，方便看最新思考
  useEffect(() => {
    if (!open || !live) return
    const el = bodyRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [text, open, live])
  if (!text) return null
  return (
    <details
      className={`ma-think-fold${live ? ' is-live' : ''}`}
      onToggle={(e) => setOpen(e.currentTarget.open)}
    >
      <summary>
        <span className="ma-think-caret" aria-hidden="true">›</span>
        <span className={`ma-think-title${live ? ' is-shimmer' : ''}`}>
          {live ? t('chat.thinking.live') : t('chat.thinking.done')}
        </span>
        <span className="ma-think-chars">{t('chat.thinking.chars', { n: chars })}</span>
      </summary>
      <div className="ma-think-body" ref={bodyRef}>{text}</div>
    </details>
  )
}

/** 历史执行过程默认只保留摘要；展开后按 50 条加载，折叠即卸载并释放。 */
function ProcessFold({ commands, summary, live = false, selectedId, authHeaders }) {
  const { t } = useLocale()
  const localCommands = Array.isArray(commands) ? commands : []
  const remote = !!summary?.firstCommandId && !!summary?.lastCommandId
  const [open, setOpen] = useState(!!live)
  const [cmds, setCmds] = useState(live && !remote ? localCommands : [])
  const [loading, setLoading] = useState(false)
  const [hasMore, setHasMore] = useState(false)
  const [error, setError] = useState('')
  const bodyRef = useRef(null)
  const anchorRef = useRef(null)
  const requestGenRef = useRef(0)
  const loadingRef = useRef(false)
  const autoOpenedRef = useRef(!!live)
  const count = Number(summary?.commandCount) || localCommands.length

  useLayoutEffect(() => {
    const anchor = anchorRef.current
    if (!anchor || anchor.el !== bodyRef.current) return
    anchorRef.current = null
    anchor.el.scrollTop = anchor.top + anchor.el.scrollHeight - anchor.height
  }, [cmds])

  async function loadCommands(beforeId = 0) {
    if (!remote || loadingRef.current) return
    loadingRef.current = true
    const generation = ++requestGenRef.current
    const el = bodyRef.current
    if (beforeId && el) {
      anchorRef.current = { el, height: el.scrollHeight, top: el.scrollTop }
    }
    setLoading(true)
    setError('')
    try {
      const query = new URLSearchParams({
        first_id: String(summary.firstCommandId),
        last_id: String(summary.lastCommandId),
        limit: String(PROCESS_PAGE_SIZE),
      })
      if (beforeId) query.set('before_id', String(beforeId))
      const res = await fetch(`${API}/admin/agents/${selectedId}/process-commands?${query}`, {
        headers: authHeaders(),
      })
      if (!res.ok) throw new Error(`加载执行过程失败 (${res.status})`)
      const data = await res.json()
      if (generation !== requestGenRef.current) return
      const incoming = mapStoredMessages(data.items).map((m) => ({ ...m, processEntering: true }))
      setCmds((prev) => {
        if (!beforeId) return incoming
        const ids = new Set(prev.map((m) => m.id))
        return [...incoming.filter((m) => !ids.has(m.id)), ...prev]
      })
      setHasMore(!!data.has_more)
    } catch (err) {
      if (generation === requestGenRef.current) setError(String(err?.message || err))
    } finally {
      if (generation === requestGenRef.current) {
        setLoading(false)
        loadingRef.current = false
      }
    }
  }

  useEffect(() => {
    if (live) {
      autoOpenedRef.current = true
      setOpen(true)
      if (remote) void loadCommands()
      else setCmds(localCommands)
      return
    }
    if (autoOpenedRef.current) {
      autoOpenedRef.current = false
      requestGenRef.current += 1
      loadingRef.current = false
      anchorRef.current = null
      setOpen(false)
      setCmds([])
      setHasMore(false)
      setLoading(false)
      setError('')
    }
    // 仅在运行态变化时处理自动展开/收起；命令分页继续由 onToggle 管理。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [live])

  function onToggle(event) {
    const nextOpen = event.currentTarget.open
    setOpen(nextOpen)
    if (!nextOpen) {
      requestGenRef.current += 1
      loadingRef.current = false
      anchorRef.current = null
      setCmds([])
      setHasMore(false)
      setLoading(false)
      setError('')
      return
    }
    if (remote) void loadCommands()
    else setCmds(localCommands)
  }

  function onProcessScroll() {
    const el = bodyRef.current
    if (!el || !hasMore || loading || el.scrollTop > 24) return
    const oldestID = cmds.find((m) => m.id)?.id
    if (oldestID) void loadCommands(oldestID)
  }

  if (!count) return null
  return (
    <details
      className={`ma-think-fold ma-process-fold${summary?.historyEntering ? ' ma-history-enter' : ''}`}
      open={open}
      onToggle={onToggle}
    >
      <summary>
        <span className="ma-think-caret" aria-hidden="true">›</span>
        <span className="ma-think-title">{t('chat.process.done')}</span>
        <span className="ma-think-chars">{t('chat.process.count', { n: count })}</span>
      </summary>
      {open && (
        <div className="ma-process-body" ref={bodyRef} onScroll={onProcessScroll} aria-busy={loading}>
          {loading && cmds.length === 0 ? <div className="ma-process-loading" aria-label="正在加载执行过程" /> : null}
          {error ? <div className="ma-process-error">{error}</div> : null}
          {cmds.map((m, idx) => (
            <div key={messageKey(m, idx)} className={`msg command ${m.decision === 'deny' ? 'cmd-denied' : ''} ${m.processEntering ? 'ma-process-enter' : ''}`}>
              <div className="msg-label">
                <span>{m.decision === 'deny' ? t('chat.process.denied') : t('chat.process.ran')}</span>
                {m.decidedBy ? <span className="cmd-by">{byLabel(m.decidedBy)}</span> : null}
              </div>
              <div className="ma-timeline-item ma-timeline-cmd">
                <span className="ma-tl-mark" aria-hidden="true">·</span>
                <div className="ma-tl-body">
                  <CmdBlock
                    content={m.content}
                    decision={m.decision}
                    risk={m.risk}
                    meaning={m.meaning}
                    note={m.note}
                    live={live}
                  />
                </div>
              </div>
            </div>
          ))}
          {loading && cmds.length > 0 ? <div className="ma-process-loading" aria-label="正在加载更早命令" /> : null}
        </div>
      )}
    </details>
  )
}

/** 运行态：水母 + 任务文案；有思考正文时折叠按钮就在这一行 */
function RunStatus({
  interrupting,
  runSec,
  taskTokens,
  phase = '',
  jellyColor = 'blue',
  avatarPackId = '',
  avatarPackVersion = 0,
  thinking = '',
}) {
  const { locale, t } = useLocale()
  const phrases = THINKING_PHRASES[locale] || THINKING_PHRASES['zh-CN']
  const [phraseIdx, setPhraseIdx] = useState(0)
  const [thinkOpen, setThinkOpen] = useState(false)
  const thinkBodyRef = useRef(null)
  useEffect(() => {
    const timer = setInterval(() => {
      setPhraseIdx((i) => (i + 1) % phrases.length)
    }, 2400)
    return () => clearInterval(timer)
  }, [phrases.length])
  useEffect(() => {
    if (!thinkOpen) return
    const el = thinkBodyRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [thinking, thinkOpen])
  const phrase = interrupting
    ? t('chat.thinking.interrupting')
    : phrases[phraseIdx % phrases.length]
  const statusRow = (
    <div className="ma-thinking" aria-live="polite">
      <JellyAvatar
        className="ma-thinking-jelly"
        color={jellyColor}
        packId={avatarPackId}
        packVersion={avatarPackVersion}
        size={18}
        state={jellyStateFromRunningPhase(phase)}
      />
      <span className="ma-thinking-text">{phrase}</span>
      {runSec > 0 && <span className="ma-thinking-sec">{fmtSec(runSec)}</span>}
      {taskTokens > 0 && <span className="ma-thinking-tokens">{fmtToken(taskTokens)} tokens</span>}
    </div>
  )
  return (
    <div className="ma-run-status">
      {thinking ? (
        <details
          className="ma-think-fold ma-run-think"
          onToggle={(e) => setThinkOpen(e.currentTarget.open)}
        >
          <summary>
            <span className="ma-think-caret" aria-hidden="true">›</span>
            {statusRow}
          </summary>
          <div className="ma-think-body" ref={thinkBodyRef}>{thinking}</div>
        </details>
      ) : statusRow}
    </div>
  )
}

/** 上下文占比圆环：探测不到则整组件隐藏（不展示 — / !） */
function ContextRing({ used, window: win, estimated = true, source = '', updatedAt = 0, anomaly = '' }) {
  const src = String(source || '').trim().toLowerCase()
  const known = win > 0 && src !== 'unavailable' && (src !== '' || used > 0)
  if (!known) return null

  const size = 32
  const stroke = 2.5
  const r = (size - stroke) / 2
  const c = 2 * Math.PI * r
  const rawPct = used / win
  const over = rawPct > 1 || !!anomaly
  // 环长始终封顶；超窗数字封顶 100，避免叹号/破环
  const ringPct = Math.min(1, Math.max(0, rawPct))
  const dash = c * ringPct
  const labelPct = Math.min(100, Math.round(ringPct * 100))
  const sourceLabel = src === 'codex_session'
    ? 'Codex Session 快照'
    : (src === 'probe' ? 'Claude /context' : source)
  const timeLabel = updatedAt > 0 ? `\n更新时间：${new Date(updatedAt * 1000).toLocaleString()}` : ''
  const overHint = over ? `\n原始占比 ${Math.round(rawPct * 100)}%（环内已按窗口封顶）` : ''
  const title = `${estimated ? '约 ' : ''}${labelPct}%${overHint}${sourceLabel ? `\n来源：${sourceLabel}` : ''}${timeLabel}${anomaly ? `\n异常：${anomaly}` : ''}`
  const tone = ringPct > 0.85 ? 'hot' : ringPct > 0.6 ? 'warm' : 'ok'
  return (
    <div
      className={`ma-ctx-ring tone-${tone}${estimated ? ' is-estimated' : ''}${over ? ' is-anomaly' : ''}`}
      title={title}
      aria-label={title}
    >
      <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} aria-hidden="true">
        <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke="#3a3d45" strokeWidth={stroke} />
        <circle
          cx={size / 2}
          cy={size / 2}
          r={r}
          fill="none"
          stroke={tone === 'hot' ? '#ee7676' : tone === 'warm' ? '#e5b75a' : '#8eb4e8'}
          strokeWidth={stroke}
          strokeDasharray={`${dash} ${c - dash}`}
          strokeLinecap="round"
          transform={`rotate(-90 ${size / 2} ${size / 2})`}
        />
      </svg>
      <span className={`ma-ctx-ring-pct${labelPct >= 100 ? ' is-full' : ''}`}>
        {labelPct}<small>%</small>
      </span>
    </div>
  )
}

/** 是否「忙」（与移动端 agentBusy 对齐，并含本地 loading/compressing） */
function isAgentBusy(a) {
  const local = getAgentSession(a?.id)
  if (local?.loading || local?.compressing) return true
  const s = String(a?.status || 'idle').toLowerCase()
  return (
    s === 'running' ||
    s === 'busy' ||
    s === '插话中' ||
    s === 'initializing' ||
    s === 'compressing' ||
    s === 'waiting'
  )
}

function fmtToken(n) {
  n = Number(n) || 0
  if (n >= 1000000) return `${(n / 1000000).toFixed(1)}M`
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`
  return String(Math.round(n))
}

function escapeHtml(s) {
  return String(s || '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

function fmtSec(sec) {
  sec = Math.max(0, Math.round(sec || 0))
  if (sec < 60) return `${sec}s`
  const m = Math.floor(sec / 60)
  const r = sec % 60
  return `${m}m${r ? `${r}s` : ''}`
}

function fmtAge(ts) {
  if (!ts) return '-'
  const sec = Math.floor((Date.now() - new Date(ts).getTime()) / 1000)
  if (sec < 60) return `${Math.max(0, sec)}秒`
  const min = Math.floor(sec / 60)
  if (min < 60) return `${min}分钟`
  const h = Math.floor(min / 60)
  if (h < 24) return `${h}小时`
  const d = Math.floor(h / 24)
  const rh = h % 24
  return rh ? `${d}天${rh}小时` : `${d}天`
}
