import { describe, expect, it } from 'vitest'
import { shouldRenderOptimisticAsk } from './taskQueuePresentation'

describe('mobile task queue presentation', () => {
  it('does not render an enqueued message in chat before execution starts', () => {
    expect(shouldRenderOptimisticAsk('enqueue')).toBe(false)
  })

  it('keeps optimistic chat feedback for direct and interrupt sends', () => {
    expect(shouldRenderOptimisticAsk()).toBe(true)
    expect(shouldRenderOptimisticAsk('direct')).toBe(true)
    expect(shouldRenderOptimisticAsk('interrupt')).toBe(true)
  })
})
