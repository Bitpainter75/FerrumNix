import { describe, it, expect } from 'vitest'
import { rotateBy, newPages, pagesBody, moveItem, segments, selectedPages, changed, pdfPageUrl, isPdf, stem, historyNew, historyPush, historyUndo, historyRedo, parseRange, selectBy, reversePages, swapPairs, interleave, toUnrotated, fromUnrotated, composeCrop, halves, isFullCrop, clipStyle, buildPages, needsKit, nextId, withDoc } from './pdf.js'

describe('pdf helpers', () => {
  it('rotates within a full turn', () => {
    expect(rotateBy(0, 90)).toBe(90)
    expect(rotateBy(270, 90)).toBe(0)
    expect(rotateBy(0, -90)).toBe(270)
    expect(rotateBy(90, -90)).toBe(0)
  })

  it('builds the body in display order without deleted pages', () => {
    let pages = newPages(4)
    pages = moveItem(pages, 3, 0)
    pages[1].rotate = 90
    pages[2].deleted = true
    expect(pagesBody(pages)).toEqual([
      { n: 4, rotate: 0 },
      { n: 1, rotate: 90 },
      { n: 3, rotate: 0 },
    ])
    expect(changed(pages)).toBe(true)
    expect(changed(newPages(3))).toBe(false)
  })

  it('moves items and ignores invalid positions', () => {
    expect(moveItem([1, 2, 3], 0, 2)).toEqual([2, 3, 1])
    expect(moveItem([1, 2, 3], 2, 0)).toEqual([3, 1, 2])
    expect(moveItem([1, 2, 3], 1, 5)).toEqual([1, 2, 3])
  })

  it('splits at marks, after every page, and skips deleted pages', () => {
    const pages = newPages(5)
    pages[1].deleted = true
    const ids = (segs) => segs.map((s) => s.map((p) => p.n))
    expect(ids(segments(pages, new Set([3])))).toEqual([[1, 3], [4, 5]])
    expect(ids(segments(pages, new Set(), true))).toEqual([[1], [3], [4], [5]])
    // Eine Marke nach der letzten Seite erzeugt keinen leeren Teil.
    expect(ids(segments(pages, new Set([5])))).toEqual([[1, 3, 4, 5]])
  })

  it('returns selected pages in display order', () => {
    let pages = newPages(4)
    pages = moveItem(pages, 3, 0)
    expect(selectedPages(pages, new Set([1, 4])).map((p) => p.n)).toEqual([4, 1])
  })

  it('builds page preview addresses and names', () => {
    expect(pdfPageUrl(2, 'a b.pdf', 3, 256, 99)).toBe('/api/m/files/pdfpage?area=2&path=a+b.pdf&page=3&size=256&v=99')
    expect(isPdf('Scan.PDF')).toBe(true)
    expect(isPdf('bild.jpg')).toBe(false)
    expect(stem('Brief.pdf')).toBe('Brief')
  })
})

