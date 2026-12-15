import { describe, it, expect, vi } from 'vitest'
import {
  isBookName,
  hasCoverThumb,
  libraryQuery,
  percent,
  shouldOfferResume,
  throttle,
  normalizeReaderSettings,
  readerDefaults,
  stepSize,
  bookCSS,
  tocFlat,
  formatContributor,
  isDangerousAttribute,
  bookOfflineItem,
  colorValue,
  wheelStep,
} from './books.js'
import { fileKind, hasThumb, needsComicRepack, comicUrl } from './files.js'
import { plan } from './offline.js'
import { parseRoute } from './routes.js'

describe('book files', () => {
  it('knows the book formats', () => {
    expect(isBookName('Roman.EPUB')).toBe(true)
    expect(isBookName('a.azw3')).toBe(true)
    expect(isBookName('comic.cbz')).toBe(true)
    expect(isBookName('notes.pdf')).toBe(false)
    expect(isBookName('.epub')).toBe(false)
    expect(fileKind('x.mobi')).toBe('book')
    expect(hasCoverThumb('a.epub')).toBe(true)
    expect(hasCoverThumb('a.mobi')).toBe(true)
    expect(hasCoverThumb('a.fb2')).toBe(false)
  })

  it('routes the library', () => {
    expect(parseRoute('/books')).toEqual({ view: 'books', query: '' })
    expect(parseRoute('/books?tab=roots')).toEqual({ view: 'books', query: 'tab=roots' })
  })

  it('builds the library query', () => {
    expect(libraryQuery({})).toBe('')
    expect(libraryQuery({ q: ' tolkien ', status: 'reading', sort: 'read' })).toBe('?q=tolkien&status=reading&sort=read')
  })

  it('builds the offline item with progress and highlights', () => {
    const it = bookOfflineItem(2, 'B/x y.epub', 'x y.epub', 10, 20)
    expect(it.kind).toBe('book')
    expect(it.extraUrls).toEqual([
      '/api/m/files/books/progress?area=2&path=B%2Fx+y.epub',
      '/api/m/files/books/annotations?area=2&path=B%2Fx+y.epub',
      '/api/m/files/books/reader',
    ])
  })
})

describe('progress', () => {
  it('rounds percent and clamps', () => {
    expect(percent(0.424)).toBe(42)
    expect(percent(2)).toBe(100)
    expect(percent(-1)).toBe(0)
    expect(percent('x')).toBe(0)
  })

  it('offers resume only in the middle of a book', () => {
    expect(shouldOfferResume(null)).toBe(false)
    expect(shouldOfferResume({ location: 'epubcfi(/6/4)', fraction: 0.005 })).toBe(false)
    expect(shouldOfferResume({ location: 'epubcfi(/6/4)', fraction: 0.4 })).toBe(true)
    expect(shouldOfferResume({ location: 'epubcfi(/6/4)', fraction: 0.4, finished: true })).toBe(false)
    expect(shouldOfferResume({ location: '', fraction: 0.4 })).toBe(false)
  })

  it('throttles saving and flushes the last state', () => {
    vi.useFakeTimers()
    const calls = []
    const save = throttle((a) => calls.push(a), 1000)
    save(1)
    save(2)
    save(3)
    expect(calls).toEqual([])
    vi.advanceTimersByTime(1000)
    expect(calls).toEqual([3])
    save(4)
    save.flush()
    expect(calls).toEqual([3, 4])
    save.flush()
    expect(calls).toEqual([3, 4])
    vi.useRealTimers()
  })
})

describe('reader settings', () => {
  it('falls back to defaults and keeps valid values', () => {
    expect(normalizeReaderSettings(null)).toEqual(readerDefaults)
    expect(readerDefaults.theme).toBe('light')
    expect(normalizeReaderSettings({ theme: 'sepia', size: 120, lineHeight: 1.83, flow: 'scrolled', font: 'x' })).toEqual({
      ...readerDefaults,
      theme: 'sepia',
      size: 120,
      lineHeight: 1.8,
      flow: 'scrolled',
    })
    expect(normalizeReaderSettings({ size: 333, lineHeight: 9 })).toEqual(readerDefaults)
  })

  it('steps font sizes within the range', () => {
    expect(stepSize(100, 1)).toBe(110)
    expect(stepSize(80, -1)).toBe(80)
    expect(stepSize(200, 1)).toBe(200)
    expect(stepSize(7, 1)).toBe(110)
  })

  it('writes css for the theme', () => {
    const css = bookCSS({ theme: 'sepia', size: 120, font: 'serif' }, true)
    expect(css).toContain('#f4ecd8')
    expect(css).toContain('font-size: 120%')
    expect(css).toContain('Georgia')
    expect(bookCSS({ theme: 'auto' }, false)).toContain('#ffffff')
    expect(bookCSS({ theme: 'auto' }, true)).toContain('#121518')
  })

  it('overrides colors set by the book in dark and sepia, not in light (issue 8)', () => {
    expect(bookCSS({ theme: 'dark' }, false)).toContain('color: inherit !important')
    expect(bookCSS({ theme: 'sepia' }, false)).toContain('background-color: transparent !important')
    expect(bookCSS({ theme: 'auto' }, true)).toContain('color: inherit !important')
    expect(bookCSS({ theme: 'light' }, true)).not.toContain('color: inherit')
    expect(bookCSS({ theme: 'auto' }, false)).not.toContain('color: inherit')
  })

  it('has a value for every highlight color', () => {
    expect(colorValue('green')).toBe('#22c55e')
    expect(colorValue('')).toBe('#facc15')
  })
})

