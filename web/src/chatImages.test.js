import test from 'node:test'
import assert from 'node:assert/strict'
import { pendingImagesFromAttachments } from './chatImages.js'

test('历史附件恢复为已上传草稿并按 id 或 url 去重', () => {
  const items = pendingImagesFromAttachments([
    { id: 'one', url: '/one.jpg', mime: 'image/jpeg', name: 'one.jpg' },
    { id: 'one', url: '/duplicate.jpg' },
    { url: '/two.png', mime: 'image/png' },
  ], 'turn-1')

  assert.equal(items.length, 2)
  assert.equal(items[0].previewUrl, '/one.jpg')
  assert.deepEqual(items[0].uploaded, { id: 'one', url: '/one.jpg', mime: 'image/jpeg', name: 'one.jpg' })
  assert.equal(items[1].uploaded.url, '/two.png')
  assert.equal('file' in items[0], false)
})
