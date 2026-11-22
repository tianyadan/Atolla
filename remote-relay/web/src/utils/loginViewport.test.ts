import { describe, expect, it } from 'vitest'
import { loginVisibleHeight } from './loginViewport'

describe('login visible viewport', () => {
  it('uses the native keyboard height when the WebView does not resize', () => {
    expect(loginVisibleHeight(844, 844, 310)).toBe(534)
  })

  it('does not subtract keyboard space twice when visualViewport already shrank', () => {
    expect(loginVisibleHeight(844, 520, 310)).toBe(520)
  })

  it('respects browser keyboard resizing without a native event', () => {
    expect(loginVisibleHeight(844, 480, 0)).toBe(480)
  })
})
