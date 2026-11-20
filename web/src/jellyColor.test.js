import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  JELLY_COLORS,
  JELLY_COLOR_FIELD,
  assignJellyColor,
  isJellyColor,
  jellyColorPayload,
  jellyStateFromAgent,
  jellyStateFromPhase,
  jellyStateFromRunningPhase,
  normalizeJellyColor,
  resolveJellyColor,
} from './jellyColor.js'

test('十二色常量与字段名', () => {
  assert.deepEqual(JELLY_COLORS, [
    'orange',
    'yellow',
    'blue',
    'green',
    'purple',
    'red',
    'cyan',
    'teal',
    'pink',
    'lime',
    'coral',
    'sky',
  ])
  assert.equal(JELLY_COLOR_FIELD, 'jelly_color')
})

test('isJellyColor / normalizeJellyColor', () => {
  assert.equal(isJellyColor('blue'), true)
  assert.equal(isJellyColor('BLUE'), true)
  assert.equal(isJellyColor('cyan'), true)
  assert.equal(isJellyColor('pink'), true)
  assert.equal(isJellyColor('black'), false)
  assert.equal(normalizeJellyColor(' Orange '), 'orange')
  assert.equal(normalizeJellyColor(' Sky '), 'sky')
  assert.equal(normalizeJellyColor('nope'), '')
})

test('assignJellyColor 与后端 id%12 一致', () => {
  assert.equal(assignJellyColor(0), 'orange')
  assert.equal(assignJellyColor(1), 'yellow')
  assert.equal(assignJellyColor(2), 'blue')
  assert.equal(assignJellyColor(3), 'green')
  assert.equal(assignJellyColor(4), 'purple')
  assert.equal(assignJellyColor(5), 'red')
  assert.equal(assignJellyColor(6), 'cyan')
  assert.equal(assignJellyColor(7), 'teal')
  assert.equal(assignJellyColor(8), 'pink')
  assert.equal(assignJellyColor(9), 'lime')
  assert.equal(assignJellyColor(10), 'coral')
  assert.equal(assignJellyColor(11), 'sky')
  assert.equal(assignJellyColor(12), 'orange')
  assert.equal(assignJellyColor(99), 'green') // 99 % 12 = 3
})

test('assignJellyColor 非数值 id 稳定哈希 mod 12', () => {
  const a = assignJellyColor('frontend_engineer')
  const b = assignJellyColor('frontend_engineer')
  assert.equal(a, b)
  assert.ok(JELLY_COLORS.includes(a))
})

test('resolveJellyColor 优先 jelly_color', () => {
  assert.equal(resolveJellyColor({ id: 1, jelly_color: 'red' }), 'red')
  assert.equal(resolveJellyColor({ id: 1, jelly_color: 'coral' }), 'coral')
  // 过渡兼容 camelCase
  assert.equal(resolveJellyColor({ id: 1, jellyColor: 'green' }), 'green')
})

test('resolveJellyColor 无字段时按 id%12', () => {
  assert.equal(resolveJellyColor({ id: 99 }), 'green') // 99 % 12 = 3
  assert.equal(resolveJellyColor({ id: 4 }), 'purple')
  assert.equal(resolveJellyColor({ id: 6 }), 'cyan')
})

test('jellyColorPayload 输出 snake_case', () => {
  assert.deepEqual(jellyColorPayload('purple'), { jelly_color: 'purple' })
  assert.deepEqual(jellyColorPayload('teal'), { jelly_color: 'teal' })
  assert.deepEqual(jellyColorPayload('nope'), {})
})

test('jellyStateFromAgent 映射', () => {
  assert.equal(jellyStateFromAgent({ status: 'error' }), 'error')
  assert.equal(jellyStateFromAgent({ status: 'waiting' }), 'waiting')
  assert.equal(jellyStateFromAgent({ status: 'running' }), 'working')
  assert.equal(jellyStateFromAgent({ status: 'idle' }, { streaming: true }), 'typing')
  assert.equal(jellyStateFromAgent({ status: 'idle' }, { loading: true }), 'working')
  assert.equal(jellyStateFromAgent({ status: 'done' }), 'idle')
})

test('jellyStateFromPhase 为正常思考使用中性工作动画并保留其他运行阶段', () => {
  assert.equal(jellyStateFromPhase('thinking'), 'coding')
  assert.equal(jellyStateFromPhase('working'), 'coding')
  assert.equal(jellyStateFromPhase('responding'), 'coding')
  assert.equal(jellyStateFromPhase('waiting'), 'waiting')
  assert.equal(jellyStateFromPhase('error'), 'error')
  assert.equal(jellyStateFromPhase('idle'), 'idle')
  assert.equal(jellyStateFromPhase('celebrate'), 'celebrate')
  assert.equal(jellyStateFromPhase('unknown', 'working'), 'working')
})

test('运行中的临时错误阶段不会让头像显示出错帧', () => {
  assert.equal(jellyStateFromRunningPhase('error'), 'coding')
  assert.equal(jellyStateFromRunningPhase('thinking'), 'coding')
  assert.equal(jellyStateFromRunningPhase('waiting'), 'waiting')
  assert.equal(jellyStateFromPhase('error'), 'error')
})
