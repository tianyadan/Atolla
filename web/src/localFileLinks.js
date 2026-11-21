const LOCAL_PATH_PREFIX = /^\/(?:Users|Volumes|private|tmp|home|workspace|opt)\//
const WINDOWS_PATH_PREFIX = /^[A-Za-z]:[\\/]/

function safeDecode(value) {
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

/** 从 Markdown href 中提取本机绝对路径及可选行列号。 */
export function parseLocalFileHref(href) {
  let value = String(href || '').trim()
  if (!value || value.startsWith('#') || /^https?:\/\//i.test(value)) return null
  if (/^file:\/\//i.test(value)) {
    try {
      value = new URL(value).pathname
    } catch {
      return null
    }
  }
  value = safeDecode(value)

  let filePath = value
  let line = 0
  let column = 0
  const lineColumn = value.match(/^(.*):(\d+):(\d+)$/)
  const lineOnly = value.match(/^(.*):(\d+)$/)
  if (lineColumn) {
    filePath = lineColumn[1]
    line = Number(lineColumn[2]) || 0
    column = Number(lineColumn[3]) || 0
  } else if (lineOnly) {
    filePath = lineOnly[1]
    line = Number(lineOnly[2]) || 0
  }

  if (!LOCAL_PATH_PREFIX.test(filePath) && !WINDOWS_PATH_PREFIX.test(filePath)) return null
  return { path: filePath, line, column }
}
