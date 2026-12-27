import { describe, it, expect } from 'vitest'
import {
  normalizeUrl,
  isPublicPath,
  isStorableApi,
  classify,
  isMediaStreamPath,
  shellAssets,
  shellVersion,
  dataCacheName,
  queueOutcome,
  enqueue,
  pickFiles,
  staleUrls,
  itemId,
  matchBookmark,
  BOOT_URLS,
  MAIL_LIMITS,
  isStorableUrl,
  mailFolderKey,
  planMailFolder,
  mailAttachmentPicks,
  mailSyncNeeded,
  mergeMailFlags,
} from './offlinecore.js'

const O = 'https://nix.example'

describe('normalizeUrl', () => {
  it('sorts parameters and drops volatile and empty ones', () => {
    expect(normalizeUrl('/api/m/files/thumb?size=256&path=a.jpg&area=1&v=17&r=2', O)).toBe(
      O + '/api/m/files/thumb?area=1&path=a.jpg&size=256',
    )
    expect(normalizeUrl('/api/m/files/docs?q=&tag=3&tag=1&sort=date', O)).toBe(O + '/api/m/files/docs?sort=date&tag=1&tag=3')
  })

  it('keeps paths with spaces stable', () => {
    const a = normalizeUrl('/api/m/files/file?' + new URLSearchParams({ area: '1', path: 'x y/ä.pdf' }), O)
    const b = normalizeUrl('/api/m/files/file?' + new URLSearchParams({ path: 'x y/ä.pdf', area: '1' }), O)
    expect(a).toBe(b)
  })
})

describe('what may be stored', () => {
  it('never stores public paths', () => {
    expect(isPublicPath('/api/p/files/s/abc/list')).toBe(true)
    expect(isPublicPath('/s/abc')).toBe(true)
    expect(isPublicPath('/help/de/03-files.html')).toBe(true)
    expect(isPublicPath('/helpdesk')).toBe(false)
    expect(isPublicPath('/p/blog/post')).toBe(true)
    expect(isPublicPath('/api/m/files/list')).toBe(false)
    expect(isStorableApi('GET', '/api/p/files/site/x')).toBe(false)
  })

  it('stores only reading API calls of the account', () => {
    expect(isStorableApi('GET', '/api/m/files/text')).toBe(true)
    expect(isStorableApi('POST', '/api/m/files/text')).toBe(false)
    expect(isStorableApi('GET', '/api/admin/diag')).toBe(false)
    expect(isStorableApi('GET', '/api/push/key')).toBe(false)
    expect(isStorableApi('GET', '/assets/main.js')).toBe(false)
  })

  it('classifies requests for the service worker', () => {
    expect(classify('GET', O + '/m/files', 'navigate', O)).toBe('navigate')
    expect(classify('GET', O + '/s/token', 'navigate', O)).toBe('pass')
    expect(classify('GET', O + '/assets/main-abc.js', 'no-cors', O)).toBe('shell')
    expect(classify('GET', O + '/api/me', 'cors', O)).toBe('api')
    expect(classify('PUT', O + '/api/m/files/text', 'cors', O)).toBe('pass')
    expect(classify('GET', 'https://other.example/api/me', 'cors', O)).toBe('pass')
    expect(classify('GET', O + '/sw.js', 'same-origin', O)).toBe('pass')
  })

  it('lets media streams bypass the service worker while online', () => {
    const music = O + '/api/m/music/stream?area=3&path=Musik%2Fa.flac'
    const lyrion = O + '/api/m/lyrion/servers/s1/stream/123'
    expect(isMediaStreamPath('/api/m/music/stream')).toBe(true)
    expect(isMediaStreamPath('/api/m/lyrion/servers/s1/stream/123')).toBe(true)
    expect(isMediaStreamPath('/api/m/music/albums/1')).toBe(false)
    // Online (auch ohne Angabe): vorbei am Service Worker.
    expect(classify('GET', music, 'cors', O)).toBe('pass')
    expect(classify('GET', music, 'no-cors', O, { online: true, destination: 'audio', range: true })).toBe('pass')
    expect(classify('GET', lyrion, 'no-cors', O, { online: true })).toBe('pass')
    // Offline: aus dem Speicher, damit offline gespeicherte Alben spielen.
    expect(classify('GET', music, 'no-cors', O, { online: false, destination: 'audio' })).toBe('api')
    expect(classify('GET', music + '&format=opus', 'no-cors', O, { online: false })).toBe('api')
    expect(classify('GET', lyrion, 'no-cors', O, { online: false })).toBe('api')
    // Videos und Teilanfragen anderer Dateien ebenso.
    const file = O + '/api/m/files/file?area=1&path=a.mp4'
    expect(classify('GET', file, 'no-cors', O, { online: true, destination: 'video' })).toBe('pass')
    expect(classify('GET', file, 'cors', O, { online: true, range: true })).toBe('pass')
    expect(classify('GET', file, 'cors', O, { online: false, destination: 'video' })).toBe('api')
    // Gewöhnliche Abrufe bleiben beim Service Worker.
    expect(classify('GET', file, 'cors', O, { online: true })).toBe('api')
    expect(classify('GET', O + '/api/m/music/albums/7', 'cors', O, { online: true })).toBe('api')
    // Nicht speicherbare Wege bleiben "pass", auch offline.
    expect(classify('GET', O + '/api/admin/diag', 'cors', O, { online: false })).toBe('pass')
    expect(classify('POST', music, 'cors', O, { online: false })).toBe('pass')
  })

  it('keeps accounts apart', () => {
    expect(dataCacheName(1)).not.toBe(dataCacheName(2))
  })
})

