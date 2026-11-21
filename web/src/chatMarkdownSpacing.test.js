import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

function declarations(selector) {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return [...css.matchAll(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`, 'g'))]
    .map((match) => match[1])
    .join('\n')
}

test('Markdown 容器不保留标签间空白且列表使用适中间距', () => {
  assert.match(declarations('.ma-timeline-assistant'), /white-space:\s*normal/)
  assert.match(declarations('.msg-body-flat li'), /line-height:\s*1\.5/)
  assert.match(declarations('.msg-body-flat li'), /margin:\s*0\.2[0-9]em 0/)
  assert.match(declarations('.msg-body-flat li > p'), /margin:\s*0\.1[0-9]em 0/)
})
