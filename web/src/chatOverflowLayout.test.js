import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

function rule(selector) {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return [...css.matchAll(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`, 'g'))]
    .map((match) => match[1])
    .join('\n')
}

test('PC 对话输出在容器内换行且不产生水平滚动条', () => {
  assert.match(rule('.ma-chatbox'), /overflow-x:\s*hidden/)
  assert.match(rule('.ma-chatbox .msg-body, .ma-chatbox .msg-body-flat, .ma-chatbox .ma-timeline-assistant'), /overflow-wrap:\s*anywhere/)
  assert.match(rule('.ma-chatbox pre, .ma-chatbox pre code'), /white-space:\s*pre-wrap/)
  assert.match(rule('.ma-chatbox pre, .ma-chatbox pre code'), /overflow-wrap:\s*anywhere/)
  assert.match(rule('.ma-chatbox table'), /table-layout:\s*fixed/)
  assert.match(rule('.ma-chatbox th, .ma-chatbox td'), /overflow-wrap:\s*anywhere/)
  assert.match(rule('.ma-chatbox .ma-think-body, .ma-chatbox .ma-process-body, .ma-chatbox .ma-tl-out'), /overflow-x:\s*hidden/)
})