describe('shell', () => {
  it('lists the app assets without the site layout', () => {
    const list = shellAssets(['assets/main-a1.js', 'assets/site-b2.js', 'assets/main-c3.css', 'index.html', 'sw.js', 'assets/x.js.map'])
    expect(list).toContain('/assets/main-a1.js')
    expect(list).toContain('/assets/main-c3.css')
    expect(list).toContain('/index.html')
    expect(list).not.toContain('/assets/site-b2.js')
    expect(list).not.toContain('/assets/x.js.map')
  })

  it('changes the version when a file changes', () => {
    const a = shellVersion(shellAssets(['assets/main-a1.js']))
    const b = shellVersion(shellAssets(['assets/main-a2.js']))
    expect(a).not.toBe(b)
    expect(shellVersion(shellAssets(['assets/main-a1.js']))).toBe(a)
  })
})

describe('write queue', () => {
  it('decides by status', () => {
    expect(queueOutcome(200)).toBe('done')
    expect(queueOutcome(204)).toBe('done')
    expect(queueOutcome(404)).toBe('drop')
    expect(queueOutcome(400)).toBe('drop')
    expect(queueOutcome(429)).toBe('retry')
    expect(queueOutcome(503)).toBe('retry')
  })

  it('keeps what an expired session turned away', () => {
    expect(queueOutcome(401)).toBe('retry')
    expect(queueOutcome(403)).toBe('drop')
  })

  it('replaces an older state of the same target only', () => {
    const put = (path, book, n) => ({ method: 'PUT', path, body: { area: 1, path: book, n } })
    const post = { method: 'POST', path: '/marks', body: { area: 1, path: 'a' } }
    let list = [put('/progress', 'a', 1), put('/progress', 'b', 1), post]
    list = enqueue(list, put('/progress', 'a', 2))
    list = enqueue(list, post)
    expect(list).toEqual([put('/progress', 'b', 1), post, put('/progress', 'a', 2), post])
  })
})

describe('folders and items', () => {
  it('limits files by count and size', () => {
    const files = [{ size: 10 }, { size: 10 }, { size: 100 }, { size: 5 }]
    const r = pickFiles(files, 3, 30)
    expect(r.files.length).toBe(3)
    expect(r.bytes).toBe(25)
    expect(r.skipped).toBe(1)
  })

  it('removes only urls nobody else needs', () => {
    const others = [{ urls: ['/b'] }]
    expect(staleUrls(['/a', '/b', BOOT_URLS[0]], ['/c'], others)).toEqual(['/a'])
  })

  it('builds stable ids', () => {
    expect(itemId({ kind: 'file', area: 1, path: 'a/b.md' })).toBe('file:1:a/b.md')
    expect(itemId({ kind: 'wiki', wikiId: 4 })).toBe('wiki:4')
    expect(itemId({ kind: 'bookmarks' })).toBe('bookmarks')
  })

  it('searches stored bookmarks', () => {
    const b = { title: 'Go Doku', url: 'https://go.dev', tags: ['Programmieren'], folderId: 2, note: 'Sprache' }
    expect(matchBookmark(b, { q: 'go sprache' })).toBe(true)
    expect(matchBookmark(b, { q: 'rust' })).toBe(false)
    expect(matchBookmark(b, { folder: 2 })).toBe(true)
    expect(matchBookmark(b, { folder: 0 })).toBe(false)
    expect(matchBookmark(b, { tags: ['programmieren'] })).toBe(true)
    expect(matchBookmark(b, { tags: ['x'] })).toBe(false)
  })
})

