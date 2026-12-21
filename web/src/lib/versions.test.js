import { describe, it, expect } from 'vitest'
import { CURRENT, versionsRoute, parseVersionsQuery, mayHaveVersions, pickSides, editableSide, versionLabel } from './versions.js'
import { parseRest } from './files.js'

describe('versions route', () => {
  it('round-trips area, path and sides', () => {
    const r = versionsRoute(3, 'Wiki/Seite eins.md', 12, CURRENT)
    expect(r.startsWith('/m/files/versions?')).toBe(true)
    expect(parseVersionsQuery(r.split('?')[1])).toEqual({ area: 3, path: 'Wiki/Seite eins.md', left: 12, right: CURRENT })
    expect(parseRest(r.slice('/m/files/'.length)).versions).toEqual({ area: 3, path: 'Wiki/Seite eins.md', left: 12, right: CURRENT })
  })

  it('leaves out missing sides and rejects bad queries', () => {
    expect(versionsRoute(1, 'a.md')).toBe('/m/files/versions?area=1&path=a.md')
    expect(parseVersionsQuery('area=1&path=a.md&left=x&right=-3')).toEqual({ area: 1, path: 'a.md', left: null, right: null })
    expect(parseVersionsQuery('area=0&path=a.md')).toBe(null)
    expect(parseVersionsQuery('area=1')).toBe(null)
    expect(parseRest('versions?area=1').versions).toBeUndefined()
  })
})

describe('mayHaveVersions', () => {
  it('knows text, office and diagrams', () => {
    for (const n of ['a.md', 'b.txt', 'c.json', 'd.docx', 'e.xlsx', 'f.odp', 'g.rtf', 'h.drawio', 'i.drawio.png']) expect(mayHaveVersions(n)).toBe(true)
    for (const n of ['a.jpg', 'b.pdf', 'c.mp3', '', null]) expect(mayHaveVersions(n)).toBe(false)
  })
})

describe('pickSides', () => {
  const vs = [{ id: 9 }, { id: 5 }]
  it('defaults to newest version against current', () => {
    expect(pickSides(vs, null, null)).toEqual({ left: 9, right: CURRENT })
    expect(pickSides([], null, null)).toEqual({ left: CURRENT, right: CURRENT })
  })
  it('keeps valid choices and replaces unknown ones', () => {
    expect(pickSides(vs, 5, 9)).toEqual({ left: 5, right: 9 })
    expect(pickSides(vs, 77, CURRENT)).toEqual({ left: 9, right: CURRENT })
    expect(pickSides(vs, 5, 77)).toEqual({ left: 5, right: CURRENT })
    expect(pickSides(vs, CURRENT, 5)).toEqual({ left: CURRENT, right: 5 })
  })
})

describe('editableSide', () => {
  it('only the current state of a text file with write right', () => {
    expect(editableSide('text', 5, CURRENT, true)).toBe('right')
    expect(editableSide('text', CURRENT, 5, true)).toBe('left')
    expect(editableSide('text', 5, 9, true)).toBe('')
    expect(editableSide('text', CURRENT, CURRENT, true)).toBe('')
    expect(editableSide('text', 5, CURRENT, false)).toBe('')
    expect(editableSide('office', 5, CURRENT, true)).toBe('')
  })
})

describe('versionLabel', () => {
  const fmt = { time: (s) => 'T' + s, bytes: (n) => n + ' B', note: (k) => 'N:' + k, unknown: '?', current: 'jetzt' }
  it('names time, author, size and note', () => {
    expect(versionLabel({ createdAt: 1, author: 'anna', size: 3, note: 'restored' }, fmt)).toBe('T1 · anna · 3 B · N:restored')
    expect(versionLabel({ createdAt: 1, author: '', size: 3, note: '' }, fmt)).toBe('T1 · ? · 3 B')
    expect(versionLabel(CURRENT, fmt)).toBe('jetzt')
  })
})
