import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { marked } from 'marked'
import JellyAvatar from './JellyAvatar.jsx'
import { resolveJellyColor } from './jellyColor.js'
import { paginateLegacyMemoryMarkdown } from './legacyMemoryPagination.js'

const API = '/api'

const STATUS_ZH = {
  generating: '生成中',
  ready: '可认领',
  failed: '生成失败',
}

const SECTION_LABELS = {
  profile: '基本档案',
  projects: '项目经历',
  credentials: '凭据线索',
  database: '数据库知识',
  servers: '服务器与部署',
  docs: '文档与原型',
  habits: '协作习惯',
  open_items: '未竟事项',
  skills: '技能摘要',
}

function MemoryMarkdownPage({ markdown }) {
  const ref = useRef(null)
  const html = useMemo(() => marked.parse(markdown, { breaks: false, gfm: true }), [markdown])

  useLayoutEffect(() => {
    if (ref.current) ref.current.innerHTML = html
  }, [html])

  return <div ref={ref} className="lm-memory-md" />
}

function formatMemoryDate(value) {
  const date = new Date(value || '')
  if (Number.isNaN(date.getTime())) return '—'
  return new Intl.DateTimeFormat('zh-CN', {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
  }).format(date).replaceAll('/', '-')
}

/**
 * 数字员工记忆书架：书本风卡片，仅解聘 AI 生成；可编辑、认领挂载。
 */