describe('mail offline', () => {
  it('stores only reading mail routes with known parameters', () => {
    const ok = (u) => isStorableUrl('GET', O + u, O)
    expect(ok('/api/m/mail/accounts')).toBe(true)
    expect(ok('/api/m/mail/accounts/3/folders')).toBe(true)
    expect(ok('/api/m/mail/accounts/3/message?folder=INBOX&uid=7')).toBe(true)
    expect(ok('/api/m/mail/accounts/3/attachment?folder=INBOX&uid=7&index=2')).toBe(true)
    // gelesen markieren, Bilder aus dem Netz, Download: nie
    expect(ok('/api/m/mail/accounts/3/message?folder=INBOX&uid=7&markSeen=1')).toBe(false)
    expect(ok('/api/m/mail/accounts/3/message?folder=INBOX&uid=7&images=1')).toBe(false)
    expect(ok('/api/m/mail/accounts/3/attachment?folder=INBOX&uid=7&index=2&download=1')).toBe(false)
    // leere und flüchtige Parameter zählen nicht
    expect(ok('/api/m/mail/accounts/3/message?folder=INBOX&uid=7&markSeen=&v=3')).toBe(true)
    for (const u of [
      '/api/m/mail/accounts/3/source?folder=INBOX&uid=7',
      '/api/m/mail/accounts/3/messages?folder=INBOX&offset=0&limit=50',
      '/api/m/mail/accounts/3/search?folder=INBOX&q=x',
      '/api/m/mail/accounts/3/compose?mode=reply&folder=INBOX&uid=7',
      '/api/m/mail/accounts/3/drafts',
      '/api/m/mail/accounts/3/event-draft?folder=INBOX&uid=7',
      '/api/m/mail/accounts/3/find?messageId=x',
      '/api/m/mail/uploads',
      '/api/m/mail/trusted',
      '/api/m/mail/recipients?q=a',
      '/api/m/mail/unread',
      '/api/m/mail/contact?email=a@b',
      '/api/m/mail/accounts/x/folders',
    ])
      expect(ok(u)).toBe(false)
    expect(isStorableUrl('POST', O + '/api/m/mail/accounts/3/send', O)).toBe(false)
    expect(isStorableUrl('GET', 'https://other.example/api/m/mail/accounts', O)).toBe(false)
    // andere Wege wie bisher
    expect(ok('/api/m/files/file?area=1&path=a.pdf&download=1')).toBe(true)
  })

  it('lets the service worker touch only storable mail routes', () => {
    expect(classify('GET', O + '/api/m/mail/accounts/3/message?folder=INBOX&uid=7', 'cors', O)).toBe('api')
    expect(classify('GET', O + '/api/m/mail/accounts/3/message?folder=INBOX&uid=7&markSeen=1', 'cors', O)).toBe('pass')
    expect(classify('GET', O + '/api/m/mail/accounts/3/source?folder=INBOX&uid=7', 'navigate', O)).toBe('pass')
    // Rahmen mit einem Anhang (PDF im Betrachter) kommen aus dem Speicher, nie als Gerüst
    expect(classify('GET', O + '/api/m/mail/accounts/3/attachment?folder=INBOX&uid=7&index=1', 'navigate', O)).toBe('api')
    expect(classify('GET', O + '/api/admin/diag', 'navigate', O)).toBe('pass')
  })

  it('keys folder lists per account and folder', () => {
    expect(mailFolderKey(3, 'INBOX')).not.toBe(mailFolderKey(4, 'INBOX'))
    expect(mailFolderKey(3, 'INBOX')).not.toBe(mailFolderKey(3, 'Archiv/2026'))
    expect(normalizeUrl(mailFolderKey(3, 'A b&c'), O)).toBe(O + '/__fnx/mail/3?folder=A+b%26c')
    expect(itemId({ kind: 'mail', accountId: '3' })).toBe('mail:3')
  })

  const list = (uids, uidValidity = 9) => ({ uidValidity, total: uids.length, items: uids.map((uid) => ({ uid, seen: false, flagged: false, answered: false })) })

  it('fetches only new mails and drops the ones that fell out', () => {
    const prev = { uidValidity: 9, msgs: { 10: { urls: ['a'] }, 9: { urls: ['b'] }, 5: { urls: ['c'] } } }
    const p = planMailFolder(prev, list([12, 11, 10, 9]))
    expect(p.reset).toBe(false)
    expect(p.fetch).toEqual([12, 11])
    expect(p.keep).toEqual([10, 9])
    expect(p.drop).toEqual([5])
  })

  it('keeps only the newest 200', () => {
    const uids = Array.from({ length: 250 }, (_, i) => 1000 - i)
    const p = planMailFolder(null, list(uids))
    expect(MAIL_LIMITS.messages).toBe(200)
    expect(p.items.length).toBe(200)
    expect(p.fetch.length).toBe(200)
    expect(p.fetch).not.toContain(1000 - 200)
    const prev = { uidValidity: 9, msgs: Object.fromEntries(p.fetch.map((u) => [u, { urls: [] }])) }
    const next = planMailFolder(prev, list([1001, ...uids]))
    expect(next.fetch).toEqual([1001])
    expect(next.drop).toEqual([1000 - 199])
  })

  it('starts over when UIDVALIDITY changes', () => {
    const prev = { uidValidity: 9, msgs: { 10: { urls: ['a'] } } }
    const p = planMailFolder(prev, list([10], 10))
    expect(p.reset).toBe(true)
    expect(p.fetch).toEqual([10])
    expect(p.keep).toEqual([])
    expect(p.drop).toEqual([10])
  })

  it('stores attachments up to 5 MB', () => {
    const m = { attachments: [{ index: 1, size: 100 }, { index: 2, size: 5 * 1024 * 1024 }, { index: 3, size: 5 * 1024 * 1024 + 1 }] }
    expect(mailAttachmentPicks(m)).toEqual({ pick: [1, 2], skipped: 1 })
    expect(mailAttachmentPicks({})).toEqual({ pick: [], skipped: 0 })
  })

  it('decides after loading the first page whether to sync', () => {
    const stored = { ...list([5, 4, 3, 2, 1]) }
    expect(mailSyncNeeded(null, list([5]))).toBe('full')
    expect(mailSyncNeeded(stored, list([5, 4, 3, 2, 1]), 50)).toBe('none')
    expect(mailSyncNeeded(stored, list([6, 5, 4, 3, 2, 1]), 50)).toBe('full')
    expect(mailSyncNeeded(stored, list([5, 3, 2, 1]), 50)).toBe('full')
    expect(mailSyncNeeded(stored, list([5, 4, 3, 2, 1], 10), 50)).toBe('full')
    // erste Seite nur 2 von 5, Gesamtzahl gleich: nichts zu tun
    expect(mailSyncNeeded(stored, { ...list([5, 4]), total: 5 }, 2)).toBe('none')
    // weiter hinten gelöscht: Gesamtzahl anders
    expect(mailSyncNeeded(stored, { ...list([5, 4]), total: 4 }, 2)).toBe('full')
    const page = list([5, 4, 3, 2, 1])
    page.items[1].seen = true
    expect(mailSyncNeeded(stored, page, 50)).toBe('flags')
    const merged = mergeMailFlags(stored.items, page.items)
    expect(merged[1].seen).toBe(true)
    expect(merged[0].seen).toBe(false)
  })
})

