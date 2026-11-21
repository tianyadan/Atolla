import type { PublicMirrorMessage } from '../api'

type ExistingMessage = PublicMirrorMessage & { pending?: boolean; queued?: boolean }

/** 仅返回最新页中追加的消息；历史回填和本地乐观消息的服务端替身不重复入场。 */
export function newMessageArrivalIds(
  previous: ExistingMessage[],
  incoming: PublicMirrorMessage[],
  initialized: boolean,
): string[] {
  if (!initialized || !incoming.length) return []

  const known = new Set(previous.map((message) => message.message_id))
  const persisted = previous.filter((message) => !message.pending && !message.queued)
  const latest = persisted[persisted.length - 1]
  const latestIndex = latest ? incoming.findIndex((message) => message.message_id === latest.message_id) : -1
  const optimistic = previous.filter((message) => message.pending || message.queued)

  return incoming.filter((message, index) => {
    if (known.has(message.message_id)) return false
    if (message.role === 'user' && optimistic.some((local) => local.role === 'user' && local.content === message.content)) return false
    if (latestIndex >= 0) return index > latestIndex
    // 最近页不再包含旧锚点时，只接受时间严格更新的消息，不能把补拉历史当成新消息。
    return !latest || (message.created_at != null && latest.created_at != null && message.created_at > latest.created_at)
  }).map((message) => message.message_id)
}
