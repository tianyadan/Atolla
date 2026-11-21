import { useEffect, useRef, useState } from 'react'
import SettingsFold from './SettingsFold.jsx'
import { useLocale } from './i18n/useLocale.js'

const API = '/api'

function FileAppIcon({ app, className = '' }) {
  if (app === 'cursor') {
    return (
      <svg className={className} viewBox="0 0 24 24" aria-hidden="true">
        <path fill="currentColor" d="M4.2 3.2 20.5 12 4.2 20.8l3.1-7.1L4.2 3.2Zm4.7 9.1 6.2-.3-6.2-.3-1.4-3.5 1.4 4.1Z" />
      </svg>
    )
  }
  if (app === 'vscode') {
    return (
      <svg className={className} viewBox="0 0 24 24" aria-hidden="true">
        <path fill="#23A8F2" d="m17.8 2.4 3.5 1.7v15.8l-3.5 1.7-9.4-7.3-4 3.1-1.7-.9V7.6l1.7-.9 4 3.1 9.4-7.4Zm0 4.6-6 5 6 5V7ZM5.5 9v6l3.6-3-3.6-3Z" />
      </svg>
    )
  }
  return (
    <svg className={className} viewBox="0 0 24 24" aria-hidden="true">
      <path fill="none" stroke="currentColor" strokeWidth="1.7" d="M5 3.5h9l5 5v12H5z" />
      <path fill="none" stroke="currentColor" strokeWidth="1.7" d="M14 3.5v5h5M8 13h8M8 16.5h6" />
    </svg>
  )
}

export default function FileOpenSettings({ authHeaders, onUnauthorized, active }) {
  const { t } = useLocale()
  const [open, setOpen] = useState(false)
  const [menuOpen, setMenuOpen] = useState(false)
  const [selected, setSelected] = useState('system')
  const [options, setOptions] = useState([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const menuRef = useRef(null)

  useEffect(() => {
    if (!active) return
    let cancelled = false
    ;(async () => {
      setError('')
      try {
        const res = await fetch(`${API}/admin/file-openers`, { headers: authHeaders() })
        if (res.status === 401) { onUnauthorized?.(); return }
        const data = await res.json().catch(() => ({}))
        if (!res.ok) throw new Error(data.error || t('settings.fileOpen.loadFail'))
        if (!cancelled) {
          setSelected(data.selected || 'system')
          setOptions(Array.isArray(data.options) ? data.options : [])
        }
      } catch (err) {
        if (!cancelled) setError(String(err?.message || err))
      }
    })()
    return () => { cancelled = true }
  }, [active, authHeaders, onUnauthorized, t])

  useEffect(() => {
    if (!menuOpen) return undefined
    const close = (event) => {
      if (!menuRef.current?.contains(event.target)) setMenuOpen(false)
    }
    document.addEventListener('pointerdown', close)
    return () => document.removeEventListener('pointerdown', close)
  }, [menuOpen])

  async function choose(appID) {
    if (busy || appID === selected) { setMenuOpen(false); return }
    setBusy(true)
    setError('')
    try {
      const res = await fetch(`${API}/admin/file-openers`, {
        method: 'PUT',
        headers: { ...authHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ app_id: appID }),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const data = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(data.error || t('settings.fileOpen.saveFail'))
      setSelected(data.selected || appID)
      setOptions(Array.isArray(data.options) ? data.options : options)
      setMenuOpen(false)
    } catch (err) {
      setError(String(err?.message || err))
    } finally {
      setBusy(false)
    }
  }

  const current = options.find((item) => item.id === selected)
    || { id: 'system', name: t('settings.fileOpen.system'), icon: 'system', available: true }
  const optionName = (item) => item.id === 'system' ? t('settings.fileOpen.system') : item.name

  return (
    <SettingsFold
      title={t('settings.fileOpen')}
      desc={t('settings.fileOpenDesc')}
      open={open}
      onToggle={() => { setOpen((value) => !value); setMenuOpen(false) }}
    >
      <div className="file-opener-setting-row">
        <div className="ma-capsule-text">
          <span className="ma-capsule-label">{t('settings.fileOpen.defaultApp')}</span>
          <p className="ma-capsule-hint">{t('settings.fileOpen.hint')}</p>
        </div>
        <div className="file-opener-select" ref={menuRef}>
          <button
            type="button"
            className="file-opener-select-trigger"
            aria-haspopup="listbox"
            aria-expanded={menuOpen}
            disabled={busy || !options.length}
            onClick={() => setMenuOpen((value) => !value)}
          >
            <FileAppIcon app={current.icon || current.id} className="file-opener-logo" />
            <span>{optionName(current)}</span>
            <span className="file-opener-select-chevron" aria-hidden="true">⌄</span>
          </button>
          {menuOpen ? (
            <div className="file-opener-options" role="listbox" aria-label={t('settings.fileOpen.defaultApp')}>
              {options.map((item) => (
                <button
                  type="button"
                  role="option"
                  aria-selected={item.id === selected}
                  className={item.id === selected ? 'is-selected' : ''}
                  disabled={!item.available}
                  key={item.id}
                  onClick={() => choose(item.id)}
                >
                  <FileAppIcon app={item.icon || item.id} className="file-opener-logo" />
                  <span>
                    <strong>{optionName(item)}</strong>
                    {!item.available ? <small>{t('settings.fileOpen.notInstalled')}</small> : null}
                  </span>
                  {item.id === selected ? <span className="file-opener-check">✓</span> : null}
                </button>
              ))}
            </div>
          ) : null}
        </div>
      </div>
      {error ? <p className="file-opener-error" role="alert">{error}</p> : null}
    </SettingsFold>
  )
}
