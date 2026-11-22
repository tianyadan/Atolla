/** Max images per ask (align PC) */
export const MAX_CHAT_IMAGES = 6

/** Longest edge before upload */
const UPLOAD_MAX_EDGE = 1600

export type ChatAttachment = {
  id: string
  url: string
  mime: string
  name: string
}

export type PendingImage = {
  localId: string
  previewUrl: string
  /** 历史附件已经上传，不需要再次持有本地 File。 */
  file?: File
  uploading: boolean
  error: string
  uploaded: ChatAttachment | null
}

/** 将历史附件恢复成待发送项，预览 URL 可由调用方提前解析为 WebView 可访问地址。 */
export function pendingImagesFromAttachments(
  attachments: ChatAttachment[],
  previewURLs: string[],
  keyPrefix = 'restore',
): PendingImage[] {
  const seen = new Set<string>()
  const out: PendingImage[] = []
  attachments.forEach((attachment, index) => {
    const identity = attachment.id || attachment.url
    if (!identity || seen.has(identity) || out.length >= MAX_CHAT_IMAGES) return
    seen.add(identity)
    out.push({
      localId: `${keyPrefix}-${index}-${identity}`,
      previewUrl: previewURLs[index] || attachment.url,
      uploading: false,
      error: '',
      uploaded: attachment,
    })
  })
  return out
}

/** Compress image via canvas to JPEG blob */
export async function compressImageFile(file: Blob, maxEdge = UPLOAD_MAX_EDGE): Promise<Blob> {
  const bmp = await createImageBitmap(file)
  const scale = Math.min(1, maxEdge / Math.max(bmp.width, bmp.height))
  const w = Math.max(1, Math.round(bmp.width * scale))
  const h = Math.max(1, Math.round(bmp.height * scale))
  const canvas = document.createElement('canvas')
  canvas.width = w
  canvas.height = h
  const ctx = canvas.getContext('2d')
  if (!ctx) {
    bmp.close()
    throw new Error('canvas unsupported')
  }
  ctx.drawImage(bmp, 0, 0, w, h)
  bmp.close()
  const blob = await new Promise<Blob>((resolve, reject) => {
    canvas.toBlob(
      (b) => (b ? resolve(b) : reject(new Error('compress failed'))),
      'image/jpeg',
      0.85,
    )
  })
  return blob
}

/** Blob → base64 (no data: prefix) */
export async function blobToBase64(blob: Blob): Promise<string> {
  const buf = await blob.arrayBuffer()
  const bytes = new Uint8Array(buf)
  let binary = ''
  const chunk = 0x8000
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk))
  }
  return btoa(binary)
}

/** Append local pending previews */
export function appendPendingImages(
  prev: PendingImage[],
  files: File[],
): { next: PendingImage[]; overflow: boolean } {
  const list = [...prev]
  let overflow = false
  for (const f of files) {
    if (!f.type.startsWith('image/')) continue
    if (list.length >= MAX_CHAT_IMAGES) {
      overflow = true
      break
    }
    list.push({
      localId: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
      previewUrl: URL.createObjectURL(f),
      file: f,
      uploading: false,
      error: '',
      uploaded: null,
    })
  }
  return { next: list, overflow }
}

/** Revoke object URLs */
export function revokePendingImages(items: PendingImage[]): void {
  for (const it of items) {
    try {
      URL.revokeObjectURL(it.previewUrl)
    } catch {
      /* ignore */
    }
  }
}

/** Read attachments from message payload */
export function attachmentsFromPayload(
  payload: Record<string, unknown> | undefined | null,
): ChatAttachment[] {
  const raw = payload?.attachments
  if (!Array.isArray(raw)) return []
  const out: ChatAttachment[] = []
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue
    const o = item as Record<string, unknown>
    const url = String(o.url || '').trim()
    const id = String(o.id || '').trim()
    if (!url && !id) continue
    out.push({
      id,
      url,
      mime: String(o.mime || 'image/jpeg'),
      name: String(o.name || ''),
    })
  }
  return out
}

/**
 * A relative attachment path belongs to the Mac, not to Capacitor's local
 * WebView origin. When this instance is actively using LAN, convert it to a
 * short-lived signed LAN URL; otherwise retain the existing cloud resolution.
 */
export async function resolveChatImageDisplayURL(instanceId: string, rawURL: string): Promise<string> {
  const url = String(rawURL || '').trim()
  if (!url || /^(?:https?:|data:|blob:)/i.test(url)) return url
  const connection = getLanConnection(instanceId)
  const route = getLanRouteState(instanceId)
  if (
    route.channel === 'lan' &&
    connection.strategy !== 'cloud_only' &&
    connection.baseUrl &&
    connection.deviceId &&
    connection.deviceSecret
  ) {
    try {
      return await createLanImageURL(connection, url)
    } catch {
      // 直连签名失败时，自动模式还可走已解锁的云中继。
    }
  }
  const name = chatImageNameFromURL(url)
  if (name) return fetchCloudChatImageDisplayURL(instanceId, name)
  return resolveApiUrl(url)
}
import { resolveApiUrl } from './apiBase'
import { createLanImageURL, getLanConnection, getLanRouteState } from './lanConnection'
import { fetchCloudChatImage } from '../api'

function chatImageNameFromURL(url: string): string | null {
  const match = /^\/api\/chat-images\/([a-zA-Z0-9_-]+\.(?:jpe?g|png|webp))(?:[?#].*)?$/i.exec(url)
  return match?.[1] ?? null
}

/** img 元素无法读取局域网失败原因；自动模式下可切到已解锁的云端图片通道。 */
export async function fetchCloudChatImageDisplayURL(instanceId: string, name: string): Promise<string> {
  if (!/^[a-zA-Z0-9_-]+\.(?:jpe?g|png|webp)$/i.test(name)) throw new Error('图片名称无效')
  const { data_base64, mime } = await fetchCloudChatImage(instanceId, name)
  if (!data_base64 || !/^image\/(?:jpeg|png|webp)$/i.test(mime)) throw new Error('图片数据无效')
  return `data:${mime};base64,${data_base64}`
}
