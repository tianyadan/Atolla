import { getToken, getUnlockToken, type AvatarPackTombstone, type PublicMirrorAgent } from '../api'
import { resolveApiUrl } from '../utils/apiBase'

export type AvatarPackRef = {
  packId: string
  version: number
  checksum: string
}

const CACHE_NAME = 'atolla-avatar-packs-v1'

export function resolveMirrorAvatarPackRef(agent: PublicMirrorAgent | { payload?: Record<string, unknown> } | null | undefined): AvatarPackRef | null {
  const payload = agent?.payload
  const packId = String(payload?.avatar_pack_id || '').trim()
  const version = Math.floor(Number(payload?.avatar_pack_version) || 0)
  const checksum = String(payload?.avatar_pack_checksum || '').trim().toLowerCase()
  if (!packId || version < 1 || !/^[a-f0-9]{64}$/.test(checksum)) return null
  return { packId, version, checksum }
}

export function avatarPackAssetUrl(instanceId: string, ref: AvatarPackRef, scale: 16 | 32 | 48): string {
  return `/api/instances/${encodeURIComponent(instanceId)}/avatar-packs/${encodeURIComponent(ref.packId)}/${ref.version}/sprite@${scale}.png`
}

export function avatarPackScale(size: number, dpr = 1): 16 | 32 | 48 {
  const needed = Math.max(1, size) * Math.max(1, dpr || 1)
  if (needed <= 16) return 16
  if (needed <= 32) return 32
  return 48
}

function assetRequest(instanceId: string, ref: AvatarPackRef, scale: 16 | 32 | 48): Request {
  const headers = new Headers()
  const token = getToken()
  const unlock = getUnlockToken(instanceId)
  if (token) headers.set('Authorization', `Bearer ${token}`)
  if (unlock) headers.set('X-Instance-Unlock', unlock)
  const resolved = resolveApiUrl(avatarPackAssetUrl(instanceId, ref, scale))
  const absolute = new URL(resolved, typeof location === 'undefined' ? 'http://localhost' : location.origin).toString()
  return new Request(absolute, { headers })
}

/** 缓存不可变版本；网络不可用时优先使用已校验过的 Cache Storage。 */
export async function getAvatarPackSprite(instanceId: string, ref: AvatarPackRef, scale: 16 | 32 | 48): Promise<Blob> {
  const request = assetRequest(instanceId, ref, scale)
  const cache = typeof caches !== 'undefined' ? await caches.open(CACHE_NAME) : null
  const cached = await cache?.match(request)
  if (cached?.headers.get('X-Avatar-Pack-Checksum')?.toLowerCase() === ref.checksum) {
    return cached.blob()
  }
  if (cached) await cache?.delete(request)
  const response = await fetch(request)
  if (!response.ok) throw new Error(`头像素材下载失败(${response.status})`)
  if (response.headers.get('X-Avatar-Pack-Checksum')?.toLowerCase() !== ref.checksum) {
    throw new Error('头像素材校验失败')
  }
  await cache?.put(request, response.clone())
  return response.blob()
}

export async function deleteCachedAvatarPackTombstones(instanceId: string, tombstones: AvatarPackTombstone[]): Promise<void> {
  if (typeof caches === 'undefined' || !instanceId || tombstones.length === 0) return
  const cache = await caches.open(CACHE_NAME)
  const targets = new Set<string>()
  for (const item of tombstones) {
    for (const version of item.versions) {
      for (const scale of [16, 32, 48] as const) {
        targets.add(avatarPackAssetUrl(instanceId, { packId: item.pack_id, version, checksum: '' }, scale))
      }
    }
  }
  for (const request of await cache.keys()) {
    const pathname = new URL(request.url, typeof location === 'undefined' ? 'http://localhost' : location.origin).pathname
    if (targets.has(pathname)) await cache.delete(request)
  }
}
