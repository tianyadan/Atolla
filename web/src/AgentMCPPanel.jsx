import { useCallback, useEffect, useMemo, useState } from 'react'
import { hasBearerToken, shouldForceLogout } from './authRequest.js'
import { useLocale } from './i18n/useLocale.js'

const API = '/api'

function resolveHeaders(authHeaders, extra = {}) {
  const base = typeof authHeaders === 'function' ? authHeaders() : (authHeaders || {})
  return { ...base, ...extra }
}

export default function AgentMCPPanel({ agentId, authHeaders, onUnauthorized }) {
  const { t } = useLocale()
  const [items, setItems] = useState([])
  const [loading, setLoading] = useState(true)
  const [busyKey, setBusyKey] = useState('')
  const [confirmKey, setConfirmKey] = useState('')
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    if (!agentId) return
    const headers = resolveHeaders(authHeaders)
    if (!hasBearerToken(headers)) return
    setLoading(true)
    try {
      const response = await fetch(`${API}/admin/agents/${agentId}/mcps`, { headers })
      if (shouldForceLogout(response.status, headers)) {
        onUnauthorized?.()
        return
      }
      const data = await response.json().catch(() => ({}))
      if (!response.ok) throw new Error(data.error || t('agentSettings.mcpLoadFailed'))
      setItems(data.items || [])
      setError('')
    } catch (err) {
      setError(err.message || t('agentSettings.mcpLoadFailed'))
    } finally {
      setLoading(false)
    }
  }, [agentId, authHeaders, onUnauthorized, t])

  useEffect(() => {
    const timer = window.setTimeout(() => void load(), 0)
    return () => window.clearTimeout(timer)
  }, [load])

  const enabledCount = useMemo(() => items.filter((item) => item.enabled).length, [items])

  async function update(item, enabled) {
    const headers = resolveHeaders(authHeaders, { 'Content-Type': 'application/json' })
    setBusyKey(item.key)
    try {
      const response = await fetch(`${API}/admin/agents/${agentId}/mcps/${encodeURIComponent(item.key)}`, {
        method: 'PATCH', headers, body: JSON.stringify({ enabled }),
      })
      if (shouldForceLogout(response.status, headers)) {
        onUnauthorized?.()
        return
      }
      const data = await response.json().catch(() => ({}))
      if (!response.ok) throw new Error(data.error || t('agentSettings.mcpUpdateFailed'))
      setItems(data.items || [])
      setError('')
    } catch (err) {
      setError(err.message || t('agentSettings.mcpUpdateFailed'))
    } finally {
      setBusyKey('')
    }
  }

  async function remove(item) {
    const headers = resolveHeaders(authHeaders)
    setBusyKey(item.key)
    try {
      const response = await fetch(`${API}/admin/agents/${agentId}/mcps/${encodeURIComponent(item.key)}`, {
        method: 'DELETE', headers,
      })
      if (shouldForceLogout(response.status, headers)) {
        onUnauthorized?.()
        return
      }
      const data = await response.json().catch(() => ({}))
      if (!response.ok) throw new Error(data.error || t('agentSettings.mcpRemoveFailed'))
      setItems(data.items || [])
      setConfirmKey('')
      setError('')
    } catch (err) {
      setError(err.message || t('agentSettings.mcpRemoveFailed'))
    } finally {
      setBusyKey('')
    }
  }

  return (
    <section className="agent-mcp-panel" aria-busy={loading}>
      <header className="agent-mcp-head">
        <div>
          <h3>{t('agentSettings.mcpTitle')}</h3>
          <p>{t('agentSettings.mcpHint')}</p>
        </div>
        <div className="agent-mcp-head-actions">
          <span>{t('agentSettings.mcpCount', { enabled: enabledCount, total: items.length })}</span>
          <button type="button" className="agent-mcp-refresh" onClick={() => void load()} disabled={loading || !!busyKey}>
            {loading ? t('agentSettings.mcpRefreshing') : t('agentSettings.refresh')}
          </button>
        </div>
      </header>
      {error ? <p className="agent-mcp-error" role="alert">{error}</p> : null}
      {loading ? (
        <div className="agent-mcp-skeleton" aria-label={t('agentSettings.mcpRefreshing')}><i /><i /><i /></div>
      ) : items.length === 0 ? (
        <div className="agent-mcp-empty">
          <strong>{t('agentSettings.mcpEmptyTitle')}</strong>
          <span>{t('agentSettings.mcpEmptyHint')}</span>
        </div>
      ) : (
        <div className="agent-mcp-list">
          {items.map((item) => {
            const busy = busyKey === item.key
            const confirming = confirmKey === item.key
            return (
              <article className="agent-mcp-row" key={item.key}>
                <span className={`agent-mcp-status${item.enabled ? ' is-enabled' : ''}`} aria-hidden="true" />
                <div className="agent-mcp-copy">
                  <strong>{item.name}</strong>
                  <span>{item.transport} / {item.source_label}</span>
                  {!item.manageable ? <small>{t('agentSettings.mcpReadOnly')}</small> : null}
                </div>
                <span className="agent-mcp-scope">{item.scope === 'project' ? t('agentSettings.mcpProject') : t('agentSettings.mcpUser')}</span>
                <div className="agent-mcp-actions">
                  {confirming ? (
                    <div className="agent-mcp-confirm">
                      <span>{t('agentSettings.mcpRemoveConfirm')}</span>
                      <button type="button" onClick={() => void remove(item)} disabled={busy}>{t('agentSettings.mcpConfirm')}</button>
                      <button type="button" onClick={() => setConfirmKey('')} disabled={busy}>{t('agentSettings.cancel')}</button>
                    </div>
                  ) : (
                    <>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={item.enabled}
                        aria-label={t('agentSettings.mcpToggle', { name: item.name })}
                        className={`agent-mcp-switch${item.enabled ? ' is-on' : ''}`}
                        onClick={() => void update(item, !item.enabled)}
                        disabled={busy || !item.manageable}
                      ><i /></button>
                      <button type="button" className="agent-mcp-remove" onClick={() => setConfirmKey(item.key)} disabled={busy || !item.manageable}>
                        {t('agentSettings.mcpRemove')}
                      </button>
                    </>
                  )}
                </div>
              </article>
            )
          })}
        </div>
      )}
      <p className="agent-mcp-footnote">{t('agentSettings.mcpApplyHint')}</p>
    </section>
  )
}
