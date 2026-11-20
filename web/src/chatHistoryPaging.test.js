import test from 'node:test'
import assert from 'node:assert/strict'
import { collectRecentUserTurns, recentUserTurns, shouldPrefetchHistory } from './chatHistoryPaging.js'

test('首屏从倒数第四次用户提问开始，包含其后的全部命令与回复', () => {
  const items = [
    { id: 1, role: 'user' }, { id: 2, role: 'assistant' },
    { id: 3, role: 'user' }, { id: 4, role: 'command' },
    { id: 5, role: 'user' }, { id: 6, role: 'assistant' },
    { id: 7, role: 'user' }, { id: 8, role: 'command' },
    { id: 9, role: 'user' }, { id: 10, role: 'assistant' },
  ]
  const result = recentUserTurns(items, 4)
  assert.deepEqual(result.items.map((m) => m.id), [3, 4, 5, 6, 7, 8, 9, 10])
  assert.equal(result.trimmed, true)
  assert.equal(result.complete, true)
})

test('命令跨页时持续向前取，直到包含该轮用户消息', () => {
  const incomplete = recentUserTurns([{ id: 2, role: 'command' }, { id: 3, role: 'assistant' }], 1)
  assert.equal(incomplete.complete, false)
  const complete = recentUserTurns([{ id: 1, role: 'user' }, ...incomplete.items], 1)
  assert.deepEqual(complete.items.map((m) => m.id), [1, 2, 3])
  assert.equal(complete.trimmed, false)
})

test('分页补齐四轮并截去第五轮，继续上翻补一整轮', async () => {
  const roles = ['user', 'assistant', 'user', 'command', 'user', 'assistant', 'user', 'command', 'command', 'user', 'assistant']
  const messages = roles.map((role, index) => ({ id: index + 1, role }))
  const fetchPage = async (cursor, limit) => {
    const older = cursor ? messages.filter((m) => m.id < cursor) : messages
    const items = older.slice(-limit)
    return { items, has_more: older.length > items.length, total: messages.length }
  }
  const recent = await collectRecentUserTurns(fetchPage, { turns: 4, limit: 3 })
  assert.deepEqual(recent.items.map((m) => m.id), [3, 4, 5, 6, 7, 8, 9, 10, 11])
  assert.equal(recent.has_more, true)
  const previous = await collectRecentUserTurns(fetchPage, { beforeId: recent.items[0].id, turns: 1, limit: 3 })
  assert.deepEqual(previous.items.map((m) => m.id), [1, 2])
  assert.equal(previous.has_more, false)
})

test('滚动到距顶部一屏时预取，未形成滚动条时补齐视口', () => {
  assert.equal(shouldPrefetchHistory(400, 500, 2000), true)
  assert.equal(shouldPrefetchHistory(600, 500, 2000), false)
  assert.equal(shouldPrefetchHistory(0, 500, 450, true), true)
  assert.equal(shouldPrefetchHistory(0, 500, 900, true), false)
})
