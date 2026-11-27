import { Capacitor } from '@capacitor/core'
import { Keyboard } from '@capacitor/keyboard'
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import {
  askAgent,
  clearToken,
  clearViewerPresence,
  decidePermission,
  fetchAgents,
  fetchJevosSettings,
  fetchMessages,
  fetchPendingPermissions,
  fetchActiveTaskPlan,
  fetchTaskQueue,
  fetchTasks,
  setAgentAutoApproveAll,
  setAgentAutoReview,
  setAgentTaskPlan,
  type ActiveTaskPlanDTO,
  markAgentTaskRead,
  setViewerPresence,
  stopAgent,
  syncMessages,
  uploadChatImage,
  type AskMode,
  type ChatImageAttachment,
  type PublicMirrorAgent,
  type PublicMirrorMessage,
  type PublicMirrorPermission,
  type PublicMirrorTask,
} from '../api'
import { TaskQueueChoiceSheet } from '../components/TaskQueueChoiceSheet'
import { TaskQueueListSheet } from '../components/TaskQueueListSheet'
import { TaskPlanSheet } from '../components/TaskPlanSheet'
import { ImageAnnotationEditor } from '../components/ImageAnnotationEditor'
import { useLocale } from '../i18n/useLocale'
import { AgentSettingsSheet } from '../components/AgentSettingsSheet'
import { CmdBlock } from '../components/CmdBlock'
import { CommandProcess } from '../components/CommandProcess'
import { ContextRing } from '../components/ContextRing'
import { MarkdownBody } from '../components/MarkdownBody'
import { Modal } from '../components/Modal'
import { MobileChatHeader } from '../components/MobileChatHeader'
import { PageShell } from '../components/PageShell'
import { copyToClipboard } from '../utils/clipboard'
import { byLabel, parseCommandMessage } from '../utils/commandMessage'
import { useUnlockHeartbeat } from '../hooks/useUnlockHeartbeat'
import { tapHaptic } from '../haptics'
import { loadChatDraft, saveChatDraft } from '../utils/draftCache'
import {
  appendPendingImages,
  attachmentsFromPayload,
  blobToBase64,
  compressImageFile,
  fetchCloudChatImageDisplayURL,
  MAX_CHAT_IMAGES,
  pendingImagesFromAttachments,
  revokePendingImages,
  resolveChatImageDisplayURL,
  type ChatAttachment,
  type PendingImage,
} from '../utils/chatImages'
import { ChatThinkingTip } from '../components/ChatThinkingTip'
import {
  ImageIcon,
  PlusIcon,
  QueueIcon,
  SendIcon,
  SlidersIcon,
  StopIcon,
  TaskPlanIcon,
} from '../components/ComposerIcons'
import { rememberChatSelection } from '../utils/chatResume'
import { syncIslandOptimisticAgent } from '../islandLiveActivity'
import { invalidateIslandSync } from '../islandSyncInvalidation'
import { JellyAvatar } from '../jelly/JellyAvatar'
import { resolveMirrorAvatarPackRef } from '../jelly/avatarPack'
import { resolveMirrorJellyColor } from '../jelly/jellyColor'
import {
  agentAutoApproveAll,
  agentAutoReview,
  agentBusy,
  agentContextUsage,
  agentRunStartedAt,
  agentTaskPlanEnabled,
} from '../utils/agentStatus'
import { resolveProgressTaskTitle } from '../utils/taskTitle'
import { canEditPendingImage, replacePendingAnnotation } from '../utils/imageAnnotation'
import { clampComposerHeight, COMPOSER_MAX_HEIGHT, COMPOSER_MIN_HEIGHT } from '../utils/composerLayout'
import { newMessageArrivalIds } from '../utils/messageArrival'
import { buildMobileChatRows, interruptedUserMessageIds } from '../utils/mobileChatRows'
import { loadOpeningChatPage } from '../utils/openingChatPage'
import { chatRouteKey, isChatRouteLoading } from '../utils/chatRouteLoading'
import { shouldRenderOptimisticAsk } from '../utils/taskQueuePresentation'


/** Seconds left until permission deadline */
function remainSec(deadline: string | null | undefined): number {
  if (!deadline) return 0
  const t = Date.parse(deadline)
  if (!Number.isFinite(t)) return 0
  return Math.max(0, Math.ceil((t - Date.now()) / 1000))
}

/** Mirror read + sync.messages cadence while chat is open */
const POLL_MS = 4_000
/** Heartbeat so PC can show mobile_viewing icon (~60s Mac TTL) */
const VIEWER_HEARTBEAT_MS = 25_000
/** Initial / poll window of newest messages */
const PAGE_SIZE = 20
/** Ask Mac to sync a bit more into mirror than UI shows */
const SYNC_LIMIT = 40
/** 只在打开会话时补齐镜像，命令密集时也能取到双方历史消息。 */
const OPENING_SYNC_LIMIT = 200

type LocalBubble = PublicMirrorMessage & {
  pending?: boolean
  failed?: boolean
  /** 已成功入队、尚未真正发出执行 */
  queued?: boolean
}

/** Resolves a Mac-owned relative attachment URL before an iOS WebView renders it. */
function ChatImageGallery({
  instanceId,
  images,
  onOpen,
}: {
  instanceId: string
  images: ChatAttachment[]
  onOpen: (sources: string[], index: number) => void
}) {
  const [sources, setSources] = useState<string[]>([])
  const [retry, setRetry] = useState(0)
  const [active, setActive] = useState(0)
  const railRef = useRef<HTMLDivElement>(null)
  const activeRef = useRef(0)
  const fallbackTriedRef = useRef(new Set<number>())
  const imageKey = JSON.stringify(images.map((image) => image.url))

  useEffect(() => {
    let cancelled = false
    const urls = JSON.parse(imageKey) as string[]
    // 一张图片失败不应遮住同一条消息中其余已加载的图片。
    void Promise.all(urls.map((url) => resolveChatImageDisplayURL(instanceId, url).catch(() => '')))
      .then((next) => { if (!cancelled) setSources(next) })
    return () => { cancelled = true }
  }, [instanceId, imageKey, retry])

  return (
    <div className="chat-msg-gallery" aria-label={`${images.length} 张聊天图片`}>
      {sources.length !== images.length ? (
        <span className="chat-image-loading">图片加载中…</span>
      ) : (
        <>
          <div
            className="chat-image-rail"
            ref={railRef}
            onScroll={(event) => {
              const el = event.currentTarget
              // 用卡片的实际位置计算页码，避免不同屏宽和间距下反馈错位。
              const cards = Array.from(el.children) as HTMLElement[]
              const firstOffset = cards[0]?.offsetLeft ?? 0
              const next = cards.reduce((nearest, card, index) =>
                Math.abs(card.offsetLeft - firstOffset - el.scrollLeft) < Math.abs(cards[nearest].offsetLeft - firstOffset - el.scrollLeft) ? index : nearest, 0)
              if (next !== activeRef.current) {
                activeRef.current = next
                setActive(next)
                tapHaptic()
              }
            }}
          >
            {sources.map((source, index) => source ? (
              <button key={images[index].id || index} type="button" className="chat-msg-img" onClick={() => {
                const available = sources.filter(Boolean)
                onOpen(available, sources.slice(0, index + 1).filter(Boolean).length - 1)
              }} aria-label={`放大查看第 ${index + 1} 张图片`}>
                <img src={source} alt={images[index].name || `图片 ${index + 1}`} loading="lazy" onError={() => {
                  const id = images[index].id
                  if (fallbackTriedRef.current.has(index) || !/^[a-zA-Z0-9_-]+$/.test(id)) {
                    setSources((prev) => prev.map((old, i) => i === index ? '' : old))
                    return
                  }
                  fallbackTriedRef.current.add(index)
                  void fetchCloudChatImageDisplayURL(instanceId, `${id}.jpg`)
                    .then((next) => setSources((prev) => prev.map((old, i) => i === index ? next : old)))
                    .catch(() => setSources((prev) => prev.map((old, i) => i === index ? '' : old)))
                }} />
              </button>
            ) : (
              <button key={images[index].id || index} type="button" className="chat-msg-img chat-msg-img--retry" onClick={() => { fallbackTriedRef.current.delete(index); setSources([]); setRetry((n) => n + 1) }}>
                第 {index + 1} 张加载失败 · 点击重试
              </button>
            ))}
          </div>
          {sources.length > 1 ? <span className="chat-image-count">{active + 1} / {sources.length} · 左右滑动</span> : null}
        </>
      )}
    </div>
  )
}

/** Sort ascending for chat UI */
function sortMessages(list: LocalBubble[]): LocalBubble[] {
  return [...list].sort((a, b) => {
    const ta = a.created_at ?? 0
    const tb = b.created_at ?? 0
    if (ta !== tb) return ta - tb
    return a.message_id.localeCompare(b.message_id)
  })
}

/** 对话框只展示已保存的模型 id；空值代表引擎 CLI 的默认模型。 */
function composerModelLabel(agent: PublicMirrorAgent | null, defaultModelLabel: string): string {
  const engine = String(agent?.engine || '').trim().toLowerCase()
  const engineLabel = engine === 'codex' ? 'Codex' : engine === 'claude' ? 'Claude' : engine === 'agent' ? 'Cursor' : (agent?.engine || 'Engine')
  const model = typeof agent?.payload?.model === 'string' ? agent.payload.model.trim() : ''
  return `${engineLabel} · ${model || defaultModelLabel}`
}

