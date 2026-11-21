/**
 * 限制前端常驻消息数量。未落库的用户/助手消息必须保留，已落库记录只保留最新部分。
 */
export function boundChatLog(rows, limit = 200) {
  const list = Array.isArray(rows) ? rows : []
  if (limit <= 0 || list.length <= limit) return list

  const protectedIndexes = new Set()
  list.forEach((row, index) => {
    // 当前乐观用户消息与末尾流式正文尚无 DB id，不能被窗口裁掉。
    if (row?.id == null && (row?.pending || index === list.length - 1)) protectedIndexes.add(index)
  })
  let slots = Math.max(0, limit - protectedIndexes.size)
  const keep = new Set(protectedIndexes)
  for (let index = list.length - 1; index >= 0 && slots > 0; index -= 1) {
    if (protectedIndexes.has(index)) continue
    keep.add(index)
    slots -= 1
  }
  return list.filter((_, index) => keep.has(index))
}

/** PC 无滚动条时 wheel 仍会触发；累计足够的向上过滚后只加载一页。 */
export function nextHistoryWheelState(accumulated, deltaY, {
  atTop,
  canLoad,
  threshold = 80,
} = {}) {
  if (!atTop || !canLoad || deltaY >= 0) return { accumulated: 0, trigger: false }
  const next = Math.max(0, Number(accumulated) || 0) + Math.abs(Number(deltaY) || 0)
  if (next < threshold) return { accumulated: next, trigger: false }
  return { accumulated: 0, trigger: true }
}
