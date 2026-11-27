import { describe, expect, it } from 'vitest'
import { chatRouteKey, isChatRouteLoading } from './chatRouteLoading'

describe('chat route loading isolation', () => {
  it('enters loading immediately when switching from a busy agent to another agent', () => {
    const loadedAgentA = chatRouteKey('mac-1', 'agent-a')

    expect(isChatRouteLoading(false, loadedAgentA, 'mac-1', 'agent-b')).toBe(true)
  })

  it('leaves loading only after the current agent route has loaded', () => {
    const loadedAgentB = chatRouteKey('mac-1', 'agent-b')

    expect(isChatRouteLoading(false, loadedAgentB, 'mac-1', 'agent-b')).toBe(false)
    expect(isChatRouteLoading(true, loadedAgentB, 'mac-1', 'agent-b')).toBe(true)
  })

  it('isolates the same agent id across different instances', () => {
    const loadedInstanceA = chatRouteKey('mac-1', 'agent-a')

    expect(isChatRouteLoading(false, loadedInstanceA, 'mac-2', 'agent-a')).toBe(true)
  })
})
