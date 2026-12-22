import { describe, it, expect, vi } from 'vitest'
import {
  bookmarksQuery,
  bookmarksPath,
  refreshedValue,
  parseBookmarksRest,
  sharedFromParams,
  urlFromText,
  isHttpUrl,
  hostOf,
  linkHref,
  floccusSetup,
  initialOf,
  buildTree,
  isInside,
  subtreeStats,
  folderOptions,
  folderPath,
  splitTags,
  addTag,
  tagSuggestions,
  bookmarkletCode,
  importFile,
  iconUrl,
  folderChain,
  childFolders,
  initialOpen,
} from './bookmarks.js'

const folders = [
  { id: 1, name: 'Reisen', parentId: 0, position: 0, count: 2 },
  { id: 2, name: '2026', parentId: 1, position: 0, count: 3 },
  { id: 3, name: 'arbeit', parentId: 0, position: 0, count: 1 },
  { id: 4, name: 'Italien', parentId: 2, position: 0, count: 4 },
  { id: 5, name: 'Waise', parentId: 99, position: 0, count: 0 },
]

describe('query and paths', () => {
  it('builds the list query', () => {
    expect(bookmarksQuery({})).toBe('sort=created&order=desc&limit=100')
    const q = new URLSearchParams(bookmarksQuery({ folder: 0, tags: ['a', 'b c'], q: ' rezept ', sort: 'title', offset: 100 }))
    expect(q.get('folder')).toBe('0')
    expect(q.getAll('tag')).toEqual(['a', 'b c'])
    expect(q.get('q')).toBe('rezept')
    expect(q.get('order')).toBe('asc')
    expect(q.get('offset')).toBe('100')
    expect(new URLSearchParams(bookmarksQuery({ sort: 'quatsch' })).get('sort')).toBe('created')
  })

  it('maps folders to paths and back', () => {
    expect(bookmarksPath()).toBe('/m/bookmarks')
    expect(bookmarksPath(0)).toBe('/m/bookmarks/unfiled')
    expect(bookmarksPath(7)).toBe('/m/bookmarks/folder/7')
    expect(parseBookmarksRest('')).toEqual({ view: 'list', folder: null })
    expect(parseBookmarksRest('unfiled')).toEqual({ view: 'list', folder: 0 })
    expect(parseBookmarksRest('folder/7')).toEqual({ view: 'list', folder: 7 })
    expect(parseBookmarksRest('folder/x')).toEqual({ view: 'list', folder: null })
    expect(parseBookmarksRest('import')).toEqual({ view: 'import', folder: null })
    expect(parseBookmarksRest('floccus')).toEqual({ view: 'floccus', folder: null })
    expect(parseBookmarksRest('bookmarklet')).toEqual({ view: 'bookmarklet', folder: null })
    expect(parseBookmarksRest('floccus/x')).toEqual({ view: 'list', folder: null })
    const n = parseBookmarksRest('new?url=https%3A%2F%2Fa.de%2F&title=A&popup=1')
    expect(n.view).toBe('new')
    expect(n.shared).toEqual({ url: 'https://a.de/', title: 'A', popup: true })
  })
})

describe('shared text', () => {
  it('takes the url parameter first', () => {
    const p = new URLSearchParams({ url: 'https://example.org/x', text: 'https://other.org', title: 'T' })
    expect(sharedFromParams(p)).toEqual({ url: 'https://example.org/x', title: 'T', popup: false })
  })

  it('finds the address in the text like Android shares it', () => {
    const p = new URLSearchParams({ text: 'Schau mal: https://example.org/a?b=1#c. Toll!', title: 'Artikel' })
    expect(sharedFromParams(p).url).toBe('https://example.org/a?b=1#c')
  })

  it('drops a title that only repeats the address', () => {
    const p = new URLSearchParams({ url: 'https://a.de/', title: 'https://a.de/' })
    expect(sharedFromParams(p).title).toBe('')
  })

  it('strips trailing punctuation but keeps balanced brackets', () => {
    expect(urlFromText('(siehe https://de.wikipedia.org/wiki/Rom_(Stadt))')).toBe('https://de.wikipedia.org/wiki/Rom_(Stadt)')
    expect(urlFromText('Link: http://a.de/x).')).toBe('http://a.de/x')
    expect(urlFromText('nichts hier')).toBe('')
    expect(urlFromText('javascript:alert(1) ftp://a.de')).toBe('')
  })

  it('accepts only http and https', () => {
    expect(isHttpUrl('https://a.de')).toBe(true)
    expect(isHttpUrl('javascript:alert(1)')).toBe(false)
    expect(isHttpUrl('a.de')).toBe(false)
  })
})

