import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const rail = fs.readFileSync(new URL('./TaskQueueRail.jsx', import.meta.url), 'utf8')

test('暂停任务采集失败时须由用户显式确认后调用人工续做接口', () => {
  assert.match(rail, /progress_status === 'failed'/)
  assert.match(rail, /resume-from-history/)
  assert.match(rail, /confirm: true/)
  assert.match(rail, /confirmingResume/)
})
