export function messageKey(m, i) {
  if (m?.id != null) return `db-${m.id}`
  if (m?.uid) return m.uid
  return `i${i}`
}

/** 找出被用户手动终止的提问；终止标记只归属到它前面的最近一条用户消息。 */
export function interruptedUserMessageKeys(chatLog) {
  const list = Array.isArray(chatLog) ? chatLog : []
  const keys = new Set()
  let currentUserKey = ''
  for (let i = 0; i < list.length; i++) {
    const message = list[i]
    if (message?.role === 'user') {
      currentUserKey = messageKey(message, i)
      continue
    }
    if (
      currentUserKey
      && message?.role === 'assistant'
      && String(message.content || '').includes('⏹ 已终止本次对话')
    ) {
      keys.add(currentUserKey)
      currentUserKey = ''
    }
  }
  return keys
}

/** 历史轮次始终收起；仅当前运行轮次的命令逐条展示。 */
export function buildChatDisplayRows(chatLog, loading) {
  const list = Array.isArray(chatLog) ? chatLog : []
  let lastUser = -1
  for (let k = 0; k < list.length; k++) {
    if (list[k]?.role === 'user') lastUser = k
  }
  const rows = []
  let i = 0
  while (i < list.length) {
    const m = list[i]
    if (m?.role === 'process') {
      rows.push({ kind: 'process', cmds: [], summary: m, key: `process-${messageKey(m, i)}` })
      i += 1
      continue
    }
    if (m?.role === 'command' && (!loading || i < lastUser)) {
      const cmds = []
      let j = i
      while (j < list.length && list[j]?.role === 'command') {
        cmds.push(list[j])
        j += 1
      }
      // 只用首条命令的身份做 key，追加消息或加载更早记录不重建已手动展开的折叠块。
      rows.push({ kind: 'process', cmds, summary: null, key: `process-${messageKey(m, i)}` })
      i = j
      continue
    }
    rows.push({ kind: 'msg', m, key: messageKey(m, i), live: loading && m?.role === 'command' && i > lastUser })
    i += 1
  }
  return rows
}

/** 只为这次接入的命令触发入场，历史快照和重渲染不重播。 */
export function getEnteringLiveCommandKeys(previousLog, chatLog, loading) {
  if (!loading || !Array.isArray(previousLog) || !previousLog.length) return []
  const existing = new Set(previousLog.map((m, i) => messageKey(m, i)))
  return buildChatDisplayRows(chatLog, loading)
    .filter((row) => row.kind === 'msg' && row.live && !existing.has(row.key))
    .map((row) => row.key)
}
