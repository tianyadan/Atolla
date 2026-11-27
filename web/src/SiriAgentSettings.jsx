import { useEffect, useMemo, useState } from 'react'
import SettingsFold from './SettingsFold.jsx'
import SettingsSelect from './SettingsSelect.jsx'
import JellyAvatar from './JellyAvatar.jsx'
import { resolveJellyColor } from './jellyColor.js'
import { useLocale } from './i18n/useLocale.js'

const API = '/api'

/** 设置 · Siri 默认数字人：与已移除的前台访客概念完全独立。 */
export default function SiriAgentSettings({ authHeaders, onUnauthorized, active }) {
  const { t } = useLocale()
  const [open, setOpen] = useState(false)
  const [agents, setAgents] = useState([])
  const [selected, setSelected] = useState('0')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!active) return undefined
    let cancelled = false
    ;(async () => {
      setError('')
      try {
        const [agentsRes, settingsRes] = await Promise.all([
          fetch(`${API}/admin/agents`, { headers: authHeaders() }),
          fetch(`${API}/admin/siri-agent`, { headers: authHeaders() }),
        ])
        if (agentsRes.status === 401 || settingsRes.status === 401) {
          onUnauthorized?.()
          return
        }
        const agentsData = await agentsRes.json().catch(() => [])
        const settingsData = await settingsRes.json().catch(() => ({}))
        if (!agentsRes.ok || !settingsRes.ok) throw new Error(settingsData.error || t('settings.siri.loadFail'))
        if (!cancelled) {
          setAgents(Array.isArray(agentsData) ? agentsData : (agentsData.items || []))
          setSelected(String(settingsData.agent_id || 0))
        }
      } catch (err) {
        if (!cancelled) setError(String(err?.message || err))
      }
    })()
    return () => { cancelled = true }
  }, [active, authHeaders, onUnauthorized, t])

  const current = useMemo(
    () => agents.find((agent) => String(agent.id) === selected) || null,
    [agents, selected],
  )

  async function changeAgent(next) {
    if (busy || next === selected) return
    setBusy(true)
    setError('')
    try {
      const response = await fetch(`${API}/admin/siri-agent`, {
        method: 'PUT',
        headers: { ...authHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ agent_id: Number(next) || 0 }),
      })
      if (response.status === 401) {
        onUnauthorized?.()
        return
      }
      const data = await response.json().catch(() => ({}))
      if (!response.ok) throw new Error(data.error || t('settings.siri.saveFail'))
      setSelected(String(data.agent_id || 0))
    } catch (err) {
      setError(String(err?.message || err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <SettingsFold
      title={t('settings.siri')}
      desc={t('settings.siriDesc')}
      open={open}
      onToggle={() => setOpen((value) => !value)}
    >
      <div className="siri-agent-setting-row">
        <div className="siri-agent-current" aria-hidden="true">
          {current
            ? <JellyAvatar color={resolveJellyColor(current)} size={42} state="idle" />
            : <span className="siri-agent-empty">S</span>}
        </div>
        <div className="ma-capsule-text">
          <span className="ma-capsule-label">{t('settings.siri.defaultAgent')}</span>
          <p className="ma-capsule-hint">{t('settings.siri.hint')}</p>
        </div>
        <SettingsSelect
          className="siri-agent-select"
          ariaLabel={t('settings.siri.defaultAgent')}
          disabled={busy}
          value={selected}
          onChange={changeAgent}
          options={[
            { value: '0', label: t('settings.siri.none') },
            ...agents.map((agent) => ({ value: String(agent.id), label: agent.name })),
          ]}
        />
      </div>
      {error ? <p className="file-opener-error" role="alert">{error}</p> : null}
    </SettingsFold>
  )
}
