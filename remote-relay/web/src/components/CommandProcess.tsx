import { useState, type ReactNode } from 'react'

type Props = { count: number; live: boolean; children: ReactNode }

/** 运行时可见；完成后自动折叠。历史审计块只受用户手动操作控制。 */
export function CommandProcess({ count, live, children }: Props) {
  const [manual, setManual] = useState<{ live: boolean; open: boolean } | null>(null)
  // 运行态切换会使上一次手动选择失效；已完成的旧轮次仍保留用户自己的展开选择。
  const expanded = manual?.live === live ? manual.open : live
  return (
    <section className={`chat-command-process${expanded ? ' is-open' : ''}`} aria-label="命令执行过程">
      <button
        className="chat-command-process-toggle"
        type="button"
        aria-expanded={expanded}
        onClick={() => setManual({ live, open: !expanded })}
      >
        <span className="chat-command-process-chevron" aria-hidden>▸</span>
        <span>执行过程 · {count} 条命令</span>
        {live ? <span className="chat-command-process-live">执行中</span> : null}
      </button>
      <div className="chat-command-process-grid" aria-hidden={!expanded} inert={!expanded}>
        <div className="chat-command-process-content">{children}</div>
      </div>
    </section>
  )
}
