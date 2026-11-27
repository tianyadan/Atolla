import Busboy from 'busboy'
import crypto from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import type { Request } from 'express'
import type { RelayDatabase } from './db.js'

const FILE_NAMES = ['manifest.json', 'preview.png', 'sprite@16.png', 'sprite@32.png', 'sprite@48.png'] as const
const ID_RE = /^[A-Za-z0-9_-]{1,128}$/

export class AvatarPackConflictError extends Error {}
export class AvatarPackUploadError extends Error {}

export function resolveAvatarPackDataRoot(): string {
  const configured = process.env.AVATAR_PACK_DATA_ROOT?.trim()
  return path.resolve(configured || path.join(process.cwd(), 'data', 'avatar-packs'))
}

function safePart(value: string, label: string): string {
  if (!ID_RE.test(value)) throw new AvatarPackUploadError(`Invalid ${label}`)
  return value
}

function sha256File(filePath: string): string {
  return crypto.createHash('sha256').update(fs.readFileSync(filePath)).digest('hex')
}

export type ReceivedAvatarPack = {
  tempDir: string
  packageChecksum: string
  fileChecksums: Record<string, string>
  sizeBytes: number
}

/** 流式接收固定五文件，限制总大小并拒绝额外字段/文件。 */
export function receiveAvatarPackUpload(req: Request): Promise<ReceivedAvatarPack> {
  const tempDir = fs.mkdtempSync(path.join(os.tmpdir(), 'atolla-avatar-pack-'))
  return new Promise((resolve, reject) => {
    let packageChecksum = ''
    let checksumsRaw = ''
    let sizeBytes = 0
    const seen = new Set<string>()
    const writes: Promise<void>[] = []
    let settled = false
    const fail = (error: unknown) => {
      if (settled) return
      settled = true
      const reason = error instanceof Error ? error : new AvatarPackUploadError('Invalid upload')
      // 解析失败时路由拿不到 tempDir，必须在接收器内部等待写流结束后精确清理。
      void Promise.allSettled(writes).then(() => {
        discardReceivedAvatarPack(tempDir)
        reject(reason)
      })
    }
    let busboy: Busboy.Busboy
    try {
      busboy = Busboy({ headers: req.headers, limits: { files: 5, fields: 2, fileSize: 12 << 20, parts: 7 } })
    } catch (error) {
      fail(error)
      return
    }
    busboy.on('field', (name, value) => {
      if (name === 'package_checksum') packageChecksum = value.trim()
      else if (name === 'file_checksums') checksumsRaw = value
      else fail(new AvatarPackUploadError(`Unexpected field ${name}`))
    })
    busboy.on('file', (_field, stream, info) => {
      const name = path.basename(info.filename)
      if (!FILE_NAMES.includes(name as (typeof FILE_NAMES)[number]) || seen.has(name) || name !== info.filename) {
        stream.resume()
        fail(new AvatarPackUploadError(`Unexpected file ${info.filename}`))
        return
      }
      seen.add(name)
      const target = path.join(tempDir, name)
      writes.push(new Promise<void>((done, writeReject) => {
        const output = fs.createWriteStream(target, { flags: 'wx', mode: 0o600 })
        stream.on('data', (chunk: Buffer) => { sizeBytes += chunk.length })
        stream.on('limit', () => writeReject(new AvatarPackUploadError(`${name} is too large`)))
        stream.on('error', writeReject)
        output.on('error', writeReject)
        output.on('finish', done)
        stream.pipe(output)
      }))
    })
    busboy.on('error', fail)
    busboy.on('finish', async () => {
      try {
        await Promise.all(writes)
        if (!/^[a-f0-9]{64}$/i.test(packageChecksum)) throw new AvatarPackUploadError('Invalid package checksum')
        const fileChecksums = JSON.parse(checksumsRaw) as Record<string, string>
        for (const name of FILE_NAMES) {
          if (!seen.has(name) || !/^[a-f0-9]{64}$/i.test(fileChecksums[name] || '') || sha256File(path.join(tempDir, name)) !== fileChecksums[name]) {
            throw new AvatarPackUploadError(`Checksum mismatch for ${name}`)
          }
        }
        if (!settled) {
          settled = true
          resolve({ tempDir, packageChecksum, fileChecksums, sizeBytes })
        }
      } catch (error) {
        fail(error)
      }
    })
    req.pipe(busboy)
  })
}

