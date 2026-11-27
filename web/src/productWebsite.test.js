import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const appSource = fs.readFileSync(new URL('./App.jsx', import.meta.url), 'utf8')
const workspaceSource = fs.readFileSync(new URL('./ModernWorkspace.jsx', import.meta.url), 'utf8')
const messagesSource = fs.readFileSync(new URL('./i18n/messages.js', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

test('更多菜单使用产品官网替代内置产品手册', () => {
  assert.match(workspaceSource, /id: 'website'[\s\S]*href: 'https:\/\/www\.atolla\.cc'/)
  assert.match(workspaceSource, /target="_blank"/)
  assert.match(workspaceSource, /rel="noreferrer"/)
  assert.match(messagesSource, /'nav\.website': '产品官网'/)
  assert.doesNotMatch(messagesSource, /nav\.manual|产品手册/)
})

test('应用不再挂载产品手册页面及样式', () => {
  assert.doesNotMatch(appSource, /ProductManual|adminMenu === 'manual'/)
  assert.doesNotMatch(css, /\.product-manual/)
})
