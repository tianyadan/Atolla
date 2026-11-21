import { describe, expect, it } from 'vitest'
import type { PublicMirrorMessage } from '../api'
import { newMessageArrivalIds } from './messageArrival'

const row = (id: string, time: number, role = 'assistant'): PublicMirrorMessage => ({
  message_id: id, agent_id: 'a', role, content: id, payload: {}, created_at: time, synced_at: time,
})

describe('newMessageArrivalIds', () => {
  it('does not animate initial history or older backfill', () => {
    expect(newMessageArrivalIds([], [row('a', 1)], false)).toEqual([])
    expect(newMessageArrivalIds([row('b', 2)], [row('a', 1), row('b', 2)], true)).toEqual([])
  })

  it('animates only appended messages even with unchanged rows and equal timestamps', () => {
    expect(newMessageArrivalIds([], [row('first', 1)], true)).toEqual(['first'])
    expect(newMessageArrivalIds([row('a', 1)], [row('a', 1), row('b', 1), row('c', 2)], true)).toEqual(['b', 'c'])
    expect(newMessageArrivalIds([row('a', 1)], [row('b', 2), row('c', 3)], true)).toEqual(['b', 'c'])
  })

  it('ignores optimistic user replacement and stale mirror rows', () => {
    const local = { ...row('local', 2, 'user'), content: 'hello', pending: true }
    const saved = { ...row('server', 2, 'user'), content: 'hello' }
    expect(newMessageArrivalIds([row('old', 1), local], [row('old', 1), saved, row('reply', 3)], true)).toEqual(['reply'])
    expect(newMessageArrivalIds([row('latest', 5)], [row('old', 1)], true)).toEqual([])
  })
})
