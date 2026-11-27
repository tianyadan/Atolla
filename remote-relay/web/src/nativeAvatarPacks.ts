import { Capacitor, registerPlugin } from '@capacitor/core'
import type { AvatarPackTombstone, PublicMirrorAgent } from './api'
import { avatarPackScale, getAvatarPackSprite, resolveMirrorAvatarPackRef, type AvatarPackRef } from './jelly/avatarPack'

type NativeFile = { name: string; base64: string; checksum: string }
export interface AtollaAvatarPacksPlugin {
  hasPack(options: { packId: string; version: number; checksum: string }): Promise<{ installed: boolean }>
  installPack(options: { packId: string; version: number; checksum: string; files: NativeFile[] }): Promise<{ ok: boolean }>
  deletePackVersion(options: { packId: string; version: number }): Promise<{ ok: boolean }>
}

const NativeAvatarPacks = registerPlugin<AtollaAvatarPacksPlugin>('AtollaAvatarPacks')
const retryAfter = new Map<string, number>()

async function sha256(blob: Blob): Promise<string> {
  const digest = await crypto.subtle.digest('SHA-256', await blob.arrayBuffer())
  return [...new Uint8Array(digest)].map((value) => value.toString(16).padStart(2, '0')).join('')
}

async function base64(blob: Blob): Promise<string> {
  const bytes = new Uint8Array(await blob.arrayBuffer())
  let binary = ''
  for (let offset = 0; offset < bytes.length; offset += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(offset, offset + 0x8000))
  }
  return btoa(binary)
}

export function uniqueAvatarPackRefs(agents: PublicMirrorAgent[]): AvatarPackRef[] {
  const refs = new Map<string, AvatarPackRef>()
  for (const agent of agents) {
    const ref = resolveMirrorAvatarPackRef(agent)
    if (ref) refs.set(`${ref.packId}:${ref.version}:${ref.checksum}`, ref)
  }
  return [...refs.values()]
}

export async function prefetchMirroredAvatarPacks(
  instanceId: string,
  agents: PublicMirrorAgent[],
  deps: {
    plugin?: AtollaAvatarPacksPlugin
    nativeIOS?: boolean
    now?: number
    getSprite?: typeof getAvatarPackSprite
  } = {},
): Promise<void> {
  const nativeIOS = deps.nativeIOS ?? (Capacitor.isNativePlatform() && Capacitor.getPlatform() === 'ios')
  if (!nativeIOS || !instanceId) return
  const plugin = deps.plugin ?? NativeAvatarPacks
  const getSprite = deps.getSprite ?? getAvatarPackSprite
  const now = deps.now ?? Date.now()
  for (const ref of uniqueAvatarPackRefs(agents)) {
    const key = `${ref.packId}:${ref.version}:${ref.checksum}`
    if ((retryAfter.get(key) || 0) > now) continue
    try {
      if ((await plugin.hasPack({ packId: ref.packId, version: ref.version, checksum: ref.checksum })).installed) continue
      const files: NativeFile[] = []
      for (const scale of [16, 32, 48] as const) {
        const blob = await getSprite(instanceId, ref, avatarPackScale(scale, 1))
        files.push({ name: `sprite@${scale}.png`, base64: await base64(blob), checksum: await sha256(blob) })
      }
      await plugin.installPack({ packId: ref.packId, version: ref.version, checksum: ref.checksum, files })
      retryAfter.delete(key)
    } catch {
      retryAfter.set(key, now + 60_000)
    }
  }
}

export async function deleteNativeAvatarPackTombstones(
  tombstones: AvatarPackTombstone[],
  deps: { plugin?: AtollaAvatarPacksPlugin; nativeIOS?: boolean } = {},
): Promise<void> {
  const nativeIOS = deps.nativeIOS ?? (Capacitor.isNativePlatform() && Capacitor.getPlatform() === 'ios')
  if (!nativeIOS || tombstones.length === 0) return
  const plugin = deps.plugin ?? NativeAvatarPacks
  const seen = new Set<string>()
  for (const item of tombstones) {
    for (const version of item.versions) {
      const key = `${item.pack_id}:${version}`
      if (seen.has(key)) continue
      seen.add(key)
      try {
        await plugin.deletePackVersion({ packId: item.pack_id, version })
      } catch {
        // 下次目录轮询继续尝试，不影响灵动岛状态同步。
      }
    }
  }
}