describe('pdf editor helpers', () => {
  const ids = (pages) => pages.filter((p) => !p.deleted).map((p) => p.n)

  it('keeps a history for undo and redo', () => {
    let h = historyNew(1)
    h = historyPush(h, 2)
    h = historyPush(h, 3)
    h = historyUndo(h)
    expect(h.present).toBe(2)
    h = historyUndo(historyUndo(h))
    expect(h.present).toBe(1)
    h = historyRedo(h)
    expect(h.present).toBe(2)
    // Ein neuer Schritt verwirft, was wiederholt werden könnte.
    h = historyPush(h, 9)
    expect(historyRedo(h).present).toBe(9)
    expect(h.future).toEqual([])
    let l = historyNew(0)
    for (let i = 1; i <= 5; i++) l = historyPush(l, i, 3)
    expect(l.past).toEqual([2, 3, 4])
  })

  it('parses page ranges', () => {
    expect([...parseRange('1-3, 7', 10)]).toEqual([0, 1, 2, 6])
    expect([...parseRange('9-', 10)]).toEqual([8, 9])
    expect([...parseRange('-2', 10)]).toEqual([0, 1])
    expect(parseRange('0', 10)).toBe(null)
    expect(parseRange('5-3', 10)).toBe(null)
    expect(parseRange('11', 10)).toBe(null)
    expect(parseRange('a', 10)).toBe(null)
    expect(parseRange('', 10)).toBe(null)
  })

  it('selects odd, even and inverted pages among visible ones', () => {
    const pages = newPages(5)
    pages[1].deleted = true
    expect([...selectBy(pages, 'odd')]).toEqual([1, 4])
    expect([...selectBy(pages, 'even')]).toEqual([3, 5])
    expect([...selectBy(pages, 'invert', new Set([1, 3]))]).toEqual([4, 5])
  })

  it('reverses, swaps pairs and interleaves a duplex stack', () => {
    expect(ids(reversePages(newPages(4)))).toEqual([4, 3, 2, 1])
    expect(ids(swapPairs(newPages(5)))).toEqual([2, 1, 4, 3, 5])
    // Vorderseiten 1, 2, 3, danach Rückseiten rückwärts: 6 ist Rückseite von 1.
    expect(ids(interleave(newPages(6)))).toEqual([1, 6, 2, 5, 3, 4])
    expect(ids(interleave(newPages(5)))).toEqual([1, 5, 2, 4, 3])
    // Gelöschte Seiten bleiben an ihrem Platz und zählen nicht mit.
    const pages = newPages(5)
    pages[2].deleted = true
    const out = reversePages(pages)
    expect(out[2].deleted).toBe(true)
    expect(ids(out)).toEqual([5, 4, 2, 1])
  })

  it('maps crops between rotated and unrotated views', () => {
    const r = { x0: 0.1, y0: 0.2, x1: 0.5, y1: 0.6 }
    expect(toUnrotated(r, 0)).toEqual(r)
    expect(toUnrotated(r, 90)).toEqual({ x0: 0.2, y0: 0.5, x1: 0.6, y1: 0.9 })
    expect(toUnrotated(r, 180)).toEqual({ x0: 0.5, y0: 0.4, x1: 0.9, y1: 0.8 })
    for (const rot of [0, 90, 180, 270]) expect(fromUnrotated(toUnrotated(r, rot), rot)).toEqual(r)
  })

  it('composes crops and splits pages into halves', () => {
    expect(composeCrop({ x0: 0.2, y0: 0, x1: 0.6, y1: 1 }, { x0: 0.5, y0: 0, x1: 1, y1: 0.5 })).toEqual({ x0: 0.4, y0: 0, x1: 0.6, y1: 0.5 })
    expect(halves({ crop: null, rotate: 0 }, true)).toEqual([
      { x0: 0, y0: 0, x1: 0.5, y1: 1 },
      { x0: 0.5, y0: 0, x1: 1, y1: 1 },
    ])
    // Um 90 Grad gedreht angezeigt: links und rechts der Ansicht sind oben und unten der Seite.
    expect(halves({ crop: null, rotate: 90 }, true)).toEqual([
      { x0: 0, y0: 0.5, x1: 1, y1: 1 },
      { x0: 0, y0: 0, x1: 1, y1: 0.5 },
    ])
    expect(isFullCrop({ x0: 0, y0: 0, x1: 1, y1: 1 })).toBe(true)
    expect(clipStyle({ x0: 0.1, y0: 0, x1: 1, y1: 0.5 })).toBe('clip-path: inset(0.00% 0.00% 50.00% 10.00%)')
  })

  it('builds the body for the server and knows when pikepdf is needed', () => {
    const pages = newPages(2)
    expect(needsKit(pages)).toBe(false)
    pages.push({ id: 9, src: 1, n: 3, rotate: 90, crop: { x0: 0, y0: 0, x1: 0.5, y1: 1 }, blank: null, deleted: false })
    pages.push({ id: 10, src: 0, n: 0, rotate: 0, crop: null, blank: { w: 595, h: 842 }, deleted: false })
    expect(needsKit(pages)).toBe(true)
    expect(changed(pages)).toBe(true)
    expect(buildPages(pages)).toEqual([
      { src: 0, n: 1, rotate: 0 },
      { src: 0, n: 2, rotate: 0 },
      { src: 1, n: 3, rotate: 90, crop: { x0: 0, y0: 0, x1: 0.5, y1: 1 } },
      { blank: { w: 595, h: 842 }, rotate: 0 },
    ])
    expect(nextId(pages)).toBe(11)
  })
})

describe('withDoc', () => {
  it('hängt asDoc nur mit Nummer an', () => {
    expect(withDoc('/m/files/pdf/build', 0)).toBe('/m/files/pdf/build')
    expect(withDoc('/m/files/pdf/build', 4)).toBe('/m/files/pdf/build?asDoc=4')
    expect(withDoc('/m/files/pdf/info?area=1', 4)).toBe('/m/files/pdf/info?area=1&asDoc=4')
    expect(pdfPageUrl(2, 'a.pdf', 1, 256, 0, 9)).toBe('/api/m/files/pdfpage?area=2&path=a.pdf&page=1&size=256&asDoc=9')
  })
})
