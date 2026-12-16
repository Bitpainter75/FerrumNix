import { describe, it, expect } from 'vitest'
import { insertAt, placeholderToken, layoutOf, docsPrefKey, docsSortDefault, tileWidth, storagePathName, placeholders, autoStoragePath, soleStoragePath, targetPreviewRequest, targetKey, targetDisplay, storagePathChoices, storagePathUses } from './storagepaths.js'

describe('storage paths', () => {
  it('inserts a placeholder at the selection', () => {
    expect(insertAt('Patrick/', 8, 8, placeholderToken('correspondent'))).toEqual({ text: 'Patrick/{{ correspondent }}', caret: 27 })
    expect(insertAt('a/XX/b', 2, 4, '{{ title }}').text).toBe('a/{{ title }}/b')
    expect(insertAt('abc', undefined, undefined, 'x').text).toBe('abcx')
  })

  it('knows the paperless placeholders', () => {
    expect(placeholders).toContain('created_year')
    expect(placeholders).toContain('tag_list')
  })

  it('picks the layout from the view, then the preference', () => {
    expect(layoutOf({ filter: { layout: 'tiles' } }, { view: 'list' })).toBe('tiles')
    expect(layoutOf(null, { view: 'grid' })).toBe('tiles')
    expect(layoutOf(null, null)).toBe('table')
    expect(layoutOf({ filter: {} }, { view: 'list' })).toBe('table')
  })

  it('has tile sizes and names', () => {
    expect(tileWidth('large')).toBeGreaterThan(tileWidth('small'))
    expect(tileWidth('quatsch')).toBe(tileWidth('medium'))
    expect(tileWidth('xlarge')).toBe(380)
    expect(tileWidth('xlarge')).toBeGreaterThan(tileWidth('large'))
    expect(storagePathName([{ id: 2, name: 'Rechnungen' }], 2)).toBe('Rechnungen')
    expect(storagePathName([], 2)).toBe('')
  })
})

describe('docsSortDefault', () => {
  it('starts an inbox with the newest arrivals and everything else by date', () => {
    expect(docsSortDefault(true)).toEqual({ view: 'list', sort: 'added', desc: true })
    expect(docsSortDefault(null).sort).toBe('date')
  })
})

describe('docsPrefKey', () => {
  it('trennt Eingänge von Alle Dokumente', () => {
    expect(docsPrefKey(null)).toBe('docs')
    expect(docsPrefKey(3)).toBe('docs:inbox')
  })
})

describe('autoStoragePath', () => {
  const data = {
    correspondents: [{ id: 1, storagePathId: 0 }, { id: 2, storagePathId: 12 }],
    tags: [{ id: 5, name: 'B', storagePathId: 15 }, { id: 6, name: 'A', storagePathId: 16 }, { id: 7, name: 'C' }],
    storagePaths: [{ id: 11, name: 'Eins' }, { id: 12, name: 'Zwei' }],
  }

  it('follows the order of the server', () => {
    expect(autoStoragePath({ storagePathId: 9, suggestion: { storagePathId: 8 } }, 2, [5], data)).toBe(9)
    expect(autoStoragePath({ suggestion: { storagePathId: 8 } }, 2, [5], data)).toBe(8)
    expect(autoStoragePath({}, 2, [5], data)).toBe(12)
    expect(autoStoragePath({}, 1, [5, 6, 7], data)).toBe(16)
  })

  it('puts the document type between correspondent and tags', () => {
    const withTypes = { ...data, types: [{ id: 3, storagePathId: 13 }, { id: 4, storagePathId: 0 }] }
    // Korrespondent geht vor
    expect(autoStoragePath({}, 2, [5], withTypes, 3)).toBe(12)
    // Typ vor Schlagwort
    expect(autoStoragePath({}, 1, [5], withTypes, 3)).toBe(13)
    // Typ ohne Speicherpfad: weiter zum Schlagwort
    expect(autoStoragePath({}, 1, [5], withTypes, 4)).toBe(15)
    // ohne Angabe gilt der Typ am Dokument, sonst der aus dem Vorschlag
    expect(autoStoragePath({ docTypeId: 3 }, 1, [5], withTypes)).toBe(13)
    expect(autoStoragePath({ suggestion: { docTypeId: 3 } }, 1, [], withTypes)).toBe(13)
    // ausdrücklich kein Typ (0) übersteuert den am Dokument
    expect(autoStoragePath({ docTypeId: 3 }, 1, [5], withTypes, 0)).toBe(15)
    // Dokument und Regel gehen weiter vor
    expect(autoStoragePath({ suggestion: { storagePathId: 8 } }, 1, [], withTypes, 3)).toBe(8)
  })

  it('is none with several storage paths and nothing else', () => {
    expect(autoStoragePath({}, 1, [7], data)).toBe(0)
    expect(autoStoragePath({}, 0, [], { ...data, storagePaths: [] })).toBe(0)
  })

  it('falls back to the only storage path', () => {
    const one = { ...data, storagePaths: [{ id: 11, name: 'Eins' }] }
    expect(autoStoragePath({}, 1, [7], one)).toBe(11)
    expect(autoStoragePath(null, 0, null, one)).toBe(11)
    // Vorher greifende Stufen gehen weiter vor.
    expect(autoStoragePath({}, 2, [], one)).toBe(12)
  })

  it('knows a sole storage path only for exactly one', () => {
    expect(soleStoragePath(undefined)).toBe(0)
    expect(soleStoragePath([])).toBe(0)
    expect(soleStoragePath([{ id: 3 }])).toBe(3)
    expect(soleStoragePath([{ id: 3 }, { id: 4 }])).toBe(0)
  })
})

