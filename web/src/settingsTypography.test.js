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

test('设置页仅模块标题保持强调字重', () => {
  assert.match(declarations('.settings-page .settings-fold-title'), /font-weight:\s*600/)
  assert.match(declarations('.settings-page .settings-fold-desc'), /font-weight:\s*400/)
  assert.match(declarations('.settings-page .settings-fold-body,\n.settings-page .settings-fold-body *'), /font-weight:\s*400/)
})

test('设置页普通文字使用浅银色层级', () => {
  assert.match(declarations('.settings-page .settings-fold-desc'), /color:\s*#aeb4bd/)
  assert.match(declarations('.settings-page .settings-fold-body'), /color:\s*#c5c9d0/)
  assert.match(declarations('.settings-page .ma-capsule-label'), /color:\s*#c5c9d0/)
  assert.match(declarations('.settings-page .ma-capsule-hint'), /color:\s*#aeb4bd/)
})