describe('book data from foliate-js', () => {
  it('flattens the table of contents', () => {
    const toc = [{ label: ' Teil 1 ', href: 'a', subitems: [{ label: 'Kapitel 1', href: 'b' }] }, { label: 'Teil 2', href: 'c' }]
    expect(tocFlat(toc)).toEqual([
      { label: 'Teil 1', href: 'a', level: 0 },
      { label: 'Kapitel 1', href: 'b', level: 1 },
      { label: 'Teil 2', href: 'c', level: 0 },
    ])
  })

  it('formats contributors', () => {
    expect(formatContributor('Anna')).toBe('Anna')
    expect(formatContributor(['Anna', { name: 'Ben' }])).toBe('Anna, Ben')
    expect(formatContributor({ de: 'Der Titel', en: 'The title' })).toBe('Der Titel')
    expect(formatContributor(null)).toBe('')
  })
})

describe('book page cleaning', () => {
  it('flags event handlers and script urls', () => {
    expect(isDangerousAttribute('onload', 'x()')).toBe(true)
    expect(isDangerousAttribute('ONCLICK', '')).toBe(true)
    expect(isDangerousAttribute('href', ' java\nscript:alert(1)')).toBe(true)
    expect(isDangerousAttribute('xlink:href', 'javascript:x')).toBe(true)
    expect(isDangerousAttribute('src', 'data:text/html,<b>')).toBe(true)
    expect(isDangerousAttribute('http-equiv', 'refresh')).toBe(true)
    expect(isDangerousAttribute('href', 'chapter2.xhtml#p3')).toBe(false)
    expect(isDangerousAttribute('src', 'data:image/png;base64,AAA')).toBe(false)
    expect(isDangerousAttribute('class', 'onboarding')).toBe(false)
  })
})

describe('wheelStep', () => {
  it('blättert bei einer Rastung sofort und sperrt kurz', () => {
    const s = {}
    expect(wheelStep(s, { deltaY: 100 }, 1000)).toBe(1)
    expect(wheelStep(s, { deltaY: 100 }, 1100)).toBe(0)
    expect(wheelStep(s, { deltaY: -100 }, 1600)).toBe(-1)
  })
  it('sammelt kleine Touchpad-Schritte', () => {
    const s = {}
    expect(wheelStep(s, { deltaY: 10 }, 0)).toBe(0)
    expect(wheelStep(s, { deltaY: 10 }, 20)).toBe(0)
    expect(wheelStep(s, { deltaY: 25 }, 40)).toBe(1)
  })
  it('rechnet Zeilen um und nimmt waagerecht, wenn das überwiegt', () => {
    expect(wheelStep({}, { deltaY: 3, deltaMode: 1 }, 0)).toBe(1)
    expect(wheelStep({}, { deltaX: -80, deltaY: 5 }, 0)).toBe(-1)
  })
})

describe('libraryOfflineItem', () => {
  it('stores PDF as a plain file and e-books with progress', async () => {
    const { libraryOfflineItem } = await import('./books.js')
    const pdf = libraryOfflineItem({ kind: 'pdf', areaId: 2, path: 'B/a.pdf', name: 'a.pdf', mtime: 5, size: 9 })
    expect(pdf).toEqual({ kind: 'file', area: 2, path: 'B/a.pdf', name: 'a.pdf', mtime: 5, size: 9 })
    const epub = libraryOfflineItem({ kind: 'epub', areaId: 2, path: 'B/a.epub', name: 'a.epub', mtime: 5, size: 9 })
    expect(epub.kind).toBe('book')
    expect(epub.extraUrls.length).toBe(3)
  })
})

describe('comics as CBR and CB7', () => {
  it('count as books with cover and come repacked from the server', () => {
    for (const n of ['a.cbr', 'B.CB7']) {
      expect(isBookName(n)).toBe(true)
      expect(fileKind(n)).toBe('book')
      expect(hasCoverThumb(n)).toBe(true)
      expect(hasThumb(n)).toBe(true)
      expect(needsComicRepack(n)).toBe(true)
    }
    expect(needsComicRepack('a.cbz')).toBe(false)
    expect(comicUrl(3, 'Comics/a b.cbr')).toBe('/api/m/files/books/comic?area=3&path=Comics%2Fa+b.cbr')
  })

  it('are stored offline in the form the reader opens', async () => {
    const p = await plan(bookOfflineItem(3, 'a.cbr', 'a.cbr', 1, 2))
    expect(p.files[0].urls[0]).toBe(comicUrl(3, 'a.cbr'))
    expect((await plan(bookOfflineItem(3, 'a.cbz', 'a.cbz', 1, 2))).files[0].urls[0]).toMatch(/\/file\?/)
  })
})
