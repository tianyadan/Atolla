#!/usr/bin/env node
import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { pathToFileURL } from 'node:url'

const generatedDirectories = new Set([
  'dist', 'dist-ssr', 'build', 'build-device', 'node_modules', '.pnpm-store',
  'DerivedData', 'xcuserdata', 'Pods', '.build', '.swiftpm', 'target', 'out',
])
const generatedFiles = /\.(?:app|xcarchive|xcresult)(?:\/|$)|\.(?:dmg|ipa|pkg|apk|aab|asar|exe)$/i

export function isBuildArtifact(path) {
  const parts = path.split('/')
  // iOS 同步后的 Web 资源，以及 Electron 打包用的暂存目录。
  if (path.startsWith('desktop/stage/') || path.startsWith('remote-relay/web/ios/App/App/public/')) return true
  if (parts.some((part) => generatedDirectories.has(part))) return true
  if (generatedFiles.test(path)) return true
  return path === 'server/server' || path === 'server/main' || path.startsWith('server/bin/') || path.startsWith('bin/')
}

export function checkPaths(paths) {
  return paths.filter(isBuildArtifact)
}

function main() {
  let input
  try {
    // 测试入口只接收路径流；正式钩子始终从 Git 暂存区读取。
    input = process.argv.includes('--paths-from-stdin')
      ? readFileSync(0, 'utf8')
      : execFileSync('git', ['diff', '--cached', '--name-only', '--diff-filter=ACMR', '-z'], { encoding: 'utf8' })
  } catch (error) {
    console.error(`无法检查暂存区：${error.message}`)
    process.exitCode = 1
    return
  }

  const blocked = checkPaths(input.split('\0').filter(Boolean))
  if (blocked.length === 0) return

  console.error('提交已阻止：暂存区包含构建产物：')
  for (const path of blocked) console.error(`  ${path}`)
  console.error('请从暂存区移除上述文件后重试（本钩子不会删除本地文件）。')
  process.exitCode = 1
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) main()
