/**
 * 按当前时间范围内实际出现的非零用量分配色阶。
 * 使用不同数值的相对排名，避免数据集中时全部挤在同一档；相同用量始终保持同色。
 */
export function buildHeatmapLevels(values) {
  const distinct = [...new Set((values || [])
    .map((value) => Number(value))
    .filter((value) => Number.isFinite(value) && value > 0))]
    .sort((left, right) => left - right)

  const levels = new Map()
  if (distinct.length === 1) {
    levels.set(distinct[0], 5)
    return levels
  }

  distinct.forEach((value, index) => {
    const level = 1 + Math.round((index * 4) / (distinct.length - 1))
    levels.set(value, level)
  })
  return levels
}

export function levelForHeatmap(tokens, levels) {
  const value = Number(tokens)
  if (!Number.isFinite(value) || value <= 0) return 0
  return levels.get(value) || 0
}

export function formatTaskDuration(durationMs) {
  const totalSeconds = Math.max(0, Math.round((Number(durationMs) || 0) / 1000))
  if (totalSeconds === 0) return '暂无'
  const hours = Math.floor(totalSeconds / 3600)
  const minutes = Math.floor((totalSeconds % 3600) / 60)
  const seconds = totalSeconds % 60
  if (hours > 0) return `${hours}小时${minutes > 0 ? ` ${minutes}分钟` : ''}`
  if (minutes > 0) return `${minutes}分钟${seconds > 0 ? ` ${seconds}秒` : ''}`
  return `${seconds}秒`
}

export function formatWorkTime(value) {
  const match = String(value || '').match(/^(\d{2}):(\d{2})/)
  return match ? `${match[1]}:${match[2]}` : '暂无'
}