/** Merge server page into local list without dropping older loaded history */
function mergeServerMessages(prev: LocalBubble[], page: PublicMirrorMessage[]): LocalBubble[] {
  const byId = new Map<string, LocalBubble>()
  for (const m of prev) {
    // 本地 pending / queued 乐观气泡等服务端同文案落库后再替换
    if (!m.pending && !m.queued) byId.set(m.message_id, m)
  }
  for (const m of page) {
    const prevRow = byId.get(m.message_id)
    byId.set(m.message_id, { ...prevRow, ...m, pending: false, failed: false, queued: false })
  }
  const localHold = prev.filter(
    (m) =>
      (m.pending || m.queued) &&
      !m.failed &&
      !page.some((s) => s.role === 'user' && s.content === m.content) &&
      !byId.has(m.message_id),
  )
  return sortMessages([...byId.values(), ...localHold])
}

/** Chat with sticky agent header, bottom-anchored thread, older-on-scroll-up */
export function ChatHistoryPage() {
  const { instanceId = '', agentId = '' } = useParams()
  const currentRouteKey = chatRouteKey(instanceId, agentId)
  const [searchParams, setSearchParams] = useSearchParams()
  const approvalRequestId = searchParams.get('approval_request_id') || ''
  const requestedTaskQueue = searchParams.get('task_queue') === '1'
  const requestedTaskId = searchParams.get('task_id') || ''
  useUnlockHeartbeat(instanceId || undefined)
  const navigate = useNavigate()
  const { t } = useLocale()
  const [agent, setAgent] = useState<PublicMirrorAgent | null>(null)
  const [messages, setMessages] = useState<LocalBubble[]>([])
  const [tasks, setTasks] = useState<PublicMirrorTask[]>([])
  const [tqActive, setTqActive] = useState(0)
  const [tqListOpen, setTqListOpen] = useState(false)
  const [tqChoice, setTqChoice] = useState<{
    question: string
    attachments: ChatImageAttachment[]
  } | null>(null)
  const [tqChoiceBusy, setTqChoiceBusy] = useState(false)
  const [queueToast, setQueueToast] = useState<{ id: number; message: string } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadedRouteKey, setLoadedRouteKey] = useState('')
  const routeLoading = isChatRouteLoading(loading, loadedRouteKey, instanceId, agentId)
  const visibleAgent = !routeLoading && agent?.agent_id === agentId ? agent : null
  const [loadingOlder, setLoadingOlder] = useState(false)
  const [hasMoreOlder, setHasMoreOlder] = useState(false)
  /** Restore unsaved composer draft for this agent (sessionStorage) */
  const [question, setQuestion] = useState(() => loadChatDraft(instanceId, agentId))
  const [sending, setSending] = useState(false)
  const [planBusy, setPlanBusy] = useState(false)
  const [activePlan, setActivePlan] = useState<ActiveTaskPlanDTO | null>(null)
  const [taskPlanSheetOpen, setTaskPlanSheetOpen] = useState(false)
  const [progressOpen, setProgressOpen] = useState(false)
  const [approveSettingsOpen, setApproveSettingsOpen] = useState(false)
  const [agentSettingsOpen, setAgentSettingsOpen] = useState(false)
  /** 电脑端 JEV 已开启且健康：自动审核前置 */
  const [jevReady, setJevReady] = useState(false)
  const [jevHint, setJevHint] = useState('')
  const [autoReviewBusy, setAutoReviewBusy] = useState(false)
  const [approveAllBusy, setApproveAllBusy] = useState(false)
  const [permQueue, setPermQueue] = useState<PublicMirrorPermission[]>([])
  const [permBusy, setPermBusy] = useState(false)
  const [, setTick] = useState(0)
  /** Waiting for AI reply after send / while engine busy on last user turn */
  const [awaitingReply, setAwaitingReply] = useState(false)
  const [copiedId, setCopiedId] = useState<string | null>(null)
  const [pendingImages, setPendingImages] = useState<PendingImage[]>([])
  const restoreMessageLockRef = useRef(false)
  const [restoringMessageId, setRestoringMessageId] = useState('')
  const [restoredMessageIds, setRestoredMessageIds] = useState<Set<string>>(() => new Set())
  const [composerMenuOpen, setComposerMenuOpen] = useState(false)
  // 关闭时保留短暂挂载期，给浮层完成淡出动画，避免菜单突然消失。
  const [composerMenuMounted, setComposerMenuMounted] = useState(false)
  const [busyStartedAt, setBusyStartedAt] = useState(0)

  const [lightboxSrc, setLightboxSrc] = useState('')
  const [lightboxImages, setLightboxImages] = useState<string[]>([])
  const [lightboxPendingId, setLightboxPendingId] = useState('')
  const [annotationTargetId, setAnnotationTargetId] = useState('')
  const lightboxTouchStartRef = useRef<number | null>(null)

  function openImageGallery(sources: string[], index: number) {
    setLightboxPendingId('')
    setLightboxImages(sources)
    setLightboxSrc(sources[index] || '')
  }

  function openPendingImage(item: PendingImage) {
    setLightboxImages([])
    setLightboxPendingId(item.localId)
    setLightboxSrc(item.previewUrl)
  }

  function closeLightbox() {
    setLightboxPendingId('')
    setLightboxSrc('')
  }

  function saveAnnotatedImage(result: { file: File; previewUrl: string }) {
    const replacement = replacePendingAnnotation(pendingImages, annotationTargetId, result.file, result.previewUrl)
    if (!replacement.replaced) {
      URL.revokeObjectURL(result.previewUrl)
      throw new Error('待发送图片已发生变化，请重新打开编辑器')
    }
    setPendingImages(replacement.next)
    if (replacement.previousPreviewUrl) URL.revokeObjectURL(replacement.previousPreviewUrl)
    setAnnotationTargetId('')
    closeLightbox()
  }

  function moveLightbox(direction: number) {
    const index = lightboxImages.indexOf(lightboxSrc)
    const next = index + direction
    if (next < 0 || next >= lightboxImages.length) return
    setLightboxSrc(lightboxImages[next])
    tapHaptic()
  }
  /** Album / screenshot picker (no capture) */
  const albumInputRef = useRef<HTMLInputElement | null>(null)
  const threadRef = useRef<HTMLDivElement | null>(null)
  const bottomRef = useRef<HTMLDivElement | null>(null)
  const composerRef = useRef<HTMLDivElement | null>(null)
  const composerInputRef = useRef<HTMLTextAreaElement | null>(null)
  const stickToBottomRef = useRef(true)
  const loadingOlderRef = useRef(false)
  const refreshingAgentRef = useRef('')
  const openingRetriesRef = useRef(0)
  const openingSatisfiedRef = useRef(false)
  /** Only seed hasMoreOlder from the first newest-page fetch */
  const olderSeededRef = useRef(false)
  const arrivingIdsRef = useRef<Map<string, number>>(new Map())
  const followUpTimersRef = useRef<number[]>([])
  const queueToastTimerRef = useRef<number | null>(null)
  /** 本机已点裁决的 request_id，短时忽略镜像回灌，避免弹窗反复出现 */
  const decidedIdsRef = useRef<Set<string>>(new Set())
  const awaitSinceRef = useRef(0)
  /** 发送前已经在列表里的助手消息，避免把上一轮回复当成这一轮的完成。 */
  const replySeenRef = useRef<Set<string>>(new Set())
  const awaitingRef = useRef(false)
  /** 当前路由数字人；异步 sync/refresh 返回后必须仍匹配，否则会把 A 的消息灌进 B */
  const routeAgentRef = useRef(agentId)
  routeAgentRef.current = agentId

  /** 入队成功只做顶部轻提示，不占用聊天消息流。 */
  function showQueueToast(message: string) {
    if (queueToastTimerRef.current !== null) window.clearTimeout(queueToastTimerRef.current)
    setQueueToast({ id: Date.now(), message })
    queueToastTimerRef.current = window.setTimeout(() => {
      setQueueToast(null)
      queueToastTimerRef.current = null
    }, 2600)
  }

  /** 把手动中断的提问恢复为草稿；不触发发送，历史附件直接复用。 */
  async function restoreInterruptedMessage(message: PublicMirrorMessage, attachments: ChatAttachment[]) {
    const messageId = message.message_id
    if (restoreMessageLockRef.current || restoredMessageIds.has(messageId)) return
    restoreMessageLockRef.current = true
    setRestoringMessageId(messageId)
    const routeAgent = agentId
    let unlockScheduled = false
    try {
      const previewURLs = await Promise.all(attachments.map(async (attachment) => {
        try {
          return await resolveChatImageDisplayURL(instanceId, attachment.url)
        } catch {
          return attachment.url
        }
      }))
      if (routeAgentRef.current !== routeAgent) return
      const restoredImages = pendingImagesFromAttachments(attachments, previewURLs, `restore-${messageId}`)
      const restoredText = String(message.content || '')
      setQuestion(restoredText)
      saveChatDraft(instanceId, agentId, restoredText)
      setPendingImages((current) => {
        revokePendingImages(current)
        return restoredImages
      })
      setRestoredMessageIds((current) => new Set(current).add(messageId))
      unlockScheduled = true
      window.setTimeout(() => {
        composerInputRef.current?.focus()
        restoreMessageLockRef.current = false
        setRestoringMessageId('')
      }, 420)
    } finally {
      if (!unlockScheduled) {
        restoreMessageLockRef.current = false
        setRestoringMessageId('')
      }
    }
  }

  useEffect(() => {
    if (composerMenuOpen) {
      setComposerMenuMounted(true)
      return undefined
    }
    if (!composerMenuMounted) return undefined

    const closeTimer = window.setTimeout(() => setComposerMenuMounted(false), 140)
    return () => window.clearTimeout(closeTimer)
  }, [composerMenuOpen, composerMenuMounted])

  useEffect(() => {
    if (requestedTaskQueue) setTqListOpen(true)
  }, [requestedTaskQueue, requestedTaskId])

  function closeTaskQueueDeepLink() {
    setTqListOpen(false)
    if (!requestedTaskQueue && !requestedTaskId) return
    const next = new URLSearchParams(searchParams)
    next.delete('task_queue')
    next.delete('task_id')
    setSearchParams(next, { replace: true })
  }

  /** Reload draft when route agent changes; clear pending images */
  useEffect(() => {
    setQuestion(loadChatDraft(instanceId, agentId))
    setPendingImages((prev) => {
      revokePendingImages(prev)
      return []
    })
  }, [instanceId, agentId])

  /** 根据真实内容高度调整 textarea；只滚动输入框，不挤压两侧 44px 操作键。 */
  const resizeComposerInput = useCallback(() => {
    const input = composerInputRef.current
    if (!input) return
    input.style.height = `${COMPOSER_MIN_HEIGHT}px`
    const nextHeight = clampComposerHeight(input.scrollHeight)
    input.style.height = `${nextHeight}px`
    input.style.overflowY = input.scrollHeight > COMPOSER_MAX_HEIGHT ? 'auto' : 'hidden'
  }, [])

  useLayoutEffect(() => {
    resizeComposerInput()
  }, [question, resizeComposerInput])

  useEffect(() => {
    return () => {
      if (queueToastTimerRef.current !== null) window.clearTimeout(queueToastTimerRef.current)
      setPendingImages((prev) => {
        revokePendingImages(prev)
        return prev
      })
    }
  }, [])

  /** Persist unsaved input so accidental back doesn't lose draft */
  useEffect(() => {
    saveChatDraft(instanceId, agentId, question)
  }, [instanceId, agentId, question])

  /** 当前路由就是恢复依据；conversation_id 仅随同记录，不跨实例复用。 */
  useEffect(() => {
    rememberChatSelection(
      instanceId,
      agentId,
      visibleAgent?.payload?.conversation_id as string | number | undefined,
    )
  }, [visibleAgent?.payload?.conversation_id, agentId, instanceId])

  /** Shared auth / unlock redirect */
  function handleApiError(err: unknown): boolean {
    const msg = err instanceof Error ? err.message : '请求失败'
    const status = (err as { status?: number })?.status
    if (msg.includes('Unauthorized') || status === 401) {
      clearToken()
      navigate('/login', { replace: true })
      return true
    }
    if (status === 403 || msg.includes('实例密码')) {
      navigate('/instances', { replace: true })
      return true
    }
    return false
  }

  /** Scroll thread to latest message (anchor at bottom) */
  function scrollThreadToBottom(behavior: ScrollBehavior = 'auto') {
    const anchor = bottomRef.current
    if (anchor) {
      anchor.scrollIntoView({ block: 'end', behavior })
      return
    }
    const el = threadRef.current
    if (!el) return
    el.scrollTop = el.scrollHeight
  }

  /** After paint: stay on latest when entering / sending / new replies */
  useLayoutEffect(() => {
    if (!stickToBottomRef.current || loadingOlderRef.current) return
    scrollThreadToBottom('auto')
  }, [messages, loading, awaitingReply])

  /** 软键盘出现后缩短整页，而不是只给输入区加底部留白；消息区仍可滚动。 */
  useEffect(() => {
    let cancelled = false
    let nativeKeyboardHeight = 0
    const baseHeight = window.innerHeight
    const page = threadRef.current?.closest<HTMLElement>('.page.page-fill')
    const vv = window.visualViewport
    const updateViewport = () => {
      if (cancelled || !page) return
      // resize:none 下原生键盘覆盖 WebView；部分 iOS/浏览器仍会缩小 visualViewport。
      // 两者取可见高度较小值，避免把键盘高度重复叠加到输入框上。
      const visibleHeight = vv ? vv.height + vv.offsetTop : window.innerHeight
      const viewportReduced = baseHeight - visibleHeight > 100
      const nativeHeight = nativeKeyboardHeight > 0 ? baseHeight - nativeKeyboardHeight : baseHeight
      const available = Math.min(viewportReduced ? visibleHeight : baseHeight, nativeHeight)
      const keyboardOpen = nativeKeyboardHeight > 0 || viewportReduced
      if (keyboardOpen) {
        page.style.setProperty('--chat-viewport-height', `${Math.max(200, Math.round(available))}px`)
      } else {
        page.style.removeProperty('--chat-viewport-height')
      }
      page.classList.toggle('keyboard-open', keyboardOpen)
      if (keyboardOpen && stickToBottomRef.current) {
        requestAnimationFrame(() => {
          if (!cancelled) scrollThreadToBottom('auto')
        })
      }
    }
    const handles: { remove: () => void }[] = []
    if (Capacitor.isNativePlatform()) {
      void Keyboard.addListener('keyboardWillShow', (info) => {
        nativeKeyboardHeight = info.keyboardHeight
        updateViewport()
      }).then((h) => { if (cancelled) h.remove(); else handles.push(h) })
      void Keyboard.addListener('keyboardWillHide', () => {
        nativeKeyboardHeight = 0
        updateViewport()
      }).then((h) => { if (cancelled) h.remove(); else handles.push(h) })
    }
    vv?.addEventListener('resize', updateViewport)
    vv?.addEventListener('scroll', updateViewport)
    window.addEventListener('resize', updateViewport)
    updateViewport()

    return () => {
      cancelled = true
      handles.forEach((h) => h.remove())
      vv?.removeEventListener('resize', updateViewport)
      vv?.removeEventListener('scroll', updateViewport)
      window.removeEventListener('resize', updateViewport)
      page?.style.removeProperty('--chat-viewport-height')
      page?.classList.remove('keyboard-open')
    }
  }, [])

  /** 同步给刷新回调：等待回复期间，空闲镜像不能把状态盖回「闲」。 */
  awaitingRef.current = awaitingReply

  /** 只认发送之后新出现的助手消息。 */
  useEffect(() => {
    if (!awaitingReply) return
    const seen = replySeenRef.current
    const hasReply = messages.some(
      (m) => m.role === 'assistant' && !m.pending && !seen.has(m.message_id),
    )
    if (hasReply) setAwaitingReply(false)
  }, [messages, awaitingReply])

  /** Refresh agent / tasks / newest message page */
  const refresh = useCallback(async () => {
    if (!instanceId || !agentId) return
    const forAgent = agentId
    if (refreshingAgentRef.current === forAgent) return
    refreshingAgentRef.current = forAgent
    try {
      const [agents, newestPage, taskList] = await Promise.all([
        fetchAgents(instanceId),
        fetchMessages(instanceId, forAgent, { limit: PAGE_SIZE }),
        fetchTasks(instanceId, forAgent),
      ])
      // 切换数字人后丢弃过期响应，避免 A 的镜像消息合并进 B 的窗口
      if (routeAgentRef.current !== forAgent) return
      const initialized = olderSeededRef.current
      // 同步命令是异步入队；前几轮轮询继续尝试补齐首屏，避免镜像尚未回写时锁定在一条消息。
      const fillOpening = !initialized || (!openingSatisfiedRef.current && openingRetriesRef.current < 3)
      const page = !fillOpening ? newestPage : await loadOpeningChatPage(
        (beforeId) => fetchMessages(instanceId, forAgent, { limit: PAGE_SIZE, before_id: beforeId }),
        newestPage,
      )
      if (routeAgentRef.current !== forAgent) return
      if (fillOpening) {
        openingRetriesRef.current += 1
        openingSatisfiedRef.current = page.messages.filter((m) => m.role === 'user').length >= 5
          && page.messages.filter((m) => m.role === 'assistant').length >= 5
      }
      const found = agents.find((a) => a.agent_id === forAgent) ?? null
      setAgent(() => {
        if (!found) return found
        // 镜像还是上一轮的 idle 时，本机已发出的消息仍应显示忙碌。
        if (awaitingRef.current && !agentBusy(found.status)) {
          return { ...found, status: 'running' }
        }
        return found
      })
      setTasks(taskList)
      if (fillOpening && (openingRetriesRef.current === 1 || stickToBottomRef.current)) {
        olderSeededRef.current = true
        setHasMoreOlder(page.has_more)
      }
      setMessages((prev) => {
        arrivingIdsRef.current.clear()
        if (stickToBottomRef.current && document.visibilityState === 'visible') {
          const arrivals = newMessageArrivalIds(prev, page.messages, initialized)
          // 大批补齐（例如切回前台）直接呈现；正常一批消息依次轻推，避免同时闪现。
          if (arrivals.length <= 6) arrivals.forEach((id, index) => arrivingIdsRef.current.set(id, index))
        }
        return mergeServerMessages(prev, page.messages)
      })
      setError(null)
    } catch (err) {
      if (routeAgentRef.current !== forAgent) return
      if (!handleApiError(err)) {
        setError(err instanceof Error ? err.message : '加载失败')
      }
    } finally {
      if (refreshingAgentRef.current === forAgent) refreshingAgentRef.current = ''
      if (routeAgentRef.current === forAgent) {
        setLoadedRouteKey(currentRouteKey)
        setLoading(false)
      }
    }
  }, [instanceId, agentId, currentRouteKey, navigate])

  /** Prefetch older messages when user scrolls near top */
  const loadOlder = useCallback(async (keepAtBottom = false) => {
    if (!instanceId || !agentId || loadingOlderRef.current || !hasMoreOlder) return
    const forAgent = agentId
    const oldest = messages.find((m) => !m.pending)
    if (!oldest) return

    const el = threadRef.current
    const prevHeight = el?.scrollHeight ?? 0
    const prevTop = el?.scrollTop ?? 0

    loadingOlderRef.current = true
    setLoadingOlder(true)
    try {
      const page = await fetchMessages(instanceId, forAgent, {
        limit: PAGE_SIZE,
        before_id: oldest.message_id,
      })
      if (routeAgentRef.current !== forAgent) return
      setHasMoreOlder(page.has_more)
      if (page.messages.length === 0) return
      setMessages((prev) => mergeServerMessages(prev, page.messages))
      requestAnimationFrame(() => {
        const node = threadRef.current
        if (!node) return
        node.scrollTop = keepAtBottom ? node.scrollHeight : node.scrollHeight - prevHeight + prevTop
      })
    } catch (err) {
      if (routeAgentRef.current !== forAgent) return
      if (!handleApiError(err)) {
        setError(err instanceof Error ? err.message : '加载历史失败')
      }
    } finally {
      loadingOlderRef.current = false
      if (routeAgentRef.current === forAgent) setLoadingOlder(false)
    }
  }, [instanceId, agentId, hasMoreOlder, messages, navigate])

  /** 短消息在大屏 iPhone/iPad 上仍可能不足一屏；预取到可滚动再交给上滑分页。 */
  useLayoutEffect(() => {
    const el = threadRef.current
    if (!loading && !loadingOlderRef.current && hasMoreOlder && messages.length > 0
      && el && el.scrollHeight <= el.clientHeight + 1) {
      void loadOlder(true)
    }
  }, [loading, loadingOlder, hasMoreOlder, messages, loadOlder])

  /** Enqueue Mac→relay message sync then read mirror (needed: mirror is not live SSE) */
  const syncThenRefresh = useCallback(async (opening = false) => {
    if (!instanceId || !agentId) return
    const forAgent = agentId
    try {
      await syncMessages(instanceId, forAgent, { limit: opening ? OPENING_SYNC_LIMIT : SYNC_LIMIT })
    } catch {
      /* offline Mac: still try mirror read */
    }
    if (routeAgentRef.current !== forAgent) return
    await refresh()
  }, [instanceId, agentId, refresh])

  useEffect(() => {
    if (!instanceId || !agentId) return
    let cancelled = false
    const forAgent = agentId
    setLoading(true)
    setLoadedRouteKey('')
    if (queueToastTimerRef.current !== null) {
      window.clearTimeout(queueToastTimerRef.current)
      queueToastTimerRef.current = null
    }
    setQueueToast(null)
    // 首屏请求完成前清空上一数字人的运行上下文，避免工作提示和停止按钮串台。
    setAgent(null)
    setTasks([])
    setAwaitingReply(false)
    awaitingRef.current = false
    awaitSinceRef.current = 0
    replySeenRef.current.clear()
    setBusyStartedAt(0)
    setActivePlan(null)
    setProgressOpen(false)
    setLoadingOlder(false)
    loadingOlderRef.current = false
    arrivingIdsRef.current.clear()
    setMessages([])
    setPermQueue([])
    setHasMoreOlder(false)
    olderSeededRef.current = false
    openingRetriesRef.current = 0
    openingSatisfiedRef.current = false
    stickToBottomRef.current = true
    // 切换对话时作废上一数字人的延迟补拉，避免把 A 的后续输出灌进 B
    followUpTimersRef.current.forEach((id) => window.clearTimeout(id))
    followUpTimersRef.current = []
    void (async () => {
      if (!cancelled && routeAgentRef.current === forAgent) await syncThenRefresh(true)
    })()
    // Keep pulling Mac messages into the mirror while this chat is open.
    const poll = window.setInterval(() => {
      if (!cancelled && routeAgentRef.current === forAgent) void syncThenRefresh()
    }, POLL_MS)
    return () => {
      cancelled = true
      window.clearInterval(poll)
      followUpTimersRef.current.forEach((id) => window.clearTimeout(id))
      followUpTimersRef.current = []
    }
  }, [instanceId, agentId, syncThenRefresh])

  /** 进入对话页时清未读（仅一次；与 viewer 心跳分离） */
  useEffect(() => {
    if (!instanceId || !agentId) return
    void markAgentTaskRead(instanceId, agentId)
      .then(() => invalidateIslandSync())
      .catch(() => {
        /* Mac offline: ignore */
      })
  }, [instanceId, agentId])

  /** Report phone viewing presence to Mac (PC shows mobile_viewing icon) */
  useEffect(() => {
    if (!instanceId || !agentId) return
    let cancelled = false
    const beat = () => {
      if (cancelled) return
      // 锁屏或切到后台视为离开对话，允许 Bark；回到前台再上报
      if (document.visibilityState === 'hidden') {
        void clearViewerPresence(instanceId, agentId).catch(() => {})
        return
      }
      void setViewerPresence(instanceId, agentId)
        .then(() => invalidateIslandSync())
        .catch(() => {
          /* Mac offline: ignore */
        })
    }
    beat()
    const hb = window.setInterval(beat, VIEWER_HEARTBEAT_MS)
    document.addEventListener('visibilitychange', beat)
    return () => {
      cancelled = true
      window.clearInterval(hb)
      document.removeEventListener('visibilitychange', beat)
      void clearViewerPresence(instanceId, agentId).catch(() => {
        /* ignore */
      })
    }
  }, [instanceId, agentId])

  /** Poll pending permission cards (Mac → relay mirror) */
  const refreshPerms = useCallback(async () => {
    if (!instanceId || !agentId) return
    const forAgent = agentId
    try {
      const items = await fetchPendingPermissions(instanceId, forAgent)
      if (routeAgentRef.current !== forAgent) return
      const decided = decidedIdsRef.current
      // 服务端已无的 id 从本机黑名单清掉
      for (const id of [...decided]) {
        if (!items.some((p) => p.request_id === id)) decided.delete(id)
      }
      const available = items.filter((p) => !decided.has(p.request_id))
      if (approvalRequestId) {
        const targetIndex = available.findIndex((p) => p.request_id === approvalRequestId)
        if (targetIndex >= 0) {
          const target = available[targetIndex]
          setPermQueue([target, ...available.filter((_, index) => index !== targetIndex)])
        } else {
          setPermQueue(available)
          setError('该审批已处理或已过期')
        }
      } else {
        setPermQueue(available)
      }
    } catch (err) {
      if (routeAgentRef.current !== forAgent) return
      if (!handleApiError(err)) {
        /* keep last queue; transient offline is ok */
      }
    }
  }, [approvalRequestId, instanceId, agentId, navigate])

  useEffect(() => {
    if (!instanceId || !agentId) return
    let cancelled = false
    void (async () => {
      if (!cancelled) await refreshPerms()
    })()
    const poll = window.setInterval(() => {
      if (!cancelled) void refreshPerms()
    }, POLL_MS)
    const tick = window.setInterval(() => setTick((n) => n + 1), 1000)
    return () => {
      cancelled = true
      window.clearInterval(poll)
      window.clearInterval(tick)
    }
  }, [instanceId, agentId, refreshPerms])

  /** Track whether user is near bottom; trigger older load near top */
  function onThreadScroll() {
    const el = threadRef.current
    if (!el) return
    const distanceBottom = el.scrollHeight - el.scrollTop - el.clientHeight
    stickToBottomRef.current = distanceBottom < 80
    if (el.scrollTop < 48) void loadOlder()
  }

  const taskPlanOn = !!visibleAgent && agentTaskPlanEnabled(visibleAgent.payload)
  const autoReviewOn = agentAutoReview(visibleAgent?.payload)
  const approveAllOn = agentAutoApproveAll(visibleAgent?.payload)
  const busy = !routeLoading && (agentBusy(visibleAgent?.status) || awaitingReply)
  const displayRows = useMemo(
    () => routeLoading ? [] : buildMobileChatRows(messages, busy),
    [messages, busy, routeLoading],
  )
  const interruptedMessageIds = useMemo(() => interruptedUserMessageIds(messages), [messages])
  const pendingPerm = permQueue[0] ?? null
  const pendingMore = Math.max(0, permQueue.length - 1)

  useEffect(() => {
    if (busy && !busyStartedAt) setBusyStartedAt(Math.floor(Date.now() / 1000))
    if (!busy && busyStartedAt) setBusyStartedAt(0)
  }, [busy, busyStartedAt])

  /** 对话中忙碌 / 等待回复时立刻上岛（不必回到列表） */
  useEffect(() => {
    if (!visibleAgent) return
    if (!busy) return
    void syncIslandOptimisticAgent(visibleAgent, { forceBusy: true, instanceId })
  }, [visibleAgent, busy, awaitingReply, instanceId])

  /** 队列角标轮询 */
  useEffect(() => {
    if (!instanceId || !agentId) return undefined
    void refreshTaskQueueBadge()
    const timer = window.setInterval(() => void refreshTaskQueueBadge(), 5000)
    return () => window.clearInterval(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [instanceId, agentId, busy])

  /** 活跃 Task Plan：待确认自动弹窗；执行中可查看 */
  useEffect(() => {
    if (!instanceId || !agentId || !taskPlanOn) {
      setActivePlan(null)
      return undefined
    }
    let cancelled = false
    async function pullPlan() {
      try {
        const plan = await fetchActiveTaskPlan(instanceId, agentId)
        if (cancelled) return
        setActivePlan(plan)
        if (plan?.phase === 'awaiting_confirm') {
          setTaskPlanSheetOpen(true)
        } else {
          // PC 或其他移动端已处理后，按共享状态自动收起过期弹窗。
          setTaskPlanSheetOpen(false)
        }
      } catch {
        /* 离线忽略 */
      }
    }
    void pullPlan()
    const timer = window.setInterval(() => void pullPlan(), 4000)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [instanceId, agentId, taskPlanOn, awaitingReply])

  const activeTask = useMemo(() => {
    const running = tasks.find((t) => {
      const s = String(t.status || '').toLowerCase()
      return s === 'running' || s === 'in_progress' || s === 'active' || s === 'busy'
    })
    return running || tasks[0] || null
  }, [tasks])

  const activeProgress = Math.min(
    100,
    Math.max(
      0,
      Math.round(
        Number(
          activePlan?.progress ??
            activeTask?.payload?.progress ??
            0,
        ) || 0,
      ),
    ),
  )

  /** Short AI-style title for the top progress strip (≤8 chars, no user raw text) */
  const progressTitle = useMemo(
    () => resolveProgressTaskTitle(activePlan, !!activeTask),
    [activePlan, activeTask],
  )

  const runStartedAt = agentRunStartedAt(visibleAgent?.payload) ?? (awaitSinceRef.current > 0
    ? Math.floor(awaitSinceRef.current / 1000)
    : busyStartedAt || Math.floor(Date.now() / 1000))
  const activeSteps: string[] = useMemo(() => {
    const raw = activeTask?.payload?.steps
    if (Array.isArray(raw)) return raw.map((s) => String(s))
    const message = String(activeTask?.payload?.message || '')
    return message ? [message] : []
  }, [activeTask])

  /** Pick images from album / camera */
  function onPickImages(files: FileList | null) {
    if (!files?.length) return
    const { next, overflow } = appendPendingImages(pendingImages, Array.from(files))
    setPendingImages(next)
    if (overflow) setError(`最多附带 ${MAX_CHAT_IMAGES} 张图片`)
  }

  /** Remove one pending preview before send */
  function onRemovePending(localId: string) {
    setPendingImages((prev) => {
      const target = prev.find((p) => p.localId === localId)
      if (target) revokePendingImages([target])
      return prev.filter((p) => p.localId !== localId)
    })
  }

  /** Compress + upload pending images, then ask with attachments */
  async function ensureUploaded(items: PendingImage[]) {
    const out: { id: string; url: string; mime: string; name: string }[] = []
    for (const it of items) {
      if (it.uploaded?.url || it.uploaded?.id) {
        out.push(it.uploaded)
        continue
      }
      setPendingImages((prev) =>
        prev.map((p) => (p.localId === it.localId ? { ...p, uploading: true, error: '' } : p)),
      )
      try {
        if (!it.file) throw new Error('待发送图片缺少本地文件')
        const blob = await compressImageFile(it.file)
        const b64 = await blobToBase64(blob)
        const name = (it.file.name || 'mobile.jpg').replace(/\.[^.]+$/, '') + '.jpg'
        const att = await uploadChatImage(instanceId, agentId, b64, name)
        setPendingImages((prev) =>
          prev.map((p) =>
            p.localId === it.localId ? { ...p, uploading: false, uploaded: att } : p,
          ),
        )
        out.push(att)
      } catch (err) {
        const msg = err instanceof Error ? err.message : '上传失败'
        setPendingImages((prev) =>
          prev.map((p) =>
            p.localId === it.localId ? { ...p, uploading: false, error: msg } : p,
          ),
        )
        throw err
      }
    }
    return out
  }

  /** 刷新队列角标 */
  async function refreshTaskQueueBadge() {
    if (!instanceId || !agentId) return
    try {
      const v = await fetchTaskQueue(instanceId, agentId)
      setTqActive(Number(v.active) || (v.hold ? 1 : 0))
    } catch {
      /* ignore */
    }
  }

  /** 真正发往 Mac；mode 用于忙碌打断/入队 */
  async function dispatchAsk(
    forInstance: string,
    forAgent: string,
    q: string,
    atts: ChatImageAttachment[],
    mode?: AskMode,
    uploadingMessageId?: string,
  ) {
    const renderOptimistic = shouldRenderOptimisticAsk(mode)
    const optimisticId = renderOptimistic ? (uploadingMessageId || `local-${Date.now()}`) : ''
    if (renderOptimistic) {
      const optimistic: LocalBubble = {
        message_id: optimisticId,
        agent_id: forAgent,
        role: 'user',
        content: q,
        payload: atts.length ? { attachments: atts } : {},
        created_at: Date.now(),
        synced_at: Date.now(),
        pending: true,
      }
      arrivingIdsRef.current.set(optimisticId, 0)
      setMessages((prev) => sortMessages(uploadingMessageId
        ? prev.map((m) => m.message_id === uploadingMessageId ? optimistic : m)
        : [...prev, optimistic]))
      stickToBottomRef.current = true
      awaitSinceRef.current = Date.now()
      replySeenRef.current = new Set(
        messages.filter((m) => m.role === 'assistant' && !m.pending).map((m) => m.message_id),
      )
      awaitingRef.current = true
      setAwaitingReply(true)
      setAgent((prev) => (prev ? { ...prev, status: 'running' } : prev))
    }
    try {
      await askAgent(forInstance, forAgent, q, atts, mode)
      if (routeAgentRef.current !== forAgent) return
      if (mode === 'enqueue') {
        // 只提示已入队；真正出队执行后，服务端会把用户消息同步到聊天区。
        showQueueToast(t('tq.enqueuedToast'))
        void refreshTaskQueueBadge()
      }
      await syncThenRefresh()
      void refreshTaskQueueBadge()
      followUpTimersRef.current.forEach((id) => window.clearTimeout(id))
      followUpTimersRef.current = [2_000, 6_000, 12_000].map((ms) =>
        window.setTimeout(() => {
          if (routeAgentRef.current === forAgent) void syncThenRefresh()
        }, ms),
      )
    } catch (err) {
      if (routeAgentRef.current !== forAgent) return
      awaitingRef.current = false
      setAwaitingReply(false)
      if (!handleApiError(err)) {
        setError(err instanceof Error ? err.message : '发送失败')
        if (optimisticId) {
          setMessages((prev) =>
            prev.map((m) =>
              m.message_id === optimisticId
                ? { ...m, failed: true, pending: false, queued: false }
                : m,
            ),
          )
        }
      }
    }
  }

  /** Send — 忙碌时先弹队列二选一 */
  async function onSend() {
    const q = question.trim()
    if (sending || tqChoice) return
    if (!q && pendingImages.length === 0) return
    const forAgent = agentId
    const forInstance = instanceId
    // 上传图片可能耗时；先显示文字，再在同一条乐观消息上补齐附件。
    const uploadingMessageId = q && pendingImages.length && !busy ? `local-upload-${Date.now()}` : ''
    if (uploadingMessageId) {
      arrivingIdsRef.current.set(uploadingMessageId, 0)
      setMessages((prev) => sortMessages([...prev, {
        message_id: uploadingMessageId,
        agent_id: forAgent,
        role: 'user',
        content: q,
        payload: {},
        created_at: Date.now(),
        synced_at: Date.now(),
        pending: true,
      }]))
      stickToBottomRef.current = true
    }
    tapHaptic()
    setSending(true)
    setError(null)
    try {
      const atts = await ensureUploaded(pendingImages)
      if (routeAgentRef.current !== forAgent) return
      setQuestion('')
      saveChatDraft(forInstance, forAgent, '')
      revokePendingImages(pendingImages)
      setPendingImages([])
      if (busy) {
        setTqChoice({ question: q, attachments: atts })
        return
      }
      await dispatchAsk(forInstance, forAgent, q, atts, undefined, uploadingMessageId || undefined)
    } catch (err) {
      if (routeAgentRef.current !== forAgent) return
      if (uploadingMessageId) {
        arrivingIdsRef.current.delete(uploadingMessageId)
        setMessages((prev) => prev.filter((m) => m.message_id !== uploadingMessageId))
      }
      if (!handleApiError(err)) {
        setError(err instanceof Error ? err.message : '发送失败')
      }
    } finally {
      if (routeAgentRef.current === forAgent) setSending(false)
    }
  }

  /** 弹层：打断 */
  async function onTqInterrupt() {
    if (!tqChoice || tqChoiceBusy) return
    const payload = tqChoice
    setTqChoiceBusy(true)
    setTqChoice(null)
    try {
      setSending(true)
      await dispatchAsk(instanceId, agentId, payload.question, payload.attachments, 'interrupt')
    } finally {
      setTqChoiceBusy(false)
      setSending(false)
    }
  }

  /** 弹层：入队 */
  async function onTqEnqueue() {
    if (!tqChoice || tqChoiceBusy) return
    const payload = tqChoice
    setTqChoiceBusy(true)
    setTqChoice(null)
    try {
      setSending(true)
      await dispatchAsk(instanceId, agentId, payload.question, payload.attachments, 'enqueue')
    } finally {
      setTqChoiceBusy(false)
      setSending(false)
    }
  }

  /** 弹层：取消回填 */
  function onTqCancel() {
    if (!tqChoice || tqChoiceBusy) return
    setQuestion(tqChoice.question)
    saveChatDraft(instanceId, agentId, tqChoice.question)
    setTqChoice(null)
  }

  /** Copy assistant reply body */
  async function onCopyMessage(id: string, text: string) {
    const t = text.trim()
    if (!t) return
    const ok = await copyToClipboard(t)
    if (!ok) return
    setCopiedId(id)
    window.setTimeout(() => setCopiedId((cur) => (cur === id ? null : cur)), 1600)
  }

  /** Toggle task plan on Mac */
  async function onTogglePlan(next: boolean) {
    if (!agent || planBusy) return
    setPlanBusy(true)
    try {
      await setAgentTaskPlan(instanceId, agentId, next)
      setAgent({
        ...agent,
        payload: { ...agent.payload, task_plan_enabled: next },
      })
    } catch (err) {
      if (!handleApiError(err)) {
        setError(err instanceof Error ? err.message : '切换失败')
      }
    } finally {
      setPlanBusy(false)
    }
  }

  /** Stop current run */
  async function onStop() {
    try {
      await stopAgent(instanceId, agentId)
      await refresh()
    } catch (err) {
      if (!handleApiError(err)) {
        setError(err instanceof Error ? err.message : '终止失败')
      }
    }
  }

  /** 拉取电脑 JEV 是否可用 */
  async function loadJevReady(): Promise<boolean> {
    try {
      const st = await fetchJevosSettings(instanceId, { force: true })
      const ok = !!st.enabled && !!st.healthy
      setJevReady(ok)
      setJevHint(ok ? '' : '请先在电脑端开启自动审核引擎')
      return ok
    } catch {
      setJevReady(false)
      setJevHint('无法检测电脑端审核引擎状态')
      return false
    }
  }

  useEffect(() => {
    if (approveSettingsOpen) void loadJevReady()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [approveSettingsOpen, instanceId])

  /** Toggle「自动审核」on Mac */
  async function onToggleAutoReview(next: boolean) {
    if (!agent || autoReviewBusy || approveAllOn) return
    if (next) {
      const ok = jevReady || (await loadJevReady())
      if (!ok) {
        setError(jevHint || '请先在电脑端开启自动审核引擎')
        return
      }
    }
    setAutoReviewBusy(true)
    try {
      await setAgentAutoReview(instanceId, agentId, next)
      setAgent({
        ...agent,
        payload: { ...agent.payload, auto_review: next },
      })
    } catch (err) {
      if (!handleApiError(err)) {
        setError(err instanceof Error ? err.message : '自动审核开关失败')
      }
    } finally {
      setAutoReviewBusy(false)
    }
  }

  /** Toggle「命令全部审批通过」on Mac */
  async function onToggleApproveAll(next: boolean) {
    if (!agent || approveAllBusy) return
    setApproveAllBusy(true)
    try {
      await setAgentAutoApproveAll(instanceId, agentId, next)
      setAgent({
        ...agent,
        payload: { ...agent.payload, auto_approve_all: next },
      })
    } catch (err) {
      if (!handleApiError(err)) {
        setError(err instanceof Error ? err.message : '全部审批通过开关失败')
      }
    } finally {
      setApproveAllBusy(false)
    }
  }

  /** Decide a pending permission card */
  async function onDecide(behavior: 'allow' | 'deny' | 'allow_session') {
    if (!pendingPerm || permBusy) return
    const rid = pendingPerm.request_id
    setPermBusy(true)
    // 先出队再请求，避免等待 enqueue 时轮询又弹回来
    decidedIdsRef.current.add(rid)
    setPermQueue((q) => q.filter((p) => p.request_id !== rid))
    try {
      await decidePermission(instanceId, agentId, rid, behavior)
      invalidateIslandSync()
      if (approvalRequestId === rid) {
        navigate(
          `/instances/${encodeURIComponent(instanceId)}/agents/${encodeURIComponent(agentId)}/chat`,
          { replace: true },
        )
      }
    } catch (err) {
      decidedIdsRef.current.delete(rid)
      if (!handleApiError(err)) {
        setError(err instanceof Error ? err.message : '授权失败')
        void refreshPerms()
      }
    } finally {
      setPermBusy(false)
    }
  }

  const title = visibleAgent?.display_name || agentId || '对话'
  const jellyColor = resolveMirrorJellyColor(visibleAgent)
  const ctxUsage = agentContextUsage(visibleAgent?.payload)
  const renderCommandProcess = (group: { key: string; commands: PublicMirrorMessage[]; live: boolean }, actions?: ReactNode) => (
    <CommandProcess key={group.key} count={group.commands.length} live={group.live} actions={actions}>
      {group.commands.map((command) => {
        const parsed = parseCommandMessage(command.content, command.payload)
        return (
          <article
            key={command.message_id}
            className={`chat-bubble bubble-special bubble-command role-command${arrivingIdsRef.current.has(command.message_id) ? ' bubble-arriving' : ''}`}
            style={arrivingIdsRef.current.has(command.message_id) ? { animationDelay: `${arrivingIdsRef.current.get(command.message_id)! * 45}ms` } : undefined}
            onAnimationEnd={(event) => {
              if (event.target === event.currentTarget && event.animationName === 'chat-bubble-arrive') {
                arrivingIdsRef.current.delete(command.message_id)
              }
            }}
          >
            <header>
              <span>{parsed.decision === 'deny' ? '已拒绝命令' : '已执行命令'}</span>
              {parsed.by ? <span className="cmd-by">{byLabel(parsed.by)}</span> : null}
            </header>
            <CmdBlock content={command.content} payload={command.payload} />
          </article>
        )
      })}
    </CommandProcess>
  )
  return (
    <PageShell
      title={title}
      bodyClassName="page-body-chat"
      header={
        <MobileChatHeader
          key={currentRouteKey}
          instanceId={instanceId}
          agent={visibleAgent}
          busy={busy}
          swipeDrawer
          onOpenAgentSettings={() => setAgentSettingsOpen(true)}
        />
      }
    >
      <div className="chat-layout">
        {queueToast ? (
          <div key={queueToast.id} className="chat-queue-toast" role="status" aria-live="polite">
            <svg viewBox="0 0 20 20" aria-hidden="true">
              <path d="m5.5 10.2 2.8 2.8 6.2-6.2" />
            </svg>
            <span>{queueToast.message}</span>
          </div>
        ) : null}
        {!routeLoading && (taskPlanOn || error) ? (
          <div className="chat-sticky-top chat-status-strip">
            {taskPlanOn ? (
              <button
                type="button"
                key="progress-strip"
                className="progress-strip progress-strip-slide"
                onClick={() => setProgressOpen(true)}
                aria-label={`任务进度 ${progressTitle} ${activeProgress}%`}
              >
                <div className="progress-strip-title">{progressTitle}</div>
                <div className="progress-strip-track-row">
                  <div className="agent-progress-bar is-ink is-pulse" aria-hidden>
                    <div style={{ width: `${activeProgress}%` }} />
                  </div>
                  <span className="progress-strip-pct">{activeProgress}%</span>
                </div>
              </button>
            ) : null}
            {error ? <p className="error-banner">{error}</p> : null}
          </div>
        ) : null}

        <div
          className="chat-thread"
          ref={threadRef}
          onScroll={onThreadScroll}
        >
          {routeLoading ? (
            <div className="chat-history-loading" role="status" aria-live="polite">
              <span className="chat-history-loading-dots" aria-hidden>
                <i />
                <i />
                <i />
              </span>
              <span>正在加载聊天记录</span>
            </div>
          ) : null}
          {!routeLoading && loadingOlder ? <p className="muted chat-thread-hint">加载更早消息…</p> : null}
          {!routeLoading && !loadingOlder && hasMoreOlder ? (
            <p className="muted chat-thread-hint">上滑加载更早消息</p>
          ) : null}
          {!routeLoading && !loadingOlder && !hasMoreOlder && messages.length > 0 ? (
            <p className="muted chat-thread-hint">没有更早的消息了</p>
          ) : null}
          {!routeLoading && messages.length === 0 ? (
            <p className="muted chat-thread-hint">暂无消息，发送一条开始对话</p>
          ) : null}
          {displayRows.map((row) => {
            if (row.kind === 'commands') {
              return renderCommandProcess(row)
            }
            const m = row.message
            const role = m.role ?? 'unknown'
            const isUser = role === 'user'
            const isAssistant = role === 'assistant'
            const isCommand = role === 'command'
            const isAuto = role === 'auto'
            const isSystem = role === 'system'
            const isStatus = role === 'status'
            const isInvokeQuote = role === 'invoke_quote'
            const isInvokeDivider = role === 'invoke_divider'
            const isSpecial =
              isCommand || isAuto || isSystem || isStatus || isInvokeQuote || isInvokeDivider
            const cmd = isCommand ? parseCommandMessage(m.content, m.payload) : null
            const imageAttachments = attachmentsFromPayload(m.payload).filter((image) => !!image.url)
            const label = isUser
              ? '你'
              : isAssistant
                ? title
                : isCommand
                  ? cmd?.decision === 'deny'
                    ? '已拒绝命令'
                    : '已执行命令'
                  : isAuto
                    ? '自动审核'
                    : isSystem
                      ? '系统'
                      : isStatus
                        ? '状态'
                        : isInvokeQuote
                          ? `引用 · ${String(m.payload?.callee_name || '同事')}`
                          : isInvokeDivider
                            ? '调用记录'
                          : role || '消息'

            const copyAction = isAssistant ? (
              <button
                type="button"
                className={`bubble-copy${copiedId === m.message_id ? ' is-copied' : ''}`}
                aria-label={copiedId === m.message_id ? '已复制' : '复制消息'}
                title={copiedId === m.message_id ? '已复制' : '复制消息'}
                onClick={() => void onCopyMessage(m.message_id, m.content || '')}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <rect x="8" y="8" width="12" height="12" rx="2" />
                  <path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" />
                </svg>
              </button>
            ) : null

            return (
              <div key={m.message_id} className={`chat-message-group${isUser ? ' is-user' : ''}`}>
              {isAssistant ? (
                <div className="chat-agent-row">
                  <div className="chat-agent-identity">
                    <JellyAvatar className="bubble-agent-avatar" instanceId={instanceId} pack={resolveMirrorAvatarPackRef(visibleAgent)} color={jellyColor} size={22} state="idle" />
                    <div className="bubble-agent-head">
                      <span className="bubble-agent-name">{label}</span>
                    </div>
                  </div>
                  <div className="chat-agent-content">
                    <article
                      className={`chat-bubble role-${role} bubble-assistant${m.failed ? ' failed' : ''}${arrivingIdsRef.current.has(m.message_id) ? ' bubble-arriving' : ''}`}
                      style={arrivingIdsRef.current.has(m.message_id) ? { animationDelay: `${arrivingIdsRef.current.get(m.message_id)! * 45}ms` } : undefined}
                      onAnimationEnd={(event) => {
                        if (event.target === event.currentTarget && event.animationName === 'chat-bubble-arrive') arrivingIdsRef.current.delete(m.message_id)
                      }}
                    >
                      <MarkdownBody content={m.content || ''} />
                    </article>
                    {/* 回复操作与命令审计入口共用一行，展开内容仍留在下方。 */}
                    {row.precedingCommands
                      ? renderCommandProcess(row.precedingCommands, copyAction)
                      : <div className="chat-message-actions">{copyAction}</div>}
                  </div>
                </div>
              ) : (
              <article
                className={`chat-bubble role-${role}${isUser ? ' bubble-user' : ''}${isSpecial ? ' bubble-special' : ''}${isCommand ? ' bubble-command' : ''}${m.failed ? ' failed' : ''}${m.pending ? ' pending' : ''}${m.queued ? ' queued' : ''}${arrivingIdsRef.current.has(m.message_id) ? ' bubble-arriving' : ''}`}
                style={arrivingIdsRef.current.has(m.message_id) ? { animationDelay: `${arrivingIdsRef.current.get(m.message_id)! * 45}ms` } : undefined}
                onAnimationEnd={(event) => {
                  if (event.target === event.currentTarget && event.animationName === 'chat-bubble-arrive') {
                    arrivingIdsRef.current.delete(m.message_id)
                  }
                }}
              >
                <header>
                  <span>{label}</span>
                  {isCommand && cmd?.by ? <span className="cmd-by">{byLabel(cmd.by)}</span> : null}
                  {m.failed
                    ? ` · ${t('chat.sendFailed')}`
                    : m.pending
                      ? ` · ${t('chat.sending')}`
                      : m.queued
                        ? ` · ${t('tq.queuedLabel')}`
                        : ''}
                </header>
                {isCommand ? (
                  <CmdBlock content={m.content} payload={m.payload} />
                ) : isAuto ? (
                  <div className="auto-trace">
                    {String(m.payload?.note || 'AI 已自动放行')}{' '}
                    <code>{m.content || ''}</code>
                  </div>
                ) : isSystem ? (
                  <div className="system-note">{m.content || ''}</div>
                ) : isStatus ? (
                  <pre className="status-snap">{m.content || ''}</pre>
                ) : isInvokeDivider ? (
                  <div className="divider-msg">{m.content || ''}</div>
                ) : isInvokeQuote ? (
                  <details className="quote-msg">
                    <summary>{String(m.payload?.callee_name || '同事')} 的结果</summary>
                    <MarkdownBody content={m.content || ''} />
                  </details>
                ) : (
                  <p className="bubble-plain">{m.content || ''}</p>
                )}
              </article>
              )}
              {imageAttachments.length ? (
                <ChatImageGallery instanceId={instanceId} images={imageAttachments} onOpen={openImageGallery} />
              ) : null}
              {isUser && interruptedMessageIds.has(m.message_id) ? (
                <button
                  type="button"
                  className="chat-restore-draft"
                  disabled={!!restoringMessageId || restoredMessageIds.has(m.message_id)}
                  aria-label={restoredMessageIds.has(m.message_id) ? '已恢复到输入框' : '恢复到输入框'}
                  title={restoredMessageIds.has(m.message_id) ? '已恢复到输入框' : '恢复到输入框'}
                  onClick={() => void restoreInterruptedMessage(m, imageAttachments)}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M9 7H5V3" />
                    <path d="M5.6 7.3A8 8 0 1 1 4.2 15" />
                  </svg>
                </button>
              ) : null}
              </div>
            )
          })}
          {/* 消息发送后保留原有的动态加载提示，直到新回复到达。 */}
          {busy ? (
            <ChatThinkingTip
              color={jellyColor}
              instanceId={instanceId}
              pack={resolveMirrorAvatarPackRef(visibleAgent)}
              runStartedAt={runStartedAt || null}
            />
          ) : null}
          <div ref={bottomRef} className="chat-thread-end" aria-hidden />
        </div>

        <div className="chat-composer" ref={composerRef}>
          <TaskQueueChoiceSheet
            open={!!tqChoice}
            busy={tqChoiceBusy}
            onInterrupt={() => void onTqInterrupt()}
            onEnqueue={() => void onTqEnqueue()}
            onCancel={onTqCancel}
          />
          {pendingImages.length > 0 ? (
            <div className="chat-attach-preview" aria-label="待发送图片">
              {pendingImages.map((it) => (
                <div key={it.localId} className={`chat-attach-thumb${it.uploading ? ' uploading' : ''}${it.error ? ' err' : ''}`}>
                  <button type="button" className="chat-attach-thumb-open" aria-label="放大查看图片" onClick={() => openPendingImage(it)}>
                    <img src={it.previewUrl} alt="" />
                  </button>
                  {it.uploading ? <span className="chat-attach-spin" aria-hidden /> : null}
                  {it.error ? <span className="chat-attach-err" title={it.error}>!</span> : null}
                  <button type="button" className="chat-attach-rm" aria-label="移除图片" disabled={sending} onClick={(e) => { e.stopPropagation(); onRemovePending(it.localId) }}>×</button>
                </div>
              ))}
            </div>
          ) : null}
          <button
            type="button"
            className="composer-model-chip"
            title={composerModelLabel(visibleAgent, t('composer.defaultModel'))}
            aria-label={`${t('composer.model')}: ${composerModelLabel(visibleAgent, t('composer.defaultModel'))}`}
            onClick={() => setAgentSettingsOpen(true)}
          >
            {composerModelLabel(visibleAgent, t('composer.defaultModel'))}
          </button>
          <div className="chat-composer-row">
            <input ref={albumInputRef} type="file" accept="image/*" multiple hidden onChange={(e) => { onPickImages(e.target.files); e.target.value = '' }} />
            <button
              type="button"
              className={`composer-round-btn composer-more-btn${composerMenuOpen ? ' is-open' : ''}`}
              aria-label="更多功能"
              aria-expanded={composerMenuOpen}
              onClick={() => {
                tapHaptic()
                setComposerMenuOpen((open) => !open)
              }}
            >
              <PlusIcon />
              {tqActive > 0 ? <em className="composer-menu-badge">{tqActive > 9 ? '9+' : tqActive}</em> : null}
            </button>
            <div className="composer-input-wrap">
              <textarea
                ref={composerInputRef}
                rows={1}
                className="chat-composer-field"
                value={question}
                onChange={(e) => setQuestion(e.target.value)}
                onFocus={() => {
                  // 用户正在查看历史消息时不抢回到底部；仅在原本贴底时跟随键盘轻微校正。
                  if (stickToBottomRef.current) {
                    window.setTimeout(() => scrollThreadToBottom('smooth'), 80)
                  }
                }}
                placeholder={busy ? '输入插话内容…' : '输入消息…'}
              />
              {busy ? (
                <button
                  type="button"
                  className="composer-send-btn is-stop"
                  aria-label={t('composer.stop')}
                  title={t('composer.stop')}
                  onClick={() => void onStop()}
                >
                  <StopIcon size={15} />
                </button>
              ) : (
                <button
                  type="button"
                  className="composer-send-btn"
                  aria-label={sending ? '发送中' : '发送'}
                  title={sending ? '发送中' : '发送'}
                  disabled={sending || (!question.trim() && pendingImages.length === 0)}
                  onClick={() => void onSend()}
                >
                  <SendIcon />
                </button>
              )}
            </div>
            {busy ? (
              <button
                type="button"
                className="composer-send-btn composer-interrupt-btn is-interrupt"
                aria-label={sending ? '发送中' : '发送插话'}
                title={sending ? '发送中' : '发送插话'}
                disabled={sending || (!question.trim() && pendingImages.length === 0)}
                onClick={() => void onSend()}
              >
                <SendIcon />
              </button>
            ) : null}
          </div>
          {composerMenuMounted ? (
            <div
              className={`composer-menu${composerMenuOpen ? ' is-open' : ' is-closing'}`}
              role="menu"
              aria-label="更多聊天功能"
              aria-hidden={!composerMenuOpen}
            >
              <button type="button" role="menuitem" disabled={sending || pendingImages.length >= MAX_CHAT_IMAGES} onClick={() => { setComposerMenuOpen(false); albumInputRef.current?.click() }}>
                <ImageIcon />
                <span>图片上传</span>
              </button>
              <button type="button" role="menuitem" disabled={!visibleAgent} onClick={() => { setComposerMenuOpen(false); setTqListOpen(true) }}>
                <QueueIcon />
                <span>任务队列</span>
                {tqActive > 0 ? <em>{tqActive > 9 ? '9+' : tqActive}</em> : null}
              </button>
              <button type="button" role="menuitemcheckbox" aria-checked={taskPlanOn} disabled={planBusy || !visibleAgent} onClick={() => { setComposerMenuOpen(false); void onTogglePlan(!taskPlanOn) }}>
                <TaskPlanIcon />
                <span>任务规划</span>
                <small>{taskPlanOn ? '已开启' : '已关闭'}</small>
              </button>
              <button type="button" role="menuitem" disabled={!visibleAgent} onClick={() => { setComposerMenuOpen(false); setApproveSettingsOpen(true) }}>
                <SlidersIcon />
                <span>命令审批设置</span>
                {(approveAllOn || autoReviewOn) ? <i className="composer-menu-dot" aria-label="已启用" /> : null}
              </button>
              <div className="composer-menu-context" aria-label="上下文使用量">
                <ContextRing usage={ctxUsage} />
                <span>上下文使用量</span>
              </div>
            </div>
          ) : null}
        </div>
      </div>

      <Modal
        open={approveSettingsOpen}
        title="命令审批设置"
        onClose={() => !autoReviewBusy && !approveAllBusy && setApproveSettingsOpen(false)}
        footer={
          <button
            type="button"
            className="btn primary"
            disabled={autoReviewBusy || approveAllBusy}
            onClick={() => setApproveSettingsOpen(false)}
          >
            关闭
          </button>
        }
      >
        <p className="modal-hint">
          控制本数字人命令授权策略。Hard Deny（如关机）仍不可绕过。与 PC 管理台同步。
        </p>
        <label className="policy-row">
          <div>
            <div className="policy-label">命令全部审批通过</div>
            <p className="muted policy-hint">
              开启后无需人工审批，全部自动通过；自动通过记录写入数据库，最多保留 7 天
            </p>
          </div>
          <input
            type="checkbox"
            checked={approveAllOn}
            disabled={approveAllBusy || !visibleAgent}
            onChange={(e) => void onToggleApproveAll(e.target.checked)}
          />
        </label>
        <label className="policy-row">
          <div>
            <div className="policy-label">自动审核</div>
            <p className="muted policy-hint">
              {jevReady
                ? '开启后由电脑端审核非常规命令（仍可能弹窗）'
                : jevHint || '请先在电脑端启用自动审核引擎'}
            </p>
          </div>
          <input
            type="checkbox"
            checked={autoReviewOn}
            disabled={autoReviewBusy || approveAllOn || !visibleAgent || !jevReady}
            onChange={(e) => void onToggleAutoReview(e.target.checked)}
          />
        </label>
      </Modal>

      <Modal
        open={Boolean(pendingPerm)}
        title={
          pendingPerm
            ? `申请授权 · 剩余 ${remainSec(pendingPerm.deadline)}s`
            : '申请授权'
        }
        onClose={() => {
          /* must decide; mask click ignored while pending */
        }}
        footer={
          pendingPerm ? (
            <div className="perm-actions">
              <button
                type="button"
                className="btn danger outline"
                disabled={permBusy}
                onClick={() => void onDecide('deny')}
              >
                拒绝
              </button>
              <button
                type="button"
                className="btn primary"
                disabled={permBusy}
                onClick={() => void onDecide('allow')}
              >
                本次允许
              </button>
              <button
                type="button"
                className="btn primary"
                disabled={permBusy}
                onClick={() => void onDecide('allow_session')}
              >
                本次会话允许
              </button>
            </div>
          ) : null
        }
      >
        {pendingPerm ? (
          <>
            {pendingPerm.note ? <p className="modal-hint">{pendingPerm.note}</p> : null}
            <div className="perm-tool">{pendingPerm.tool_name || 'Tool'}</div>
            <CmdBlock
              startExpanded
              content={pendingPerm.summary}
              payload={{
                command: pendingPerm.summary,
                risk: pendingPerm.risk,
                meaning: pendingPerm.meaning,
                note: pendingPerm.note,
                decision: 'ask',
              }}
            />
            {pendingMore > 0 ? <p className="muted">+{pendingMore} 条排队中</p> : null}
            <p className="muted policy-hint">
              Hard Deny 不可绕过。会话允许仅匹配规范化命令签名。超时自动拒绝。
            </p>
          </>
        ) : null}
      </Modal>

      <Modal
        open={progressOpen}
        title="任务进度"
        onClose={() => setProgressOpen(false)}
        footer={
          <button type="button" className="btn primary" onClick={() => setProgressOpen(false)}>
            关闭
          </button>
        }
      >
        {activeTask || activePlan ? (
          <>
            <p className="modal-hint">{progressTitle}</p>
            <div className="progress-strip-track-row">
              <div className="agent-progress-bar is-ink is-pulse" aria-hidden>
                <div style={{ width: `${activeProgress}%` }} />
              </div>
              <span className="progress-strip-pct">{activeProgress}%</span>
            </div>
            {activeSteps.length > 0 ? (
              <ol className="progress-steps">
                {activeSteps.map((s, i) => (
                  <li key={`${i}-${s}`}>{s}</li>
                ))}
              </ol>
            ) : (
              <p className="muted">
                {String(activePlan?.message || activeTask?.payload?.message || '暂无步骤详情')}
              </p>
            )}
          </>
        ) : (
          <p className="muted">暂无进行中的任务</p>
        )}
      </Modal>

      <AgentSettingsSheet
        open={agentSettingsOpen}
        instanceId={instanceId}
        agentId={agentId}
        agentName={visibleAgent?.display_name ?? undefined}
        onClose={() => setAgentSettingsOpen(false)}
      />

      {lightboxSrc ? (
        <div
          className="chat-lightbox"
          role="dialog"
          aria-modal="true"
          aria-label="图片预览"
          onClick={closeLightbox}
          onTouchStart={(event) => { lightboxTouchStartRef.current = event.touches[0]?.clientX ?? null }}
          onTouchEnd={(event) => {
            const start = lightboxTouchStartRef.current
            lightboxTouchStartRef.current = null
            if (start == null) return
            const delta = (event.changedTouches[0]?.clientX ?? start) - start
            if (Math.abs(delta) > 45) moveLightbox(delta < 0 ? 1 : -1)
          }}
        >
          <button
            type="button"
            className="chat-lightbox-close"
            aria-label="关闭"
            onClick={(e) => {
              e.stopPropagation()
              closeLightbox()
            }}
          >
            ×
          </button>
          {lightboxPendingId ? (() => {
            const item = pendingImages.find((pending) => pending.localId === lightboxPendingId)
            const eligibility = canEditPendingImage(item)
            return (
              <button
                type="button"
                className="chat-lightbox-edit"
                disabled={!eligibility.ok || sending}
                title={eligibility.reason || '编辑图片'}
                onClick={(event) => {
                  event.stopPropagation()
                  if (!eligibility.ok) return
                  setAnnotationTargetId(lightboxPendingId)
                  closeLightbox()
                }}
              >
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M12 20h9M16.5 3.5a2.1 2.1 0 013 3L8 18l-4 1 1-4z" /></svg>
                编辑图片
              </button>
            )
          })() : null}
          <img src={lightboxSrc} alt="放大图片" onClick={(event) => event.stopPropagation()} />
          {lightboxImages.length > 1 ? (
            <div className="chat-lightbox-controls" onClick={(event) => event.stopPropagation()}>
              <button type="button" aria-label="上一张图片" disabled={lightboxImages.indexOf(lightboxSrc) === 0} onClick={() => moveLightbox(-1)}>‹</button>
              <span>{lightboxImages.indexOf(lightboxSrc) + 1} / {lightboxImages.length}</span>
              <button type="button" aria-label="下一张图片" disabled={lightboxImages.indexOf(lightboxSrc) === lightboxImages.length - 1} onClick={() => moveLightbox(1)}>›</button>
            </div>
          ) : null}
        </div>
      ) : null}

      {annotationTargetId ? (() => {
        const item = pendingImages.find((pending) => pending.localId === annotationTargetId)
        if (!item?.file) return null
        return <ImageAnnotationEditor sourceFile={item.file} sourceUrl={item.previewUrl} onCancel={() => setAnnotationTargetId('')} onSave={saveAnnotatedImage} onError={setError} />
      })() : null}

      <TaskPlanSheet
        open={taskPlanSheetOpen}
        instanceId={instanceId}
        agentId={agentId}
        plan={activePlan}
        onClose={() => setTaskPlanSheetOpen(false)}
        onChanged={() => {
          void fetchActiveTaskPlan(instanceId, agentId).then(setActivePlan)
          invalidateIslandSync()
        }}
        onError={(msg) => setError(msg)}
      />

      <TaskQueueListSheet
        open={tqListOpen}
        instanceId={instanceId}
        agentId={agentId}
        focusTaskId={requestedTaskId}
        onClose={() => {
          closeTaskQueueDeepLink()
          void refreshTaskQueueBadge()
        }}
        onError={(msg) => setError(msg)}
      />
    </PageShell>
  )
}
