export function messageKey(m, i) {
  if (m?.id != null) return `db-${m.id}`
  if (m?.uid) return m.uid
  return `i${i}`
}

const CHAT_TIME_GAP_MS = 60 * 60 * 1000

function sameLocalDay(left, right) {
  return left.getFullYear() === right.getFullYear()
    && left.getMonth() === right.getMonth()
    && left.getDate() === right.getDate()
}

function padTimePart(value) {
  return String(value).padStart(2, '0')
}

function formatChatTime(time, now, locale) {
  const date = new Date(time)
  const current = new Date(now)
  const clock = `${padTimePart(date.getHours())}:${padTimePart(date.getMinutes())}`
  if (sameLocalDay(date, current)) return clock

  const yesterday = new Date(current.getFullYear(), current.getMonth(), current.getDate() - 1)
  if (sameLocalDay(date, yesterday)) {
    return locale === 'en' ? `Yesterday ${clock}` : `昨天 ${clock}`
  }
  if (date.getFullYear() === current.getFullYear()) {
    return locale === 'en'
      ? `${date.getMonth() + 1}/${date.getDate()} ${clock}`
      : `${date.getMonth() + 1}月${date.getDate()}日 ${clock}`
  }
  return locale === 'en'
    ? `${date.getFullYear()}/${date.getMonth() + 1}/${date.getDate()} ${clock}`
    : `${date.getFullYear()}年${date.getMonth() + 1}月${date.getDate()}日 ${clock}`
}

/** 只以用户与 Agent 正文消息计算空闲时长，命令和过程事件不切碎对话。 */
function insertChatTimeRows(rows, { now = Date.now(), locale = 'zh-CN' } = {}) {
  const result = []
  let previousConversationTime = 0
  for (const row of rows) {
    const role = row?.kind === 'msg' ? row.m?.role : ''
    const time = Number(row?.m?.time) || 0
    const isConversationMessage = role === 'user' || role === 'assistant'
    if (isConversationMessage && time > 0) {
      if (previousConversationTime > 0 && time - previousConversationTime > CHAT_TIME_GAP_MS) {
        result.push({
          kind: 'time',
          key: `time-${row.key}`,
          time,
          label: formatChatTime(time, now, locale),
        })
      }
      previousConversationTime = time
    }
    result.push(row)
  }
  return result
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
export function buildChatDisplayRows(chatLog, loading, timeOptions) {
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
      rows.push({
        kind: 'process',
        cmds: [],
        summary: m,
        key: `process-${messageKey(m, i)}`,
        // 切回仍在执行的 Agent 时，当前轮次不能退回历史折叠态。
        live: loading && i > lastUser,
      })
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
      rows.push({ kind: 'process', cmds, summary: null, key: `process-${messageKey(m, i)}`, live: false })
      i = j
      continue
    }
    rows.push({ kind: 'msg', m, key: messageKey(m, i), live: loading && m?.role === 'command' && i > lastUser })
    i += 1
  }
  // 已落库的执行摘要属于同一轮最终回答，视觉上应位于 Agent 回答内部，
  // 而不是作为一条游离在回答上方的时间线记录。
  const nested = []
  for (let index = 0; index < rows.length; index++) {
    const row = rows[index]
    const next = rows[index + 1]
    const sameTurn = Number(row?.summary?.turnId) > 0
      && Number(row.summary.turnId) === Number(next?.m?.turnId)
    if (row.kind === 'process' && row.summary && next?.kind === 'msg'
      && next.m?.role === 'assistant' && sameTurn) {
      nested.push({ ...next, process: row })
      index += 1
      continue
    }
    nested.push(row)
  }
  return insertChatTimeRows(nested, timeOptions)
}

/** 只为这次接入的命令触发入场，历史快照和重渲染不重播。 */
export function getEnteringLiveCommandKeys(previousLog, chatLog, loading) {
  if (!loading || !Array.isArray(previousLog) || !previousLog.length) return []
  const existing = new Set(previousLog.map((m, i) => messageKey(m, i)))
  return buildChatDisplayRows(chatLog, loading)
    .filter((row) => row.kind === 'msg' && row.live && !existing.has(row.key))
    .map((row) => row.key)
}
