import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const panel = fs.readFileSync(new URL('./AgentMCPPanel.jsx', import.meta.url), 'utf8')
const settings = fs.readFileSync(new URL('./ManagedAgents.jsx', import.meta.url), 'utf8')
const messages = fs.readFileSync(new URL('./i18n/messages.js', import.meta.url), 'utf8')

test('员工设置提供 Agent 级 MCP 管理且不提供安装入口', () => {
  assert.match(settings, /settingsTab === 'mcp'/)
  assert.match(settings, /<AgentMCPPanel[^>]+agentId=\{selected\.id\}/)
  assert.match(panel, /\/admin\/agents\/\$\{agentId\}\/mcps/)
  assert.doesNotMatch(panel, /install|安装/)
})

test('MCP 使用无原生复选框的可访问开关', () => {
  assert.match(panel, /role="switch"/)
  assert.match(panel, /aria-checked=\{item\.enabled\}/)
  assert.doesNotMatch(panel, /<input[^>]+type="checkbox"/)
})

test('MCP 文案明确进程级生效边界', () => {
  assert.match(messages, /不向系统提示词注入说明/)
  assert.match(messages, /不会打断当前任务/)
  assert.match(messages, /仅从此员工移除/)
  assert.match(messages, /Cursor CLI 暂不支持按员工切换/)
})