export function discardReceivedAvatarPack(tempDir: string): void {
  if (path.basename(tempDir).startsWith('atolla-avatar-pack-') && path.dirname(tempDir) === os.tmpdir()) {
    fs.rmSync(tempDir, { recursive: true, force: true })
  }
}

export function installAvatarPackVersion(
  db: RelayDatabase,
  instanceId: string,
  packId: string,
  version: number,
  upload: ReceivedAvatarPack,
  root = resolveAvatarPackDataRoot(),
): { idempotent: boolean } {
  safePart(instanceId, 'instance id')
  safePart(packId, 'pack id')
  if (!Number.isInteger(version) || version < 1) throw new AvatarPackUploadError('Invalid version')
  const existing = db.prepare(
    'SELECT package_checksum FROM avatar_pack_versions WHERE instance_id=? AND pack_id=? AND version=?',
  ).get(instanceId, packId, version) as { package_checksum: string } | undefined
  if (existing) {
    if (existing.package_checksum === upload.packageChecksum) return { idempotent: true }
    throw new AvatarPackConflictError('Avatar pack version checksum conflict')
  }
  const relative = path.join(instanceId, packId, String(version))
  const finalDir = path.join(root, relative)
  fs.mkdirSync(path.dirname(finalDir), { recursive: true })
  if (fs.existsSync(finalDir)) throw new AvatarPackConflictError('Avatar pack storage already exists')
  fs.renameSync(upload.tempDir, finalDir)
  const now = Date.now()
  try {
    db.transaction(() => {
      db.prepare(`INSERT INTO avatar_packs(instance_id,pack_id,deleted_at,created_at,updated_at)
        VALUES(?,?,NULL,?,?) ON CONFLICT(instance_id,pack_id) DO UPDATE SET deleted_at=NULL,updated_at=excluded.updated_at`)
        .run(instanceId, packId, now, now)
      db.prepare(`INSERT INTO avatar_pack_versions(instance_id,pack_id,version,package_checksum,file_checksums_json,storage_path,size_bytes,created_at)
        VALUES(?,?,?,?,?,?,?,?)`)
        .run(instanceId, packId, version, upload.packageChecksum, JSON.stringify(upload.fileChecksums), relative, upload.sizeBytes, now)
    })()
  } catch (error) {
    fs.rmSync(finalDir, { recursive: true, force: true })
    throw error
  }
  return { idempotent: false }
}

export function tombstoneAvatarPack(db: RelayDatabase, instanceId: string, packId: string): boolean {
  const existing = db.prepare('SELECT deleted_at FROM avatar_packs WHERE instance_id=? AND pack_id=?')
    .get(instanceId, packId) as { deleted_at: number | null } | undefined
  if (!existing) return false
  if (existing.deleted_at != null) return true
  const now = Date.now()
  db.prepare('UPDATE avatar_packs SET deleted_at=?,updated_at=? WHERE instance_id=? AND pack_id=?')
    .run(now, now, instanceId, packId)
  return true
}

export type AvatarPackTombstone = {
  pack_id: string
  versions: number[]
  deleted_at: number
}

