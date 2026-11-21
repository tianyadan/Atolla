import test from 'node:test'
import assert from 'node:assert/strict'
import { parseLocalFileHref } from './localFileLinks.js'

test('识别带行列号和转义空格的本地文件链接', () => {
  assert.deepEqual(
    parseLocalFileHref('/Users/demo/My%20Project/App.css:1921:4'),
    { path: '/Users/demo/My Project/App.css', line: 1921, column: 4 },
  )
  assert.deepEqual(
    parseLocalFileHref('/Volumes/work/README.md'),
    { path: '/Volumes/work/README.md', line: 0, column: 0 },
  )
})

test('外部网址和站内路由不作为本地文件打开', () => {
  assert.equal(parseLocalFileHref('https://example.com/file.md'), null)
  assert.equal(parseLocalFileHref('/manual/getting-started'), null)
  assert.equal(parseLocalFileHref('#section'), null)
})
