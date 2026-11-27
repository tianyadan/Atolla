import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const source = fs.readFileSync(new URL('./AgentSkillsPanel.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

test('技能商店使用轻量二级导航和统一工具栏', () => {
  assert.match(source, /className="sk-tabs" role="tablist"/)
  assert.match(source, /className="sk-store-toolbar"/)
  assert.match(source, /className="settings-select-compact sk-category-control"/)
  assert.match(css, /\.ma-settings-modern \.sk-tabs\s*\{[\s\S]*border-bottom:/)
  assert.match(css, /\.ma-settings-modern \.sk-tabs button\.active\s*\{[\s\S]*box-shadow:\s*inset 0 -2px/)
})

test('技能商店卡片改为低边框目录式布局', () => {
  assert.match(css, /\.ma-settings-modern \.sk-grid,[\s\S]*gap:\s*0/)
  assert.match(css, /\.ma-settings-modern \.sk-store-card\s*\{[\s\S]*border-bottom:/)
  assert.match(css, /\.ma-settings-modern \.sk-store-card:hover\s*\{[\s\S]*transform:\s*none/)
  assert.match(css, /\.ma-settings-modern \.sk-tag\s*\{[\s\S]*border:\s*0/)
  assert.match(css, /\.ma-settings-modern \.sk-risk\s*\{[\s\S]*background:\s*transparent/)
})

test('技能商店按钮与员工设置控件保持一致', () => {
  assert.match(css, /\.ma-settings-modern \.sk-install-btn,[\s\S]*min-height:\s*var\(--settings-control-height\)/)
  assert.match(css, /\.ma-settings-modern \.sk-btn-publish:hover/)
  assert.match(css, /\.ma-settings-modern \.sk-empty\s*\{[\s\S]*min-height:/)
})
