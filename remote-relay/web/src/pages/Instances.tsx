import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import {
  clearToken,
  fetchAgents,
  fetchInstances,
  fetchUnlockOtpStatus,
  hasUnlockToken,
  revokeInstancePassword,
  saveReceiveEmail,
  sendUnlockOtp,
  unlockInstance,
  type PublicInstance,
  type UnlockOtpStatus,
} from '../api'
import { confirmSendUnlockOtp } from '../utils/biometricConfirm'
import {
  IconApple,
  IconLaptop,
  IconMore,
  IconMoon,
  IconMonitor,
  IconPlus,
  IconSearch,
  IconSliders,
  IconSun,
  IconWindows,
} from '../components/InstanceIcons'
import { SettingsIcon } from '../components/SettingsIcon'
import { Modal } from '../components/Modal'
import { tapHaptic } from '../haptics'
import { getStoredTheme, toggleTheme, type ThemeMode } from '../utils/theme'
import {
  loadPendingDeepLink,
  navigateToDeepLinkChat,
} from '../utils/deepLink'
import {
  formatPct,
  formatTempC,
  formatUptime,
  hostOsFamily,
  instanceCardSubtitle,
  isInstanceOnline,
} from '../utils/instance'
import {
  chatRoute,
  loadInstanceChatSelection,
  rememberChatSelection,
} from '../utils/chatResume'
import { rememberSettingsBack } from '../utils/settingsNav'
import { hasLanInstanceAccess } from '../utils/connectionSession'

type StatusFilter = 'online' | 'offline'

