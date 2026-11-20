/** 以用户提问为轮次边界，避免命令消息挤掉首屏的用户气泡。 */
export function recentUserTurns(items, turns) {
  let remaining = turns
  for (let i = items.length - 1; i >= 0; i--) {
    if (items[i]?.role !== 'user') continue
    remaining -= 1
    if (remaining === 0) return { items: items.slice(i), trimmed: i > 0, complete: true }
  }
  return { items, trimmed: false, complete: false }
}

/** 服务端按消息条数分页；持续补页直到完整拿到指定轮次。 */
export async function collectRecentUserTurns(fetchPage, { beforeId = 0, turns, limit }) {
  let items = []
  let cursor = beforeId
  let lastPage = null
  while (true) {
    const page = await fetchPage(cursor, limit)
    if (!page) return null
    lastPage = page
    const batch = page.items || []
    if (!batch.length) break
    items = [...batch, ...items]
    const sliced = recentUserTurns(items, turns)
    if (sliced.complete || !page.has_more) {
      return { ...page, items: sliced.items, has_more: !!page.has_more || sliced.trimmed }
    }
    const oldest = batch[0]?.id
    if (!oldest || oldest === cursor) break
    cursor = oldest
  }
  return { ...lastPage, items, has_more: false }
}

/** 提前一屏触发；只有内容尚不足以滚动时才自动继续补齐视口。 */
export function shouldPrefetchHistory(scrollTop, clientHeight, scrollHeight, fillingViewport = false) {
  if (clientHeight <= 0) return false
  return fillingViewport
    ? scrollHeight <= clientHeight
    : scrollTop <= clientHeight
}
