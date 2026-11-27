import fs from 'node:fs'
import test from 'node:test'
import assert from 'node:assert/strict'

const workspaceSource = fs.readFileSync(new URL('./ModernWorkspace.jsx', import.meta.url), 'utf8')
const agentsSource = fs.readFileSync(new URL('./ManagedAgents.jsx', import.meta.url), 'utf8')

test('最近对话头像读取会话摘要中的自定义头像包并在设置保存后刷新', () => {
  assert.match(workspaceSource, /packId=\{item\.avatar_pack_id\}/)
  assert.match(workspaceSource, /packVersion=\{item\.avatar_pack_version\}/)
  assert.match(workspaceSource, /onAgentUpdated=\{loadConversations\}/)
  assert.match(agentsSource, /await onAgentUpdated\?\.\(\)/)
})

test('普通回复与运行态头像跟随当前数字员工的自定义头像包', () => {
  assert.match(agentsSource, /row\.m\.role === 'assistant' \|\| row\.m\.role === 'invoke_quote'/)
  assert.match(agentsSource, /avatarPackId=\{selected\.avatar_pack_id\}/)
  assert.match(agentsSource, /avatarPackVersion=\{selected\.avatar_pack_version\}/)
  assert.match(agentsSource, /packId=\{avatarPackId\}/)
  assert.match(agentsSource, /packVersion=\{avatarPackVersion\}/)
})
