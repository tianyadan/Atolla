import { useEffect, useState } from 'react'

export default function LeaderDispatchAudit({ authHeaders, onUnauthorized }) {
  const [items, setItems] = useState([])
  const [creations, setCreations] = useState([])
  const [notifications, setNotifications] = useState([])
  const [error, setError] = useState('')
  useEffect(() => {
    let live = true
    fetch('/api/admin/leader-dispatch-audits', { headers: authHeaders() })
      .then((res) => {
        if (res.status === 401) { onUnauthorized?.(); return null }
        if (!res.ok) throw new Error('审计记录读取失败')
        return res.json()
      })
      .then((data) => { if (live && data) { setItems(data.items || []); setCreations(data.creations || []); setNotifications(data.notifications || []) } })
      .catch((err) => { if (live) setError(err.message) })
    return () => { live = false }
  }, [authHeaders, onUnauthorized])
  return <section className="admin-placeholder" aria-label="Leader 派发审计">
    <h2>Leader 派发审计</h2>
    <p>分数为派发当时快照；用户指令与工作目录仅作为线索，不代表文件已经修改。</p>
    {error && <p role="alert">{error}</p>}
    <h3>自主创建依据</h3>
    {creations.length === 0 && <p>暂无自建记录</p>}
    {creations.map((item) => <article key={item.action_id} style={{ marginBlock: 12, padding: 14, border: '1px solid var(--border-color, #ddd)', borderRadius: 10 }}>
      <strong>数字人 #{item.agent_id} · {item.role} · {item.status === 'initializing' ? '运行条件检查中' : item.status === 'failed' ? '初始化失败' : '已通过检查'}</strong>
      <p>{new Date(item.created_at).toLocaleString()} · 创建原因：{item.reason}</p>
      {(item.candidates || []).map((candidate, index) => <div key={`${candidate.agent_id}-${index}`} style={{ lineHeight: 1.7 }}>
        {candidate.agent_name} #{candidate.agent_id}：{candidate.excluded || `${candidate.score} 分，队列 ${candidate.active} 项${candidate.busy ? '，忙碌' : ''}`}；{(candidate.reasons || []).join('；') || '无其他匹配证据'}
      </div>)}
    </article>)}
    <h3>任务派发</h3>
    {!error && items.length === 0 && <p>暂无派发记录</p>}
    {items.map((item) => <article key={item.action_id} style={{ marginBlock: 18, padding: 18, border: '1px solid var(--border-color, #ddd)', borderRadius: 12 }}>
      <strong>任务 #{item.task_id} · {item.question}</strong>
      <p>{new Date(item.created_at).toLocaleString()} · 选中 #{item.selected_agent_id}</p>
      {item.estimate_minutes > 0 && <p>预计执行约 {item.estimate_minutes} 分钟（不含排队） · {item.estimate_source === 'role_project_p75' ? '同岗位同项目近 30 天 P75' : item.estimate_source === 'role_p75' ? '同岗位近 30 天 P75' : '按任务类型粗估'} · 样本 {item.estimate_samples} 条{item.actual_minutes > 0 && ` · 实际执行 ${item.actual_minutes} 分钟`}</p>}
      {item.health_state && <p>健康状态：{item.health_state} · 已延期 {item.health_rounds}/3 轮{item.health_reason && ` · ${item.health_reason}`}{item.last_progress_at && ` · 最近可信进展 ${new Date(item.last_progress_at).toLocaleString()}`}{item.next_check_at && item.health_state !== 'done' && ` · 下次检查 ${new Date(item.next_check_at).toLocaleString()}`}</p>}
      <div style={{ display: 'grid', gap: 10 }}>
        {item.candidates.map((candidate) => <div key={candidate.agent_id} style={{ padding: 12, background: 'var(--surface-secondary, #f5f5f5)', borderRadius: 9 }}>
          <strong>{candidate.agent_name} #{candidate.agent_id}{candidate.agent_id === item.selected_agent_id ? ' · 已选中' : ''}</strong>
          <span> · {candidate.excluded || `${candidate.score} 分`}</span>
          <div style={{ lineHeight: 1.6 }}>{(candidate.reasons || []).join('；') || '无匹配证据'}{!candidate.excluded && `；队列 ${candidate.active} 项${candidate.busy ? '，执行中' : ''}`}</div>
        </div>)}
      </div>
    </article>)}
    <h3>主动通知取舍</h3>
    {notifications.length === 0 && <p>暂无通知候选</p>}
    {notifications.map((notice) => <article key={notice.key} style={{ marginBlock: 12, padding: 14, border: '1px solid var(--border-color, #ddd)', borderRadius: 10 }}>
      <strong>{notice.title} · {notice.state}</strong>
      <p>{new Date(notice.created_at).toLocaleString()} · 优先级 {notice.priority} · 尝试 {notice.attempts} 次{notice.reason && ` · ${notice.reason}`}</p>
      <div>{notice.body}</div>
    </article>)}
  </section>
}
