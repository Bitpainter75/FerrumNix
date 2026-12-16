import { describe, it, expect } from 'vitest'
import { activeNav, barActive, bottomChoice, bottomTabs, logoPath, moveBottomEntry, moveNavEntry, normalizeNavLayout, orderRail, railEntries, railActive, showNavEntry, toggleBottomEntry, visibleRail } from './appnav.js'
import { moreCount } from './navseen.js'
import { startPath } from './sections.js'
import { parseRoute } from './routes.js'

describe('activeNav', () => {
  it('maps routes to entries', () => {
    expect(activeNav(parseRoute('/'))).toBe('files')
    expect(activeNav(parseRoute('/m/files/docs'))).toBe('docs')
    expect(activeNav(parseRoute('/m/files/docs?inbox=3'))).toBe('docs:inbox:3')
    expect(activeNav(parseRoute('/m/files/docs?view=5'))).toBe('docs:view:5')
    expect(activeNav(parseRoute('/m/files/docs?tag=2'))).toBe('docs')
    expect(activeNav(parseRoute('/m/files/1/Fotos'))).toBe('files')
    expect(activeNav(parseRoute('/overview'))).toBe('overview')
    expect(activeNav(parseRoute('/mail?account=1'))).toBe('mail')
    expect(activeNav(parseRoute('/calendar'))).toBe('calendar')
    expect(activeNav(parseRoute('/wiki/4/Seite'))).toBe('wiki:4')
    expect(activeNav(parseRoute('/m/bookmarks/folder/2'))).toBe('bookmarks')
    expect(activeNav(parseRoute('/m/watch/7'))).toBe('watch')
    expect(activeNav(parseRoute('/m/backup/plans'))).toBe('backup')
    expect(activeNav(parseRoute('/account/devices'))).toBe('account')
    expect(activeNav(parseRoute('/mail/accounts'))).toBe('mail')
    expect(activeNav(parseRoute('/contacts/books'))).toBe('contacts')
    expect(activeNav(null)).toBe('')
  })
})

describe('railEntries', () => {
  it('lists the sections with module checks and badges', () => {
    const r = railEntries(['mail', 'music', 'backup', 'settings'], [{ id: 3, alias: 'Doku', site: null }])
    // Backup steht über den Einstellungen (Patrick, 2026-12-11).
    expect(r.map((e) => e.id)).toEqual(['overview', 'files', 'docs', 'inbox', 'mail', 'wiki', 'books', 'photos', 'music', 'backup', 'admin'])
    expect(r.find((e) => e.id === 'backup')).toMatchObject({ icon: 'backup', path: '/m/backup' })
    expect(r.filter((e) => e.badge).map((e) => e.badge)).toEqual(['docs', 'docs', 'mail'])
    expect(r.find((e) => e.id === 'wiki').menu).toHaveLength(1)
  })

  it('leaves out wikis without any and modules while unknown', () => {
    expect(railEntries(null, []).map((e) => e.id)).toEqual(['overview', 'files', 'docs', 'inbox'])
  })

  it('maps the active entry', () => {
    expect(railActive('docs:inbox:4')).toBe('docs')
    expect(railActive('wiki:2')).toBe('wiki')
    expect(railActive('mail')).toBe('mail')
    expect(railActive('backup')).toBe('backup')
    // Bereiche liegt unter Einstellungen, auch über die frühere Adresse in der Ablage.
    expect(railActive(activeNav(parseRoute('/m/areas')))).toBe('admin')
    expect(railActive(activeNav(parseRoute('/m/files/areas')))).toBe('admin')
    expect(railActive(activeNav(parseRoute('/m/files/trash?area=2')))).toBe('files')
    expect(railActive('accounts')).toBe('admin')
    expect(railActive(activeNav(parseRoute('/m/deploy?area=1&path=x')))).toBe('admin')
    expect(railActive('')).toBe('')
  })
})

