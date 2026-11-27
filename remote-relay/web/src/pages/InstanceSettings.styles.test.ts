import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

const page = readFileSync(new URL('./InstanceSettings.tsx', import.meta.url), 'utf8')
const css = readFileSync(new URL('../index.css', import.meta.url), 'utf8')

describe('notification settings appearance', () => {
  it('removes switch row dividers only in the notification block', () => {
    expect(page).toContain('className="settings-block settings-notify-block"')
    expect(css).toMatch(/\.settings-notify-block\s+\.settings-toggle-row\s*\{[^}]*border-top:\s*0;/)
  })

  it('uses theme-aware monochrome for enabled notification switches', () => {
    expect(css).toMatch(/\.settings-notify-block\s+\.settings-switch\s+input:checked\s*\+\s*span\s*\{[^}]*background:\s*var\(--text-h\);/)
  })
})
