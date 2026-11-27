import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const source = fs.readFileSync(new URL('./NotifySettings.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

test('通知设置提供统一 CLI Hook 总开关与三类适配器管理', () => {
  assert.match(source, /cli_completed/)
  assert.match(source, /Codex CLI/)
  assert.match(source, /Claude Code/)
  assert.match(source, /Cursor Agent/)
  assert.match(source, /admin\/cli-hooks\/detect/)
  assert.match(source, /cliAction\(item\.provider, 'repair'\)/)
})

test('CLI Hook 状态使用轻量行布局而不是嵌套卡片', () => {
  assert.match(css, /\.notify-cli-list\s*\{[\s\S]*gap:\s*2px/)
  assert.match(css, /\.notify-cli-item\s*\{[\s\S]*border-bottom:/)
  assert.match(css, /\.notify-cli-dot\.is-healthy/)
})
