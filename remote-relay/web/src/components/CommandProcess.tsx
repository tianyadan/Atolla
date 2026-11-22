import { useState, type ReactNode } from 'react'

type Props = { count: number; live: boolean; children: ReactNode; actions?: ReactNode }

/** 运行时可见；完成后自动折叠。历史审计块只受用户手动操作控制。 */
export function CommandProcess({ count, live, children, actions }: Props) {
  const [manual, setManual] = useState<{ live: boolean; open: boolean } | null>(null)
  // 运行态切换会使上一次手动选择失效；已完成的旧轮次仍保留用户自己的展开选择。
  const expanded = manual?.live === live ? manual.open : live
  return (
    <section className={`chat-command-process${expanded ? ' is-open' : ''}`} aria-label="命令执行过程">
      <div className="chat-message-actions">
        <button
          className="chat-command-process-toggle"
          type="button"
          aria-label={`${expanded ? '收起' : '展开'}执行过程，${count} 条命令${live ? '，执行中' : ''}`}
          title={`执行过程 · ${count} 条命令`}
          aria-expanded={expanded}
          onClick={() => setManual({ live, open: !expanded })}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <rect x="2.75" y="4.25" width="18.5" height="15.5" rx="2.5" />
            <path d="m7 9 3 3-3 3M12.5 15h4" />
          </svg>
        </button>
        {live ? <span className="chat-command-process-live">执行中</span> : null}
        {actions}
      </div>
      <div className="chat-command-process-grid" aria-hidden={!expanded} inert={!expanded}>
        <div className="chat-command-process-content">{children}</div>
      </div>
    </section>
  )
}
