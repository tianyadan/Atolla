export const ANNOTATION_MAX_EDGE = 1600
export const ANNOTATION_BACKGROUND = '#ffffff'

export function fitAnnotationSize(width, height, maxEdge = ANNOTATION_MAX_EDGE) {
  const safeWidth = Math.max(1, Math.round(Number(width) || 1))
  const safeHeight = Math.max(1, Math.round(Number(height) || 1))
  const safeMax = Math.max(1, Math.round(Number(maxEdge) || ANNOTATION_MAX_EDGE))
  const scale = Math.min(1, safeMax / Math.max(safeWidth, safeHeight))
  return {
    width: Math.max(1, Math.round(safeWidth * scale)),
    height: Math.max(1, Math.round(safeHeight * scale)),
  }
}

export function annotationFileName(name) {
  const raw = String(name || 'paste').trim() || 'paste'
  const base = raw.replace(/\.[^.]+$/, '') || 'paste'
  return `${base}-annotated.jpg`
}

export function canEditPendingImage(item) {
  const file = item?.file
  const mime = String(file?.type || '').toLowerCase()
  const name = String(file?.name || '').toLowerCase()
  if (mime === 'image/gif' || name.endsWith('.gif')) {
    return { ok: false, reason: '暂不支持编辑 GIF' }
  }
  if (item?.uploading) return { ok: false, reason: '图片正在上传' }
  if (item?.uploaded?.id || item?.uploaded?.url) return { ok: false, reason: '图片已上传' }
  if (!file) return { ok: false, reason: '图片不可编辑' }
  return { ok: true, reason: '' }
}

export function beginAnnotationSave(state) {
  if (state?.saving) return { started: false, state }
  return { started: true, state: { ...(state || {}), saving: true } }
}

export function replacePendingAnnotation(items, localId, file, previewUrl) {
  const index = (items || []).findIndex((item) => item?.localId === localId)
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
    previousPreviewUrl: previous?.previewUrl || '',
  }
}

export class HistoryStack {
  constructor(limit = 50) {
    this.limit = Math.max(1, Math.round(Number(limit) || 50))
    this.snapshots = []
    this.index = -1
  }

  get size() {
    return this.snapshots.length
  }

  get canUndo() {
    return this.index > 0
  }

  get canRedo() {
    return this.index >= 0 && this.index < this.snapshots.length - 1
  }

  current() {
    return this.index >= 0 ? this.snapshots[this.index] : null
  }

  push(snapshot) {
    if (this.index < this.snapshots.length - 1) {
      this.snapshots = this.snapshots.slice(0, this.index + 1)
    }
    this.snapshots.push(snapshot)
    if (this.snapshots.length > this.limit) this.snapshots.shift()
    this.index = this.snapshots.length - 1
    return snapshot
  }

  undo() {
    if (this.index <= 0) return null
    this.index -= 1
    return this.snapshots[this.index]
  }

  redo() {
    if (this.index < 0 || this.index >= this.snapshots.length - 1) return null
    this.index += 1
    return this.snapshots[this.index]
  }
}
