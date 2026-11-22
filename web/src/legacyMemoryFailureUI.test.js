import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const shelf = fs.readFileSync(new URL('./LegacyMemoryShelf.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

test('离职记忆生成失败必须明确展示失败状态和错误原因', () => {
  assert.match(shelf, /failed:\s*'生成失败'/)
  assert.match(shelf, /className="lm-generation-error" role="alert">生成错误：/)
  assert.match(css, /\.lm-generation-error\s*\{[^}]*color:\s*#fecaca/s)
})
