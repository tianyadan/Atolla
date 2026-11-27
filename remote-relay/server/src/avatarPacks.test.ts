import crypto from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import request from 'supertest'
import type { Express } from 'express'
import { createApp } from './app.js'
import { initDb, type RelayDatabase } from './db.js'
import { cleanupExpiredAvatarPackVersions } from './avatarPacks.js'

const INSTANCE_ID = 'avatar-mac-1'
const PASSWORD = 'Ab12Cd'
const SITE_PASSWORD = 'avatar-site-pass'
const PACK_ID = 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa'
const names = ['manifest.json', 'preview.png', 'sprite@16.png', 'sprite@32.png', 'sprite@48.png']

let db: RelayDatabase
let app: Express
let dbPath: string
let dataRoot: string

function sha(raw: Buffer): string {
  return crypto.createHash('sha256').update(raw).digest('hex')
}

async function register(): Promise<void> {
  const response = await request(app).post('/api/device/register').send({
    instance_id: INSTANCE_ID, display_name: 'Avatar Mac', password: PASSWORD,
    registry_version: 1, actions: ['ping'],
  })
  expect(response.status).toBe(200)
}

function upload(packageChecksum = 'a'.repeat(64)): request.Test {
  const files = Object.fromEntries(names.map((name) => [name, Buffer.from(`content:${name}`)]))
  const checksums = Object.fromEntries(names.map((name) => [name, sha(files[name])]))
  let test = request(app)
    .put(`/api/device/avatar-packs/${PACK_ID}/1`)
    .set('X-Instance-Id', INSTANCE_ID)
    .set('X-Instance-Password', PASSWORD)
    .field('package_checksum', packageChecksum)
    .field('file_checksums', JSON.stringify(checksums))
  for (const name of names) test = test.attach('files', files[name], name)
  return test
}

async function siteAccess(): Promise<{ token: string; unlock: string }> {
  const login = await request(app).post('/api/auth/login').send({ password: SITE_PASSWORD })
  const token = login.body.token as string
  const unlocked = await request(app).post(`/api/instances/${INSTANCE_ID}/unlock`)
    .set('Authorization', `Bearer ${token}`).send({ password: PASSWORD })
  return { token, unlock: unlocked.body.unlock_token as string }
}

beforeEach(() => {
  process.env.SITE_PASSWORD = SITE_PASSWORD
  dbPath = path.join(os.tmpdir(), `relay-avatar-${Date.now()}-${Math.random()}.db`)
  dataRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'relay-avatar-data-'))
  process.env.AVATAR_PACK_DATA_ROOT = dataRoot
  db = initDb(dbPath)
  app = createApp(db)
})

afterEach(() => {
  db.close()
  fs.rmSync(dbPath, { force: true })
  fs.rmSync(dataRoot, { recursive: true, force: true })
  delete process.env.SITE_PASSWORD
  delete process.env.AVATAR_PACK_DATA_ROOT
})

describe('avatar pack persistence', () => {
  it('requires device auth and verifies all five files', async () => {
    await register()
    const unauthorized = await request(app).put(`/api/device/avatar-packs/${PACK_ID}/1`)
    expect(unauthorized.status).toBe(401)
    const installed = await upload()
    expect(installed.status).toBe(201)
    expect(installed.body.idempotent).toBe(false)
    for (const name of names) {
      expect(fs.existsSync(path.join(dataRoot, INSTANCE_ID, PACK_ID, '1', name))).toBe(true)
    }
    const duplicate = await upload()
    expect(duplicate.status).toBe(200)
    expect(duplicate.body.idempotent).toBe(true)
    const conflict = await upload('b'.repeat(64))
    expect(conflict.status).toBe(409)
  })

  it('serves immutable sprite only to an unlocked matching instance', async () => {
    await register()
    expect((await upload()).status).toBe(201)
    const { token, unlock } = await siteAccess()
    const pathName = `/api/instances/${INSTANCE_ID}/avatar-packs/${PACK_ID}/1/sprite@48.png`
    expect((await request(app).get(pathName)).status).toBe(401)
    const response = await request(app).get(pathName)
      .set('Authorization', `Bearer ${token}`).set('X-Instance-Unlock', unlock)
    expect(response.status).toBe(200)
    expect(response.headers['cache-control']).toContain('immutable')
    expect(response.headers.etag).toBe(`"${sha(Buffer.from('content:sprite@48.png'))}"`)
  })

  it('lists a tombstone immediately but keeps immutable URLs readable for seven days', async () => {
    await register()
    await upload()
    const { token, unlock } = await siteAccess()
    const deleted = await request(app).delete(`/api/device/avatar-packs/${PACK_ID}`)
      .set('X-Instance-Id', INSTANCE_ID).set('X-Instance-Password', PASSWORD)
    expect(deleted.status).toBe(200)
    const retried = await request(app).delete(`/api/device/avatar-packs/${PACK_ID}`)
      .set('X-Instance-Id', INSTANCE_ID).set('X-Instance-Password', PASSWORD)
    expect(retried.status).toBe(200)
    const tombstones = await request(app)
      .get(`/api/instances/${INSTANCE_ID}/avatar-packs/tombstones`)
      .set('Authorization', `Bearer ${token}`).set('X-Instance-Unlock', unlock)
    expect(tombstones.status).toBe(200)
    expect(tombstones.body.items).toEqual([{ pack_id: PACK_ID, versions: [1], deleted_at: expect.any(Number) }])
    const response = await request(app)
      .get(`/api/instances/${INSTANCE_ID}/avatar-packs/${PACK_ID}/1/sprite@16.png`)
      .set('Authorization', `Bearer ${token}`).set('X-Instance-Unlock', unlock)
    expect(response.status).toBe(200)
    expect(fs.existsSync(path.join(dataRoot, INSTANCE_ID, PACK_ID, '1'))).toBe(true)
  })

  it('retains tombstones for seven days then removes unreferenced files', async () => {
    await register()
    await upload()
    await request(app).delete(`/api/device/avatar-packs/${PACK_ID}`)
      .set('X-Instance-Id', INSTANCE_ID).set('X-Instance-Password', PASSWORD)
    db.prepare('UPDATE avatar_packs SET deleted_at=? WHERE instance_id=? AND pack_id=?')
      .run(Date.now() - 8 * 24 * 60 * 60 * 1000, INSTANCE_ID, PACK_ID)
    const { token, unlock } = await siteAccess()
    const expired = await request(app)
      .get(`/api/instances/${INSTANCE_ID}/avatar-packs/${PACK_ID}/1/sprite@16.png`)
      .set('Authorization', `Bearer ${token}`).set('X-Instance-Unlock', unlock)
    expect(expired.status).toBe(404)
    // 即使定时清理尚未执行，超过保留期的旧直链也必须立即失效。
    expect(fs.existsSync(path.join(dataRoot, INSTANCE_ID, PACK_ID, '1'))).toBe(true)
    expect(cleanupExpiredAvatarPackVersions(db, Date.now(), dataRoot)).toBe(1)
    expect(fs.existsSync(path.join(dataRoot, INSTANCE_ID, PACK_ID, '1'))).toBe(false)
  })
})
