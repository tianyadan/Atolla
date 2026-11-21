type ChatMessage = { message_id: string; role: string | null }
type ChatPage<T> = { messages: T[]; has_more: boolean }

export async function loadOpeningChatPage<T extends ChatMessage>(
  fetchPage: (beforeId?: string) => Promise<ChatPage<T>>,
  firstPage?: ChatPage<T>,
): Promise<ChatPage<T>> {
  let page = firstPage ?? await fetchPage()
  let messages = page.messages
  // 命令日志不算双方对话；首屏至少追溯到双方各五条，避免没有滚动条时无法继续翻历史。
  for (let pages = 1; pages < 10 && page.has_more; pages += 1) {
    const users = messages.filter((message) => message.role === 'user').length
    const assistants = messages.filter((message) => message.role === 'assistant').length
    if (users >= 5 && assistants >= 5) break
    const oldest = messages[0]?.message_id
    if (!oldest) break
    page = await fetchPage(oldest)
    if (page.messages.length === 0 || page.messages[0].message_id === oldest) {
      return { messages, has_more: false }
    }
    messages = [...page.messages, ...messages]
  }
  return { messages, has_more: page.has_more }
}
