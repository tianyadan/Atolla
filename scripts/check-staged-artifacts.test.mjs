import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import { checkPaths } from './check-staged-artifacts.mjs'

const checker = fileURLToPath(new URL('./check-staged-artifacts.mjs', import.meta.url))

test('拦截常见构建目录和安装包，保留源码与资源文件', () => {
  assert.deepEqual(checkPaths([
    'web/dist/index.html',
    'desktop/stage/bin/atolla-server',
    'dist/electron/Atolla.dmg',
    'remote-relay/web/ios/App/App/public/index.html',
    'macos/AtollaIsland/.build/release/AtollaIsland',
    'remote-relay/web/ios/App/build/Atolla.app/Contents/Info.plist',
    'scripts/build-electron.sh',
    'web/public/favicon.svg',
    'remote-relay/web/ios/App/App/Assets.xcassets/AppIcon.appiconset/icon.png',
  ]), [
    'web/dist/index.html',
    'desktop/stage/bin/atolla-server',
    'dist/electron/Atolla.dmg',
    'remote-relay/web/ios/App/App/public/index.html',
    'macos/AtollaIsland/.build/release/AtollaIsland',
    'remote-relay/web/ios/App/build/Atolla.app/Contents/Info.plist',
  ])
})

test('路径流含空格或换行时仍准确拦截', () => {
  const result = spawnSync(process.execPath, [checker, '--paths-from-stdin'], {
    input: 'web/src/App.jsx\0dist/My App.app/Contents/Info.plist\0build/odd\nname.bin\0',
    encoding: 'utf8',
  })
  assert.equal(result.status, 1)
  assert.match(result.stderr, /dist\/My App\.app\/Contents\/Info\.plist/)
  assert.match(result.stderr, /build\/odd\nname\.bin/)
})

test('正常源码路径允许提交', () => {
  const result = spawnSync(process.execPath, [checker, '--paths-from-stdin'], {
    input: 'scripts/dev-electron.sh\0web/src/App.jsx\0',
    encoding: 'utf8',
  })
  assert.equal(result.status, 0)
  assert.equal(result.stderr, '')
})
