import { useEffect, useState } from 'react'
import { avatarPackScale, getAvatarPackSprite, type AvatarPackRef } from './avatarPack'

export function useAvatarPackSprite(instanceId: string | undefined, pack: AvatarPackRef | null | undefined, size: number): string {
  const [url, setUrl] = useState('')
  const packKey = pack ? `${pack.packId}:${pack.version}:${pack.checksum}` : ''

  useEffect(() => {
    let cancelled = false
    let objectUrl = ''
    setUrl('')
    if (!instanceId || !pack) return () => { cancelled = true }
    const dpr = typeof window === 'undefined' ? 1 : window.devicePixelRatio || 1
    void getAvatarPackSprite(instanceId, pack, avatarPackScale(size, dpr))
      .then((blob) => {
        if (cancelled) return
        objectUrl = URL.createObjectURL(blob)
        setUrl(objectUrl)
      })
      .catch(() => { if (!cancelled) setUrl('') })
    return () => {
      cancelled = true
      if (objectUrl) URL.revokeObjectURL(objectUrl)
    }
    // packKey 代表不可变资源身份，避免对象引用变化造成重复下载。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [instanceId, packKey, size])

  return url
}
