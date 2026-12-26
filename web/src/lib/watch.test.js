import { describe, it, expect } from 'vitest'
import {
  parseRepo,
  matchPattern,
  matchesAny,
  patternFromName,
  patternRegExp,
  splitPatterns,
  intervalText,
  intervalChoices,
  suggestName,
  parseWatchRest,
  filterWatches,
  watchBody,
  watchErrors,
  emptyWatch,
  watchForm,
  watchState,
  isHttpUrl,
} from './watch.js'

const t = (key, p) => key + (p ? ':' + JSON.stringify(p) : '')

describe('parseRepo', () => {
  it.each([
    ['owner/name', 'owner/name'],
    ['  owner/name  ', 'owner/name'],
    ['https://github.com/owner/name', 'owner/name'],
    ['https://github.com/owner/name/', 'owner/name'],
    ['https://github.com/owner/name/releases', 'owner/name'],
    ['https://github.com/owner/name/releases/tag/v1.2.3', 'owner/name'],
    ['http://www.github.com/owner/name.git', 'owner/name'],
    ['github.com/owner/name?tab=readme', 'owner/name'],
    ['git@github.com:owner/my.repo.git', 'owner/my.repo'],
    ['Some-Org/go_tool', 'Some-Org/go_tool'],
  ])('%s', (input, want) => {
    expect(parseRepo(input)).toBe(want)
  })

  it.each(['', 'owner', 'https://github.com/owner', 'own er/name', '-bad/name', 'owner/..', 'https://gitlab.com/owner/name'])(
    'rejects %s',
    (input) => {
      expect(parseRepo(input)).toBe('')
    },
  )
})

describe('matchPattern', () => {
  it.each([
    ['*linux-amd64*.tar.gz', 'tool_1.2_linux-amd64.tar.gz', true],
    ['*linux-amd64*.tar.gz', 'tool_1.2_linux-arm64.tar.gz', false],
    ['*LINUX*', 'tool-linux.zip', true],
    ['tool-?.zip', 'tool-1.zip', true],
    ['tool-?.zip', 'tool-12.zip', false],
    ['*.deb', 'a/b.deb', false],
    ['tool-[0-9].zip', 'tool-7.zip', true],
    ['tool-[^0-9].zip', 'tool-x.zip', true],
    ['tool-[^0-9].zip', 'tool-7.zip', false],
    ['a.b', 'axb', false],
    ['checksums.txt', 'checksums.txt', true],
  ])('%s against %s', (pattern, name, want) => {
    expect(matchPattern(pattern, name)).toBe(want)
  })

  it('rejects broken patterns', () => {
    expect(patternRegExp('tool-[abc')).toBeNull()
    expect(patternRegExp('tool\\')).toBeNull()
    expect(matchPattern('tool-[', 'tool-[')).toBe(false)
  })

  it('matches any of several patterns and ignores empty ones', () => {
    expect(matchesAny(['*.deb', '*.rpm'], 'x.rpm')).toBe(true)
    expect(matchesAny(['', '  '], 'x.rpm')).toBe(false)
    expect(matchesAny([], 'x')).toBe(false)
  })

  it('splits patterns from lines and commas without duplicates', () => {
    expect(splitPatterns('*.deb, *.rpm\n\n*.DEB\n  checksums.txt ')).toEqual(['*.deb', '*.rpm', 'checksums.txt'])
  })
})

describe('interval', () => {
  it('describes intervals', () => {
    expect(intervalText(15, t)).toBe('watch.every.minutes:{"n":15}')
    expect(intervalText(60, t)).toBe('watch.every.hour')
    expect(intervalText(360, t)).toBe('watch.every.hours:{"n":6}')
    expect(intervalText(1440, t)).toBe('watch.every.day')
    expect(intervalText(90, t)).toBe('watch.every.minutes:{"n":90}')
  })

  it('keeps an unusual stored interval among the choices', () => {
    expect(intervalChoices(360)).not.toContain(90)
    expect(intervalChoices(90)).toContain(90)
    expect(intervalChoices(90)[2]).toBe(60)
  })
})

describe('names and routes', () => {
  it('suggests a name', () => {
    expect(suggestName('release', 'https://github.com/owner/cool-tool/releases')).toBe('cool-tool')
    expect(suggestName('release', 'nonsense')).toBe('')
    expect(suggestName('page', 'https://www.example.org/shop?id=1')).toBe('example.org')
    expect(suggestName('page', 'kaputt')).toBe('')
  })

  it('parses the rest of the route', () => {
    expect(parseWatchRest('')).toEqual({ id: null })
    expect(parseWatchRest('12')).toEqual({ id: 12 })
    expect(parseWatchRest('12?x=1')).toEqual({ id: 12 })
    expect(parseWatchRest('0')).toEqual({ id: null })
    expect(parseWatchRest('abc')).toEqual({ id: null })
  })

  it('checks page addresses', () => {
    expect(isHttpUrl('https://example.org/a')).toBe(true)
    expect(isHttpUrl('ftp://example.org')).toBe(false)
    expect(isHttpUrl('https://user:pw@example.org')).toBe(false)
    expect(isHttpUrl('example.org')).toBe(false)
  })
})

