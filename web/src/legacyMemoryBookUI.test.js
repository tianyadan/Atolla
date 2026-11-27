import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import { paginateLegacyMemoryMarkdown } from './legacyMemoryPagination.js'

const source = fs.readFileSync(new URL('./LegacyMemoryShelf.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')
const paginationSource = fs.readFileSync(new URL('./legacyMemoryPagination.js', import.meta.url), 'utf8')

test('点击记忆书后立即进入展开态并在接口返回前展示纸页骨架', () => {
  assert.match(source, /setOpeningBook\(book\)[\s\S]*fetch\(`/)
  assert.match(source, /openingBook && reader/)
  assert.match(source, /className="lm-page-loading"/)
  assert.match(source, /onClick=\{\(\) => openBook\(m\)\}/)
})

test('记忆阅读器使用双页书本布局承载身份与正文', () => {
  assert.match(source, /lm-reader-page lm-reader-page-left/)
  assert.match(source, /lm-reader-page lm-reader-page-right/)
  assert.match(source, /className="lm-book-facts"/)
  assert.match(source, /<MemoryMarkdownPage markdown=/)
  assert.match(source, /className="lm-reader-actions"/)
})

test('记忆正文按语义块分页并隐藏 Markdown 源码编辑框', () => {
  assert.match(paginationSource, /export function paginateLegacyMemoryMarkdown/)
  assert.match(paginationSource, /marked\.lexer\(markdown\)/)
  assert.match(source, /marked\.parse\(markdown/)
  assert.match(source, /aria-label="记忆书翻页"/)
  assert.doesNotMatch(source, /className="lm-page-body"/)
  assert.doesNotMatch(source, />合上书本</)
})

test('分页器移除重复离职标题并将长章节拆分为多页', () => {
  const pages = paginateLegacyMemoryMarkdown(`# 离职记忆 · 小 A（工程师）\n\n## 基本档案\n\n${'这是一段可交接经验。'.repeat(180)}`, 320)
  assert.ok(pages.length > 1)
  assert.equal(pages.some((page) => page.includes('# 离职记忆')), false)
  assert.equal(pages.every((page) => page.trim().length > 0), true)
})

test('书本阅读器提供展开、翻页、退出合书动画与减少动态效果兜底', () => {
  assert.match(css, /@keyframes lm-reader-book-open/)
  assert.match(css, /@keyframes lm-reader-page-unfold/)
  assert.match(css, /@keyframes lm-memory-page-next/)
  assert.match(css, /@keyframes lm-reader-book-close/)
  assert.match(source, /closingBook \? ' is-closing'/)
  assert.match(css, /\.lm-reader-book\s*\{[^}]*animation:\s*lm-reader-book-open/s)
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)[\s\S]*\.lm-reader-mask[\s\S]*animation:\s*none/)
})

test('书本左页展示离职记忆固定字段与九类章节', () => {
  for (const label of ['记忆类型', '离职记忆', '姓名', '岗位', '执行引擎', '生成状态', '生成时间', '基本档案', '项目经历', '凭据线索', '数据库知识', '服务器与部署', '文档与原型', '协作习惯', '未竟事项', '技能摘要']) {
    assert.match(source, new RegExp(label))
  }
})
