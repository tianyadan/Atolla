import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const source = readFileSync(new URL('./ManagedAgents.jsx', import.meta.url), 'utf8')
const messages = readFileSync(new URL('./i18n/messages.js', import.meta.url), 'utf8')

test('常用工作目录独立于权限绑定并在创建、设置中保存', () => {
  assert.match(source, /preferred_work_dir: newPreferredWorkDir/)
  assert.match(source, /preferred_work_dir: preferredWorkDirDraft/)
  assert.match(source, /selected\.preferred_work_dir/)
  assert.match(source, /agentSettings\.preferredWorkDirHint/)
  assert.match(messages, /供 Leader 匹配；未绑定工作区时也作为执行起始目录。不限制文件访问/)
})