describe('target preview', () => {
  it('builds the request from the card', () => {
    const doc = { id: 7, areaId: 2, path: 'Eingang/a.pdf' }
    expect(targetPreviewRequest(doc, { title: ' Brief ', correspondentId: 3, docTypeId: 0, date: '2026-01-02', tagIds: [5], storagePathId: '4' })).toEqual({
      docId: 7,
      storagePathId: 4,
      title: 'Brief',
      correspondentId: 3,
      docTypeId: 0,
      date: '2026-01-02',
      tagIds: [5],
    })
  })
  it('uses area and path without a number', () => {
    const r = targetPreviewRequest({ areaId: 2, path: 'Eingang/a.pdf' }, { storagePathId: 1 })
    expect(r).toMatchObject({ area: 2, path: 'Eingang/a.pdf', storagePathId: 1, title: '', correspondentId: 0, tagIds: [] })
    expect(r.docId).toBeUndefined()
  })
  it('has no request without a storage path', () => {
    expect(targetPreviewRequest({ id: 1 }, { storagePathId: 0 })).toBeNull()
    expect(targetPreviewRequest(null, { storagePathId: 1 })).toBeNull()
    expect(targetKey(null)).toBe('')
  })
  it('splits folder and file', () => {
    expect(targetDisplay('A/B/c.pdf')).toEqual({ dir: 'A/B', file: 'c.pdf' })
    expect(targetDisplay('c.pdf')).toEqual({ dir: '', file: 'c.pdf' })
    expect(targetDisplay('')).toEqual({ dir: '', file: '' })
  })
})

describe('storage path choices', () => {
  it('offers shared entries only shared storage paths', () => {
    const list = [{ id: 1, private: true }, { id: 2, private: false }]
    expect(storagePathChoices(list, true)).toEqual({ choices: [{ id: 2, private: false }], onlyPrivate: false })
    expect(storagePathChoices(list, false).choices.map((x) => x.id)).toEqual([1, 2])
    expect(storagePathChoices([{ id: 1, private: true }], true)).toEqual({ choices: [], onlyPrivate: true })
    expect(storagePathChoices([{ id: 1, private: true }], false).onlyPrivate).toBe(false)
    expect(storagePathChoices([], true).onlyPrivate).toBe(false)
    expect(storagePathChoices(undefined, true).choices).toEqual([])
  })

  it('lists what still uses a storage path', () => {
    expect(storagePathUses({ error: 'storage_path_in_use', correspondents: 2, tags: 0, grants: 1, documents: 0 })).toEqual([
      { kind: 'correspondents', n: 2 },
      { kind: 'grants', n: 1 },
    ])
    expect(storagePathUses(null)).toEqual([])
  })
})