export default function LegacyMemoryShelf({ authHeaders, onUnauthorized, active }) {
  const [items, setItems] = useState([])
  const [agents, setAgents] = useState([])
  const [loading, setLoading] = useState(false)
  const [err, setErr] = useState('')
  const [detail, setDetail] = useState(null)
  const [openingBook, setOpeningBook] = useState(null)
  const [bookPage, setBookPage] = useState(0)
  const [pageDirection, setPageDirection] = useState('next')
  const [closingBook, setClosingBook] = useState(false)
  const [claimOpen, setClaimOpen] = useState(false)
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [claimAgentId, setClaimAgentId] = useState(0)
  const [busy, setBusy] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    setErr('')
    try {
      const [memRes, agRes] = await Promise.all([
        fetch(`${API}/admin/legacy-memories`, { headers: authHeaders() }),
        fetch(`${API}/admin/agents`, { headers: authHeaders() }),
      ])
      if (memRes.status === 401 || agRes.status === 401) { onUnauthorized?.(); return }
      const md = await memRes.json().catch(() => ({}))
      const ad = await agRes.json().catch(() => ({}))
      if (!memRes.ok) throw new Error(md.error || '加载记忆书架失败')
      setItems(md.items || [])
      setAgents(ad.items || [])
    } catch (e) {
      setErr(String(e.message || e))
    } finally {
      setLoading(false)
    }
  }, [authHeaders, onUnauthorized])

  useEffect(() => {
    if (active) load()
  }, [active, load])

  useEffect(() => {
    if (!openingBook) return undefined
    const onBookKey = (event) => {
      if (event.key === 'Escape' && !busy && !deleteOpen && !claimOpen) closeBook()
      if (event.key === 'ArrowLeft') turnBookPage(-1)
      if (event.key === 'ArrowRight') turnBookPage(1)
    }
    window.addEventListener('keydown', onBookKey)
    return () => window.removeEventListener('keydown', onBookKey)
    // 翻页函数只依赖当前页数；键盘监听随阅读器状态更新。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [openingBook, busy, deleteOpen, claimOpen, bookPage])

  // 生成中自动刷新
  useEffect(() => {
    if (!active) return undefined
    const hasGen = items.some((m) => m.status === 'generating')
    if (!hasGen) return undefined
    const t = setInterval(load, 4000)
    return () => clearInterval(t)
  }, [active, items, load])

  const readyAgents = useMemo(
    () => agents.filter((a) => a.status !== 'initializing'),
    [agents],
  )
  const reader = detail || openingBook
  const memoryPages = useMemo(
    () => paginateLegacyMemoryMarkdown(detail?.body_markdown || ''),
    [detail?.body_markdown],
  )

  useEffect(() => {
    if (!closingBook) return undefined
    const timer = window.setTimeout(() => {
      setDetail(null)
      setOpeningBook(null)
      setDeleteOpen(false)
      setClosingBook(false)
      setBookPage(0)
    }, 560)
    return () => window.clearTimeout(timer)
  }, [closingBook])

  function closeBook() {
    if (busy || closingBook) return
    setClosingBook(true)
  }

  function turnBookPage(delta) {
    if (!detail || closingBook) return
    setBookPage((current) => {
      const next = Math.max(0, Math.min(memoryPages.length - 1, current + delta))
      if (next !== current) setPageDirection(delta > 0 ? 'next' : 'prev')
      return next
    })
  }

  async function openBook(book) {
    setOpeningBook(book)
    setDetail(null)
    setBookPage(0)
    setPageDirection('next')
    setClosingBook(false)
    setBusy(true)
    try {
      const res = await fetch(`${API}/admin/legacy-memories/${book.id}`, { headers: authHeaders() })
      if (res.status === 401) { setOpeningBook(null); onUnauthorized?.(); return }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(d.error || '打开失败')
      setDetail(d)
    } catch (e) {
      setErr(String(e.message || e))
      setOpeningBook(null)
    } finally {
      setBusy(false)
    }
  }

  async function retryBook() {
    if (!detail || busy) return
    setBusy(true)
    try {
      const res = await fetch(`${API}/admin/legacy-memories/${detail.id}/retry`, {
        method: 'POST', headers: authHeaders(),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      if (!res.ok) {
        const d = await res.json().catch(() => ({}))
        throw new Error(d.error || '重试失败')
      }
      setDetail(null)
      setOpeningBook(null)
      await load()
    } catch (e) {
      setErr(String(e.message || e))
    } finally {
      setBusy(false)
    }
  }

  async function claimBook() {
    if (!detail || !claimAgentId || busy) return
    setBusy(true)
    setErr('')
    try {
      const res = await fetch(`${API}/admin/legacy-memories/${detail.id}/claim`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ agent_id: Number(claimAgentId) }),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(d.error || '认领失败')
      setClaimOpen(false)
      setDetail(null)
      setOpeningBook(null)
      await load()
    } catch (e) {
      setErr(String(e.message || e))
    } finally {
      setBusy(false)
    }
  }

  async function deleteBook() {
    if (!detail || busy) return
    setBusy(true)
    setErr('')
    try {
      const res = await fetch(`${API}/admin/legacy-memories/${detail.id}`, {
        method: 'DELETE',
        headers: authHeaders(),
      })
      if (res.status === 401) { onUnauthorized?.(); return }
      const d = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(d.error || '删除失败')
      setDeleteOpen(false)
      setDetail(null)
      setOpeningBook(null)
      await load()
    } catch (e) {
      setErr(String(e.message || e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="lm-shelf">
      <div className="lm-shelf-head">
        <div>
          <h2>数字员工记忆</h2>
          <p className="lm-shelf-sub">离职记忆如书陈列 · 仅解聘后由 AI 生成 · 认领后写入员工规则并下架</p>
        </div>
        <button type="button" className="ghost" disabled={loading || busy} onClick={load}>刷新</button>
      </div>
      {err && <p className="tm-err">{err}</p>}
      {loading && !items.length && <p className="empty">加载中…</p>}
      {!loading && items.length === 0 && (
        <div className="lm-empty">
          <div className="lm-empty-book" aria-hidden />
          <p>书架空空如也</p>
          <p className="muted">解聘数字员工并勾选「保留记忆」后，这里会出现一本可认领的记忆书</p>
        </div>
      )}
      <div className="lm-book-row">
        {items.map((m) => (
          <button
            key={m.id}
            type="button"
            className={`lm-book st-${m.status}`}
            disabled={busy}
            onClick={() => openBook(m)}
          >
            <span className="lm-book-spine" />
            <span className="lm-book-cover">
              <JellyAvatar color={resolveJellyColor({ id: m.source_agent_id || m.id })} size={40} state="idle" />
              <strong>{m.agent_name}</strong>
              <em>{m.job_title || '数字员工'}</em>
              <span className={`lm-book-badge st-${m.status}`}>{STATUS_ZH[m.status] || m.status}</span>
            </span>
          </button>
        ))}
      </div>

      {openingBook && reader && (
        <div className="modal-mask lm-reader-mask" onClick={closeBook}>
          <article
            className={`lm-reader-book${detail ? ' is-loaded' : ' is-loading'}${closingBook ? ' is-closing' : ''}`}
            role="dialog"
            aria-modal="true"
            aria-label={`${reader.agent_name}的记忆书`}
            aria-busy={!detail}
            onClick={(event) => event.stopPropagation()}
          >
            <div className="lm-reader-pages">
              <section className="lm-reader-page lm-reader-page-left">
                <button type="button" className="lm-reader-close" disabled={busy} onClick={closeBook} aria-label="关闭记忆书">×</button>
                <span className="lm-page-kicker">数字员工档案</span>
                <div className="lm-reader-head">
                  <JellyAvatar
                    className="lm-reader-avatar"
                    color={resolveJellyColor({ id: reader.source_agent_id || reader.id })}
                    size={54}
                    state="idle"
                  />
                  <div>
                    <h2>{reader.agent_name}</h2>
                    <p>{STATUS_ZH[reader.status] || reader.status}</p>
                  </div>
                </div>
                <div className="lm-page-rule" aria-hidden />
                <dl className="lm-book-facts">
                  <div><dt>记忆类型</dt><dd>离职记忆</dd></div>
                  <div><dt>姓名</dt><dd>{reader.agent_name || '—'}</dd></div>
                  <div><dt>岗位</dt><dd>{reader.job_title || '数字员工'}</dd></div>
                  <div><dt>执行引擎</dt><dd>{reader.engine || '—'}</dd></div>
                  <div><dt>生成状态</dt><dd>{STATUS_ZH[reader.status] || reader.status || '—'}</dd></div>
                  <div><dt>生成时间</dt><dd>{formatMemoryDate(reader.created_at)}</dd></div>
                </dl>
                <div className="lm-book-sections">
                  <span>记忆章节</span>
                  <div>
                    {(reader.sections || []).map((section) => (
                      <em key={section}>{SECTION_LABELS[section] || section}</em>
                    ))}
                    {!reader.sections?.length && <em>正在读取</em>}
                  </div>
                </div>
                <blockquote>经验会离开岗位，但不必离开团队。</blockquote>
              </section>

              <section className="lm-reader-page lm-reader-page-right">
                <span className="lm-page-kicker">记忆正文</span>
                {!detail && (
                  <div className="lm-page-loading" aria-label="正在翻开记忆书">
                    <span /><span /><span /><span /><span /><span />
                  </div>
                )}
                {detail && (detail.status === 'ready' || detail.status === 'failed') && (
                  <div key={`${bookPage}-${pageDirection}`} className={`lm-page-turn is-${pageDirection}`}>
                    <MemoryMarkdownPage markdown={memoryPages[bookPage] || memoryPages[0]} />
                  </div>
                )}
                {detail?.status === 'generating' && (
                  <div className="lm-page-message">
                    <span className="lm-writing-dot" aria-hidden />
                    <strong>正在整理记忆</strong>
                    <p>AI 正在梳理工作经验与规则，请稍候。</p>
                  </div>
                )}
                {detail?.error_message && (
                  <p className="lm-generation-error" role="alert">生成错误：{detail.error_message}</p>
                )}
                <span className="lm-page-number" aria-hidden>Atolla Memory</span>
              </section>
            </div>

            {detail && (
              <footer className="lm-reader-actions">
                <nav className="lm-page-nav" aria-label="记忆书翻页">
                  <button type="button" disabled={bookPage <= 0} onClick={() => turnBookPage(-1)} aria-label="上一页">←</button>
                  <span>{bookPage + 1} / {memoryPages.length}</span>
                  <button type="button" disabled={bookPage >= memoryPages.length - 1} onClick={() => turnBookPage(1)} aria-label="下一页">→</button>
                </nav>
                <div className="lm-reader-operations">
                  <button type="button" className="lm-reader-text-action danger" disabled={busy} onClick={() => setDeleteOpen(true)}>删除记忆</button>
                  {(detail.status === 'failed' || detail.status === 'ready') && (
                    <button type="button" className="lm-reader-text-action" disabled={busy} onClick={retryBook}>重新生成</button>
                  )}
                  {detail.status === 'ready' && (
                    <button type="button" className="lm-reader-claim" disabled={busy} onClick={() => { setClaimOpen(true); setClaimAgentId(readyAgents[0]?.id || 0) }}>
                      认领挂载
                    </button>
                  )}
                </div>
              </footer>
            )}
          </article>
        </div>
      )}

      {deleteOpen && detail && (
        <div className="modal-mask" onClick={() => !busy && setDeleteOpen(false)}>
          <div className="modal-card ma-settings" onClick={(e) => e.stopPropagation()}>
            <h2>删除记忆</h2>
            <p className="muted">确定删除「{detail.agent_name}」的离职记忆吗？永久删除后无法恢复。</p>
            <div className="modal-actions">
              <button type="button" className="ghost" disabled={busy} onClick={() => setDeleteOpen(false)}>取消</button>
              <button type="button" className="danger" disabled={busy} onClick={deleteBook}>
                {busy ? '删除中…' : '确认删除'}
              </button>
            </div>
          </div>
        </div>
      )}

      {claimOpen && detail && (
        <div className="modal-mask" onClick={() => !busy && setClaimOpen(false)}>
          <div className="modal-card ma-settings" onClick={(e) => e.stopPropagation()}>
            <h2>认领记忆</h2>
            <p className="muted">将「{detail.agent_name}」的记忆一次性写入所选员工规则区；每位最多 5 本，该书认领后下架。</p>
            <label>
              挂载到
              <select value={claimAgentId} disabled={busy} onChange={(e) => setClaimAgentId(Number(e.target.value))}>
                <option value={0}>请选择数字员工</option>
                {readyAgents.map((a) => (
                  <option key={a.id} value={a.id}>{a.name}</option>
                ))}
              </select>
            </label>
            <div className="modal-actions">
              <button type="button" className="ghost" disabled={busy} onClick={() => setClaimOpen(false)}>取消</button>
              <button type="button" className="primary" disabled={busy || !claimAgentId} onClick={claimBook}>
                {busy ? '挂载中…' : '确认认领'}
              </button>
            </div>
          </div>
        </div>
      )}
    </section>
  )
}