describe('list', () => {
  const list = [
    { id: 1, kind: 'release', enabled: true, lastCheck: 1, lastError: '' },
    { id: 2, kind: 'page', enabled: true, lastCheck: 1, lastError: 'timeout' },
    { id: 3, kind: 'page', enabled: false, lastCheck: 0, lastError: '' },
  ]

  it('filters', () => {
    expect(filterWatches(list, 'all').length).toBe(3)
    expect(filterWatches(list, 'release').map((w) => w.id)).toEqual([1])
    expect(filterWatches(list, 'page').map((w) => w.id)).toEqual([2, 3])
    expect(filterWatches(list, 'error').map((w) => w.id)).toEqual([2])
  })

  it('derives the state', () => {
    expect(list.map(watchState)).toEqual(['ok', 'error', 'paused'])
    expect(watchState({ enabled: true, lastCheck: 0 })).toBe('new')
  })
})

describe('form', () => {
  it('builds a release body', () => {
    const f = emptyWatch('release')
    f.release.repo = 'https://github.com/owner/tool/releases'
    f.release.assetPatterns = ['*linux*', '*linux*', ' ']
    f.release.download = true
    f.release.area = 3
    f.release.path = 'Programme'
    f.fetchLatest = true
    expect(watchErrors(f)).toEqual([])
    const b = watchBody(f)
    expect(b.name).toBe('tool')
    expect(b.page).toBeNull()
    expect(b.release).toEqual({ repo: 'owner/tool', prerelease: false, assetPatterns: ['*linux*'], download: true, area: 3, path: 'Programme', subfolderPerVersion: false, links: [] })
    expect(b.fetchLatest).toBe(true)
  })

  it('builds a page body', () => {
    const f = emptyWatch('page', 60)
    f.page.url = ' https://example.org/shop '
    f.page.selector = ' #stock '
    f.name = 'Shop'
    const b = watchBody(f)
    expect(b).toMatchObject({ kind: 'page', name: 'Shop', intervalMinutes: 60, release: null })
    expect(b.page).toEqual({ url: 'https://example.org/shop', selector: '#stock', keyword: '', keywordMode: 'any', links: [], area: 0, path: '', subfolderPerVersion: false })
  })

  it('finds invalid fields', () => {
    const f = emptyWatch('release')
    f.release.download = true
    f.intervalMinutes = 5
    expect(watchErrors(f).sort()).toEqual(['interval', 'patterns', 'repo', 'target'])
    const p = emptyWatch('page')
    p.page.url = 'nope'
    expect(watchErrors(p)).toEqual(['url'])
  })

  it('reads a stored watch back into the form', () => {
    const f = watchForm({ kind: 'page', name: 'X', enabled: false, intervalMinutes: 30, page: { url: 'https://a.b', selector: 'main', keyword: 'da', keywordMode: 'appears' }, release: null })
    expect(f.kind).toBe('page')
    expect(f.enabled).toBe(false)
    expect(f.page.keywordMode).toBe('appears')
    expect(f.release.repo).toBe('')
  })
})

describe('own download links', () => {
  it('checks links like the server', async () => {
    const { validLink, splitLinks } = await import('./watch.js')
    for (const l of ['https://a.example/f/app_{version}-*_amd64.deb', 'https://a.example/{tag}/app.zip', 'https://a.example/get?v={version}']) expect(validLink(l, 'release'), l).toBe(true)
    for (const l of ['http://a.example/app.zip', 'https://{version}.example/app.zip', 'https://*.example/app.zip', 'https://a.example/*/app.zip', 'https://a.example/app*.zip?x=1', 'https://u:p@a.example/app.zip', 'https://a.example/{name}.zip', 'https://a.example/{version.zip', 'file:///etc/passwd', '*.zip'])
      expect(validLink(l, 'release'), l).toBe(false)
    for (const l of ['*linux*.zip', 'App-{version}.zip']) expect(validLink(l, 'page'), l).toBe(true)
    for (const l of ['a/b.zip', '[.zip', '{tag}.zip']) expect(validLink(l, 'page'), l).toBe(false)
    expect(splitLinks(' https://a/x,y \n\nhttps://a/x,y\n*.zip')).toEqual(['https://a/x,y', '*.zip'])
  })

  it('needs a folder and sends it for pages too', async () => {
    const { watchTarget } = await import('./watch.js')
    const f = emptyWatch('page')
    f.page.url = 'https://a.example'
    f.page.links = ['*.zip']
    expect(watchErrors(f)).toEqual(['target'])
    Object.assign(f.page, { area: 3, path: 'dl' })
    expect(watchErrors(f)).toEqual([])
    const b = watchBody(f)
    expect(b.page).toMatchObject({ links: ['*.zip'], area: 3, path: 'dl' })
    expect(watchTarget(b)).toEqual({ area: 3, path: 'dl' })
    expect(watchTarget({ kind: 'release', release: { area: 3, links: [] } })).toBe(null)
  })
})

