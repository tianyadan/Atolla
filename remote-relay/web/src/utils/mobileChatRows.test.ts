import { describe, expect, it } from 'vitest'
import { buildMobileChatRows } from './mobileChatRows'

const message = (message_id: string, role: string) => ({ message_id, role })

describe('buildMobileChatRows', () => {
  it('groups consecutive commands and preserves surrounding messages', () => {
    const rows = buildMobileChatRows([
      message('u', 'user'), message('c1', 'command'), message('c2', 'command'),
      message('reply', 'assistant'), message('c3', 'command'),
    ], false)
    expect(rows.map((row) => [row.kind, row.key])).toEqual([
      ['message', 'u'], ['commands', 'commands-c1'], ['message', 'reply'], ['commands', 'commands-c3'],
    ])
    expect(rows[1]).toMatchObject({ commands: [message('c1', 'command'), message('c2', 'command')], live: false })
  })

  it('only keeps the current running turn live; completion folds it', () => {
    const messages = [message('old', 'command'), message('u', 'user'), message('now', 'command')]
    expect(buildMobileChatRows(messages, true).filter((row) => row.kind === 'commands').map((row) => row.live)).toEqual([false, true])
    expect(buildMobileChatRows(messages, false).filter((row) => row.kind === 'commands').map((row) => row.live)).toEqual([false, false])
  })

  it('keeps group keys stable when older history is prepended, commands append, or a new turn starts', () => {
    const initial = [message('u', 'user'), message('c1', 'command')]
    const expanded = [message('older', 'assistant'), ...initial, message('c2', 'command'), message('reply', 'assistant'), message('u2', 'user')]
    expect(buildMobileChatRows(initial, true)[1].key).toBe(buildMobileChatRows(expanded, true)[2].key)
    expect(buildMobileChatRows(expanded, true)[2]).toMatchObject({ live: false })
  })
})
