import { describe, expect, it } from 'vitest'

import {
  ANNOTATION_BACKGROUND,
  HistoryStack,
  annotationFileName,
  canEditPendingImage,
  fitAnnotationSize,
  replacePendingAnnotation,
} from './imageAnnotation'
import type { PendingImage } from './chatImages'

function pending(localId: string, previewUrl: string): PendingImage {
  return {
    localId,
    previewUrl,
    file: { name: `${localId}.png` } as File,
    uploading: false,
    error: '',
    uploaded: null,
  }
}

describe('mobile image annotation helpers', () => {
  it('uses an explicit white background for flattened jpeg output', () => {
    expect(ANNOTATION_BACKGROUND).toBe('#ffffff')
  })

  it('rejects gif and active uploads before opening the editor', () => {
    expect(canEditPendingImage({ ...pending('gif', 'blob:gif'), file: { name: 'demo.gif', type: 'image/gif' } as File })).toEqual({ ok: false, reason: '暂不支持编辑 GIF' })
    expect(canEditPendingImage({ ...pending('busy', 'blob:busy'), uploading: true })).toEqual({ ok: false, reason: '图片正在上传' })
    expect(canEditPendingImage(pending('ready', 'blob:ready'))).toEqual({ ok: true, reason: '' })
  })

  it('limits the longest edge without upscaling', () => {
    expect(fitAnnotationSize(3200, 1800, 1600)).toEqual({ width: 1600, height: 900 })
    expect(fitAnnotationSize(800, 600, 1600)).toEqual({ width: 800, height: 600 })
  })

  it('creates a flattened jpeg name', () => {
    expect(annotationFileName('screen.png')).toBe('screen-annotated.jpg')
    expect(annotationFileName('paste')).toBe('paste-annotated.jpg')
  })

  it('replaces the selected item in place and clears stale upload state', () => {
    const first = { ...pending('a', 'blob:old'), uploading: true, error: 'old', uploaded: { id: 'remote', url: '/old', mime: 'image/jpeg', name: 'old.jpg' } }
    const second = pending('b', 'blob:b')
    const edited = { name: 'edited.jpg' } as File

    const result = replacePendingAnnotation([first, second], 'a', edited, 'blob:new')

    expect(result.replaced).toBe(true)
    expect(result.previousPreviewUrl).toBe('blob:old')
    expect(result.next[0]).toMatchObject({ localId: 'a', file: edited, previewUrl: 'blob:new', uploading: false, error: '', uploaded: null })
    expect(result.next[1]).toBe(second)
  })

  it('returns the original array when the selected item no longer exists', () => {
    const items = [pending('a', 'blob:a')]
    const result = replacePendingAnnotation(items, 'missing', { name: 'edited.jpg' } as File, 'blob:new')
    expect(result).toEqual({ next: items, replaced: false, previousPreviewUrl: '' })
    expect(result.next).toBe(items)
  })

  it('caps history and truncates redo after a new branch', () => {
    const history = new HistoryStack<string>(50)
    for (let i = 0; i < 52; i += 1) history.push(`s${i}`)
    expect(history.size).toBe(50)
    expect(history.current()).toBe('s51')
    expect(history.undo()).toBe('s50')
    expect(history.undo()).toBe('s49')
    expect(history.redo()).toBe('s50')
    history.push('branch')
    expect(history.current()).toBe('branch')
    expect(history.redo()).toBeNull()
  })
})