describe('document files offline', () => {
  it('stores file, preview, pages and info of a document, never as download', () => {
    const ok = (u) => isStorableUrl('GET', O + u, O)
    expect(ok('/api/m/files/docs/12/file')).toBe(true)
    expect(ok('/api/m/files/docs/12/thumb?size=512&v=99')).toBe(true)
    expect(ok('/api/m/files/docs/12/pdfpage?page=2&size=1600')).toBe(true)
    expect(ok('/api/m/files/docs/12/info')).toBe(true)
    expect(ok('/api/m/files/docs/12/file?download=1')).toBe(false)
    expect(ok('/api/m/files/docs/12/thumb?size=256&path=x')).toBe(false)
    expect(ok('/api/m/files/docs/12/unknown')).toBe(false)
    expect(isStorableUrl('POST', O + '/api/m/files/docs/12/file', O)).toBe(false)
    // übrige Wege der Sicht Dokumente wie bisher
    expect(ok('/api/m/files/docs/item?area=1&path=a.pdf')).toBe(true)
    expect(ok('/api/m/files/docs?type=3')).toBe(true)
  })
})

describe('shopping list offline', () => {
  it('stores the state and the pictures, nothing else', () => {
    for (const u of ['/api/m/shopping/state', '/api/m/shopping/images/abc_DEF-1.jpg']) expect(isStorableUrl('GET', u)).toBe(true)
    for (const u of ['/api/m/shopping/rev', '/api/m/shopping/people', '/api/m/shopping/products/3/prices', '/api/m/shopping/lookup/images/x', '/api/m/shopping/state?x=1']) expect(isStorableUrl('GET', u)).toBe(false)
    expect(isStorableUrl('POST', '/api/m/shopping/ops')).toBe(false)
    expect(itemId({ kind: 'shopping' })).toBe('shopping')
  })
})
