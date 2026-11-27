const API = '/api/admin/avatar-packs'

/** 系统水母与自定义素材共用一个单选组；颜色仍保留为自定义素材失败时的回退值。 */
export function isAvatarOptionSelected(option, selected) {
  const selectedPackID = String(selected?.packId || '')
  if (option?.type === 'custom') {
    return Boolean(selectedPackID)
      && selectedPackID === String(option.packId || '')
      && Number(selected?.packVersion) === Number(option.packVersion)
  }
  return !selectedPackID && String(selected?.color || '') === String(option?.color || '')
}

async function readResponse(res) {
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    const error = new Error(data.error || `请求失败(${res.status})`)
    error.status = res.status
    error.data = data
    throw error
  }
  return data
}

export async function fetchAvatarPacks(headers = {}) {
  return readResponse(await fetch(API, { headers }))
}

export async function fetchAvatarPackPrompt(headers = {}) {
  return readResponse(await fetch(`${API}/prompt`, { headers }))
}

export async function downloadAvatarPackTemplate(headers = {}) {
  const res = await fetch(`${API}/template`, { headers })
  if (!res.ok) {
    const data = await res.json().catch(() => ({}))
    const error = new Error(data.error || `请求失败(${res.status})`)
    error.status = res.status
    throw error
  }
  return res.blob()
}

export async function importAvatarPack(file, headers = {}) {
  const body = new FormData()
  body.append('file', file)
  return readResponse(await fetch(`${API}/import`, { method: 'POST', headers, body }))
}

export async function confirmAvatarPack(token, headers = {}) {
  return readResponse(await fetch(`${API}/import/${encodeURIComponent(token)}/confirm`, { method: 'POST', headers }))
}

export async function discardAvatarPackPreview(token, headers = {}) {
  return readResponse(await fetch(`${API}/import/${encodeURIComponent(token)}`, { method: 'DELETE', headers }))
}

export async function replaceAvatarPack(packId, file, upgradeAgents = true, headers = {}) {
  const body = new FormData()
  body.append('file', file)
  body.append('upgrade_agents', String(Boolean(upgradeAgents)))
  return readResponse(await fetch(`${API}/${encodeURIComponent(packId)}/replace`, { method: 'POST', headers, body }))
}

export async function updateAvatarPackMetadata(packId, values, headers = {}) {
  return readResponse(await fetch(`${API}/${encodeURIComponent(packId)}`, {
    method: 'PATCH', headers: { ...headers, 'Content-Type': 'application/json' }, body: JSON.stringify(values),
  }))
}

export async function deleteAvatarPack(packId, headers = {}) {
  return readResponse(await fetch(`${API}/${encodeURIComponent(packId)}`, { method: 'DELETE', headers }))
}

export async function retryAvatarPackSync(packId, headers = {}) {
  return readResponse(await fetch(`${API}/${encodeURIComponent(packId)}/retry-sync`, { method: 'POST', headers }))
}

export function avatarPackSpriteURL(packId, version, density = 3) {
  // JellyAvatar 使用 1/2/3 表示精灵密度；头像包接口使用实际像素规格 16/32/48。
  const safeDensity = Math.max(1, Math.min(3, Math.round(Number(density) || 3)))
  return `${API}/${encodeURIComponent(packId)}/${Number(version)}/sprite@${safeDensity * 16}.png`
}

export async function fetchAvatarPackSprite(packId, version, density = 3, headers = {}) {
  const requestHeaders = { ...headers }
  if (!requestHeaders.Authorization && typeof localStorage !== 'undefined') {
    const token = localStorage.getItem('avatar_admin_token')
    if (token) requestHeaders.Authorization = `Bearer ${token}`
  }
  const res = await fetch(avatarPackSpriteURL(packId, version, density), { headers: requestHeaders })
  if (!res.ok) throw new Error(`头像素材加载失败(${res.status})`)
  return res.blob()
}

export function importStageLabel(stage) {
  return ({ extracting: '正在解压', validating: '正在校验', composing: '正在合成', saving: '正在保存', syncing: '正在同步' })[stage] || ''
}
