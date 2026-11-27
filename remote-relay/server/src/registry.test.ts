import { describe, expect, it } from 'vitest'
import { isEnqueueActionAllowed } from './commands.js'
import { KNOWN_ACTIONS, V1_EXECUTABLE } from './registry.js'

describe('notification relay registry', () => {
  const actions = [
    'notify.prefs.get',
    'notify.prefs.update',
    'notify.bark.verify.send',
    'notify.bark.verify.confirm',
    'cli.hooks.list',
    'cli.hooks.detect',
    'cli.hooks.update',
    'cli.hooks.repair',
  ]

  it('allows the advertised notification preference and Bark verification actions', () => {
    for (const action of actions) {
      expect(KNOWN_ACTIONS).toContain(action)
      expect(V1_EXECUTABLE.has(action)).toBe(true)
      expect(isEnqueueActionAllowed(action, actions)).toBe(true)
    }
  })

  it('rejects an unadvertised notification action and JEV management actions', () => {
    expect(isEnqueueActionAllowed('notify.bark.verify.send', [])).toBe(false)
    expect(isEnqueueActionAllowed('jevos.settings.install', ['jevos.settings.install'])).toBe(false)
    // 自动审核开关仍需要读取电脑端健康状态，不开放远程安装/启停。
    expect(isEnqueueActionAllowed('jevos.settings.get', ['jevos.settings.get'])).toBe(true)
  })
})