describe('nav layout', () => {
  const mods = ['mail', 'calendar', 'music', 'watch', 'settings']
  const all = railEntries(mods, [], null)
  const ids = (list) => list.map((e) => e.id)

  it('keeps the default without a layout', () => {
    expect(ids(orderRail(all, normalizeNavLayout(null)))).toEqual(ids(all))
    expect(ids(visibleRail(all, null))).toEqual(ids(all).filter((x) => x !== 'inbox'))
  })

  it('orders by the layout, keeps the overview first and settings last', () => {
    const l = { order: ['mail', 'files', 'overview', 'docs', 'calendar', 'books', 'music', 'watch'], hidden: [] }
    expect(ids(orderRail(all, l))).toEqual(['overview', 'mail', 'files', 'docs', 'inbox', 'calendar', 'books', 'photos', 'music', 'watch', 'admin'])
    // Auch wenn order die Einstellungen nennt, bleiben sie zuletzt.
    expect(ids(orderRail(all, { order: ['admin', 'watch', 'overview'] })).at(-1)).toBe('admin')
    expect(ids(orderRail(all, { order: ['admin', 'watch', 'overview'] }))[0]).toBe('overview')
  })

  it('shows the next entry on top when the overview is hidden', () => {
    const l = { order: ['mail', 'overview', 'files'], hidden: ['overview'] }
    expect(ids(visibleRail(all, l))[0]).toBe('mail')
  })

  it('keeps settings visible even when hidden', () => {
    expect(ids(visibleRail(all, { hidden: ['admin'] })).at(-1)).toBe('admin')
  })

  it('puts entries missing from order at their default place', () => {
    // docs und calendar fehlen (etwa neu eingeschaltet): hinter ihren Vorgänger der Vorgabe.
    const l = { order: ['watch', 'music', 'books', 'mail', 'files', 'overview'], hidden: [] }
    expect(ids(orderRail(all, l))).toEqual(['overview', 'watch', 'music', 'books', 'photos', 'mail', 'calendar', 'files', 'docs', 'inbox', 'admin'])
    // Ohne Vorgänger an den Anfang, in der Reihenfolge der Vorgabe.
    expect(ids(orderRail(all, { order: ['watch'] }))).toEqual(['overview', 'files', 'docs', 'inbox', 'mail', 'calendar', 'books', 'photos', 'music', 'watch', 'admin'])
    // Unbekannte und nicht verfügbare Kennungen stören nicht.
    expect(ids(orderRail(all, { order: ['vault', 'x', 'mail'] }))[0]).toBe('overview')
  })

  it('hides entries but never all of them', () => {
    const l = { order: [], hidden: ['files', 'watch', 'admin'] }
    expect(ids(visibleRail(all, l))).toEqual(['overview', 'docs', 'mail', 'calendar', 'books', 'photos', 'music', 'admin'])
    const allHidden = { order: [], hidden: ids(all) }
    expect(ids(visibleRail(all, allHidden))).toEqual(ids(all).filter((x) => x !== 'inbox'))
  })

  it('takes the first four visible for the bottom bar', () => {
    const l = { order: ['music', 'mail', 'overview', 'files', 'docs', 'calendar', 'books', 'watch'], hidden: ['overview'] }
    expect(ids(bottomTabs(all, l))).toEqual(['music', 'mail', 'files', 'docs'])
    expect(ids(bottomTabs(all, { ...l, hidden: [] }))).toEqual(['overview', 'music', 'mail', 'files'])
    expect(ids(bottomTabs(railEntries(['settings'], [], ['overview']), null))).toEqual(['overview'])
  })

  it('starts at the next visible entry when files is hidden', () => {
    expect(startPath(visibleRail(all, { hidden: ['files'] }), null)).toBe('/overview')
    expect(startPath(visibleRail(all, { order: ['calendar', 'overview', 'files'], hidden: ['files'] }), null)).toBe('/overview')
    expect(startPath(visibleRail(all, { order: ['calendar', 'overview', 'files'], hidden: ['files', 'overview'] }), null)).toBe('/calendar')
    expect(startPath(visibleRail(all, { order: ['mail', 'overview', 'files', 'docs'], hidden: ['files', 'overview'] }), null)).toBe('/mail')
  })

  it('moves entries', () => {
    expect(moveNavEntry(['a', 'b', 'c'], 'c', 0)).toEqual(['c', 'a', 'b'])
    expect(moveNavEntry(['a', 'b', 'c'], 'a', 9)).toEqual(['b', 'c', 'a'])
    expect(moveNavEntry(['a', 'b', 'c'], 'x', 0)).toEqual(['a', 'b', 'c'])
  })

  it('never moves the overview or settings and nothing past them', () => {
    // Backup und Einstellungen bleiben unten, nichts kommt dahinter.
    expect(moveNavEntry(['overview', 'files', 'mail', 'backup', 'admin'], 'files', 9)).toEqual(['overview', 'mail', 'files', 'backup', 'admin'])
    expect(moveNavEntry(['overview', 'files', 'backup', 'admin'], 'backup', 0)).toEqual(['overview', 'files', 'backup', 'admin'])
    const list = ['overview', 'files', 'mail', 'admin']
    expect(moveNavEntry(list, 'overview', 2)).toEqual(list)
    expect(moveNavEntry(list, 'admin', 0)).toEqual(list)
    expect(moveNavEntry(list, 'mail', 0)).toEqual(['overview', 'mail', 'files', 'admin'])
    expect(moveNavEntry(list, 'files', 9)).toEqual(['overview', 'mail', 'files', 'admin'])
  })

  it('normalizes server answers', () => {
    expect(normalizeNavLayout({ order: ['a', 'a', 3], hidden: 'x' })).toEqual({ order: ['a'], hidden: [], bottom: [], inbox: false })
    expect(normalizeNavLayout({ order: [], hidden: [], bottom: ['mail', 'mail', 1] }).bottom).toEqual(['mail'])
  })
})

