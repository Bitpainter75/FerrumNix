import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { sections, sectionNeeds, sectionIcons, sectionOn, effectiveSections, blockedBy, toggleSection, routeSection, startPath, offlineKindSection } from './sections.js'
import { railEntries } from './appnav.js'
import { availableTiles } from './overview.js'
import { menuKeys } from './filemenu.js'
import { parseRoute } from './routes.js'
import de from './locales/de.js'
import en from './locales/en.js'

// Die Liste der Bereiche steht im Server in internal/auth/sections.go; beide müssen gleich sein.
function goSections() {
  const src = readFileSync(new URL('../../../internal/auth/sections.go', import.meta.url), 'utf8')
  const consts = Object.fromEntries([...src.matchAll(/(Section\w+)\s*=\s*"([a-z]+)"/g)].map((m) => [m[1], m[2]]))
  const list = /var Sections = \[\]string\{([^}]*)\}/s.exec(src)[1]
  const order = list.split(',').map((s) => s.trim()).filter(Boolean).map((n) => consts[n])
  const needs = {}
  for (const m of src.matchAll(/(Section\w+):\s*\{(Section\w+)\}/g)) needs[consts[m[1]]] = [consts[m[2]]]
  return { order, needs }
}

describe('sections', () => {
  it('match the server', () => {
    const go = goSections()
    expect(sections).toEqual(go.order)
    expect(sectionNeeds).toEqual(go.needs)
    for (const s of sections) {
      expect(sectionIcons[s]).toBeTruthy()
      expect(de['sections.name.' + s]).toBeTruthy()
      expect(en['sections.name.' + s]).toBeTruthy()
      expect(de['sections.hint.' + s]).toBeTruthy()
    }
  })

  it('computes dependencies', () => {
    expect(effectiveSections([])).toEqual(sections)
    const eff = effectiveSections(['files'])
    expect(eff).not.toContain('docs')
    expect(eff).not.toContain('wiki')
    expect(eff).not.toContain('books')
    expect(eff).toContain('music')
    expect(blockedBy(['files'], 'docs')).toBe('files')
    expect(blockedBy(['files'], 'music')).toBe('')
    expect(toggleSection(['mail'], 'files')).toEqual(['files', 'mail'])
    expect(toggleSection(['files', 'mail'], 'files')).toEqual(['mail'])
    expect(sectionOn(null, 'mail')).toBe(true)
    expect(sectionOn(['files'], 'mail')).toBe(false)
  })

  it('maps routes to sections', () => {
    const r = (p) => routeSection(parseRoute(p))
    expect(r('/')).toBe('files')
    expect(r('/m/files/docs')).toBe('docs')
    expect(r('/m/files/docs?inbox=2')).toBe('docs')
    expect(r('/m/files/trash')).toBe('files')
    expect(r('/overview')).toBe('overview')
    expect(r('/mail')).toBe('mail')
    expect(r('/m/vault')).toBe('vault')
    expect(r('/m/bookmarks')).toBe('bookmarks')
    expect(r('/m/settings')).toBe('')
    expect(r('/m/accounts/sections/3')).toBe('')
    expect(r('/account/appearance')).toBe('')
  })

  it('picks the start page', () => {
    const mods = ['mail', 'calendar', 'settings']
    const all = railEntries(mods, [], null)
    expect(startPath(all, null)).toBe('/')
    const noFiles = effectiveSections(['files'])
    expect(startPath(railEntries(mods, [], noFiles), noFiles)).toBe('/overview')
    const onlyCal = ['calendar']
    expect(startPath(railEntries(mods, [], onlyCal), onlyCal)).toBe('/calendar')
    // Nichts frei: Verwaltung für Administratoren, sonst keine Startseite.
    expect(startPath(railEntries(mods, [], []), [])).toBe('/m/settings')
    expect(startPath(railEntries(['mail'], [], []), [])).toBe('')
  })

  it('hides navigation, tiles and menu entries', () => {
    const mods = ['mail', 'calendar', 'music', 'bookmarks', 'vault', 'watch', 'contacts']
    const wikis = [{ id: 1, alias: 'W', site: null }]
    const ids = (en) => railEntries(mods, wikis, en).map((e) => e.id)
    expect(ids(null)).toEqual(['overview', 'files', 'docs', 'inbox', 'mail', 'calendar', 'contacts', 'wiki', 'books', 'photos', 'music', 'bookmarks', 'vault', 'watch'])
    expect(ids(effectiveSections(['files', 'mail', 'overview']))).toEqual(['calendar', 'contacts', 'music', 'bookmarks', 'vault', 'watch'])

    const tiles = (en) => availableTiles(false, [{ id: 'files' }, { id: 'mail' }, { id: 'calendar' }, { id: 'widgets' }], en).map((t) => t.id)
    expect(tiles(effectiveSections(['docs', 'calendar']))).not.toContain('inbox')
    expect(tiles(effectiveSections(['docs', 'calendar']))).not.toContain('calendar')
    expect(tiles(effectiveSections(['files']))).not.toContain('note')
    expect(tiles(effectiveSections(['files']))).toContain('weather')

    const keys = (en) => menuKeys({ isDir: false, isAudio: true, canWrite: true, tagEditable: true, sections: en })
    expect(keys(null)).toContain('play')
    expect(keys(null)).toContain('event')
    expect(keys(effectiveSections(['music', 'calendar']))).not.toContain('play')
    expect(keys(effectiveSections(['music', 'calendar']))).not.toContain('musicTags')
    expect(keys(effectiveSections(['music', 'calendar']))).not.toContain('event')
    expect(menuKeys({ isDir: true, canManage: true, wiki: 'mark', sections: effectiveSections(['wiki']) })).not.toContain('markWiki')
  })

  it('knows the section of offline entries', () => {
    expect(offlineKindSection('folder')).toBe('files')
    expect(offlineKindSection('view')).toBe('docs')
    expect(offlineKindSection('mail')).toBe('mail')
    expect(offlineKindSection('unknown')).toBe('')
  })
})