describe('host and initial', () => {
  it('shows the host without www', () => {
    expect(hostOf('https://www.Example.org/a')).toBe('example.org')
    expect(hostOf('http://192.168.1.5:5000/')).toBe('192.168.1.5')
    expect(hostOf('kaputt')).toBe('kaputt')
    expect(hostOf('javascript:alert(1)')).toBe('javascript')
  })

  it('picks a letter or digit for the placeholder', () => {
    expect(initialOf('https://www.heise.de')).toBe('H')
    expect(initialOf('http://192.168.1.1')).toBe('1')
    expect(initialOf('https://-zeit.de')).toBe('Z')
    expect(initialOf('')).toBe('?')
  })
})

describe('folder tree', () => {
  it('builds a sorted tree and keeps orphans at the top', () => {
    const tree = buildTree(folders)
    expect(tree.map((n) => n.name)).toEqual(['arbeit', 'Reisen', 'Waise'])
    const reisen = tree.find((n) => n.id === 1)
    expect(reisen.children.map((n) => n.name)).toEqual(['2026'])
    expect(reisen.children[0].children.map((n) => n.name)).toEqual(['Italien'])
  })

  it('survives a cycle', () => {
    const tree = buildTree([
      { id: 1, name: 'a', parentId: 2 },
      { id: 2, name: 'b', parentId: 1 },
    ])
    const count = (list) => list.reduce((n, x) => n + 1 + count(x.children), 0)
    expect(count(tree)).toBe(2)
  })

  it('knows what lies inside', () => {
    expect(isInside(folders, 4, 1)).toBe(true)
    expect(isInside(folders, 1, 1)).toBe(true)
    expect(isInside(folders, 3, 1)).toBe(false)
  })

  it('counts what a delete takes along', () => {
    expect(subtreeStats(folders, 1)).toEqual({ folders: 2, bookmarks: 9 })
    expect(subtreeStats(folders, 3)).toEqual({ folders: 0, bookmarks: 1 })
  })

  it('lists options with depth and paths', () => {
    expect(folderOptions(folders).map((o) => `${o.depth}:${o.name}`)).toEqual(['0:arbeit', '0:Reisen', '1:2026', '2:Italien', '0:Waise'])
    expect(folderPath(folders, 4)).toEqual(['Reisen', '2026', 'Italien'])
  })
})

describe('tags', () => {
  it('splits the input at commas and keeps the rest', () => {
    expect(splitTags('rezept, Kochen ,  rez')).toEqual({ tags: ['rezept', 'Kochen'], rest: 'rez' })
    expect(splitTags('a,,A,b,', [])).toEqual({ tags: ['a', 'b'], rest: '' })
    expect(splitTags('neu, alt,', ['ALT'])).toEqual({ tags: ['neu'], rest: '' })
  })

  it('adds a tag only once', () => {
    expect(addTag(['Rezept'], 'rezept')).toEqual(['Rezept'])
    expect(addTag(['a'], '  b  c ')).toEqual(['a', 'b c'])
    expect(addTag(['a'], ' ')).toEqual(['a'])
  })

  it('suggests matching tags, prefix first', () => {
    const all = [
      { name: 'Backen', count: 1 },
      { name: 'Kochen', count: 5 },
      { name: 'kochbuch', count: 2 },
      { name: 'Reise', count: 9 },
    ]
    expect(tagSuggestions(all, 'ko', []).map((t) => t.name)).toEqual(['Kochen', 'kochbuch'])
    expect(tagSuggestions(all, 'en', ['kochen']).map((t) => t.name)).toEqual(['Backen'])
    expect(tagSuggestions(all, '', [], 2).map((t) => t.name)).toEqual(['Reise', 'Kochen'])
  })
})

