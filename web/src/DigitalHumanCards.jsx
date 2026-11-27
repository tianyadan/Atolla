import { useEffect, useMemo, useRef, useState } from 'react'
import JellyAvatar from './JellyAvatar.jsx'
import { jellyStateFromAgent, resolveJellyColor } from './jellyColor.js'
import DismissAgentModal from './DismissAgentModal.jsx'

const API = '/api'
const PAGE_SIZE = 12 // 一页 12 张：4 列 × 3 行

/** 引擎展示色 */
function engineColor(id) {
  if (id === 'claude') return '#D97757'
  if (id === 'codex') return '#10a37f'
  if (id === 'agent') return '#6366f1'
  return '#94a3b8'
}

/** 设置图标（齿轮，避免射线状「太阳」观感） */
function GearIcon() {
  return (
    <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z" />
      <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
    </svg>
  )
}

/** 删除图标 */
function TrashIcon() {
  return (
    <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M3 6h18" />
      <path d="M8 6V4h8v2" />
      <path d="M19 6l-1 14H6L5 6" />
      <path d="M10 11v6M14 11v6" />
    </svg>
  )
}

function RefreshIcon() {
  return (
    <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M20 11a8 8 0 1 0-2.34 5.66" />
      <path d="M20 4v7h-7" />
    </svg>
  )
}

/** 保留原生 input 的键盘与读屏能力，仅替换浏览器默认外观。 */
function SelectControl({ checked, mixed = false, disabled = false, label, onChange }) {
  const inputRef = useRef(null)

  useEffect(() => {
    if (inputRef.current) inputRef.current.indeterminate = mixed
  }, [mixed])

  return (
    <label className={`dh-select-control${disabled ? ' is-disabled' : ''}`}>
      <input
        ref={inputRef}
        className="dh-checkbox-input"
        type="checkbox"
        checked={checked}
        disabled={disabled}
        onChange={(event) => onChange?.(event.target.checked)}
      />
      <span className="dh-checkbox-mark" aria-hidden="true">
        <svg viewBox="0 0 16 16" fill="none">
          {mixed ? <path d="M4 8h8" /> : <path d="m3.8 8.2 2.6 2.6 5.8-6" />}
        </svg>
      </span>
      {label && <span className="dh-select-label">{label}</span>}
    </label>
  )
}

/**
 * 数字人管理：卡片网格、多选解聘、分页（12/页）。
 * onOpenSettings(agent) / onHire 由父级打开现有招聘/设置流程。
 */
