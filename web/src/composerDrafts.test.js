import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import * as composerDrafts from './composerDrafts.js'
import { readComposerDraft, writeComposerDraft } from './composerDrafts.js'

const managedAgents = fs.readFileSync(new URL('./ManagedAgents.jsx', import.meta.url), 'utf8')

test('切换数字人时只读取对应的输入草稿', () => {
  let drafts = {}
  drafts = writeComposerDraft(drafts, 11, '给小 A 的任务')
  drafts = writeComposerDraft(drafts, 22, '给小 B 的任务')

  assert.equal(readComposerDraft(drafts, 11), '给小 A 的任务')
  assert.equal(readComposerDraft(drafts, 22), '给小 B 的任务')
  assert.equal(readComposerDraft(drafts, 33), '')
})

test('发送后只清除当前数字人的输入草稿', () => {
  let drafts = { 11: '小 A 草稿', 22: '小 B 草稿' }
  drafts = writeComposerDraft(drafts, 11, '')

  assert.equal(readComposerDraft(drafts, 11), '')
  assert.equal(readComposerDraft(drafts, 22), '小 B 草稿')
  assert.equal(Object.hasOwn(drafts, 11), false)
})

test('草稿更新函数基于对应数字人的原值计算', () => {
  const drafts = writeComposerDraft({ 11: '第一段', 22: '保留' }, 11, (value) => `${value}第二段`)

  assert.equal(readComposerDraft(drafts, 11), '第一段第二段')
  assert.equal(readComposerDraft(drafts, 22), '保留')
})

test('对话输入框绑定当前数字人的草稿且按发送目标清理', () => {
  assert.match(managedAgents, /const question = readComposerDraft\(composerDrafts, selectedId\)/)
  assert.match(managedAgents, /value=\{question\}/)
  assert.equal([...managedAgents.matchAll(/setQuestionForAgent\(id, ''\)/g)].length, 2)
})

test('图片草稿按数字人隔离且清理当前人时保留其他人的图片', () => {
  assert.equal(typeof composerDrafts.readComposerImages, 'function')
  assert.equal(typeof composerDrafts.writeComposerImages, 'function')

  const imageA = { localId: 'a', previewUrl: 'blob:a' }
  const imageB = { localId: 'b', previewUrl: 'blob:b' }
  let drafts = {}
  drafts = composerDrafts.writeComposerImages(drafts, 11, [imageA])
  drafts = composerDrafts.writeComposerImages(drafts, 22, [imageB])

  assert.deepEqual(composerDrafts.readComposerImages(drafts, 11), [imageA])
  assert.deepEqual(composerDrafts.readComposerImages(drafts, 22), [imageB])
  drafts = composerDrafts.writeComposerImages(drafts, 11, [])
  assert.deepEqual(composerDrafts.readComposerImages(drafts, 11), [])
  assert.deepEqual(composerDrafts.readComposerImages(drafts, 22), [imageB])
})
