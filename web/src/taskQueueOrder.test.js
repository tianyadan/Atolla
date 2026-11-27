import test from 'node:test'
import assert from 'node:assert/strict'
import { sortLiveTasks } from './taskQueueOrder.js'

test('连续置顶后的界面顺序与实际执行 C→B→A 一致', () => {
  const tasks = [
    { id: 1, position: 1, status: 'paused', pause_rank: 1 },
    { id: 2, position: 2, status: 'queued', pause_rank: 2 },
    { id: 3, position: 3, status: 'queued', pause_rank: 3 },
    { id: 4, position: 4, status: 'queued' },
  ]
  assert.deepEqual(sortLiveTasks(tasks).map((task) => task.id), [3, 2, 1, 4])
  assert.deepEqual(tasks.map((task) => task.id), [1, 2, 3, 4])
})

test('执行中保持第一位，普通待做先入先出', () => {
  const tasks = [
    { id: 9, position: 9, status: 'queued' },
    { id: 7, position: 7, status: 'running' },
    { id: 8, position: 8, status: 'queued' },
  ]
  assert.deepEqual(sortLiveTasks(tasks).map((task) => task.id), [7, 8, 9])
})
