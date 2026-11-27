import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const source = fs.readFileSync(new URL('./ManagedAgents.jsx', import.meta.url), 'utf8')
const styles = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

test('点击 Leader 会激活它自己的会话并强制重拉历史', () => {
  const workspace = fs.readFileSync(new URL('./ModernWorkspace.jsx', import.meta.url), 'utf8')
  assert.match(workspace, /async function openLeaderChat\(\)/)
  assert.match(workspace, /pickLeaderConversation\(conversations, leaderAgent\.id\)/)
  assert.match(workspace, /conversations\/\$\{item\.id\}\/activate/)
  assert.match(workspace, /setRefreshKey\(\(value\) => value \+ 1\)/)
  assert.match(workspace, /setLeaderOpenKey\(\(value\) => value \+ 1\)/)
  assert.match(workspace, /onClick=\{\(\) => \{ void openLeaderChat\(\) \}\}/)
  assert.match(source, /focusEpoch = 0/)
  assert.match(source, /\[focusAgentId, focusEpoch, openSettings\]/)
})

test('Leader 专属头部只显示身份与名字，避免普通数字人的监控控件挤占空间', () => {
  const header = source.match(/<header className="ma-detail-head">([\s\S]*?)<div className="ma-detail-tools">/)?.[1] || ''
  assert.ok(/!leaderMode && <EngineTagWithSkills/.test(header), '引擎标签应仅出现在普通数字人模式')
  assert.ok(/!leaderMode && <EngineUsageChip/.test(header), '额度芯片应仅出现在普通数字人模式')
  assert.ok(/!leaderMode && <span className=\{`ma-status/.test(header), '任务状态应仅出现在普通数字人模式')
  assert.ok(/\.ma-leader-mode \.ma-detail-name \{[^}]*text-overflow: ellipsis/.test(styles), '长名字应被截断')
})

test('Leader 聊天不暴露内部思考折叠内容和 token 统计', () => {
  assert.ok(/!leaderMode && !loading && liveThinking/.test(source), '历史思考不应显示')
  assert.ok(/thinking=\{leaderMode \? '' : liveThinking\}/.test(source), '实时思考不应显示')
  assert.ok(/taskTokens=\{leaderMode \? 0 : \(sess\.taskTokens \|\| 0\)\}/.test(source), 'token 计数不应显示')
})

test('Leader 系统与状态反馈也保留在气泡聊天流', () => {
  assert.match(source, /\['user', 'assistant', 'system', 'status'\]\.includes\(row\.m\?\.role\)/)
  assert.match(source, /row\.m\.role === 'system' \? \([\s\S]*?leaderMode \? <div className="ma-timeline-assistant"/)
  assert.match(source, /row\.m\.role === 'status' \? \([\s\S]*?leaderMode \? <div className="ma-timeline-assistant"/)
})

test('Leader 消息只有外层气泡，Markdown 正文不再绘制内层背景和留白', () => {
  const inner = styles.match(/\.ma-leader-mode \.ma-timeline-assistant > \.msg-body\s*\{([^}]*)\}/)?.[1] || ''
  assert.match(inner, /background:\s*transparent\s*;/)
  assert.match(inner, /padding:\s*0\s*;/)
  assert.match(inner, /border-radius:\s*0\s*;/)
})

test('Leader 确认卡由持久消息 ID 恢复且只调用服务端决策接口', () => {
  assert.match(source, /leaderActionId: meta\?\.leader_action_id/)
  assert.match(source, /<LeaderConfirmationCard[\s\S]*?actionId=\{row\.m\.leaderActionId\}/)
  assert.match(source, /admin\/leader\/confirmations\/\$\{encodeURIComponent\(actionId\)\}/)
  assert.match(source, /decision: 'approve'|decision: approve \? 'approve' : 'reject'/)
  assert.match(source, /row\.m\.role === 'assistant' \? \([\s\S]*?<AgentMarkdown content=\{row\.m\.content \|\| ''\}[\s\S]*?row\.m\.leaderActionId \? \([\s\S]*?<LeaderConfirmationCard/, '确认卡应位于 Leader 助手气泡内')
})

test('Leader 任务回执持久保存原会话入口并可从聊天跳转', () => {
  assert.match(source, /leaderTaskConversationId: Number\(meta\?\.leader_task_conversation_id\) \|\| 0/)
  assert.match(source, /row\.m\.leaderTaskConversationId > 0[\s\S]*?onOpenTaskConversation\?\.\(row\.m\.leaderTaskAgentId, row\.m\.leaderTaskConversationId\)/)
  const workspace = fs.readFileSync(new URL('./ModernWorkspace.jsx', import.meta.url), 'utf8')
  assert.match(workspace, /async function openLeaderTaskConversation\(agentId, conversationId\)/)
  assert.match(workspace, /conversations\/\$\{conversationId\}\/activate/)
})

test('中断后结果不确定的确认卡只提示核验，不允许重复执行', () => {
  assert.match(source, /card\?\.status === 'pending' \? <div className="ma-leader-confirm-actions">/)
  assert.match(source, /card\?\.status === 'uncertain' \? `结果待核验/)
})

test('两阶段气泡在快速回应时替换占位，刷新快照消除已落库占位', () => {
  assert.match(source, /ev\.type === 'leader_pending'[\s\S]*?leaderStage: 'pending'/)
  assert.match(source, /ev\.type === 'leader_fast'[\s\S]*?findIndex\(\(m\) => m\.leaderRequestId === ev\.request_id && m\.leaderStage === 'pending'\)/)
  assert.match(source, /uid: idx >= 0 \? n\[idx\]\.uid : `leader-fast-\$\{ev\.request_id\}`/)
  assert.match(source, /m\.leaderStage === 'pending' && \['quick', 'failed'\]\.includes\(db\.leaderStage\)/)
  assert.match(source, /ev\.type === 'leader_waiting'[\s\S]*?保留“…”/)
  assert.match(source, /ev\.type === 'leader_error'[\s\S]*?leaderStage: 'failed'/)
  assert.match(styles, /\.ma-leader-mode \.ma-leader-fresh \.ma-timeline-assistant[\s\S]*?leader-bubble-in/)
  assert.match(styles, /@media \(prefers-reduced-motion: reduce\)[\s\S]*?\.ma-leader-mode \.ma-leader-pending \.ma-timeline-assistant \{ animation: none; \}/)
})

test('Leader SSE 将持久化阶段消息作为独立气泡，并按消息 ID 去重', () => {
  assert.match(source, /ev\.type === 'leader_message'[\s\S]*?prev\.some\(\(m\) => m\.id != null && m\.id === ev\.message_id\)/)
  assert.match(source, /leaderStage: ev\.stage, leaderRequestId: ev\.request_id, leaderFresh: true/)
  assert.match(source, /leaderActionId: meta\.leader_action_id/)
  assert.match(source, /leaderTaskConversationId: Number\(meta\.leader_task_conversation_id\)/)
  assert.match(source, /ev\.type === 'leader_fast'[\s\S]*?m\.id === ev\.message_id/)
})

test('开发环境 Leader 气泡可打开按请求隔离的诊断弹窗', () => {
  assert.match(source, /leaderMode && import\.meta\.env\.DEV && row\.m\.leaderRequestId/)
  assert.match(source, /<LeaderRequestDiagnosticButton requestId=\{row\.m\.leaderRequestId\} authHeaders=\{authHeaders\}/)
  assert.match(source, /admin\/leader\/requests\/\$\{encodeURIComponent\(requestId\)\}\?diagnostics=1/)
  assert.match(source, /createPortal\([\s\S]*?role="dialog"[\s\S]*?document\.body,/)
  assert.match(source, /diagnostics\.current_node/)
  assert.match(source, /diagnostics\.failure/)
  assert.match(styles, /\.ma-leader-diagnostic-overlay/)
})
