import { describe, it, expect } from 'vitest'
import { activeNav, bottomTabs, logoPath, moveNavEntry, normalizeNavLayout, orderRail, railEntries, railActive, visibleRail } from './appnav.js'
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
    expect(r.map((e) => e.id)).toEqual(['overview', 'files', 'docs', 'mail', 'wiki', 'books', 'photos', 'music', 'backup', 'admin'])
    expect(r.find((e) => e.id === 'backup')).toMatchObject({ icon: 'backup', path: '/m/backup' })
    expect(r.filter((e) => e.badge).map((e) => e.badge)).toEqual(['docs', 'mail'])
    expect(r.find((e) => e.id === 'wiki').menu).toHaveLength(1)
  })

  it('leaves out wikis without any and modules while unknown', () => {
    expect(railEntries(null, []).map((e) => e.id)).toEqual(['overview', 'files', 'docs'])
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
    expect(ids(visibleRail(all, null))).toEqual(ids(all))
  })

  it('orders by the layout, keeps the overview first and settings last', () => {
    const l = { order: ['mail', 'files', 'overview', 'docs', 'calendar', 'books', 'music', 'watch'], hidden: [] }
    expect(ids(orderRail(all, l))).toEqual(['overview', 'mail', 'files', 'docs', 'calendar', 'books', 'photos', 'music', 'watch', 'admin'])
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
    expect(ids(orderRail(all, l))).toEqual(['overview', 'watch', 'music', 'books', 'photos', 'mail', 'calendar', 'files', 'docs', 'admin'])
    // Ohne Vorgänger an den Anfang, in der Reihenfolge der Vorgabe.
    expect(ids(orderRail(all, { order: ['watch'] }))).toEqual(['overview', 'files', 'docs', 'mail', 'calendar', 'books', 'photos', 'music', 'watch', 'admin'])
    // Unbekannte und nicht verfügbare Kennungen stören nicht.
    expect(ids(orderRail(all, { order: ['vault', 'x', 'mail'] }))[0]).toBe('overview')
  })

  it('hides entries but never all of them', () => {
    const l = { order: [], hidden: ['files', 'watch', 'admin'] }
    expect(ids(visibleRail(all, l))).toEqual(['overview', 'docs', 'mail', 'calendar', 'books', 'photos', 'music', 'admin'])
    const allHidden = { order: [], hidden: ids(all) }
    expect(ids(visibleRail(all, allHidden))).toEqual(ids(all))
  })

  it('takes the first four visible for the bottom bar', () => {
    const l = { order: ['music', 'mail', 'overview', 'files', 'docs', 'calendar', 'books', 'watch'], hidden: ['overview'] }
    expect(ids(bottomTabs(visibleRail(all, l)))).toEqual(['music', 'mail', 'files', 'docs'])
    expect(ids(bottomTabs(visibleRail(all, { ...l, hidden: [] })))).toEqual(['overview', 'music', 'mail', 'files'])
    expect(ids(bottomTabs(visibleRail(railEntries(['settings'], [], ['overview']), null)))).toEqual(['overview'])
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
    expect(normalizeNavLayout({ order: ['a', 'a', 3], hidden: 'x' })).toEqual({ order: ['a'], hidden: [] })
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