describe('bookmarklet', () => {
  it('opens the new page with the current address', () => {
    const code = bookmarkletCode('https://nix.example.org/')
    expect(code.startsWith('javascript:')).toBe(true)
    expect(code).toContain('"https://nix.example.org/m/bookmarks/new?popup=1&url="')
    // Der Code muss im Browser laufen: ohne "javascript:" auswerten und das geöffnete Ziel prüfen.
    const open = vi.fn()
    const fn = new Function('location', 'document', 'window', 'encodeURIComponent', code.slice('javascript:'.length))
    fn({ href: 'https://a.de/x?y=1' }, { title: 'A & B' }, { open }, encodeURIComponent)
    expect(open).toHaveBeenCalledOnce()
    expect(open.mock.calls[0][0]).toBe('https://nix.example.org/m/bookmarks/new?popup=1&url=https%3A%2F%2Fa.de%2Fx%3Fy%3D1&title=A%20%26%20B')
  })

  it('escapes the origin as a string', () => {
    expect(bookmarkletCode('https://a.de/"+alert(1)+"')).toContain('\\"+alert(1)+\\"')
  })
})

describe('api helpers', () => {
  it('sends imports as multipart with the CSRF header', async () => {
    const fetchImpl = vi.fn(async () => ({ ok: true, json: async () => ({ folders: 2, bookmarks: 10, skipped: 1 }) }))
    const res = await importFile(new Blob(['<html>']), 5, fetchImpl)
    expect(res.bookmarks).toBe(10)
    const [url, init] = fetchImpl.mock.calls[0]
    expect(url).toBe('/api/m/bookmarks/import?folder=5')
    expect(init.headers['X-FerrumNix']).toBe('1')
    expect(init.body).toBeInstanceOf(FormData)
  })

  it('reports import errors with their code', async () => {
    const fetchImpl = vi.fn(async () => ({ ok: false, status: 413, json: async () => ({ error: 'file_too_large' }) }))
    await expect(importFile(new Blob(['x']), null, fetchImpl)).rejects.toMatchObject({ status: 413, code: 'file_too_large' })
  })

  it('versions the icon address', () => {
    expect(iconUrl({ id: 3, fetchedAt: 99 })).toBe('/api/m/bookmarks/bookmarks/3/icon?v=99')
  })
})

describe('Ordnerhierarchie', () => {
  const folders = [
    { id: 1, parentId: 0, name: 'Import' },
    { id: 2, parentId: 1, name: 'Lesezeichenleiste' },
    { id: 3, parentId: 2, name: 'Software' },
    { id: 4, parentId: 2, name: 'Musik' },
    { id: 5, parentId: 3, name: 'Linux' },
    { id: 6, parentId: 0, name: 'Leer' },
  ]
  it('liefert Brotkrumen und Unterordner', () => {
    expect(folderChain(folders, 5).map((c) => c.name)).toEqual(['Import', 'Lesezeichenleiste', 'Software', 'Linux'])
    expect(childFolders(folders, 2).map((f) => f.name)).toEqual(['Musik', 'Software'])
    expect(childFolders(folders, 0).map((f) => f.id)).toEqual([1, 6])
  })
  it('öffnet die oberen Ebenen bis zur ersten Verzweigung', () => {
    expect(initialOpen(folders)).toEqual([1, 2])
  })
})

describe('Abgleich mit Floccus', () => {
  it('macht nur http und https anklickbar', () => {
    expect(linkHref('https://a.de/')).toBe('https://a.de/')
    expect(linkHref('http://nas.local:5000/')).toBe('http://nas.local:5000/')
    expect(linkHref('javascript:alert(1)')).toBeUndefined()
    expect(linkHref('ftp://files.example/')).toBeUndefined()
    expect(linkHref('')).toBeUndefined()
  })
  it('nennt Adresse und Ordner für Floccus', () => {
    expect(floccusSetup('https://nix.example/')).toEqual({ url: 'https://nix.example/linkwarden', folder: 'Floccus', secure: true })
    expect(floccusSetup('http://192.168.1.5:8080').secure).toBe(false)
  })
})

describe('refreshedValue', () => {
  it('replaces only what was not edited', () => {
    expect(refreshedValue('Alt', 'Alt', 'Neu')).toBe('Neu')
    expect(refreshedValue('', '', 'Neu')).toBe('Neu')
    expect(refreshedValue('Mein Titel', 'Alt', 'Neu')).toBe('Mein Titel')
  })
})
