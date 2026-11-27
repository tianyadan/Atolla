import { useCallback, useEffect, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import {
  clearToken,
  confirmNotifyBarkVerify,
  detectCLIHooks,
  fetchCLIHooks,
  fetchNotifyPrefs,
  repairCLIHook,
  sendNotifyBarkVerify,
  updateCLIHook,
  updateNotifyPrefs,
  type CLIHookAdapter,
  type NotifyPrefs,
} from '../api'
import { PageShell } from '../components/PageShell'
import { useUnlockHeartbeat } from '../hooks/useUnlockHeartbeat'
import { useLocale } from '../i18n/useLocale'

/** 实例内设置：仅管理该电脑的通知偏好。 */
export function InstanceSettingsPage() {
  const { instanceId = '' } = useParams()
  const [searchParams] = useSearchParams()
  const navigate = useNavigate()
  const { t } = useLocale()
  useUnlockHeartbeat(instanceId || undefined)
  const fromSettings = searchParams.get('from') === 'settings'

  const [prefs, setPrefs] = useState<NotifyPrefs | null>(null)
  const [prefsBusy, setPrefsBusy] = useState(false)
  const [cliHooks, setCLIHooks] = useState<CLIHookAdapter[]>([])
  const [cliBusy, setCLIBusy] = useState('')
  /** 未验证时点开开关，暂存待开启项 */
  const [pendingPref, setPendingPref] = useState<keyof NotifyPrefs | null>(null)
  const [otpCode, setOtpCode] = useState('')
  const [otpBusy, setOtpBusy] = useState(false)
  const [otpCooldown, setOtpCooldown] = useState(0)
  const [err, setErr] = useState<string | null>(null)

  /** 401/403 时退回 */
  function handleAuth(e: unknown) {
    const status = (e as { status?: number })?.status
    const msg = e instanceof Error ? e.message : ''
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

  const load = useCallback(async () => {
    if (!instanceId) return
    setErr(null)
    try {
      const [nextPrefs, hooks] = await Promise.all([fetchNotifyPrefs(instanceId), fetchCLIHooks(instanceId)])
      setPrefs(nextPrefs)
      setCLIHooks(hooks.items || [])
    } catch (e) {
      if (!handleAuth(e)) setErr(e instanceof Error ? e.message : '加载失败')
    }
    // handleAuth 只处理鉴权跳转，不随渲染变化重新发起读取。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [instanceId])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    if (otpCooldown <= 0) return undefined
    const t = window.setTimeout(() => setOtpCooldown((c) => c - 1), 1000)
    return () => window.clearTimeout(t)
  }, [otpCooldown])

  /** 关闭直接保存；开启且未验证则进入验码。 */
  async function togglePref(key: 'task_done' | 'permission' | 'cli_completed', next: boolean) {
    if (!prefs || !instanceId || prefsBusy || otpBusy) return
    if (next && !prefs.bark_verified) {
      setPendingPref(key)
      setOtpCode('')
      setErr(null)
      return
    }
    const prev = prefs
    const body = { ...prefs, [key]: next }
    setPrefs(body)
    setPrefsBusy(true)
    setErr(null)
    try {
      setPrefs(await updateNotifyPrefs(instanceId, body))
      setPendingPref(null)
    } catch (e) {
      setPrefs(prev)
      if (!handleAuth(e)) setErr(e instanceof Error ? e.message : '保存通知失败')
    } finally {
      setPrefsBusy(false)
    }
  }

  /** 发送 Bark 验证码 */
  async function onSendBarkOtp() {
    if (!instanceId || otpBusy || otpCooldown > 0) return
    setOtpBusy(true)
    setErr(null)
    try {
      await sendNotifyBarkVerify(instanceId)
      setOtpCooldown(60)
    } catch (e) {
      if (!handleAuth(e)) setErr(e instanceof Error ? e.message : '发送失败')
    } finally {
      setOtpBusy(false)
    }
  }

  /** 校验验证码并开启待定开关 */
  async function onConfirmBarkOtp() {
    if (!prefs || !instanceId || otpBusy) return
    const code = otpCode.trim()
    if (!/^\d{6}$/.test(code)) {
      setErr('请输入 6 位验证码')
      return
    }
    setOtpBusy(true)
    setErr(null)
    try {
      let next = await confirmNotifyBarkVerify(instanceId, code)
      setPrefs(next)
      const key = pendingPref
      setPendingPref(null)
      setOtpCode('')
      if (key === 'task_done' || key === 'permission' || key === 'cli_completed') {
        next = await updateNotifyPrefs(instanceId, { ...next, [key]: true })
        setPrefs(next)
      }
    } catch (e) {
      if (!handleAuth(e)) setErr(e instanceof Error ? e.message : '验证失败')
    } finally {
      setOtpBusy(false)
    }
  }

  /** Prefer agents list over removed「功能」hub */
  const agentsPath = `/instances/${encodeURIComponent(instanceId)}/agents`
  const backTo = fromSettings ? '/settings/preferences' : agentsPath

  async function onDetectCLIHooks() {
    if (!instanceId || cliBusy) return
    setCLIBusy('detect')
    setErr(null)
    try {
      setCLIHooks((await detectCLIHooks(instanceId)).items || [])
    } catch (e) {
      if (!handleAuth(e)) setErr(e instanceof Error ? e.message : 'CLI 检测失败')
    } finally {
      setCLIBusy('')
    }
  }

  async function onToggleCLIHook(provider: string, enabled: boolean) {
    if (!instanceId || cliBusy) return
    setCLIBusy(provider)
    setErr(null)
    try {
      const saved = await updateCLIHook(instanceId, provider, enabled)
      setCLIHooks((items) => items.map((item) => item.provider === provider ? saved : item))
    } catch (e) {
      if (!handleAuth(e)) setErr(e instanceof Error ? e.message : '保存失败')
    } finally {
      setCLIBusy('')
    }
  }

  async function onRepairCLIHook(provider: string) {
    if (!instanceId || cliBusy) return
    setCLIBusy(`${provider}:repair`)
    setErr(null)
    try {
      const saved = await repairCLIHook(instanceId, provider)
      setCLIHooks((items) => items.map((item) => item.provider === provider ? saved : item))
    } catch (e) {
      if (!handleAuth(e)) setErr(e instanceof Error ? e.message : '修复失败')
    } finally {
      setCLIBusy('')
    }
  }

  return (
    <PageShell title={t('instance.settings')} backTo={backTo}>
      {err ? <p className="error-banner">{err}</p> : null}

      <h2 className="settings-section-title">{t('settings.notify')}</h2>
      <div className="settings-block settings-notify-block">
        <label className="settings-row settings-toggle-row">
          <span>
            <span className="settings-label">{t('settings.notify.taskDone')}</span>
          </span>
          <span className={`settings-switch${prefsBusy || otpBusy ? ' busy' : ''}`}>
            <input
              type="checkbox"
              checked={!!prefs?.task_done}
              disabled={prefsBusy || otpBusy || !prefs}
              onChange={(e) => void togglePref('task_done', e.target.checked)}
            />
            <span />
          </span>
        </label>
        <label className="settings-row settings-toggle-row">
          <span><span className="settings-label">CLI 任务完成通知</span></span>
          <span className={`settings-switch${prefsBusy || otpBusy ? ' busy' : ''}`}>
            <input
              type="checkbox"
              checked={!!prefs?.cli_completed}
              disabled={prefsBusy || otpBusy || !prefs}
              onChange={(e) => void togglePref('cli_completed', e.target.checked)}
            />
            <span />
          </span>
        </label>
        <div className="settings-row" style={{ display: 'block' }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 12 }}>
            <span className="settings-label">Agent CLI Hook</span>
            <button type="button" className="btn outline" disabled={!!cliBusy} onClick={() => void onDetectCLIHooks()}>
              {cliBusy === 'detect' ? '检测中…' : '重新检测'}
            </button>
          </div>
          <div style={{ marginTop: 8 }}>
            {cliHooks.map((item) => (
              <div key={item.provider} style={{ minHeight: 48, display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
                <span>
                  <span className="settings-label">{{ codex: 'Codex CLI', claude: 'Claude Code', 'cursor-agent': 'Cursor Agent' }[item.provider] || item.provider}</span>
                  <small style={{ display: 'block', opacity: 0.62 }}>{item.cli_version || item.last_error || item.capability_status}</small>
                </span>
                <span style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  {item.capability_status === 'needs_attention' && item.enabled ? (
                    <button type="button" className="btn outline" disabled={!!cliBusy} onClick={() => void onRepairCLIHook(item.provider)}>修复</button>
                  ) : null}
                  <span className={`settings-switch${cliBusy ? ' busy' : ''}`}>
                    <input
                      type="checkbox"
                      checked={!!item.enabled}
                      disabled={!!cliBusy || !item.detected || item.capability_status === 'unsupported'}
                      onChange={(e) => void onToggleCLIHook(item.provider, e.target.checked)}
                    />
                    <span />
                  </span>
                </span>
              </div>
            ))}
          </div>
        </div>
        <label className="settings-row settings-toggle-row">
          <span>
            <span className="settings-label">{t('settings.notify.permission')}</span>
          </span>
          <span className={`settings-switch${prefsBusy || otpBusy ? ' busy' : ''}`}>
            <input
              type="checkbox"
              checked={!!prefs?.permission}
              disabled={prefsBusy || otpBusy || !prefs}
              onChange={(e) => void togglePref('permission', e.target.checked)}
            />
            <span />
          </span>
        </label>
        {pendingPref && !prefs?.bark_verified ? (
          <div
            style={{
              marginTop: 12,
              display: 'flex',
              gap: 8,
              flexWrap: 'wrap',
              alignItems: 'center',
            }}
          >
            <input
              type="text"
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={6}
              placeholder={t('settings.notify.code')}
              value={otpCode}
              disabled={otpBusy}
              onChange={(e) => setOtpCode(e.target.value.replace(/\D/g, '').slice(0, 6))}
              style={{
                width: 96,
                padding: '8px 10px',
                borderRadius: 10,
                border: '1px solid var(--border)',
                background: 'var(--bg, #fff)',
                color: 'inherit',
              }}
            />
            <button
              type="button"
              className="btn outline"
              disabled={otpBusy || otpCooldown > 0}
              onClick={() => void onSendBarkOtp()}
            >
              {otpCooldown > 0 ? `${otpCooldown}s` : t('settings.notify.send')}
            </button>
            <button
              type="button"
              className="btn primary"
              disabled={otpBusy || otpCode.length !== 6}
              onClick={() => void onConfirmBarkOtp()}
            >
              {t('settings.notify.confirm')}
            </button>
            <button
              type="button"
              className="btn outline"
              disabled={otpBusy}
              onClick={() => {
                setPendingPref(null)
                setOtpCode('')
                setErr(null)
              }}
            >
              {t('settings.notify.cancel')}
            </button>
          </div>
        ) : null}
      </div>

    </PageShell>
  )
}
