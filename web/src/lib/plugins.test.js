import { describe, it, expect } from 'vitest'
import { textIn, pluginPath, pluginTitle, pluginSubNav, pluginNavEntry, railPluginEntries, pluginNoteText, rightsOf } from './plugins.js'
import { pluginTiles, availableTiles, isPluginTile, keepHidden } from './overview.js'
import { sparkPath, stateClass } from './pluginview.js'
import { parseRoute } from './routes.js'
import { activeNav, railEntries } from './appnav.js'
import { helpUrlForRoute } from './help.js'

const linux = {
  id: 'linux',
  name: { en: 'Linux', de: 'Linux-Server' },
  icon: 'server',
  nav: [{ path: '', label: { en: 'Servers', de: 'Server' } }],
  tiles: [{ tile: 'status', kind: 'status-list', label: { en: 'Servers', de: 'Server' }, data: null }],
  reachable: true,
  blocked: false,
}

describe('plugins', () => {
  it('picks texts by language', () => {
    expect(textIn({ en: 'A', de: 'B' }, 'de-DE')).toBe('B')
    expect(textIn({ en: 'A', de: 'B' }, 'fr')).toBe('A')
    expect(textIn({ nl: 'C' }, 'fr')).toBe('C')
    expect(textIn(null, 'de')).toBe('')
  })

  it('builds paths and routes', () => {
    expect(pluginPath('linux')).toBe('/x/linux')
    expect(pluginPath('linux', '/hosts/1')).toBe('/x/linux/hosts/1')
    expect(parseRoute('/x/linux/hosts/1?tab=log')).toEqual({ view: 'plugin', id: 'linux', rest: 'hosts/1?tab=log' })
    expect(parseRoute('/x/Bad').view).toBe('notfound')
    expect(activeNav({ view: 'plugin', id: 'linux' })).toBe('x:linux')
    expect(helpUrlForRoute('de', parseRoute('/m/plugins'))).toBe('/help/de/16-plugins.html')
    expect(helpUrlForRoute('en', parseRoute('/x/linux/hosts'))).toBe('/help/en/17-ferrumtix.html')
    expect(helpUrlForRoute('en', parseRoute('/x/docker'))).toBe('/help/en/16-plugins.html')
  })

  it('adds rail entries before the administration', () => {
    const e = railPluginEntries([linux], 'de')
    expect(e).toEqual([{ id: 'x:linux', icon: 'server', label: 'Server', path: '/x/linux', plugin: true }])
    const all = railEntries(['settings'], [], null, [linux], 'en')
    expect(all.map((x) => x.id).slice(-2)).toEqual(['x:linux', 'admin'])
    expect(railPluginEntries([{ ...linux, nav: [] }], 'en')).toEqual([])
  })

  it('reads plugin notifications', () => {
    const body = JSON.stringify({ title: { en: 'nas is down', de: 'nas ist nicht erreichbar' } })
    expect(pluginNoteText(body, 'de')).toEqual({ title: 'nas ist nicht erreichbar', body: '' })
    expect(pluginNoteText('nonsense', 'de').title).toBe('FerrumNix')
  })

  it('describes rights', () => {
    const r = rightsOf({ adminOnly: true, permissions: { secrets: [{ name: 'ssh', type: 'ssh-key' }], notify: true, outbound: ['home'] } })
    expect(r.map((x) => x.key)).toEqual(['plugins.right.adminOnly', 'plugins.right.homeNetwork', 'plugins.right.secret', 'plugins.right.notify', 'plugins.right.home'])
  })
})

describe('plugin tiles', () => {
  it('lists tiles of reachable, not blocked plugins', () => {
    const t = pluginTiles([linux, { ...linux, id: 'docker', blocked: true }], 'de')
    expect(t).toEqual([{ id: 'x:linux:status', icon: 'server', plugin: 'linux', tile: 'status', text: 'Server', href: '/x/linux' }])
    expect(availableTiles(true, [{ id: 'system' }], null, [linux]).some((x) => x.id === 'x:linux:status')).toBe(true)
    expect(isPluginTile('x:linux:status')).toBe(true)
    expect(isPluginTile('system')).toBe(false)
    // Je Gerät eine eigene Kachel mit dem Namen des Geräts und dem Weg zu seiner Seite.
    const dev = pluginTiles([{ ...linux, tiles: [{ plugin: 'linux', tile: 'server:nas.lan', kind: 'facts', label: { en: 'NAS' }, data: { title: 'NAS', link: 'hosts/nas.lan' } }] }], 'de')
    expect(dev).toEqual([{ id: 'x:linux:server:nas.lan', icon: 'server', plugin: 'linux', tile: 'server:nas.lan', text: 'NAS', href: '/x/linux/hosts/nas.lan' }])
    expect(isPluginTile('x:linux:server:nas.lan')).toBe(true)
    expect(isPluginTile('x:linux:server:')).toBe(false)
  })

  it('keeps hidden plugin tiles in the saved layout', () => {
    const avail = availableTiles(true, [{ id: 'system' }], null, [])
    const saved = [{ id: 'system', on: true }, { id: 'x:linux:status', on: true }]
    const out = keepHidden([{ id: 'system', on: true }], saved, avail, [], 0)
    expect(out.some((e) => e.id === 'x:linux:status')).toBe(true)
  })

  it('draws sparklines and states', () => {
    expect(sparkPath([1])).toBe('')
    expect(sparkPath([0, 50, 100], 100)).toBe('M0.00 30.00 L50.00 15.00 L100.00 0.00')
    expect(stateClass('error')).toBe('error')
    expect(stateClass('<b>')).toBe('')
  })
})

describe('pluginTitle', () => {
  it('nimmt den Eintrag der Navigation, sonst den Namen', () => {
    expect(pluginTitle({ id: 'linux', name: { en: 'FerrumTix' }, nav: [{ label: { en: 'Servers', de: 'Server' } }] }, 'de')).toBe('Server')
    expect(pluginTitle({ id: 'linux', name: { en: 'FerrumTix' }, nav: [] }, 'de')).toBe('FerrumTix')
    expect(pluginTitle({ id: 'x' }, 'de')).toBe('x')
    // Mit mehreren Einträgen benennen diese die Unterseiten, das Plugin heißt wie sein Name.
    const dl = { id: 'ferrumfix', name: { en: 'Downloads' }, nav: [{ path: '', label: { en: 'Active' } }, { path: 'done', label: { en: 'Finished' } }] }
    expect(pluginTitle(dl, 'de')).toBe('Downloads')
    expect(pluginSubNav(dl)).toHaveLength(2)
    expect(pluginSubNav({ nav: [{ path: '' }] })).toEqual([])
    expect(pluginTitle(null, 'de')).toBe('')
  })
})

describe('pluginNavEntry', () => {
  const nav = [{ path: '' }, { path: 'done' }, { path: 'hosters' }, { path: 'hosters/new' }]
  it('nimmt den längsten passenden Pfad', () => {
    expect(pluginNavEntry(nav, '')).toBe(nav[0])
    expect(pluginNavEntry(nav, 'add')).toBe(nav[0])
    expect(pluginNavEntry(nav, 'done')).toBe(nav[1])
    expect(pluginNavEntry(nav, 'donex')).toBe(nav[0])
    expect(pluginNavEntry(nav, 'hosters/new/1')).toBe(nav[3])
    expect(pluginNavEntry(nav, '/hosters/')).toBe(nav[2])
    expect(pluginNavEntry([{ path: 'a' }], 'b')).toBe(null)
  })
})
