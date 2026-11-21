function draftKey(agentId) {
  return agentId ? String(agentId) : ''
}

/** 读取指定数字人的输入草稿；未创建草稿时输入框保持为空。 */
export function readComposerDraft(drafts, agentId) {
  const key = draftKey(agentId)
  return key ? String(drafts?.[key] || '') : ''
}

/**
 * 按数字人隔离更新输入草稿。空草稿直接移出缓存，避免长期积累无效键。
 */
export function writeComposerDraft(drafts, agentId, nextValue) {
  const key = draftKey(agentId)
  if (!key) return drafts

  const current = readComposerDraft(drafts, agentId)
  const resolved = typeof nextValue === 'function' ? nextValue(current) : nextValue
  const next = String(resolved ?? '')
  if (next === current) return drafts

  const updated = { ...drafts }
  if (next) updated[key] = next
  else delete updated[key]
  return updated
}

/** 读取指定数字人的待发送图片，未创建图片草稿时返回空数组。 */
export function readComposerImages(drafts, agentId) {
  const key = draftKey(agentId)
  const items = key ? drafts?.[key] : null
  return Array.isArray(items) ? items : []
}

/** 按数字人隔离更新待发送图片；空数组不占用草稿缓存。 */
export function writeComposerImages(drafts, agentId, nextValue) {
  const key = draftKey(agentId)
  if (!key) return drafts

  const current = readComposerImages(drafts, agentId)
  const resolved = typeof nextValue === 'function' ? nextValue(current) : nextValue
  const next = Array.isArray(resolved) ? resolved : []
  if (next === current) return drafts

  const updated = { ...drafts }
  if (next.length) updated[key] = next
  else delete updated[key]
  return updated
}
