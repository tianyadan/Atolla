import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const source = fs.readFileSync(new URL('./EngineUsageChip.jsx', import.meta.url), 'utf8')

test('Cursor 用量弹窗同时展示 Auto 与全部用量，并保留精确百分比', () => {
  assert.match(source, /usage\.plan/)
  assert.match(source, /usage\.updatedLabel/)
  assert.match(source, /usage\.resetLabel/)
  assert.match(source, /cursor_auto/)
  assert.match(source, /cursor_total/)
  assert.match(source, /used_percent_exact/)
  assert.match(source, /detailWindows/)
  assert.match(source, /ma-engine-usage-secondary/)
  assert.doesNotMatch(source, /usage\.source/)
})
