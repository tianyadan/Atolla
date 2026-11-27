import { beforeEach, describe, expect, it, vi } from 'vitest'
import { avatarPackAssetUrl, avatarPackScale, deleteCachedAvatarPackTombstones, getAvatarPackSprite, resolveMirrorAvatarPackRef } from './avatarPack'

const checksum = 'a'.repeat(64)
const ref = { packId: 'pack/a', version: 2, checksum }

describe('custom avatar pack helpers', () => {
  beforeEach(() => {
    const values = new Map<string, string>()
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => values.get(key) || null,
      setItem: (key: string, value: string) => values.set(key, value),
      removeItem: (key: string) => values.delete(key),
      clear: () => values.clear(),
      key: () => null,
      length: 0,
    })
    vi.stubGlobal('sessionStorage', {
      getItem: () => null,
      removeItem: () => undefined,
      key: () => null,
      length: 0,
    })
  })

  it('rejects old or incomplete mirror payloads', () => {
    expect(resolveMirrorAvatarPackRef({ payload: {} })).toBeNull()
    expect(resolveMirrorAvatarPackRef({ payload: { avatar_pack_id: 'p', avatar_pack_version: 1, avatar_pack_checksum: 'bad' } })).toBeNull()
    expect(resolveMirrorAvatarPackRef({ payload: { avatar_pack_id: 'p', avatar_pack_version: 1, avatar_pack_checksum: checksum } })).toEqual({ packId: 'p', version: 1, checksum })
  })

  it('builds immutable version URL and chooses DPR scale', () => {
    expect(avatarPackAssetUrl('mac/1', ref, 32)).toBe('/api/instances/mac%2F1/avatar-packs/pack%2Fa/2/sprite@32.png')
    expect(avatarPackScale(16, 1)).toBe(16)
    expect(avatarPackScale(16, 2)).toBe(32)
    expect(avatarPackScale(20, 3)).toBe(48)
  })

  it('uses a verified cached response while offline', async () => {
    const response = new Response(new Blob(['sprite']), { headers: { 'X-Avatar-Pack-Checksum': checksum } })
    const match = vi.fn().mockResolvedValue(response)
    const open = vi.fn().mockResolvedValue({ match, delete: vi.fn(), put: vi.fn() })
    vi.stubGlobal('caches', { open })
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const blob = await getAvatarPackSprite('mac-1', ref, 48)
    expect(await blob.text()).toBe('sprite')
    expect(fetchMock).not.toHaveBeenCalled()
    vi.unstubAllGlobals()
  })

  it('rejects a network response with another package checksum', async () => {
    vi.stubGlobal('caches', { open: vi.fn().mockResolvedValue({ match: vi.fn(), delete: vi.fn(), put: vi.fn() }) })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(new Blob(['bad']), { status: 200, headers: { 'X-Avatar-Pack-Checksum': 'b'.repeat(64) } })))
    await expect(getAvatarPackSprite('mac-1', ref, 16)).rejects.toThrow('校验失败')
    vi.unstubAllGlobals()
  })

  it('removes all cached scales listed by relay tombstones', async () => {
    const requests = [16, 32, 48].map((scale) => new Request(`http://localhost${avatarPackAssetUrl('mac-1', { packId: 'pack-1', version: 2, checksum }, scale as 16 | 32 | 48)}`))
    requests.push(new Request('http://localhost/api/instances/mac-1/avatar-packs/other/1/sprite@48.png'))
    const remove = vi.fn().mockResolvedValue(true)
    vi.stubGlobal('caches', { open: vi.fn().mockResolvedValue({ keys: vi.fn().mockResolvedValue(requests), delete: remove }) })
    await deleteCachedAvatarPackTombstones('mac-1', [{ pack_id: 'pack-1', versions: [2], deleted_at: 1 }])
    expect(remove).toHaveBeenCalledTimes(3)
    vi.unstubAllGlobals()
  })
})
