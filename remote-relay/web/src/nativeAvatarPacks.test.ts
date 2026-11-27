import { describe, expect, it, vi } from 'vitest'
import type { PublicMirrorAgent } from './api'
import type { AvatarPackRef } from './jelly/avatarPack'
import { deleteNativeAvatarPackTombstones, prefetchMirroredAvatarPacks, uniqueAvatarPackRefs } from './nativeAvatarPacks'

const checksum = 'a'.repeat(64)
function agent(id: string, pack = 'pack-1'): PublicMirrorAgent {
  return {
    agent_id: id, display_name: id, engine: 'codex', status: 'idle', synced_at: 1,
    payload: { avatar_pack_id: pack, avatar_pack_version: 1, avatar_pack_checksum: checksum },
  }
}

describe('native avatar prefetch', () => {
  it('deduplicates identical immutable references and ignores old mirrors', () => {
    expect(uniqueAvatarPackRefs([agent('1'), agent('2'), { ...agent('3'), payload: {} }])).toEqual([
      { packId: 'pack-1', version: 1, checksum },
    ])
  })

  it('does not call native bridge outside iOS', async () => {
    const plugin = { hasPack: vi.fn(), installPack: vi.fn(), deletePackVersion: vi.fn() }
    await prefetchMirroredAvatarPacks('mac', [agent('1')], { plugin, nativeIOS: false })
    expect(plugin.hasPack).not.toHaveBeenCalled()
  })

  it('skips packs already installed in App Group', async () => {
    const plugin = {
      hasPack: vi.fn().mockResolvedValue({ installed: true }),
      installPack: vi.fn(), deletePackVersion: vi.fn(),
    }
    await prefetchMirroredAvatarPacks('mac', [agent('1'), agent('2')], { plugin, nativeIOS: true })
    expect(plugin.hasPack).toHaveBeenCalledTimes(1)
    expect(plugin.installPack).not.toHaveBeenCalled()
  })

  it('downloads and verifies all three scales before installing', async () => {
    const plugin = {
      hasPack: vi.fn().mockResolvedValue({ installed: false }),
      installPack: vi.fn().mockResolvedValue({ ok: true }), deletePackVersion: vi.fn(),
    }
    const getSprite = vi.fn(async (_instance: string, _ref: AvatarPackRef, scale: 16 | 32 | 48) => new Blob([`sprite-${scale}`], { type: 'image/png' }))
    await prefetchMirroredAvatarPacks('mac', [agent('install', 'pack-install')], { plugin, nativeIOS: true, getSprite })
    expect(getSprite).toHaveBeenCalledTimes(3)
    expect(plugin.installPack).toHaveBeenCalledTimes(1)
    const payload = plugin.installPack.mock.calls[0][0]
    expect(payload.files.map((file: { name: string }) => file.name)).toEqual(['sprite@16.png', 'sprite@32.png', 'sprite@48.png'])
    expect(payload.files.every((file: { checksum: string }) => /^[a-f0-9]{64}$/.test(file.checksum))).toBe(true)
  })

  it('does not install a partial download and backs off for sixty seconds', async () => {
    const plugin = {
      hasPack: vi.fn().mockResolvedValue({ installed: false }),
      installPack: vi.fn(), deletePackVersion: vi.fn(),
    }
    const getSprite = vi.fn(async (_instance: string, _ref: AvatarPackRef, scale: 16 | 32 | 48) => {
      if (scale === 32) throw new Error('offline')
      return new Blob([`sprite-${scale}`])
    })
    const agents = [agent('retry', 'pack-retry')]
    await prefetchMirroredAvatarPacks('mac', agents, { plugin, nativeIOS: true, getSprite, now: 1_000 })
    await prefetchMirroredAvatarPacks('mac', agents, { plugin, nativeIOS: true, getSprite, now: 30_000 })
    expect(plugin.hasPack).toHaveBeenCalledTimes(1)
    expect(plugin.installPack).not.toHaveBeenCalled()
  })

  it('deletes every tombstoned App Group version idempotently', async () => {
    const plugin = {
      hasPack: vi.fn(), installPack: vi.fn(),
      deletePackVersion: vi.fn().mockResolvedValue({ ok: true }),
    }
    await deleteNativeAvatarPackTombstones([
      { pack_id: 'pack-old', versions: [1, 2, 2], deleted_at: 1 },
    ], { plugin, nativeIOS: true })
    expect(plugin.deletePackVersion.mock.calls.map(([value]) => value)).toEqual([
      { packId: 'pack-old', version: 1 },
      { packId: 'pack-old', version: 2 },
    ])
  })
})
