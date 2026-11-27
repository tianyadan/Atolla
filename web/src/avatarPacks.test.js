import assert from 'node:assert/strict'
import { test } from 'node:test'
import * as avatarPacks from './avatarPacks.js'
import { avatarPackSpriteURL, discardAvatarPackPreview, fetchAvatarPackSprite, importStageLabel, replaceAvatarPack } from './avatarPacks.js'

test('avatar options are mutually exclusive between system color and custom pack', () => {
  const selected = { color: 'blue', packId: 'custom-pack', packVersion: 2 }
  assert.equal(avatarPacks.isAvatarOptionSelected?.({ type: 'system', color: 'blue' }, selected), false)
  assert.equal(avatarPacks.isAvatarOptionSelected?.({ type: 'custom', packId: 'custom-pack', packVersion: 2 }, selected), true)
})

test('avatarPackSpriteURL converts renderer density to the immutable pixel-size URL', () => {
  assert.equal(avatarPackSpriteURL('pack/a', 2, 2), '/api/admin/avatar-packs/pack%2Fa/2/sprite@32.png')
})

test('importStageLabel uses explicit import stages', () => {
  assert.equal(importStageLabel('validating'), '正在校验')
  assert.equal(importStageLabel('unknown'), '')
})

test('replaceAvatarPack posts zip and upgrade choice to immutable replace endpoint', async () => {
  const originalFetch = globalThis.fetch
  let request
  globalThis.fetch = async (url, options) => {
    request = { url, options }
    return { ok: true, json: async () => ({ token: 'preview-token' }) }
  }
  try {
    const file = new Blob(['zip'], { type: 'application/zip' })
    await replaceAvatarPack('pack/a', file, false, { Authorization: 'Bearer test' })
    assert.equal(request.url, '/api/admin/avatar-packs/pack%2Fa/replace')
    assert.equal(request.options.method, 'POST')
    assert.equal(request.options.headers.Authorization, 'Bearer test')
    assert.equal(request.options.body.get('upgrade_agents'), 'false')
    assert.equal(request.options.body.get('file').size, file.size)
    assert.equal(request.options.body.get('file').type, file.type)
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('discardAvatarPackPreview releases a single-use preview token', async () => {
  const originalFetch = globalThis.fetch
  let request
  globalThis.fetch = async (url, options) => {
    request = { url, options }
    return { ok: true, json: async () => ({ ok: true }) }
  }
  try {
    await discardAvatarPackPreview('token/a', { Authorization: 'Bearer test' })
    assert.equal(request.url, '/api/admin/avatar-packs/import/token%2Fa')
    assert.equal(request.options.method, 'DELETE')
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('fetchAvatarPackSprite uses admin JWT instead of an unauthenticated image request', async () => {
  const originalFetch = globalThis.fetch
  const originalStorage = globalThis.localStorage
  let request
  globalThis.localStorage = { getItem: (key) => key === 'avatar_admin_token' ? 'jwt-token' : null }
  globalThis.fetch = async (url, options) => {
    request = { url, options }
    return { ok: true, blob: async () => new Blob(['sprite'], { type: 'image/png' }) }
  }
  try {
    const blob = await fetchAvatarPackSprite('pack/a', 2, 2)
    assert.equal(request.url, '/api/admin/avatar-packs/pack%2Fa/2/sprite@32.png')
    assert.equal(request.options.headers.Authorization, 'Bearer jwt-token')
    assert.equal(await blob.text(), 'sprite')
  } finally {
    globalThis.fetch = originalFetch
    if (originalStorage === undefined) delete globalThis.localStorage
    else globalThis.localStorage = originalStorage
  }
})