describe('logoPath', () => {
  const e = (id, path) => ({ id, path })
  it('überspringt Übersicht und Einstellungen', () => {
    expect(logoPath([e('overview', '/overview'), e('mail', '/mail'), e('files', '/')])).toBe('/mail')
  })
  it('nimmt den ersten Eintrag, wenn die Übersicht nicht oben steht', () => {
    expect(logoPath([e('files', '/'), e('overview', '/overview')])).toBe('/')
  })
  it('fällt ohne passenden Eintrag auf die Startseite zurück', () => {
    expect(logoPath([e('overview', '/overview'), e('admin', '/m/settings')], '/overview')).toBe('/overview')
  })
})

describe('bottom bar', () => {
  const mods = ['mail', 'calendar', 'music', 'watch', 'settings']
  const all = railEntries(mods, [], null)
  const ids = (list) => list.map((e) => e.id)

  it('uses an own choice for the bottom bar, whatever the main menu does', () => {
    const l = { order: ['mail', 'files'], hidden: ['watch', 'overview'], bottom: ['watch', 'music', 'overview'] }
    expect(ids(bottomTabs(all, l))).toEqual(['watch', 'music', 'overview'])
    // Hauptmenü, Logo und Startseite bleiben, wie sie ohne die Auswahl wären.
    const menu = { ...l, bottom: [] }
    expect(visibleRail(all, l)).toEqual(visibleRail(all, menu))
    expect(logoPath(visibleRail(all, l))).toBe(logoPath(visibleRail(all, menu)))
    expect(startPath(visibleRail(all, l), null)).toBe(startPath(visibleRail(all, menu), null))
  })

  it('drops missing entries from the bottom bar without filling up', () => {
    const l = { order: [], hidden: [], bottom: ['vault', 'x:linux', 'mail', 'wiki'] }
    expect(ids(bottomTabs(all, l))).toEqual(['mail'])
    // Bleibt nichts, gilt das Hauptmenü; die feste Verwaltung zählt nie.
    expect(ids(bottomTabs(all, { ...l, bottom: ['vault'] }))).toEqual(['overview', 'files', 'docs', 'mail'])
    expect(ids(bottomTabs(all, { ...l, bottom: ['admin'] }))).toEqual(['overview', 'files', 'docs', 'mail'])
    expect(bottomChoice(all, null)).toEqual([])
    const withWiki = railEntries(mods, [{ id: 3, alias: 'W' }], null, [{ id: 'linux', name: 'Linux', nav: [{ label: { en: 'Linux' } }] }])
    expect(ids(bottomTabs(withWiki, l))).toEqual(['x:linux', 'mail', 'wiki'])
  })

  it('counts at "More" only what the drawer shows and the bottom bar does not', () => {
    const l = { order: [], hidden: ['watch'], bottom: ['mail', 'files'] }
    const fresh = { docs: 2, mail: 5, watch: 7 }
    expect(moreCount(visibleRail(all, l), bottomTabs(all, l), fresh, '')).toBe(2)
  })

  it('adds and removes bottom entries between one and four', () => {
    const have = ids(all)
    expect(toggleBottomEntry(['mail'], 'overview', have)).toEqual(['mail', 'overview'])
    expect(toggleBottomEntry(['mail', 'overview'], 'mail', have)).toEqual(['overview'])
    expect(toggleBottomEntry(['mail'], 'mail', have)).toEqual(['mail'])
    expect(toggleBottomEntry(['mail', 'docs', 'files', 'music'], 'watch', have)).toEqual(['mail', 'docs', 'files', 'music'])
    // Fehlendes bleibt gespeichert, zählt nicht und weicht erst, wenn der Platz gebraucht wird.
    expect(toggleBottomEntry(['vault', 'mail'], 'mail', have)).toEqual(['vault', 'mail'])
    expect(toggleBottomEntry(['vault', 'mail'], 'docs', have)).toEqual(['vault', 'mail', 'docs'])
    expect(toggleBottomEntry(['vault', 'mail', 'x:a', 'docs'], 'files', have)).toEqual(['vault', 'mail', 'docs', 'files'])
  })

  it('moves bottom entries freely, the overview too', () => {
    const have = ids(all)
    expect(moveBottomEntry(['mail', 'overview', 'docs'], 'overview', 2, have)).toEqual(['mail', 'docs', 'overview'])
    expect(moveBottomEntry(['mail', 'overview', 'docs'], 'docs', -1, have)).toEqual(['docs', 'mail', 'overview'])
    expect(moveBottomEntry(['mail', 'vault', 'docs'], 'docs', 0, have)).toEqual(['docs', 'vault', 'mail'])
    expect(moveBottomEntry(['mail', 'vault'], 'vault', 0, have)).toEqual(['mail', 'vault'])
  })
})

