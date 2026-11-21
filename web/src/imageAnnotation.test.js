import test from 'node:test'
import assert from 'node:assert/strict'

import {
  ANNOTATION_BACKGROUND,
  HistoryStack,
  annotationFileName,
  beginAnnotationSave,
  canEditPendingImage,
  fitAnnotationSize,
  replacePendingAnnotation,
} from './imageAnnotation.js'

test('flattened jpeg uses an explicit white background', () => {
  assert.equal(ANNOTATION_BACKGROUND, '#ffffff')
})

test('canEditPendingImage rejects gif and active upload states', () => {
  assert.deepEqual(canEditPendingImage({ file: { type: 'image/gif', name: 'demo.gif' } }), {
    ok: false,
    reason: '暂不支持编辑 GIF',
  })
  assert.deepEqual(canEditPendingImage({ file: { type: 'image/png', name: 'demo.png' }, uploading: true }), {
    ok: false,
    reason: '图片正在上传',
  })
  assert.deepEqual(canEditPendingImage({ file: { type: 'image/png', name: 'demo.png' }, uploaded: { id: 'remote' } }), {
    ok: false,
    reason: '图片已上传',
  })
  assert.deepEqual(canEditPendingImage({ file: { type: 'image/png', name: 'demo.png' } }), { ok: true, reason: '' })
})

test('beginAnnotationSave permits only the first concurrent save', () => {
  assert.deepEqual(beginAnnotationSave({ saving: false }), { started: true, state: { saving: true } })
  assert.deepEqual(beginAnnotationSave({ saving: true }), { started: false, state: { saving: true } })
})

test('fitAnnotationSize limits the longest edge without upscaling', () => {
  assert.deepEqual(fitAnnotationSize(3200, 1800, 1600), { width: 1600, height: 900 })
  assert.deepEqual(fitAnnotationSize(800, 600, 1600), { width: 800, height: 600 })
})

test('annotationFileName creates a flattened jpeg name', () => {
  assert.equal(annotationFileName('screen.png'), 'screen-annotated.jpg')
  assert.equal(annotationFileName('paste'), 'paste-annotated.jpg')
})

test('replacePendingAnnotation replaces in place and clears stale upload state', () => {
  const original = { localId: 'a', previewUrl: 'blob:old', file: { name: 'old.png' }, uploading: true, error: 'old', uploaded: { id: 'remote' } }
  const sibling = { localId: 'b', previewUrl: 'blob:b' }
  const edited = { name: 'edited.jpg' }

  const result = replacePendingAnnotation([original, sibling], 'a', edited, 'blob:new')

  assert.equal(result.replaced, true)
  assert.equal(result.previousPreviewUrl, 'blob:old')
  assert.equal(result.next[0].file, edited)
  assert.equal(result.next[0].previewUrl, 'blob:new')
  assert.equal(result.next[0].uploading, false)
  assert.equal(result.next[0].error, '')
  assert.equal(result.next[0].uploaded, null)
  assert.equal(result.next[1], sibling)
})

test('replacePendingAnnotation leaves a missing id unchanged', () => {
  const items = [{ localId: 'a', previewUrl: 'blob:a' }]
  const result = replacePendingAnnotation(items, 'missing', { name: 'edited.jpg' }, 'blob:new')
  assert.equal(result.replaced, false)
  assert.equal(result.previousPreviewUrl, '')
  assert.equal(result.next, items)
})

test('HistoryStack caps snapshots and truncates redo after a new change', () => {
  const history = new HistoryStack(50)
  for (let i = 0; i < 52; i += 1) history.push(`s${i}`)
  assert.equal(history.size, 50)
  assert.equal(history.current(), 's51')
  assert.equal(history.canUndo, true)
  assert.equal(history.canRedo, false)
  assert.equal(history.undo(), 's50')
  assert.equal(history.undo(), 's49')
  assert.equal(history.redo(), 's50')
  assert.equal(history.canRedo, true)
  history.push('branch')
  assert.equal(history.current(), 'branch')
  assert.equal(history.redo(), null)
  assert.equal(history.canRedo, false)
})
