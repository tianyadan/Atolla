import test from 'node:test'
import assert from 'node:assert/strict'
import { boundChatLog, nextHistoryWheelState } from './chatTimelineWindow.js'

test('有界窗口保留未落库消息并只留下最新的已落库记录', () => {
  const rows = [
    { uid: 'pending-user', role: 'user', pending: true },
    ...Array.from({ length: 240 }, (_, index) => ({ id: index + 1, role: 'command' })),
    { uid: 'streaming-assistant', role: 'assistant' },
  ]
  const bounded = boundChatLog(rows, 200)
  assert.equal(bounded.length, 200)
  assert.equal(bounded[0].uid, 'pending-user')
  assert.equal(bounded.at(-1).uid, 'streaming-assistant')
  assert.equal(bounded.filter((row) => row.id).at(0).id, 43)
})
test('只有在顶部累计向上过滚达到阈值时才触发一次加载', () => {
  let state = nextHistoryWheelState(0, -30, { atTop: true, canLoad: true, threshold: 80 })
  assert.deepEqual(state, { accumulated: 30, trigger: false })
  state = nextHistoryWheelState(state.accumulated, -55, { atTop: true, canLoad: true, threshold: 80 })
  assert.deepEqual(state, { accumulated: 0, trigger: true })
  assert.deepEqual(
    nextHistoryWheelState(60, 20, { atTop: true, canLoad: true, threshold: 80 }),
    { accumulated: 0, trigger: false },
  )
  assert.deepEqual(
    nextHistoryWheelState(60, -30, { atTop: false, canLoad: true, threshold: 80 }),
    { accumulated: 0, trigger: false },
  )
})
