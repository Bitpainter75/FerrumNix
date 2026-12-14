import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { columnsOf, groupsOf, toggled, stateOf } from './alerts.js'
import de from './locales/de.js'

describe('alerts', () => {
  it('puts the app before the targets', () => {
    const c = columnsOf({ appOff: ['a'], targets: [{ id: 'x', name: 'Handy', off: null, enabled: false }] }, 'App')
    expect(c.map((x) => x.label)).toEqual(['App', 'Handy'])
    expect(c[0].off).toEqual(['a'])
    expect(c[1]).toEqual({ id: 'x', label: 'Handy', off: [], enabled: false })
  })
  it('groups events and takes names of plugins from the manifest', () => {
    const g = groupsOf(
      [
        { key: 'backup_failed', group: 'backup', level: 'failure' },
        { key: 'plugin:linux:host_down', group: 'plugin:linux', groupName: { en: 'FerrumTix' }, label: { en: 'Server down', de: 'Server ausgefallen' }, level: 'failure' },
        { key: 'backup_warning', group: 'backup', level: 'warning' },
      ],
      'de',
      (k) => k,
    )
    expect(g.map((x) => [x.label, x.events.length])).toEqual([['alerts.group.backup', 2], ['FerrumTix', 1]])
    expect(g[1].events[0].label).toBe('Server ausgefallen')
  })
  it('toggles single events and whole groups', () => {
    expect(toggled(['a'], ['b'], false)).toEqual(['a', 'b'])
    expect(toggled(['a', 'b'], ['a', 'b'], true)).toEqual([])
    expect([stateOf([], ['a', 'b']), stateOf(['a'], ['a', 'b']), stateOf(['a', 'b'], ['a', 'b'])]).toEqual(['all', 'some', 'none'])
  })
  it('names every event of the core', () => {
    const src = readFileSync(new URL('../../../internal/alerts/events.go', import.meta.url), 'utf8')
    const events = [...src.matchAll(/\{Key: "([a-z_]+)", Group: "([a-z]+)"/g)]
    expect(events.length).toBeGreaterThan(5)
    for (const [, key, group] of events) {
      expect(de['alerts.event.' + key], key).toBeTruthy()
      expect(de['alerts.group.' + group], group).toBeTruthy()
    }
  })
})
