import type { PendingImage } from './chatImages'

export const ANNOTATION_MAX_EDGE = 1600
export const ANNOTATION_BACKGROUND = '#ffffff'

export function fitAnnotationSize(
  width: number,
  height: number,
  maxEdge = ANNOTATION_MAX_EDGE,
): { width: number; height: number } {
  const safeWidth = Math.max(1, Math.round(Number(width) || 1))
  const safeHeight = Math.max(1, Math.round(Number(height) || 1))
  const safeMax = Math.max(1, Math.round(Number(maxEdge) || ANNOTATION_MAX_EDGE))
  const scale = Math.min(1, safeMax / Math.max(safeWidth, safeHeight))
  return {
    width: Math.max(1, Math.round(safeWidth * scale)),
    height: Math.max(1, Math.round(safeHeight * scale)),
  }
}

export function annotationFileName(name: string): string {
  const raw = String(name || 'paste').trim() || 'paste'
  const base = raw.replace(/\.[^.]+$/, '') || 'paste'
  return `${base}-annotated.jpg`
}

export function canEditPendingImage(item: PendingImage | undefined): { ok: boolean; reason: string } {
  const mime = String(item?.file?.type || '').toLowerCase()
  const name = String(item?.file?.name || '').toLowerCase()
  if (mime === 'image/gif' || name.endsWith('.gif')) return { ok: false, reason: '暂不支持编辑 GIF' }
  if (item?.uploading) return { ok: false, reason: '图片正在上传' }
  if (item?.uploaded?.id || item?.uploaded?.url) return { ok: false, reason: '图片已上传' }
  if (!item?.file) return { ok: false, reason: '图片不可编辑' }
  return { ok: true, reason: '' }
}

export function replacePendingAnnotation(
  items: PendingImage[],
  localId: string,
  file: File,
  previewUrl: string,
): { next: PendingImage[]; replaced: boolean; previousPreviewUrl: string } {
  const index = items.findIndex((item) => item.localId === localId)
  if (index < 0) return { next: items, replaced: false, previousPreviewUrl: '' }
  const previous = items[index]
  const next = [...items]
  next[index] = {
    ...previous,
    file,
    previewUrl,
    uploading: false,
    error: '',
    uploaded: null,
  }
  return {
    next,
    replaced: true,
    previousPreviewUrl: previous.previewUrl || '',
  }
}

export class HistoryStack<T> {
  private readonly limit: number
  private snapshots: T[] = []
  private index = -1

  constructor(limit = 50) {
    this.limit = Math.max(1, Math.round(Number(limit) || 50))
  }

  get size(): number {
    return this.snapshots.length
  }

  get canUndo(): boolean {
    return this.index > 0
  }

  get canRedo(): boolean {
    return this.index >= 0 && this.index < this.snapshots.length - 1
  }

  current(): T | null {
    return this.index >= 0 ? this.snapshots[this.index] : null
  }

  push(snapshot: T): T {
    if (this.index < this.snapshots.length - 1) {
      this.snapshots = this.snapshots.slice(0, this.index + 1)
    }
    this.snapshots.push(snapshot)
    if (this.snapshots.length > this.limit) this.snapshots.shift()
    this.index = this.snapshots.length - 1
    return snapshot
  }

  undo(): T | null {
    if (this.index <= 0) return null
    this.index -= 1
    return this.snapshots[this.index]
  }

  redo(): T | null {
    if (this.index < 0 || this.index >= this.snapshots.length - 1) return null
    this.index += 1
    return this.snapshots[this.index]
  }
}
