import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import { buildHeatmapLevels, formatTaskDuration, formatWorkTime, levelForHeatmap } from './profileTokenUsageScale.js'

const source = fs.readFileSync(new URL('./ProfileTokenUsage.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')
const workspaceCss = fs.readFileSync(new URL('./styles/modern-workspace.css', import.meta.url), 'utf8')

function loadTokenFormatter() {
  const body = source.match(/export function formatTokenWan\(tokens\) \{([\s\S]*?)\n\}/)?.[1]
  assert.ok(body, '未找到 Token 格式化函数')
  return Function('tokens', body)
}

test('个人 Token 热力图遵循深色工作台且不展示说明性标题', () => {
  assert.doesNotMatch(source, /<p>个人信息<\/p>/)
  assert.doesNotMatch(source, /profile-token-note/)
  assert.match(css, /\.profile-token-panel\s*\{[^}]*background:\s*var\(--modern-bg,/s)
  assert.match(css, /\.profile-heatmap-scroll\s*\{[^}]*display:\s*flex[^}]*justify-content:\s*center/s)
})

test('引擎筛选使用分段导航而不是胶囊按钮', () => {
  const tabs = css.match(/\.profile-engine-tabs\s*\{([^}]*)\}/s)?.[1] || ''
  const tab = css.match(/\.profile-engine-tab\s*\{([^}]*)\}/s)?.[1] || ''
  assert.match(tabs, /border-bottom/)
  assert.doesNotMatch(tab, /border-radius:\s*999px/)
})

test('热力图只保留页面内悬浮提示，月份按日历周列定位', () => {
  assert.doesNotMatch(source, /\s+title=\{day\.beforeStart/)
  assert.match(source, /data-tooltip=\{day\.beforeStart/)
  assert.match(css, /\.profile-months span\s*\{[^}]*position:\s*absolute/s)
  assert.match(css, /--month-week/)
})

test('切换引擎不显示页面加载文案，折叠账户入口与三点按钮共用 32px 基线', () => {
  assert.doesNotMatch(source, /profile-heatmap-status/)
  assert.match(workspaceCss, /\.modern-workspace\.is-collapsed \.modern-account-trigger\s*\{[^}]*width:\s*32px[^}]*height:\s*32px/s)
  assert.match(workspaceCss, /\.modern-workspace\.is-collapsed \.modern-more-wrap\s*\{[^}]*width:\s*32px[^}]*height:\s*32px/s)
})

test('热力图悬浮数字不足一亿显示万，达到一亿后切换为亿', () => {
  const formatToken = loadTokenFormatter()

  assert.equal(formatToken(0), '0万')
  assert.equal(formatToken(99_990_000), '9999万')
  assert.equal(formatToken(100_000_000), '1亿')
  assert.equal(formatToken(125_000_000), '1.3亿')
})

test('汇总及各引擎热力图使用五档独立高辨识度色阶', () => {
  assert.match(source, /buildHeatmapLevels/)
  assert.match(source, /className="level-5"/)

  for (const selector of ['profile-token-panel', 'profile-tone-codex', 'profile-tone-claude', 'profile-tone-cursor']) {
    const palette = css.match(new RegExp(`\\.${selector}\\s*\\{([^}]*)\\}`, 's'))?.[1] || ''
    for (let level = 1; level <= 5; level += 1) {
      assert.match(palette, new RegExp(`--profile-level-${level}:\\s*#[0-9a-fA-F]{6}`), `${selector} 缺少第 ${level} 档独立颜色`)
    }
  }
})

test('集中分布的用量仍能覆盖五档色阶', () => {
  const levels = buildHeatmapLevels([80, 85, 90, 95, 100])

  assert.deepEqual([80, 85, 90, 95, 100].map((value) => levelForHeatmap(value, levels)), [1, 2, 3, 4, 5])
})

test('相同用量保持同色，零值与异常值不着色', () => {
  const levels = buildHeatmapLevels([80, 80, 90, 100])

  assert.equal(levelForHeatmap(80, levels), levelForHeatmap(80, levels))
  assert.equal(levelForHeatmap(0, levels), 0)
  assert.equal(levelForHeatmap(Number.NaN, levels), 0)
})

test('只有一个非零用量时展示为当前最高档', () => {
  const levels = buildHeatmapLevels([0, 120, 0])

  assert.equal(levelForHeatmap(120, levels), 5)
})

test('本月工作指标使用四张简约卡片并支持响应式布局', () => {
  assert.match(source, /className="profile-month-metrics"/)
  assert.equal((source.match(/className="profile-metric-card"/g) || []).length, 4)
  assert.match(css, /\.profile-month-metrics\s*\{[^}]*grid-template-columns:\s*repeat\(4,/s)
  assert.match(css, /@media \(max-width:\s*900px\)[^{]*\{[^}]*\.profile-month-metrics\s*\{[^}]*repeat\(2,/s)
})

test('任务时长与工作时间使用紧凑中文格式', () => {
  assert.equal(formatTaskDuration(0), '暂无')
  assert.equal(formatTaskDuration(42_000), '42秒')
  assert.equal(formatTaskDuration(125_000), '2分钟 5秒')
  assert.equal(formatTaskDuration(7_320_000), '2小时 2分钟')
  assert.equal(formatWorkTime('08:15:00'), '08:15')
  assert.equal(formatWorkTime(''), '暂无')
})

test('热力图色阶保持 GitHub 风格亮度并随消耗增加色彩强度', () => {
  const metrics = (hex) => {
    const channels = hex.match(/[0-9a-fA-F]{2}/g).map((value) => Number.parseInt(value, 16))
    return {
      luminance: channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722,
      chroma: Math.max(...channels) - Math.min(...channels),
    }
  }

  for (const selector of ['profile-token-panel', 'profile-tone-codex', 'profile-tone-claude', 'profile-tone-cursor']) {
    const palette = css.match(new RegExp(`\\.${selector}\\s*\\{([^}]*)\\}`, 's'))?.[1] || ''
    const levels = Array.from({ length: 5 }, (_, index) => {
      const color = palette.match(new RegExp(`--profile-level-${index + 1}:\\s*(#[0-9a-fA-F]{6})`))?.[1]
      assert.ok(color, `${selector} 缺少第 ${index + 1} 档颜色`)
      return metrics(color)
    })
    assert.ok(levels.every((level) => level.luminance >= 85), `${selector} 存在过深、接近背景的色阶`)
    for (let index = 1; index < levels.length; index += 1) {
      assert.ok(levels[index - 1].chroma < levels[index].chroma, `${selector} 的颜色强度应随消耗增加`)
    }
  }
})
