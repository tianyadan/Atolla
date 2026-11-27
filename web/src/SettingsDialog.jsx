import { useEffect, useMemo, useRef, useState } from 'react'
import AvatarPackSettings from './AvatarPackSettings.jsx'
import DbSettings from './DbSettings.jsx'
import EngineSettings from './EngineSettings.jsx'
import FileOpenSettings from './FileOpenSettings.jsx'
import GitHubIdeaSettings from './GitHubIdeaSettings.jsx'
import IslandSettings from './IslandSettings.jsx'
import JevSettings from './JevSettings.jsx'
import LanguageSettings from './LanguageSettings.jsx'
import NotifySettings from './NotifySettings.jsx'
import RuntimeSettings from './RuntimeSettings.jsx'
import SiriAgentSettings from './SiriAgentSettings.jsx'
import { SettingsPanelProvider } from './SettingsFold.jsx'
import WatchdogSettings from './WatchdogSettings.jsx'
import { CURRENT_VERSION } from './changelog.js'
import { useLocale } from './i18n/useLocale.js'
import { ModernIcon } from './modernWorkspaceIcons.jsx'

function AboutAtolla() {
  const { t } = useLocale()
  return (
    <div className="settings-about">
      <div className="settings-about-mark">
        <img src="/brand-jellyfish-white.png" alt="Atolla" draggable={false} />
      </div>
      <h3>Atolla</h3>
      <p>{t('settings.about.tagline')}</p>
      <div className="settings-about-version">
        <span>{t('settings.about.version')}</span>
        <strong>{CURRENT_VERSION}</strong>
      </div>
      <a href="https://www.atolla.cc" target="_blank" rel="noreferrer">
        <span>www.atolla.cc</span>
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <path d="M6 3h7v7M13 3 6.5 9.5M11 9.5V13H3V5h3.5" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.4" />
        </svg>
      </a>
    </div>
  )
}

export default function SettingsDialog({ open, authHeaders, onUnauthorized, onClose }) {
  const { t } = useLocale()
  const [activeId, setActiveId] = useState('language')
  const closeRef = useRef(null)
  const modules = useMemo(() => [
    { id: 'language', group: t('settings.group.general'), label: t('settings.language'), desc: t('settings.languageDesc'), icon: 'globe' },
    { id: 'file-open', group: t('settings.group.general'), label: t('settings.fileOpen'), desc: t('settings.fileOpenDesc'), icon: 'document' },
    { id: 'notify', group: t('settings.group.general'), label: t('settings.notify'), desc: t('settings.notifyDesc'), icon: 'info' },
    { id: 'avatar', group: t('settings.group.agents'), label: t('settings.avatar'), desc: t('settings.avatarDesc'), icon: 'agents' },
    { id: 'siri', group: t('settings.group.agents'), label: t('settings.siri'), desc: t('settings.siriDesc'), icon: 'chat' },
    { id: 'github', group: t('settings.group.agents'), label: t('settings.githubIdea'), desc: t('settings.githubIdeaDesc'), icon: 'folder' },
    { id: 'engine', group: t('settings.group.system'), label: t('settings.engine'), desc: t('settings.engineDesc'), icon: 'robot' },
    { id: 'runtime', group: t('settings.group.system'), label: t('settings.runtime'), desc: t('settings.runtimeDesc'), icon: 'clock' },
    { id: 'watchdog', group: t('settings.group.system'), label: t('settings.watchdog'), desc: t('settings.watchdogDesc'), icon: 'shield' },
    { id: 'island', group: t('settings.group.system'), label: t('settings.island'), desc: t('settings.islandDesc'), icon: 'monitor' },
    { id: 'jev', group: t('settings.group.system'), label: t('settings.jev'), desc: t('settings.jevDesc'), icon: 'document' },
    { id: 'database', group: t('settings.group.system'), label: t('settings.db'), desc: t('settings.dbDesc'), icon: 'archive' },
    { id: 'about', group: t('settings.group.about'), label: t('settings.about'), desc: t('settings.aboutDesc'), icon: 'info' },
  ], [t])
  const activeModule = modules.find((item) => item.id === activeId) || modules[0]

  useEffect(() => {
    if (!open) return undefined
    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    closeRef.current?.focus()
    const onKeyDown = (event) => {
      if (event.key === 'Escape') onClose?.()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => {
      document.body.style.overflow = previousOverflow
      window.removeEventListener('keydown', onKeyDown)
    }
  }, [open, onClose])

  let lastGroup = ''
  return (
    <div className="settings-dialog-mask" role="presentation" hidden={!open} onMouseDown={(event) => {
      if (event.target === event.currentTarget) onClose?.()
    }}>
      <section className="settings-dialog" role="dialog" aria-modal="true" aria-labelledby="settings-dialog-title">
        <aside className="settings-dialog-sidebar">
          <header className="settings-dialog-brand">
            <span><ModernIcon name="settings" size={18} /></span>
            <div>
              <strong id="settings-dialog-title">{t('settings.title')}</strong>
              <small>Setting</small>
            </div>
          </header>
          <nav className="settings-dialog-nav" aria-label={t('settings.title')}>
            {modules.map((item) => {
              const showGroup = item.group !== lastGroup
              lastGroup = item.group
              return (
                <div className="settings-dialog-nav-block" key={item.id}>
                  {showGroup ? <span className="settings-dialog-nav-group">{item.group}</span> : null}
                  <button
                    type="button"
                    className={activeId === item.id ? 'is-active' : ''}
                    aria-current={activeId === item.id ? 'page' : undefined}
                    onClick={() => setActiveId(item.id)}
                  >
                    <ModernIcon name={item.icon} size={17} />
                    <span>{item.label}</span>
                  </button>
                </div>
              )
            })}
          </nav>
        </aside>
        <main className="settings-dialog-main settings-page">
          <header className="settings-dialog-head">
            <div>
              <h2>{activeModule.label}</h2>
              <p>{activeModule.desc}</p>
            </div>
            <button ref={closeRef} type="button" className="settings-dialog-close" onClick={onClose} aria-label={t('settings.close')}>×</button>
          </header>
          <div className="settings-dialog-scroll">
            <SettingsPanelProvider>
              <div className="settings-dialog-panel" hidden={activeId !== 'language'}><LanguageSettings /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'avatar'}><AvatarPackSettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'avatar'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'file-open'}><FileOpenSettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'file-open'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'siri'}><SiriAgentSettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'siri'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'notify'}><NotifySettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'notify'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'github'}><GitHubIdeaSettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'github'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'watchdog'}><WatchdogSettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'watchdog'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'runtime'}><RuntimeSettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'runtime'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'island'}><IslandSettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'island'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'jev'}><JevSettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'jev'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'engine'}><EngineSettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'engine'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'database'}><DbSettings authHeaders={authHeaders} onUnauthorized={onUnauthorized} active={open && activeId === 'database'} /></div>
              <div className="settings-dialog-panel" hidden={activeId !== 'about'}><AboutAtolla /></div>
            </SettingsPanelProvider>
          </div>
        </main>
      </section>
    </div>
  )
}
