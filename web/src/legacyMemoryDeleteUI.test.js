import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const source = fs.readFileSync(new URL('./LegacyMemoryShelf.jsx', import.meta.url), 'utf8')

test('离职记忆详情提供物理删除入口与二次确认', () => {
  assert.match(source, /删除记忆/)
  assert.match(source, /永久删除后无法恢复/)
  assert.match(source, /method:\s*'DELETE'/)
  assert.match(source, /className="danger"/)
})

test('删除请求期间禁止重复提交，成功后关闭详情并刷新书架', () => {
  const deleteBook = source.match(/async function deleteBook\(\) \{([\s\S]*?)\n  \}/)?.[1] || ''
  assert.match(deleteBook, /if \(!detail \|\| busy\) return/)
  assert.match(deleteBook, /setDetail\(null\)[\s\S]*await load\(\)/)
})
