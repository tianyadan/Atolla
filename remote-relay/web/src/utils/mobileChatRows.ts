/** 移动端把同一段连续命令归为一个审计块；首条 ID 作为稳定身份，历史前插和尾部追加不重置展开状态。 */
export function buildMobileChatRows<T extends { message_id: string; role: string | null }>(messages: T[], busy: boolean) {
  let lastUser = -1
  messages.forEach((message, index) => {
    if (message.role === 'user') lastUser = index
  })

  type CommandRow = { kind: 'commands'; key: string; commands: T[]; live: boolean }
  const rows: ({ kind: 'message'; key: string; message: T; precedingCommands?: CommandRow } | CommandRow)[] = []
  for (let index = 0; index < messages.length;) {
    const message = messages[index]
    if (message.role !== 'command') {
      rows.push({ kind: 'message', key: message.message_id, message })
      index += 1
      continue
    }
    const first = index
    const commands: T[] = []
    while (index < messages.length && messages[index].role === 'command') {
      commands.push(messages[index])
      index += 1
    }
    const group: CommandRow = { kind: 'commands', key: `commands-${message.message_id}`, commands, live: busy && first > lastUser }
    // 命令紧贴对应回复呈现；尚未收到回复时仍显示原位置，避免运行过程消失。
    if (messages[index]?.role === 'assistant') {
      const reply = messages[index]
      rows.push({ kind: 'message', key: reply.message_id, message: reply, precedingCommands: group })
      index += 1
    } else {
      rows.push(group)
    }
  }
  return rows
}

/** 手动终止提示归属到它前面的最近一条用户消息，普通失败不提供恢复入口。 */
export function interruptedUserMessageIds<T extends { message_id: string; role: string | null; content?: string | null }>(messages: T[]): Set<string> {
  const ids = new Set<string>()
  let currentUserId = ''
  for (const message of messages) {
    if (message.role === 'user') {
      currentUserId = message.message_id
      continue
    }
    if (currentUserId && message.role === 'assistant' && String(message.content || '').includes('⏹ 已终止本次对话')) {
      ids.add(currentUserId)
      currentUserId = ''
    }
  }
  return ids
}
