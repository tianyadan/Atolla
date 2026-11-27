import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const source = fs.readFileSync(new URL('./ModernWorkspace.jsx', import.meta.url), 'utf8')
const appSource = fs.readFileSync(new URL('./App.jsx', import.meta.url), 'utf8')
const messages = fs.readFileSync(new URL('./i18n/messages.js', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./styles/modern-workspace.css', import.meta.url), 'utf8')

test('PC 端账户操作收拢到三点菜单，且不再保留前台对话入口', () => {
  assert.doesNotMatch(source, /modern-account-menu/)
  assert.doesNotMatch(source, /setAccountOpen\(/, '移除账户菜单后不得保留失效的状态更新')

  const menuStart = source.indexOf('id="modern-more-menu"')
  const logout = source.indexOf('onLogout?.()', menuStart)

  assert.ok(menuStart >= 0, '应保留三点菜单容器')
  assert.doesNotMatch(source, /onOpenFrontend|top\.frontendChat/, '已移除的前台对话不得残留入口')
  assert.ok(logout > menuStart, '退出登录应保留在三点菜单中')
  assert.doesNotMatch(source, /modern-more-version|CURRENT_VERSION/, '版本信息应移入设置弹窗')
  assert.match(css, /\.modern-more-item\.danger-item\s*\{[^}]*color:\s*#ef8585/s)
})

test('PC 端三点菜单不应被固定 520px 高度强制滚动', () => {
  const menuStyles = css.match(/\.modern-more-menu\s*\{([\s\S]*?)\n\}/)?.[1] || ''

  assert.doesNotMatch(menuStyles, /max-height:\s*min\(72vh,\s*520px\)/)
  assert.match(menuStyles, /max-height:\s*calc\(100dvh\s*-\s*72px\)/)
})

test('PC 端不再提供内置 iOS App 构建入口', () => {
  assert.doesNotMatch(source, /id:\s*['"]app['"]|nav\.app/)
  assert.doesNotMatch(appSource, /AppPanel|adminMenu === ['"]app['"]|nav\.app/)
  assert.doesNotMatch(messages, /['"]nav\.app['"]|['"]app\.[^'"]+['"]/)
})
