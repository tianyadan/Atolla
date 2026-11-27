import { marked } from 'marked'

function splitLongMarkdownBlock(raw, limit) {
  const lines = String(raw || '').split('\n').filter((line) => line.trim())
  const pieces = lines.length > 1
    ? lines
    : (String(raw || '').match(/[^。！？；.!?]+[。！？；.!?]?/g) || [raw])
  const out = []
  let current = ''
  for (const piece of pieces) {
    const next = current ? `${current}\n${piece}` : piece
    if (current && next.length > limit) {
      out.push(current)
      current = piece
    } else {
      current = next
    }
  }
  if (current) out.push(current)
  return out
}

/** 按 Markdown 语义块分页，避免页面直接显示 #、-、` 等源码标识。 */
export function paginateLegacyMemoryMarkdown(source, limit = 900) {
  const markdown = String(source || '')
    .replace(/^\s*#\s+离职记忆[^\n]*\n?/, '')
    .trim()
  if (!markdown) return ['暂无可展示的记忆正文。']

  const chunks = marked.lexer(markdown).flatMap((token) => {
    const raw = String(token.raw || '').trim()
    return raw.length > limit ? splitLongMarkdownBlock(raw, limit) : [raw]
  }).filter(Boolean)
  const pages = []
  let current = ''
  let units = 0
  for (const chunk of chunks) {
    const chunkUnits = chunk.replace(/[#>*_`\-[\]()]/g, '').length + 70
    if (current && units + chunkUnits > limit) {
      pages.push(current.trim())
      current = ''
      units = 0
    }
    current += `${current ? '\n\n' : ''}${chunk}`
    units += chunkUnits
  }
  if (current.trim()) pages.push(current.trim())
  return pages.length ? pages : ['暂无可展示的记忆正文。']
}
