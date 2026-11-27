import { createContext, useContext } from 'react'

const SettingsPanelContext = createContext(false)

/** 弹窗分栏模式下，设置模块直接呈现内容，不再嵌套折叠标题。 */
export function SettingsPanelProvider({ children }) {
  return <SettingsPanelContext.Provider value>{children}</SettingsPanelContext.Provider>
}

/** 设置页可折叠模块：点标题展开或收起。 */
export default function SettingsFold({ title, desc, open, onToggle, children }) {
  const panelMode = useContext(SettingsPanelContext)

  if (panelMode) {
    return (
      <section className="settings-fold settings-fold-panel is-open">
        <div className="settings-fold-body">{children}</div>
      </section>
    )
  }

  return (
    <section className={`settings-fold${open ? ' is-open' : ''}`}>
      <button
        type="button"
        className="settings-fold-head"
        aria-expanded={open}
        onClick={onToggle}
      >
        <span className="settings-fold-text">
          <span className="settings-fold-title">{title}</span>
          {desc ? <span className="settings-fold-desc">{desc}</span> : null}
        </span>
        <svg className="settings-fold-chevron" viewBox="0 0 16 16" aria-hidden="true">
          <path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </button>
      {open ? <div className="settings-fold-body">{children}</div> : null}
    </section>
  )
}
