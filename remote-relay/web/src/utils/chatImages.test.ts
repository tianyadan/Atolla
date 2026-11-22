import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../api', () => ({ fetchCloudChatImage: vi.fn() }))
vi.mock('./lanConnection', () => ({
  createLanImageURL: vi.fn(),
  getLanConnection: () => ({ strategy: 'cloud_only' }),
  getLanRouteState: () => ({ channel: 'cloud' }),
}))

import { fetchCloudChatImage } from '../api'
import { pendingImagesFromAttachments, resolveChatImageDisplayURL } from './chatImages'

describe('chat image display URL', () => {
  beforeEach(() => vi.resetAllMocks())

  it('fetches Mac-local images through the unlocked cloud relay, not its static origin', async () => {
    vi.mocked(fetchCloudChatImage).mockResolvedValue({ data_base64: 'aW1hZ2U=', mime: 'image/jpeg' })
    expect(await resolveChatImageDisplayURL('mac-1', '/api/chat-images/abc123.jpg'))
      .toBe('data:image/jpeg;base64,aW1hZ2U=')
    expect(fetchCloudChatImage).toHaveBeenCalledWith('mac-1', 'abc123.jpg')
  })

  it('keeps absolute images and rejects an invalid relay image payload', async () => {
    expect(await resolveChatImageDisplayURL('mac-1', 'https://example.com/image.jpg'))
      .toBe('https://example.com/image.jpg')
    vi.mocked(fetchCloudChatImage).mockResolvedValue({ data_base64: '', mime: 'text/html' })
    await expect(resolveChatImageDisplayURL('mac-1', '/api/chat-images/abc123.jpg')).rejects.toThrow('图片数据无效')
  })
})

describe('pendingImagesFromAttachments', () => {
  it('restores uploaded attachments without a local file and removes duplicates', () => {
    const items = pendingImagesFromAttachments([
      { id: 'one', url: '/one.jpg', mime: 'image/jpeg', name: 'one.jpg' },
      { id: 'one', url: '/duplicate.jpg', mime: 'image/jpeg', name: '' },
      { id: '', url: '/two.png', mime: 'image/png', name: 'two.png' },
    ], ['data:first', 'data:duplicate', 'data:second'], 'turn-1')
    expect(items).toHaveLength(2)
    expect(items[0]).toMatchObject({ previewUrl: 'data:first', uploaded: { id: 'one' } })
    expect(items[1]).toMatchObject({ previewUrl: 'data:second', uploaded: { url: '/two.png' } })
    expect(items[0].file).toBeUndefined()
  })
})
