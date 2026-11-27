import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

const css = readFileSync(new URL('../index.css', import.meta.url), 'utf8')

describe('chat stop button appearance', () => {
  it('keeps the white stop glyph on a red background in every theme', () => {
    expect(css).toMatch(/\.composer-input-wrap \.composer-send-btn\.is-stop\s*\{[^}]*color:\s*#fff;/)
    expect(css).toMatch(/\.composer-input-wrap \.composer-send-btn\.is-stop::before\s*\{[^}]*background:\s*var\(--danger, #ef4444\);/)
    // 深色主题与系统主题只能重写普通发送按钮，不能覆盖停止态。
    expect(css).toMatch(/html\.theme-dark \.composer-input-wrap \.composer-send-btn:not\(\.is-stop\)::before/)
    expect(css).toMatch(/html:not\(\.theme-light\):not\(\.theme-dark\) \.composer-input-wrap \.composer-send-btn:not\(\.is-stop\)::before/)
    expect(css).toMatch(/html\.theme-light \.composer-input-wrap \.composer-send-btn:not\(\.is-stop\)::before/)
  })
})