describe('inbox entry', () => {
  const all = railEntries(['mail', 'calendar', 'music', 'watch', 'settings'], [], null)
  const ids = (list) => list.map((e) => e.id)
  const off = { order: ['overview', 'mail', 'files', 'docs'], hidden: ['watch'], bottom: [] }

  it('is off unless switched on, also with an own layout', () => {
    for (const l of [null, normalizeNavLayout(null), normalizeNavLayout(off)]) {
      expect(ids(visibleRail(all, l))).not.toContain('inbox')
      expect(ids(bottomTabs(all, l))).not.toContain('inbox')
    }
    // Auch wenn sonst alles ausgeblendet ist.
    expect(ids(visibleRail(all, { hidden: ids(all) }))).not.toContain('inbox')
    expect(ids(railEntries(['mail'], [], ['files', 'mail']))).not.toContain('inbox')
  })

  it('comes right after documents and can move', () => {
    const l = { ...off, inbox: true }
    const shown = ids(visibleRail(all, l))
    expect(shown.indexOf('inbox')).toBe(shown.indexOf('docs') + 1)
    expect(ids(visibleRail(all, { order: ['inbox', 'files'], hidden: [], inbox: true })).slice(0, 2)).toEqual(['overview', 'inbox'])
    expect(logoPath(visibleRail(all, { inbox: true }))).toBe('/')
    expect(startPath(visibleRail(all, { inbox: true }), null)).toBe('/')
  })

  it('can be in the bottom bar without being in the main menu', () => {
    expect(ids(bottomTabs(all, { ...off, bottom: ['inbox', 'mail'] }))).toEqual(['inbox', 'mail'])
  })

  it('is active in an inbox only where the bar shows it', () => {
    const on = visibleRail(all, { inbox: true })
    const without = visibleRail(all, null)
    for (const path of ['/m/files/docs?inbox=3', '/m/files/docs?inbox=mine']) {
      const a = activeNav(parseRoute(path))
      expect([barActive(a, on), barActive(a, without)]).toEqual(['inbox', 'docs'])
    }
    expect(barActive(activeNav(parseRoute('/m/files/docs')), on)).toBe('docs')
    expect(barActive(activeNav(parseRoute('/m/files/docs?view=3')), on)).toBe('docs')
    expect(barActive('mail', on)).toBe('mail')
    expect(barActive('', on)).toBe('')
  })

  it('switches with its own setting', () => {
    expect(showNavEntry('inbox', true, off, ['a'])).toEqual({ inbox: true })
    expect(showNavEntry('inbox', false, off, ['a'])).toEqual({ inbox: false })
    expect(showNavEntry('mail', false, off, ['a'])).toEqual({ order: ['a'], hidden: ['watch', 'mail'] })
    expect(showNavEntry('watch', true, off, ['a'])).toEqual({ order: ['a'], hidden: [] })
  })
})
