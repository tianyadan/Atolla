import { describe, expect, it } from 'vitest'
import { drawerSwipeProgress, isDrawerOpenSwipe } from './drawerSwipe'

describe('isDrawerOpenSwipe', () => {
  it('opens only for a deliberate right swipe from the left edge', () => {
    expect(isDrawerOpenSwipe({ x: 22, y: 280 }, { x: 115, y: 295 })).toBe(true)
    expect(isDrawerOpenSwipe({ x: 50, y: 280 }, { x: 150, y: 280 })).toBe(false)
    expect(isDrawerOpenSwipe({ x: 22, y: 280 }, { x: 75, y: 280 })).toBe(false)
    expect(isDrawerOpenSwipe({ x: 22, y: 280 }, { x: 78, y: 280 })).toBe(true)
    expect(isDrawerOpenSwipe({ x: 22, y: 280 }, { x: 125, y: 370 })).toBe(false)
    expect(isDrawerOpenSwipe({ x: 22, y: 280 }, { x: 5, y: 280 })).toBe(false)
  })

  it('tracks a short horizontal drag before the open threshold', () => {
    expect(drawerSwipeProgress({ x: 12, y: 280 }, { x: 28, y: 282 }, 320)).toBeCloseTo(0.05)
    expect(drawerSwipeProgress({ x: 12, y: 280 }, { x: 172, y: 280 }, 320)).toBeCloseTo(0.5)
    expect(drawerSwipeProgress({ x: 12, y: 280 }, { x: 400, y: 280 }, 320)).toBe(1)
  })

  it('does not preview off-edge, reverse or vertical scroll gestures', () => {
    expect(drawerSwipeProgress({ x: 42, y: 280 }, { x: 142, y: 280 }, 320)).toBeNull()
    expect(drawerSwipeProgress({ x: 12, y: 280 }, { x: 4, y: 280 }, 320)).toBeNull()
    expect(drawerSwipeProgress({ x: 12, y: 280 }, { x: 28, y: 320 }, 320)).toBeNull()
    expect(drawerSwipeProgress({ x: 12, y: 280 }, { x: 16, y: 280 }, 320)).toBeNull()
  })

  it('keeps a locked horizontal drag open despite later vertical drift or cancellation', () => {
    const start = { x: 12, y: 280 }
    const drifted = { x: 120, y: 355 }
    expect(drawerSwipeProgress(start, drifted, 320)).toBeNull()
    expect(drawerSwipeProgress(start, drifted, 320, true)).toBeCloseTo(108 / 320)
    expect(isDrawerOpenSwipe(start, drifted)).toBe(false)
    expect(isDrawerOpenSwipe(start, drifted, true)).toBe(true)
    expect(isDrawerOpenSwipe(start, { x: 40, y: 355 }, true)).toBe(false)
  })
})
