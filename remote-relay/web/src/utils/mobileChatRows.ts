/** 移动端把同一段连续命令归为一个审计块；首条 ID 作为稳定身份，历史前插和尾部追加不重置展开状态。 */
export function buildMobileChatRows<T extends { message_id: string; role: string | null }>(messages: T[], busy: boolean) {
  let lastUser = -1
  messages.forEach((message, index) => {
    if (message.role === 'user') lastUser = index
  })

  const rows: ({ kind: 'message'; key: string; message: T } | { kind: 'commands'; key: string; commands: T[]; live: boolean })[] = []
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
    rows.push({ kind: 'commands', key: `commands-${message.message_id}`, commands, live: busy && first > lastUser })
  }
  return rows
}