/** Instances list — B/W prototype layout, light/dark, wired to real APIs */
export function InstancesPage() {
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const unlockTargetId = searchParams.get('unlock') || ''
  const resumeAfterUnlock = searchParams.get('resume') === '1'
  const onboarding = searchParams.get('onboarding') === '1'
  const [items, setItems] = useState<PublicInstance[]>([])
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [busyId, setBusyId] = useState<string | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const [query, setQuery] = useState('')
  /** 底部胶囊：默认看在线实例 */
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('online')
  const [menuId, setMenuId] = useState<string | null>(null)
  const [detailTarget, setDetailTarget] = useState<PublicInstance | null>(null)

  const [enterTarget, setEnterTarget] = useState<PublicInstance | null>(null)
  const [enterPassword, setEnterPassword] = useState('')
  const [enterError, setEnterError] = useState<string | null>(null)
  const [enterBusy, setEnterBusy] = useState(false)
  const [otpStatus, setOtpStatus] = useState<UnlockOtpStatus | null>(null)
  const [otpSending, setOtpSending] = useState(false)
  const [otpHint, setOtpHint] = useState<string | null>(null)
  const [otpUnsupported, setOtpUnsupported] = useState(false)
  const [receiveDraft, setReceiveDraft] = useState('')
  const [receiveBusy, setReceiveBusy] = useState(false)
  const [revokeTarget, setRevokeTarget] = useState<PublicInstance | null>(null)

  /** Load instance list from API */
  const load = useCallback(async () => {
    setError(null)
    try {
      setItems(await fetchInstances())
    } catch (err) {
      const msg = err instanceof Error ? err.message : '加载失败'
      if (msg.includes('Unauthorized') || msg.includes('401')) {
        clearToken()
        navigate('/login', { replace: true })
        return
      }
      setError(msg)
    } finally {
      setLoading(false)
    }
  }, [navigate])

  /** 解锁后恢复该实例最近数字人；无历史时进入一次性数字人选择。 */
  const resumeInstanceChat = useCallback(async (instanceId: string) => {
    const rows = await fetchAgents(instanceId)
    const saved = loadInstanceChatSelection(instanceId)
    const selected = saved && rows.find((item) => item.agent_id === saved.agentId)
    if (!selected) {
      navigate(`/instances/${encodeURIComponent(instanceId)}/start`, { replace: true })
      return
    }
    rememberChatSelection(
      instanceId,
      selected.agent_id,
      selected.payload?.conversation_id as string | number,
    )
    navigate(chatRoute({ instanceId, agentId: selected.agent_id }), { replace: true })
  }, [navigate])

  useEffect(() => {
    void load()
    const tick = window.setInterval(() => setNow(Date.now()), 10_000)
    const refresh = window.setInterval(() => void load(), 15_000)
    return () => {
      window.clearInterval(tick)
      window.clearInterval(refresh)
    }
  }, [load])

  /** 灵动岛深链恢复：实例存在则直达或自动打开密码框。 */
  useEffect(() => {
    if (loading || !unlockTargetId) return
    const target = loadPendingDeepLink()
    const deepLinkTarget = target?.instanceId === unlockTargetId ? target : null
    if (!deepLinkTarget && !resumeAfterUnlock) return
    const instance = items.find((item) => item.instance_id === unlockTargetId)
    if (!instance) {
      setError('目标实例不存在或已被移除')
      return
    }
    if (hasUnlockToken(unlockTargetId) || hasLanInstanceAccess(unlockTargetId)) {
      if (deepLinkTarget) {
        navigateToDeepLinkChat(navigate, deepLinkTarget, {
          pathname: window.location.pathname,
          search: window.location.search,
        })
      } else {
        void resumeInstanceChat(unlockTargetId)
      }
      return
    }
    if (enterTarget?.instance_id !== instance.instance_id) {
      setEnterTarget(instance)
      setEnterPassword('')
      setEnterError(null)
    }
  }, [enterTarget?.instance_id, items, loading, navigate, resumeAfterUnlock, resumeInstanceChat, unlockTargetId])

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    return items.filter((inst) => {
      const online = isInstanceOnline(inst.last_heartbeat_at, now)
      if (statusFilter === 'online' && !online) return false
      if (statusFilter === 'offline' && online) return false
      if (!q) return true
      return (
        inst.display_name.toLowerCase().includes(q) ||
        inst.instance_id.toLowerCase().includes(q)
      )
    })
  }, [items, query, statusFilter, now])

  /** 在线 / 离线数量（底部胶囊角标） */
  const statusCounts = useMemo(() => {
    let online = 0
    let offline = 0
    for (const inst of items) {
      if (isInstanceOnline(inst.last_heartbeat_at, now)) online += 1
      else offline += 1
    }
    return { online, offline }
  }, [items, now])

  /** 切换在线/离线 Tab，原生壳轻触震动 */
  function onStatusTab(next: StatusFilter) {
    if (next === statusFilter) return
    tapHaptic()
    setStatusFilter(next)
  }

  /** 打开解锁弹窗时拉验证码能力 */
  useEffect(() => {
    if (!enterTarget) {
      setOtpStatus(null)
      setOtpHint(null)
      setOtpUnsupported(false)
      setReceiveDraft('')
      return
    }
    let cancelled = false
    void (async () => {
      try {
        const st = await fetchUnlockOtpStatus(enterTarget.instance_id)
        if (!cancelled) {
          setOtpUnsupported(false)
          setOtpStatus(st)
        }
      } catch (err) {
        if (cancelled) return
        const status = (err as { status?: number })?.status
        // 404 = 旧中继包未含验证码 API
        setOtpUnsupported(status === 404)
        setOtpStatus({
          ready: !!enterTarget.unlock_otp_ready,
          smtp_ok: !!enterTarget.unlock_otp_smtp_ok,
          receive_email_set: false,
          receive_email_masked: '',
        })
      }
    })()
    return () => {
      cancelled = true
    }
  }, [enterTarget])

  /** Enter digital-agent list (unlock if needed); skip legacy「功能」hub */
  function onEnterClick(inst: PublicInstance) {
    setMenuId(null)
    if (hasUnlockToken(inst.instance_id) || hasLanInstanceAccess(inst.instance_id)) {
      navigate(`/instances/${encodeURIComponent(inst.instance_id)}/agents`)
      return
    }
    setEnterTarget(inst)
    setEnterPassword('')
    setEnterError(null)
    setOtpHint(null)
    setReceiveDraft('')
  }

  /** 弹窗内保存接收邮箱后刷新 OTP 状态 */
  async function onSaveReceiveInModal() {
    if (!enterTarget || receiveBusy) return
    const email = receiveDraft.trim()
    if (!email) {
      setEnterError('请填写接收邮箱')
      return
    }
    setReceiveBusy(true)
    setEnterError(null)
    try {
      await saveReceiveEmail(email)
      const st = await fetchUnlockOtpStatus(enterTarget.instance_id)
      setOtpStatus(st)
      setOtpHint(st.ready ? '接收邮箱已保存，可点「验证码登录」发码。' : null)
    } catch (err) {
      setEnterError(err instanceof Error ? err.message : '保存接收邮箱失败')
    } finally {
      setReceiveBusy(false)
    }
  }

  /** 验证码登录：Face ID/确认后发码；未就绪时给出明确原因 */
  async function onSendUnlockOtp() {
    if (!enterTarget || otpSending || enterBusy) return
    setEnterError(null)
    setOtpHint(null)
    if (otpUnsupported) {
      setEnterError('当前中继未支持验证码登录，请确认已部署最新 remote-relay 包并重启。')
      return
    }
    if (!otpStatus?.smtp_ok) {
      setEnterError('Mac「远程中继」尚未配置或校验通过发送邮箱 SMTP，校验成功后再试。')
      return
    }
    if (!otpStatus?.receive_email_set) {
      setEnterError('请先填写下方接收邮箱并保存（也可在右上角 ⚙ 设置里填写）。')
      return
    }
    if (!otpStatus.ready) {
      setEnterError('验证码登录尚未就绪')
      return
    }
    const ok = await confirmSendUnlockOtp(otpStatus.receive_email_masked || '')
    if (!ok) return
    setOtpSending(true)
    try {
      const res = await sendUnlockOtp(enterTarget.instance_id)
      setOtpHint(
        `验证码已发送至 ${res.receive_email_masked || '接收邮箱'}，请查收后填入下方（一次性）。`,
      )
    } catch (err) {
      setEnterError(err instanceof Error ? err.message : '发送失败')
    } finally {
      setOtpSending(false)
    }
  }

  /** Submit 6-digit instance password */
  async function submitEnter(e?: FormEvent) {
    e?.preventDefault?.()
    if (!enterTarget || enterBusy) return
    setEnterBusy(true)
    setEnterError(null)
    try {
      await unlockInstance(enterTarget.instance_id, enterPassword.trim())
      const id = enterTarget.instance_id
      setEnterTarget(null)
      setEnterPassword('')
      const pending = loadPendingDeepLink()
      if (pending?.instanceId === id) {
        navigateToDeepLinkChat(navigate, pending, {
          pathname: window.location.pathname,
          search: window.location.search,
        })
      } else if (resumeAfterUnlock) {
        await resumeInstanceChat(id)
      } else {
        navigate(`/instances/${encodeURIComponent(id)}/agents`)
      }
    } catch (err) {
      setEnterError(err instanceof Error ? err.message : '验证失败')
    } finally {
      setEnterBusy(false)
    }
  }

  /** Confirm 注销 */
  async function confirmRevoke() {
    if (!revokeTarget) return
    const id = revokeTarget.instance_id
    setBusyId(id)
    setError(null)
    try {
      await revokeInstancePassword(id)
      setRevokeTarget(null)
      await load()
    } catch (err) {
      setError(err instanceof Error ? err.message : '注销失败')
    } finally {
      setBusyId(null)
    }
  }

  const [theme, setThemeMode] = useState<ThemeMode>(() => getStoredTheme())
  const [bindHintOpen, setBindHintOpen] = useState(false)

  /** Toggle global light/dark (persisted, applies to all pages) */
  function onToggleTheme() {
    setThemeMode(toggleTheme())
  }

  /** Pick B/W host glyph by OS family */
  function renderOsIcon(os: string | undefined) {
    const family = hostOsFamily(os)
    if (family === 'mac') return <IconApple size={22} />
    if (family === 'windows') return <IconWindows size={20} />
    if (family === 'linux') return <IconLaptop size={22} />
    return <IconMonitor size={22} />
  }

  return (
    <div className="page page-fill instances-dark">
      <header className="inst-topbar">
        <div className="inst-topbar-left">
          <h1>实例</h1>
        </div>
        <div className="inst-topbar-right">
          <button
            type="button"
            className="inst-icon-btn"
            aria-label={theme === 'light' ? '切换深色主题' : '切换浅色主题'}
            title={theme === 'light' ? '深色' : '浅色'}
            onClick={onToggleTheme}
          >
            {theme === 'light' ? <IconMoon size={20} /> : <IconSun size={20} />}
          </button>
          <button
            type="button"
            className="inst-icon-btn"
            aria-label="设置"
            title="设置"
            onClick={() => {
              rememberSettingsBack('/instances')
              navigate('/settings')
            }}
          >
            <SettingsIcon size={20} />
          </button>
          <button
            type="button"
            className="inst-add-btn"
            aria-label="绑定实例"
            title="绑定实例"
            onClick={() => setBindHintOpen(true)}
          >
            <IconPlus size={18} />
          </button>
        </div>
      </header>

      <main className="inst-body">
        <div className="inst-toolbar">
          <label className="inst-search">
            <IconSearch size={16} />
            <input
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索实例..."
            />
          </label>
          <button
            type="button"
            className="inst-filter-btn"
            aria-label="筛选"
            title="筛选"
            onClick={() => onStatusTab(statusFilter === 'online' ? 'offline' : 'online')}
          >
            <IconSliders size={18} />
          </button>
        </div>

        {error ? <p className="error-banner">{error}</p> : null}
        {loading ? <p className="inst-muted">加载中…</p> : null}

        <ul className="inst-list">
          {filtered.map((inst) => {
            const online = isInstanceOnline(inst.last_heartbeat_at, now)
            const host = inst.host || {}
            const cpu = formatPct(host.cpu_pct)
            const mem = formatPct(host.mem_pct)
            const disk = formatPct(host.disk_pct)
            const subtitle = instanceCardSubtitle(inst, now)

            return (
              <li key={inst.instance_id} className={`inst-card${online ? '' : ' is-offline'}`}>
                <button
                  type="button"
                  className="inst-card-main"
                  onClick={() => onEnterClick(inst)}
                  aria-label={`进入 ${inst.display_name}`}
                >
                  <div className="inst-card-head">
                    <span className="inst-avatar">{renderOsIcon(host.os)}</span>
                    <div className="inst-card-title">
                      <div className="inst-name-row">
                        <span className={`inst-status-dot-inline ${online ? 'on' : 'off'}`} />
                        <span className="inst-name">{inst.display_name}</span>
                      </div>
                      <div className="inst-sub">{subtitle}</div>
                    </div>
                  </div>

                  {online ? (
                    <div className="inst-metrics">
                      <div className="inst-metric">
                        <div className="inst-metric-top">
                          <span>CPU</span>
                          <strong>{cpu}%</strong>
                        </div>
                        <div className="inst-bar">
                          <div className="inst-bar-fill" style={{ width: `${cpu}%` }} />
                        </div>
                      </div>
                      <div className="inst-metric">
                        <div className="inst-metric-top">
                          <span>内存</span>
                          <strong>{mem}%</strong>
                        </div>
                        <div className="inst-bar">
                          <div className="inst-bar-fill" style={{ width: `${mem}%` }} />
                        </div>
                      </div>
                      <div className="inst-metric">
                        <div className="inst-metric-top">
                          <span>磁盘</span>
                          <strong>{disk}%</strong>
                        </div>
                        <div className="inst-bar">
                          <div className="inst-bar-fill" style={{ width: `${disk}%` }} />
                        </div>
                      </div>
                    </div>
                  ) : null}
                </button>

                <div className="inst-menu-wrap">
                  <button
                    type="button"
                    className="inst-icon-btn"
                    aria-label="更多"
                    onClick={(e) => {
                      e.stopPropagation()
                      setMenuId((id) => (id === inst.instance_id ? null : inst.instance_id))
                    }}
                  >
                    <IconMore size={18} />
                  </button>
                  {menuId === inst.instance_id ? (
                    <div className="inst-menu-pop">
                      <button
                        type="button"
                        onClick={() => {
                          setMenuId(null)
                          setDetailTarget(inst)
                        }}
                      >
                        查看详情
                      </button>
                      <button
                        type="button"
                        onClick={() => {
                          setMenuId(null)
                          onEnterClick(inst)
                        }}
                      >
                        进入
                      </button>
                      <button
                        type="button"
                        className="danger"
                        onClick={() => {
                          setMenuId(null)
                          setRevokeTarget(inst)
                        }}
                      >
                        注销
                      </button>
                    </div>
                  ) : null}
                </div>
              </li>
            )
          })}
        </ul>

        {!loading && filtered.length === 0 ? (
          <div className="inst-empty">
            <p className="inst-empty-title">
              {items.length === 0
                ? onboarding ? '先绑定一个实例' : '暂无实例'
                : statusFilter === 'online'
                  ? '暂无在线实例'
                  : '暂无离线实例'}
            </p>
            <p className="inst-empty-sub">
              {items.length === 0
                ? '请在 Mac 管理台启用远程中继并完成注册；绑定成功后实例会自动出现在这里'
                : statusFilter === 'online'
                  ? '可切换到「离线」查看其它设备'
                  : '可切换到「在线」查看当前可用设备'}
            </p>
          </div>
        ) : null}
      </main>

      {/* 底部居中椭圆胶囊：在线 / 离线 */}
      <nav className="inst-status-dock" aria-label="实例状态筛选">
        <div className="inst-status-capsule" role="tablist">
          <button
            type="button"
            role="tab"
            aria-selected={statusFilter === 'online'}
            className={`inst-status-tab${statusFilter === 'online' ? ' is-active' : ''}`}
            onClick={() => onStatusTab('online')}
          >
            <span className="inst-status-dot on" aria-hidden />
            在线
            <span className="inst-status-count">{statusCounts.online}</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={statusFilter === 'offline'}
            className={`inst-status-tab${statusFilter === 'offline' ? ' is-active' : ''}`}
            onClick={() => onStatusTab('offline')}
          >
            <span className="inst-status-dot off" aria-hidden />
            离线
            <span className="inst-status-count">{statusCounts.offline}</span>
          </button>
        </div>
      </nav>

      <Modal
        open={!!detailTarget}
        title="实例详情"
        className="inst-detail-modal"
        onClose={() => setDetailTarget(null)}
        footer={
          <button type="button" className="btn inst-detail-done" onClick={() => setDetailTarget(null)}>
            关闭
          </button>
        }
      >
        {detailTarget ? (
          <div className="inst-detail">
            <div className="inst-detail-hero">
              <span className="inst-detail-device-icon">{renderOsIcon(detailTarget.host?.os)}</span>
              <div className="inst-detail-hero-copy">
                <strong className="inst-detail-name">{detailTarget.display_name}</strong>
                <span className="inst-detail-os">{detailTarget.host?.os || '未知系统'}</span>
              </div>
              <span className={`inst-detail-status${isInstanceOnline(detailTarget.last_heartbeat_at, now) ? ' is-online' : ''}`}>
                <span className="inst-status-dot-inline" aria-hidden />
                {isInstanceOnline(detailTarget.last_heartbeat_at, now) ? '在线' : '离线'}
              </span>
            </div>

            <section className="inst-detail-section" aria-label="设备信息">
              <h4>设备信息</h4>
              <dl className="inst-detail-facts">
                <div><dt>实例 ID</dt><dd className="inst-detail-id">{detailTarget.instance_id}</dd></div>
                <div><dt>连接状态</dt><dd>{detailTarget.status || '—'}</dd></div>
                <div><dt>IP 地址</dt><dd>{detailTarget.host?.ip || '—'}</dd></div>
                <div><dt>运行时长</dt><dd>{formatUptime(detailTarget.host?.uptime_sec)}</dd></div>
                <div><dt>温度</dt><dd>{formatTempC(detailTarget.host?.temp_c)}</dd></div>
              </dl>
            </section>

            <section className="inst-detail-section" aria-label="资源用量">
              <h4>资源用量</h4>
              <div className="inst-detail-metrics">
                {([
                  ['CPU', detailTarget.host?.cpu_pct],
                  ['内存', detailTarget.host?.mem_pct],
                  ['磁盘', detailTarget.host?.disk_pct],
                ] as const).map(([label, value]) => (
                  <div className="inst-detail-metric" key={label}>
                    <div className="inst-detail-metric-label"><span>{label}</span><strong>{formatPct(value)}%</strong></div>
                    <div className="inst-detail-meter" role="meter" aria-label={`${label}使用率`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={formatPct(value)}>
                      <span style={{ width: `${formatPct(value)}%` }} />
                    </div>
                  </div>
                ))}
              </div>
            </section>
          </div>
        ) : null}
      </Modal>

      <Modal
        open={!!enterTarget}
        title="输入实例密码"
        onClose={() => {
          if (enterBusy || otpSending) return
          setEnterTarget(null)
          if (unlockTargetId) navigate('/instances', { replace: true })
        }}
        footer={
          <>
            <button
              type="button"
              className="btn"
              disabled={enterBusy || otpSending || receiveBusy}
              onClick={() => setEnterTarget(null)}
            >
              取消
            </button>
            <button
              type="button"
              className="btn"
              disabled={enterBusy || otpSending || receiveBusy}
              onClick={() => void onSendUnlockOtp()}
            >
              {otpSending ? '发送中…' : '验证码登录'}
            </button>
            <button
              type="button"
              className="btn primary"
              disabled={enterBusy || otpSending || receiveBusy || enterPassword.trim().length !== 6}
              onClick={() => void submitEnter()}
            >
              {enterBusy ? '验证中…' : '进入'}
            </button>
          </>
        }
      >
        <p className="muted modal-hint">
          请输入 Mac「{enterTarget?.display_name}」上的 6 位实例密码，或点「验证码登录」收邮箱验证码。连续错误
          5 次将锁定 5 分钟。
        </p>
        {otpUnsupported ? (
          <p className="error-banner">中继未包含验证码接口，请升级并重启 remote-relay 后再试。</p>
        ) : null}
        {!otpUnsupported && otpStatus && !otpStatus.ready ? (
          <p className="muted modal-hint">
            {!otpStatus.smtp_ok ? (
              <>验证码登录未就绪：Mac「远程中继」需先配置并校验 SMTP。</>
            ) : (
              <>
                验证码登录未就绪：请填写接收邮箱（下方或 <Link to="/settings">设置</Link>）。
              </>
            )}
          </p>
        ) : null}
        {!otpUnsupported && otpStatus?.ready ? (
          <p className="muted modal-hint">
            验证码将发至 {otpStatus.receive_email_masked || '已配置邮箱'}。接收邮箱可在{' '}
            <Link to="/settings">设置</Link> 修改。
          </p>
        ) : null}
        {enterError ? <p className="error-banner">{enterError}</p> : null}
        {otpHint ? <p className="muted modal-hint">{otpHint}</p> : null}
        {!otpUnsupported && otpStatus && !otpStatus.receive_email_set ? (
          <div className="field" style={{ marginBottom: '0.75rem' }}>
            <label>
              接收邮箱（验证码发到这里）
              <input
                type="email"
                inputMode="email"
                autoComplete="email"
                placeholder="you@example.com"
                value={receiveDraft}
                onChange={(e) => setReceiveDraft(e.target.value)}
                disabled={receiveBusy || enterBusy}
              />
            </label>
            <button
              type="button"
              className="btn"
              style={{ marginTop: 8 }}
              disabled={receiveBusy || enterBusy || !receiveDraft.trim()}
              onClick={() => void onSaveReceiveInModal()}
            >
              {receiveBusy ? '保存中…' : '保存接收邮箱'}
            </button>
          </div>
        ) : null}
        <form onSubmit={(e) => void submitEnter(e)}>
          <label className="field">
            实例密码 / 验证码
            <input
              type="password"
              inputMode="text"
              autoComplete="off"
              maxLength={6}
              value={enterPassword}
              onChange={(e) => setEnterPassword(e.target.value)}
              placeholder="6 位密码或验证码"
              autoFocus
            />
          </label>
        </form>
      </Modal>

      <Modal
        open={!!revokeTarget}
        title="确认注销"
        onClose={() => !busyId && setRevokeTarget(null)}
        footer={
          <>
            <button
              type="button"
              className="btn"
              disabled={!!busyId}
              onClick={() => setRevokeTarget(null)}
            >
              取消
            </button>
            <button
              type="button"
              className="btn danger"
              disabled={!!busyId}
              onClick={() => void confirmRevoke()}
            >
              {busyId ? '处理中…' : '确认注销'}
            </button>
          </>
        }
      >
        <p className="modal-hint">
          注销后，「{revokeTarget?.display_name}」的实例密码将立即失效，该 Mac 需重新生成并注册才能继续同步。
        </p>
      </Modal>

      <Modal
        open={bindHintOpen}
        title="绑定实例"
        onClose={() => setBindHintOpen(false)}
        footer={
          <button type="button" className="btn primary" onClick={() => setBindHintOpen(false)}>
            知道了
          </button>
        }
      >
        <p className="modal-hint">
          请在电脑端管理台启用远程中继并完成注册。绑定成功后，实例会自动出现在此列表。
        </p>
      </Modal>
    </div>
  )
}
