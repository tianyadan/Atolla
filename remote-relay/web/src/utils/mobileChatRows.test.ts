import { describe, expect, it } from 'vitest'
import { buildMobileChatRows, interruptedUserMessageIds } from './mobileChatRows'

const message = (message_id: string, role: string) => ({ message_id, role })

describe('buildMobileChatRows', () => {
  it('groups consecutive commands and preserves surrounding messages', () => {
    const rows = buildMobileChatRows([
      message('u', 'user'), message('c1', 'command'), message('c2', 'command'),
      message('reply', 'assistant'), message('c3', 'command'),
    ], false)
    expect(rows.map((row) => [row.kind, row.key])).toEqual([
      ['message', 'u'], ['message', 'reply'], ['commands', 'commands-c3'],
    ])
    expect(rows[1]).toMatchObject({ precedingCommands: { commands: [message('c1', 'command'), message('c2', 'command')], live: false } })
  })

  it('only keeps the current running turn live; completion folds it', () => {
    const messages = [message('old', 'command'), message('u', 'user'), message('now', 'command')]
    expect(buildMobileChatRows(messages, true).filter((row) => row.kind === 'commands').map((row) => row.live)).toEqual([false, true])
    expect(buildMobileChatRows(messages, false).filter((row) => row.kind === 'commands').map((row) => row.live)).toEqual([false, false])
  })

  it('keeps group keys stable when older history is prepended, commands append, or a new turn starts', () => {
    const initial = [message('u', 'user'), message('c1', 'command')]
    const expanded = [message('older', 'assistant'), ...initial, message('c2', 'command'), message('reply', 'assistant'), message('u2', 'user')]
    const initialGroup = buildMobileChatRows(initial, true)[1]
    const completedReply = buildMobileChatRows(expanded, true)[2]
    expect(initialGroup.key).toBe(completedReply.kind === 'message' ? completedReply.precedingCommands?.key : null)
    expect(completedReply).toMatchObject({ precedingCommands: { live: false } })
  })

  it('attaches completed commands under the following assistant reply without crossing a user turn', () => {
    const rows = buildMobileChatRows([
      message('u1', 'user'), message('c1', 'command'), message('c2', 'command'), message('reply', 'assistant'),
      message('u2', 'user'), message('c3', 'command'),
    ], false)
    expect(rows.map((row) => row.key)).toEqual(['u1', 'reply', 'u2', 'commands-c3'])
    expect(rows[1]).toMatchObject({
      kind: 'message',
      precedingCommands: { key: 'commands-c1', commands: [message('c1', 'command'), message('c2', 'command')], live: false },
    })
  })

  it('keeps commands in place when another message separates them from the reply', () => {
    const rows = buildMobileChatRows([
      message('u', 'user'), message('c', 'command'), message('notice', 'status'), message('reply', 'assistant'),
    ], false)
    expect(rows.map((row) => row.key)).toEqual(['u', 'commands-c', 'notice', 'reply'])
  })
})

describe('interruptedUserMessageIds', () => {
  it('only marks the user turn followed by a manual stop marker', () => {
    const messages = [
      { ...message('u1', 'user'), content: '正常任务' },
      { ...message('a1', 'assistant'), content: '正常完成' },
      { ...message('u2', 'user'), content: '中断任务' },
      { ...message('c2', 'command'), content: '执行中' },
      { ...message('a2', 'assistant'), content: '⏹ 已终止本次对话' },
      { ...message('u3', 'user'), content: '失败任务' },
      { ...message('a3', 'assistant'), content: '网络错误' },
    ]
    expect([...interruptedUserMessageIds(messages)]).toEqual(['u2'])
  })
})
