import { describe, expect, it } from 'vitest'
import { loadOpeningChatPage } from './openingChatPage'

const message = (message_id: string, role: string) => ({ message_id, role })

describe('loadOpeningChatPage', () => {
  it('does not let command records crowd both sides of the conversation out of the opening screen', async () => {
    const history = [
      ...Array.from({ length: 5 }, (_, i) => message(`u${i}`, 'user')),
      ...Array.from({ length: 5 }, (_, i) => message(`a${i}`, 'assistant')),
      ...Array.from({ length: 19 }, (_, i) => message(`c${i}`, 'command')),
      message('latest', 'assistant'),
    ]
    const page = await loadOpeningChatPage(async (beforeId) => {
      const end = beforeId ? history.findIndex((item) => item.message_id === beforeId) : history.length
      const start = Math.max(0, end - 20)
      return { messages: history.slice(start, end), has_more: start > 0 }
    })
    expect(page.messages.map((item) => item.message_id)).toEqual(history.map((item) => item.message_id))
    expect(page.has_more).toBe(false)
  })

  it('stops at five per side and retains the pagination cursor', async () => {
    const history = [message('older', 'user'), ...Array.from({ length: 6 }, (_, i) => message(`u${i}`, 'user')),
      ...Array.from({ length: 6 }, (_, i) => message(`a${i}`, 'assistant'))]
    const page = await loadOpeningChatPage(async (beforeId) => {
      const end = beforeId ? history.findIndex((item) => item.message_id === beforeId) : history.length
      const start = Math.max(0, end - 4)
      return { messages: history.slice(start, end), has_more: start > 0 }
    })
    expect(page.messages.map((item) => item.message_id)).toEqual(history.slice(1).map((item) => item.message_id))
    expect(page.has_more).toBe(true)
  })

  it('stops on an empty page instead of repeatedly requesting the same cursor', async () => {
    let calls = 0
    const page = await loadOpeningChatPage(async () => {
      calls += 1
      return calls === 1
        ? { messages: [message('last', 'assistant')], has_more: true }
        : { messages: [], has_more: false }
    })
    expect(calls).toBe(2)
    expect(page.messages.map((item) => item.message_id)).toEqual(['last'])
    expect(page.has_more).toBe(false)
  })
})