describe('lastTarget', () => {
  it('remembers the last download folder if the area still exists', async () => {
    const { lastTarget, rememberTarget, emptyWatch } = await import('./watch.js')
    const store = {}
    globalThis.localStorage = { getItem: (k) => store[k] ?? null, setItem: (k, v) => (store[k] = String(v)) }
    expect(lastTarget([{ id: 3 }])).toBe(null)
    rememberTarget(3, 'Programme')
    expect(lastTarget([{ id: 3 }])).toEqual({ area: 3, path: 'Programme' })
    expect(lastTarget([{ id: 4 }])).toBe(null)
    expect(emptyWatch().release.subfolderPerVersion).toBe(false)
    delete globalThis.localStorage
  })
})

describe('sortWatches', () => {
  it('sorts by change with unseen first, by name and by last check', async () => {
    const { sortWatches } = await import('./watch.js')
    const list = [
      { name: 'b', unseen: false, lastChange: 30, lastCheck: 1, kind: 'page' },
      { name: 'a', unseen: true, lastChange: 10, lastCheck: 3, kind: 'release' },
      { name: 'c', unseen: false, lastChange: 20, lastCheck: 2, kind: 'release' },
    ]
    expect(sortWatches(list).map((w) => w.name)).toEqual(['a', 'b', 'c'])
    expect(sortWatches(list, 'name', false).map((w) => w.name)).toEqual(['a', 'b', 'c'])
    expect(sortWatches(list, 'name', true).map((w) => w.name)).toEqual(['c', 'b', 'a'])
    expect(sortWatches(list, 'checked', true).map((w) => w.name)).toEqual(['a', 'c', 'b'])
    expect(sortWatches(list, 'kind', false).map((w) => w.name)).toEqual(['b', 'a', 'c'])
  })
})

describe('patternFromName', () => {
  it('replaces tag and version numbers', () => {
    expect(patternFromName('app-1.4.0-linux-amd64.tar.gz', 'v1.4.0')).toBe('app-*-linux-amd64.tar.gz')
    expect(patternFromName('tool_v2.0_x86_64.AppImage', 'v2.0')).toBe('tool_*_x86_64.AppImage')
    expect(patternFromName('tool-3.1.2-win.zip', 'release-7')).toBe('tool-*-win.zip')
    expect(patternFromName('plain.deb', '')).toBe('plain.deb')
  })
  it('escapes special characters and the result matches the name', () => {
    const p = patternFromName('a[1],b?.zip', 'x')
    expect(p).toBe('a\\[1\\]?b\\?.zip')
    expect(matchPattern(p, 'a[1],b?.zip')).toBe(true)
    expect(matchPattern(patternFromName('app-1.4.0-linux.tar.gz', 'v1.4.0'), 'app-1.5.0-linux.tar.gz')).toBe(true)
  })
})

describe('sourceUrl', () => {
  it('liefert Releases bzw. die Seite, nur http und https', async () => {
    const { sourceUrl } = await import('./watch.js')
    expect(sourceUrl({ kind: 'release', release: { repo: 'a/b' } })).toBe('https://github.com/a/b/releases')
    expect(sourceUrl({ kind: 'page', page: { url: 'https://x.de/y' } })).toBe('https://x.de/y')
    expect(sourceUrl({ kind: 'page', page: { url: 'javascript:alert(1)' } })).toBe('')
    expect(sourceUrl({ kind: 'release', release: { repo: '' } })).toBe('')
  })
})

describe('Verlassen des Bereichs', () => {
  it('nennt nur ungesehene Beobachtungen mit ihrem Stand', async () => {
    const { seenItems } = await import('./watch.js')
    expect(seenItems([{ id: 1, unseen: true, lastChange: 7 }, { id: 2, unseen: false, lastChange: 9 }, { id: 3, unseen: true }])).toEqual([
      { id: 1, lastChange: 7 },
      { id: 3, lastChange: 0 },
    ])
  })
})
