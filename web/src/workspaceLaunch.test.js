import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const appSource = fs.readFileSync(new URL('./App.jsx', import.meta.url), 'utf8')
const workspaceSource = fs.readFileSync(new URL('./ModernWorkspace.jsx', import.meta.url), 'utf8')
const agentsSource = fs.readFileSync(new URL('./ManagedAgents.jsx', import.meta.url), 'utf8')
const launchSource = fs.readFileSync(new URL('./AtollaLaunchScreen.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

test('登录校验和工作台首轮加载使用统一 Atolla 过渡页', () => {
  assert.match(appSource, /<AtollaLaunchScreen message=/)
  assert.match(workspaceSource, /!workspaceReady && <AtollaLaunchScreen/)
  assert.match(launchSource, /正在同步数字员工与最近对话/)
  assert.match(css, /\.atolla-launch\s*\{/)
})

test('数字人首轮名单返回前不揭示工作台空状态', () => {
  assert.match(workspaceSource, /workspaceDataReady && agentPanelReady && launchDelayDone/)
  assert.match(workspaceSource, /onInitialReady=\{\(\) => setAgentPanelReady\(true\)\}/)
  assert.match(agentsSource, /loadAgents\(\)\.then\([\s\S]*onInitialReady\?\.\(\)/)
})

test('启动过渡支持减少动效偏好', () => {
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)[\s\S]*\.atolla-launch/)
})

test('未选择数字员工使用独立 SVG 空状态与准确文案', () => {
  assert.match(agentsSource, /function DigitalEmployeeEmptyMark\(\)/)
  assert.match(agentsSource, /当前尚未选择数字员工/)
  assert.match(agentsSource, /className="ma-agent-empty-action"[\s\S]*setTalentMarketOpen\(true\)/)
  assert.doesNotMatch(agentsSource, /还没有选中同事|className="ma-empty-icon"/)
  assert.match(css, /\.ma-agent-empty-mark\s*\{/)
})