export default function DigitalHumanCards({ authHeaders, onUnauthorized, onOpenSettings, onHire, active }) {
  const [agents, setAgents] = useState([])
  const [loading, setLoading] = useState(false)
  const [selected, setSelected] = useState(() => new Set())
  const [err, setErr] = useState('')
  const [page, setPage] = useState(1)
  const [dismissAgents, setDismissAgents] = useState([]) // [{id,name}]
  const [leaderId, setLeaderId] = useState(0)
  const [leaderTarget, setLeaderTarget] = useState(null)
  const [savingLeader, setSavingLeader] = useState(false)

  const totalPages = Math.max(1, Math.ceil(agents.length / PAGE_SIZE))
  const pageItems = useMemo(() => {
    const p = Math.min(page, totalPages)
    const start = (p - 1) * PAGE_SIZE
    return agents.slice(start, start + PAGE_SIZE)
  }, [agents, page, totalPages])

  async function load({ preserveError = false } = {}) {
    setLoading(true)
    if (!preserveError) setErr('')
    try {
      const res = await fetch(`${API}/admin/agents`, { headers: authHeaders() })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json()
      const list = Array.isArray(d) ? d : (d.items || [])
      setAgents(list)
      const leaderRes = await fetch(`${API}/admin/leader-agent`, { headers: authHeaders() })
      if (leaderRes.status === 401) { onUnauthorized?.(); return }
      if (!leaderRes.ok) throw new Error('加载 Leader 配置失败')
      setLeaderId(Number((await leaderRes.json()).agent_id) || 0)
      setPage((p) => {
        const pages = Math.max(1, Math.ceil(list.length / PAGE_SIZE))
        return Math.min(p, pages)
      })
    } catch (e) {
      setErr((current) => preserveError && current ? current : String(e))
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    if (active) load()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active])

  function toggleSelect(id) {
    setSelected((prev) => {
      const n = new Set(prev)
      if (n.has(id)) n.delete(id)
      else n.add(id)
      return n
    })
  }

  // 全选当前页
  function toggleAll() {
    const ids = pageItems.map((a) => a.id)
    const allOn = ids.length > 0 && ids.every((id) => selected.has(id))
    setSelected((prev) => {
      const n = new Set(prev)
      if (allOn) ids.forEach((id) => n.delete(id))
      else ids.forEach((id) => n.add(id))
      return n
    })
  }

  const pageAllSelected = pageItems.length > 0 && pageItems.every((a) => selected.has(a.id))
  const pageSomeSelected = !pageAllSelected && pageItems.some((a) => selected.has(a.id))

  function deleteOne(a) {
    setDismissAgents([{ id: a.id, name: a.name }])
  }

  function deleteSelected() {
    const list = agents.filter((a) => selected.has(a.id)).map((a) => ({ id: a.id, name: a.name }))
    if (!list.length) return
    setDismissAgents(list)
  }

  async function confirmLeader() {
    if (!leaderTarget) return
    setSavingLeader(true)
    setErr('')
    try {
      const res = await fetch(`${API}/admin/leader-agent`, {
        method: 'PUT',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ agent_id: leaderTarget.id, expected_agent_id: leaderId }),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const data = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(data.error || '切换 Leader 失败')
      setLeaderId(Number(data.agent_id) || 0)
      setLeaderTarget(null)
      window.dispatchEvent(new Event('atolla:leader-changed'))
    } catch (e) {
      await load({ preserveError: true }) // 状态冲突时读取新的 Leader，保留本次失败原因。
      setErr(String(e.message || e))
      setLeaderTarget(null)
    } finally {
      setSavingLeader(false)
    }
  }

  return (
    <section className="dh-manage">
      <div className="dh-toolbar">
        <div className="dh-toolbar-copy">
          <h2>全部数字员工</h2>
          <span>{agents.length} 位数字员工</span>
        </div>
        <div className="dh-toolbar-actions">
          <SelectControl
            checked={pageAllSelected}
            mixed={pageSomeSelected}
            disabled={!pageItems.length}
            label="全选本页"
            onChange={toggleAll}
          />
          {selected.size > 0 && (
            <button type="button" className="dh-batch-dismiss" onClick={deleteSelected}>
              解聘所选 <span>{selected.size}</span>
            </button>
          )}
          <button type="button" className="dh-hire-btn" onClick={() => onHire?.()}>＋ 一键招聘</button>
          <button type="button" className="dh-refresh-btn" disabled={loading} onClick={load} title="刷新列表" aria-label="刷新列表">
            <RefreshIcon />
          </button>
        </div>
      </div>
      {err && <p className="dh-err">{err}</p>}
      {loading && !agents.length && (
        <div className="dh-grid" aria-label="正在加载数字员工">
          {Array.from({ length: 4 }, (_, index) => <div className="dh-card dh-card-skeleton" key={index} />)}
        </div>
      )}
      {!loading && agents.length === 0 && (
        <div className="dh-empty">
          <strong>尚未招聘数字员工</strong>
          <span>从人才市场选择适合的角色加入团队。</span>
          <button type="button" className="dh-hire-btn" onClick={() => onHire?.()}>前往招聘</button>
        </div>
      )}
      {!!agents.length && <div className="dh-grid">
        {pageItems.map((a) => (
          <article key={a.id} className={`dh-card ${selected.has(a.id) ? 'is-selected' : ''}`}>
            <div className="dh-card-select">
              <SelectControl checked={selected.has(a.id)} onChange={() => toggleSelect(a.id)} />
            </div>
            <div className="dh-card-main">
              <div className="dh-avatar">
                <JellyAvatar color={resolveJellyColor(a)} packId={a.avatar_pack_id} packVersion={a.avatar_pack_version} size={48} state={jellyStateFromAgent(a)} />
              </div>
              <div className="dh-card-copy">
                <div className="dh-name-row">
                  <h3 className="dh-name" title={a.name}>{a.name}</h3>
                  {a.id === leaderId && <span className="dh-leader-badge">Leader</span>}
                </div>
                <p className="dh-folder">{a.folder_name || (a.folder_id ? `组 #${a.folder_id}` : '未入组')}</p>
              </div>
            </div>
            <div className="dh-engine">
              <span className="dh-engine-name"><i style={{ '--eng': engineColor(a.engine) }} />{a.engine || '未配置引擎'}</span>
              {(Number(a.skill_count) || 0) > 0 && (
                <span className="dh-skill-count" title={`已安装 ${a.skill_count} 个技能`}>{a.skill_count} 个技能</span>
              )}
            </div>
            <div className="dh-card-actions">
              <button type="button" className="dh-leader-action" onClick={() => setLeaderTarget({ id: a.id === leaderId ? 0 : a.id, name: a.name })}>
                {a.id === leaderId ? '取消 Leader' : '设为 Leader'}
              </button>
              <button type="button" className="dh-icon-btn" title="设置" onClick={() => onOpenSettings?.(a)}>
                <GearIcon />
              </button>
              <button type="button" className="dh-icon-btn danger" title="解聘" onClick={() => deleteOne(a)}>
                <TrashIcon />
              </button>
            </div>
          </article>
        ))}
      </div>}
      {agents.length > PAGE_SIZE && (
        <div className="dh-pager">
          <button type="button" disabled={page <= 1} onClick={() => setPage((p) => Math.max(1, p - 1))}>上一页</button>
          <span>{Math.min(page, totalPages)} / {totalPages}（共 {agents.length}）</span>
          <button type="button" disabled={page >= totalPages} onClick={() => setPage((p) => Math.min(totalPages, p + 1))}>下一页</button>
        </div>
      )}
      <DismissAgentModal
        open={dismissAgents.length > 0}
        agents={dismissAgents}
        authHeaders={authHeaders}
        onUnauthorized={onUnauthorized}
        onClose={() => setDismissAgents([])}
        onDone={(ids) => {
          setSelected((prev) => {
            const n = new Set(prev)
            ids.forEach((id) => n.delete(id))
            return n
          })
          load()
        }}
      />
      {leaderTarget && (
        <div className="modal-mask" onMouseDown={() => !savingLeader && setLeaderTarget(null)}>
          <div className="modal-card dh-leader-confirm" role="dialog" aria-modal="true" aria-label="确认 Leader 身份" onMouseDown={(event) => event.stopPropagation()}>
            <h2>确认 Leader 身份</h2>
            <p>{leaderTarget.id === 0
              ? `取消 ${leaderTarget.name} 的 Leader 身份？`
              : leaderId
                ? `将 ${leaderTarget.name} 设为 Leader？原 Leader ${agents.find((a) => a.id === leaderId)?.name || ''} 将恢复为普通数字人。`
                : `将 ${leaderTarget.name} 设为全局唯一的 Leader？`}</p>
            <div className="dh-leader-confirm-actions">
              <button type="button" className="ghost" disabled={savingLeader} onClick={() => setLeaderTarget(null)}>拒绝</button>
              <button type="button" className="new" disabled={savingLeader} onClick={confirmLeader}>{savingLeader ? '处理中…' : '确认'}</button>
            </div>
          </div>
        </div>
      )}
    </section>
  )
}