export function listAvatarPackTombstones(db: RelayDatabase, instanceId: string): AvatarPackTombstone[] {
  const rows = db.prepare(`SELECT p.pack_id,p.deleted_at,v.version
    FROM avatar_packs p JOIN avatar_pack_versions v
      ON v.instance_id=p.instance_id AND v.pack_id=p.pack_id
    WHERE p.instance_id=? AND p.deleted_at IS NOT NULL
    ORDER BY p.deleted_at ASC,p.pack_id ASC,v.version ASC`).all(instanceId) as Array<{
      pack_id: string; deleted_at: number; version: number
    }>
  const grouped = new Map<string, AvatarPackTombstone>()
  for (const row of rows) {
    let item = grouped.get(row.pack_id)
    if (!item) {
      item = { pack_id: row.pack_id, versions: [], deleted_at: row.deleted_at }
      grouped.set(row.pack_id, item)
    }
    item.versions.push(row.version)
  }
  return [...grouped.values()]
}

export function openAvatarPackAsset(
  db: RelayDatabase,
  instanceId: string,
  packId: string,
  version: number,
  scale: number,
  root = resolveAvatarPackDataRoot(),
): { filePath: string; checksum: string; packageChecksum: string } | null {
  const name = `sprite@${scale}.png`
  if (![16, 32, 48].includes(scale)) return null
  const row = db.prepare(`SELECT v.file_checksums_json,v.storage_path,v.package_checksum,p.deleted_at FROM avatar_pack_versions v
    JOIN avatar_packs p ON p.instance_id=v.instance_id AND p.pack_id=v.pack_id
    WHERE v.instance_id=? AND v.pack_id=? AND v.version=?`)
    .get(instanceId, packId, version) as { file_checksums_json: string; storage_path: string; package_checksum: string; deleted_at: number | null } | undefined
  if (!row) return null
  if (row.deleted_at != null && row.deleted_at <= Date.now() - 7 * 24 * 60 * 60 * 1000) return null
  const checksums = JSON.parse(row.file_checksums_json) as Record<string, string>
  const filePath = path.join(root, row.storage_path, name)
  if (!fs.existsSync(filePath)) return null
  return { filePath, checksum: checksums[name] || '', packageChecksum: row.package_checksum }
}

/** 清理已墓碑且超过保留期、同时不再被任何员工镜像引用的精确版本目录。 */
export function cleanupExpiredAvatarPackVersions(
  db: RelayDatabase,
  now = Date.now(),
  root = resolveAvatarPackDataRoot(),
  retentionMs = 7 * 24 * 60 * 60 * 1000,
): number {
  const rows = db.prepare(`SELECT v.instance_id,v.pack_id,v.version,v.storage_path
    FROM avatar_pack_versions v JOIN avatar_packs p
      ON p.instance_id=v.instance_id AND p.pack_id=v.pack_id
    WHERE p.deleted_at IS NOT NULL AND p.deleted_at <= ?`).all(now - retentionMs) as Array<{
      instance_id: string; pack_id: string; version: number; storage_path: string
    }>
  let removed = 0
  const deleteVersion = db.prepare('DELETE FROM avatar_pack_versions WHERE instance_id=? AND pack_id=? AND version=?')
  for (const row of rows) {
    const agents = db.prepare('SELECT payload_json FROM agents_mirror WHERE instance_id=?').all(row.instance_id) as Array<{ payload_json: string }>
    const referenced = agents.some(({ payload_json }) => {
      try {
        const payload = JSON.parse(payload_json) as Record<string, unknown>
        return payload.avatar_pack_id === row.pack_id && Number(payload.avatar_pack_version) === row.version
      } catch { return false }
    })
    if (referenced) continue
    const target = path.resolve(root, row.storage_path)
    if (!target.startsWith(path.resolve(root) + path.sep)) continue
    fs.rmSync(target, { recursive: true, force: true })
    deleteVersion.run(row.instance_id, row.pack_id, row.version)
    removed += 1
  }
  db.prepare(`DELETE FROM avatar_packs WHERE deleted_at IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM avatar_pack_versions v WHERE v.instance_id=avatar_packs.instance_id AND v.pack_id=avatar_packs.pack_id)`).run()
  return removed
}
