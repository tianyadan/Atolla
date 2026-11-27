import test from 'node:test'
import assert from 'node:assert/strict'
import { buildChatDisplayRows, getEnteringLiveCommandKeys, interruptedUserMessageKeys } from './chatDisplayRows.js'

const earlierTurn = [
  { id: 1, role: 'user', content: '旧任务' },
  { id: 2, role: 'command', content: 'first' },
  { id: 3, role: 'command', content: 'second' },
  { id: 4, role: 'assistant', content: '完成' },
]

test('sending a new message keeps the prior command group folded with a stable key', () => {
  const before = buildChatDisplayRows(earlierTurn, false)
  const after = buildChatDisplayRows([
    ...earlierTurn,
    { id: 5, role: 'user', content: '新任务' },
  ], true)

  assert.equal(before[1].kind, 'process')
  assert.equal(after[1].kind, 'process')
  assert.equal(after[1].key, before[1].key)
  assert.deepEqual(after[1].cmds.map((m) => m.id), [2, 3])
})

test('only commands of the current running turn are live, then archived', () => {
  const log = [
    ...earlierTurn,
    { id: 5, role: 'user', content: '新任务' },
    { uid: 'new-command', role: 'command', content: 'third' },
  ]
  const running = buildChatDisplayRows(log, true)
  const finished = buildChatDisplayRows(log, false)

  assert.equal(running[1].kind, 'process')
  assert.equal(running[4].kind, 'msg')
  assert.equal(running[4].live, true)
  assert.equal(finished[1].kind, 'process')
  assert.equal(finished[4].kind, 'process')
  assert.deepEqual(finished[4].cmds.map((m) => m.content), ['third'])
})

test('loading earlier messages does not change the identity of an existing fold', () => {
  const oldKey = buildChatDisplayRows(earlierTurn, false)[1].key
  const withHistory = [
    { id: 0, role: 'system', content: '较早记录' },
    ...earlierTurn,
  ]
  assert.equal(buildChatDisplayRows(withHistory, false)[2].key, oldKey)
})

test('only newly arriving live commands animate, including a batch of commands', () => {
  const current = [...earlierTurn, { id: 5, role: 'user', content: '新任务' }]
  const next = [
    ...current,
    { uid: 'cmd-a', role: 'command', content: 'first new' },
    { uid: 'cmd-b', role: 'command', content: 'second new' },
  ]
  assert.deepEqual(getEnteringLiveCommandKeys(current, next, true), ['cmd-a', 'cmd-b'])
  assert.deepEqual(getEnteringLiveCommandKeys(next, next, true), [])
  assert.deepEqual(getEnteringLiveCommandKeys(current, next, false), [])
  assert.deepEqual(getEnteringLiveCommandKeys([], next, true), [])
})

test('服务端执行过程摘要直接形成按需加载折叠块', () => {
  const summary = {
    id: 11,
    role: 'process',
    commandCount: 86,
    firstCommandId: 11,
    lastCommandId: 96,
  }
  const rows = buildChatDisplayRows([
    { id: 10, role: 'user', content: '长任务' },
    summary,
    { id: 97, role: 'assistant', content: '完成' },
  ], false)
  assert.equal(rows[1].kind, 'process')
  assert.equal(rows[1].summary, summary)
  assert.deepEqual(rows[1].cmds, [])
})

test('切回仍在工作的 Agent 时自动展开当前轮次的执行过程', () => {
  const summary = {
    id: 21,
    role: 'process',
    turnId: 20,
    commandCount: 3,
    firstCommandId: 21,
    lastCommandId: 23,
  }
  const runningRows = buildChatDisplayRows([
    { id: 20, role: 'user', content: '继续处理' },
    summary,
  ], true)
  const finishedRows = buildChatDisplayRows([
    { id: 20, role: 'user', content: '继续处理' },
    summary,
  ], false)

  assert.equal(runningRows[1].kind, 'process')
  assert.equal(runningRows[1].live, true)
  assert.equal(finishedRows[1].live, false)
})

test('已完成轮次的执行过程归入紧随其后的 Agent 回答', () => {
  const summary = {
    id: 31,
    role: 'process',
    turnId: 30,
    commandCount: 2,
    firstCommandId: 31,
    lastCommandId: 32,
  }
  const rows = buildChatDisplayRows([
    { id: 30, role: 'user', content: '优化页面' },
    summary,
    { id: 33, role: 'assistant', turnId: 30, content: '已经完成。' },
  ], false)

  assert.equal(rows.length, 2)
  assert.equal(rows[1].kind, 'msg')
  assert.equal(rows[1].m.role, 'assistant')
  assert.equal(rows[1].process.summary, summary)
})

test('只标记带手动终止提示的用户轮次', () => {
  const log = [
    { id: 1, role: 'user', content: '正常问题' },
    { id: 2, role: 'assistant', content: '正常回答' },
    { id: 3, role: 'user', content: '被终止问题' },
    { id: 4, role: 'command', content: '执行中' },
    { id: 5, role: 'assistant', content: '部分回答\n\n⏹ 已终止本次对话' },
    { id: 6, role: 'user', content: '后续问题' },
    { id: 7, role: 'assistant', content: '网络错误' },
  ]
  assert.deepEqual([...interruptedUserMessageKeys(log)], ['db-3'])
})

test('相邻对话超过一小时才在后一条消息前插入时间分割线', () => {
  const now = new Date(2026, 10, 23, 12, 0).getTime()
  const start = new Date(2026, 10, 23, 8, 0).getTime()
  const rows = buildChatDisplayRows([
    { id: 1, role: 'user', content: '第一条', time: start },
    { id: 2, role: 'assistant', content: '恰好一小时', time: start + 60 * 60 * 1000 },
    { id: 3, role: 'user', content: '超过一小时', time: start + 2 * 60 * 60 * 1000 + 1 },
  ], false, { now, locale: 'zh-CN' })

  assert.deepEqual(rows.map((row) => row.kind), ['msg', 'msg', 'time', 'msg'])
  assert.equal(rows[2].time, start + 2 * 60 * 60 * 1000 + 1)
  assert.equal(rows[2].label, '10:00')
  assert.equal(rows[2].key, 'time-db-3')
})
