import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const source = fs.readFileSync(new URL('./DigitalHumanCards.jsx', import.meta.url), 'utf8')
const appSource = fs.readFileSync(new URL('./App.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')
const workspaceCss = fs.readFileSync(new URL('./styles/modern-workspace.css', import.meta.url), 'utf8')

test('数字员工管理使用自绘多选控件并保留原生可访问能力', () => {
  assert.match(source, /function SelectControl/)
  assert.match(source, /className="dh-checkbox-input"/)
  assert.match(source, /inputRef\.current\.indeterminate = mixed/)
  assert.match(css, /\.dh-checkbox-input\s*\{[^}]*opacity:\s*0/)
  assert.match(css, /\.dh-checkbox-input:checked \+ \.dh-checkbox-mark/)
})

test('数字员工卡片采用简约信息层级与按需批量操作', () => {
  assert.match(source, /className="dh-card-main"/)
  assert.match(source, /className="dh-engine-name"/)
  assert.match(source, /selected\.size > 0/)
  assert.match(source, /className="dh-card dh-card-skeleton"/)
  assert.doesNotMatch(source, /className="dh-check-all"/)
  assert.doesNotMatch(source, /className="tag engine-tag"/)
})

test('数字员工管理顶部导航不再使用厚重卡片容器', () => {
  assert.match(appSource, /agents-manage' \? ' dh-module-bar'/)
  assert.match(workspaceCss, /\.modern-module-bar\.dh-module-bar\s*\{[^}]*border-color:\s*transparent transparent #24262c/)
})
