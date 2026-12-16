import { describe, it, expect } from 'vitest'
import { homeInbox,
  fileKind,
  canPreview,
  joinPath,
  parentPath,
  baseName,
  isWithin,
  fileUrl,
  crumbs,
  entryPointFor,
  routeFor,
  parseRest,
  revealRoute,
  trashRoute,
  snippetParts,
  kindRoute,
  docsRoute,
  manageRoute,
  sortEntries,
  hasThumb,
  needsPreview,
  previewUrl,
  thumbSrcset,
  thumbUrl,
  zipMultiUrl,
  downloadUrlFor,
  canDropInto,
} from './files.js'

describe('fileKind', () => {
  it('maps extensions case-insensitively', () => {
    expect(fileKind('Bild.JPG')).toBe('image')
    expect(fileKind('notiz.md')).toBe('markdown')
    expect(fileKind('rechnung.pdf')).toBe('pdf')
    expect(fileKind('film.webm')).toBe('video')
    expect(fileKind('setup.exe')).toBe('other')
    expect(fileKind('.bashrc')).toBe('other')
    expect(fileKind('README')).toBe('other')
  })

  it('knows what the viewer can show', () => {
    expect(canPreview('a.png')).toBe(true)
    expect(canPreview('a.zip')).toBe(false)
    expect(canPreview('a.docx')).toBe(false)
  })
})

describe('paths', () => {
  it('joins and splits', () => {
    expect(joinPath('', 'a')).toBe('a')
    expect(joinPath('a/b', 'c')).toBe('a/b/c')
    expect(parentPath('a/b/c')).toBe('a/b')
    expect(parentPath('a')).toBe('')
    expect(baseName('a/b/c.txt')).toBe('c.txt')
    expect(isWithin('a/b', 'a')).toBe(true)
    expect(isWithin('ab', 'a')).toBe(false)
    expect(isWithin('x', '')).toBe(true)
  })

  it('builds file urls', () => {
    expect(fileUrl(3, 'a b/c.pdf')).toBe('/api/m/files/file?area=3&path=a+b%2Fc.pdf')
    expect(fileUrl(3, 'x', true)).toContain('download=1')
  })
})

describe('crumbs', () => {
  it('marks parts above the entry point as unreachable', () => {
    expect(crumbs('Familie/Rezepte/Kuchen', 'Familie/Rezepte')).toEqual([
      { name: 'Familie', path: 'Familie', reachable: false },
      { name: 'Rezepte', path: 'Familie/Rezepte', reachable: true },
      { name: 'Kuchen', path: 'Familie/Rezepte/Kuchen', reachable: true },
    ])
    expect(crumbs('', '')).toEqual([])
    expect(crumbs('a', '').every((c) => c.reachable)).toBe(true)
  })

  it('picks the deepest matching entry point', () => {
    const area = { entryPoints: ['Familie', 'Arbeit/Projekt'] }
    expect(entryPointFor(area, 'Arbeit/Projekt/x')).toBe('Arbeit/Projekt')
    expect(entryPointFor(area, 'Familie')).toBe('Familie')
    expect(entryPointFor({ entryPoints: [''] }, 'a/b')).toBe('')
  })
})

describe('routes', () => {
  it('round-trips areas and paths with special characters', () => {
    const r = routeFor(7, 'Ordner mit Leerzeichen/ä#?%.txt')
    expect(r).toBe('/m/files/7/Ordner%20mit%20Leerzeichen/%C3%A4%23%3F%25.txt')
    expect(parseRest(r.slice('/m/files/'.length))).toEqual({ area: 7, path: 'Ordner mit Leerzeichen/ä#?%.txt' })
    expect(routeFor(2, '')).toBe('/m/files/2')
    expect(parseRest('2')).toEqual({ area: 2, path: '' })
  })

  it('rejects broken input', () => {
    expect(parseRest('')).toEqual({ area: null, path: '' })
    expect(parseRest('abc/x')).toEqual({ area: null, path: '' })
    expect(parseRest('3/%E0%A4%A')).toEqual({ area: 3, path: '' })
  })
})

describe('filters and sorting', () => {
  it('parses filter routes', () => {
    expect(parseRest('kind/image')).toEqual({ area: null, path: '', kind: 'image' })
    expect(parseRest('kind/unbekannt')).toEqual({ area: null, path: '' })
    expect(parseRest('shares')).toEqual({ area: null, path: '', shares: true })
    expect(parseRest('trash')).toEqual({ area: null, path: '', trash: true, trashArea: null })
    expect(parseRest('trash?area=4')).toEqual({ area: null, path: '', trash: true, trashArea: 4 })
    expect(parseRest('trash?area=x')).toEqual({ area: null, path: '', trash: true, trashArea: null })
    expect(parseRest(trashRoute(9).slice('/m/files/'.length)).trashArea).toBe(9)
    expect(trashRoute()).toBe('/m/files/trash')
    // "Meine Seiten" gibt es nicht mehr (Veröffentlichen gehört zum Wiki): alte Adresse führt zur Ablage.
    expect(parseRest('sites')).toEqual({ area: null, path: '' })
    expect(parseRest('docs')).toEqual({ area: null, path: '', docs: true, inbox: null, view: null })
    expect(parseRest('docs?inbox=7')).toEqual({ area: null, path: '', docs: true, inbox: 7, view: null })
    expect(parseRest('docs?inbox=mine')).toEqual({ area: null, path: '', docs: true, inbox: null, view: null, myInbox: true })
    expect(parseRest('docs?inbox=x')).toEqual({ area: null, path: '', docs: true, inbox: null, view: null })
    expect(parseRest('docs?view=3')).toEqual({ area: null, path: '', docs: true, inbox: null, view: 3 })
    expect(parseRest(docsRoute(4).slice('/m/files/'.length)).inbox).toBe(4)
    expect(docsRoute()).toBe('/m/files/docs')
    expect(docsRoute(null, null, { tag: 5 })).toBe('/m/files/docs?tag=5')
    expect(parseRest('docs?tag=5').tag).toBe(5)
    expect(parseRest('docs?correspondent=9').correspondent).toBe(9)
    expect(parseRest('docs?tag=x').tag).toBeUndefined()
    expect(parseRest('docs?correspondent=-1').correspondent).toBe(-1)
    expect(parseRest('docs?tag=-2').tag).toBeUndefined()
    expect(docsRoute(null, null, { tag: -1 })).toBe('/m/files/docs?tag=-1')
    expect(docsRoute(null, null, { type: 2 })).toBe('/m/files/docs?type=2')
    expect(parseRest('docs?type=2').type).toBe(2)
    expect(parseRest(manageRoute('types').slice('/m/files/'.length))).toEqual({ area: null, path: '', docs: true, manage: 'types', inbox: null, view: null })
    expect(parseRest('docs/manage/unbekannt').manage).toBe('correspondents')
    expect(manageRoute('tags', 4)).toBe('/m/files/docs/manage/tags?grant=4')
    expect(parseRest('docs/manage/tags?grant=4').grant).toBe(4)
    expect(parseRest('3/a?x=1')).toEqual({ area: 3, path: 'a' })
    expect(parseRest(kindRoute('audio').slice('/m/files/'.length)).kind).toBe('audio')
  })

  it('sorts folders first, names naturally', () => {
    const list = [
      { name: 'b10.txt', isDir: false, mtime: 1, size: 5 },
      { name: 'B2.txt', isDir: false, mtime: 3, size: 1 },
      { name: 'z', isDir: true, mtime: 0, size: 0 },
      { name: 'a', isDir: true, mtime: 9, size: 0 },
    ]
    expect(sortEntries(list).map((e) => e.name)).toEqual(['a', 'z', 'B2.txt', 'b10.txt'])
    expect(sortEntries(list, 'name', true).map((e) => e.name)).toEqual(['z', 'a', 'b10.txt', 'B2.txt'])
    expect(sortEntries(list, 'mtime', true).map((e) => e.name)).toEqual(['a', 'z', 'B2.txt', 'b10.txt'])
    expect(sortEntries(list, 'size').map((e) => e.name)).toEqual(['a', 'z', 'B2.txt', 'b10.txt'])
  })

  it('knows which files get thumbnails', () => {
    expect(hasThumb('a.jpg')).toBe(true)
    expect(hasThumb('a.pdf')).toBe(true)
    expect(hasThumb('a.md')).toBe(false)
    expect(thumbUrl(1, 'x y.jpg', 512)).toBe('/api/m/files/thumb?area=1&path=x+y.jpg&size=512')
    expect(thumbUrl(1, 'a.jpg', 256, 1700000000)).toBe('/api/m/files/thumb?area=1&path=a.jpg&size=256&v=1700000000')
    for (const n of ['a.CR3', 'b.nef', 'c.dng', 'd.mkv', 'e.heic', 'f.avif', 'g.tif', 'h.ico', 'i.mp3', 'j.odt', 'k.docx', 'l.mobi', 'm.svg', 'n.doc', 'o.xls', 'p.txt', 'q.ppt', 'r.rtf']) {
      expect(hasThumb(n)).toBe(true)
    }
    expect(hasThumb('a.ts')).toBe(false)
    expect(hasThumb('a.docm')).toBe(false)
  })

  it('shows SVG as the file itself and previews formats browsers cannot show', () => {
    expect(thumbUrl(1, 'logo.svg', 512, 5)).toBe('/api/m/files/file?area=1&path=logo.svg&v=5')
    expect(thumbSrcset(1, 'logo.svg')).toBe('')
    expect(thumbSrcset(1, 'a.jpg')).toContain('size=512')
    expect(needsPreview('Foto.CR2')).toBe(true)
    expect(needsPreview('handy.HEIC')).toBe(true)
    expect(needsPreview('scan.tiff')).toBe(true)
    expect(needsPreview('bild.avif')).toBe(false)
    expect(needsPreview('bild.jpg')).toBe(false)
    expect(fileKind('foto.arw')).toBe('image')
    expect(previewUrl(2, 'x y.nef', 9)).toBe('/api/m/files/preview?area=2&path=x+y.nef&v=9')
  })
})

describe('snippetParts', () => {
  it('splits highlighted parts without producing html', () => {
    expect(snippetParts('ein \x02Rezept\x03 mit <b>')).toEqual([
      { text: 'ein ', mark: false },
      { text: 'Rezept', mark: true },
      { text: ' mit <b>', mark: false },
    ])
    expect(snippetParts('')).toEqual([])
    expect(snippetParts('\x02offen')).toEqual([{ text: 'offen', mark: true }])
  })
})

describe('selection', () => {
  it('builds the zip url for several items', () => {
    expect(zipMultiUrl(4, 'Urlaub', ['a b.jpg', 'Tag 1'])).toBe('/api/m/files/zipmulti?area=4&path=Urlaub&item=a+b.jpg&item=Tag+1')
  })

  it('downloads a single file directly and everything else as zip', () => {
    const file = { name: 'a.pdf', path: 'x/a.pdf', isDir: false }
    const dir = { name: 'b', path: 'x/b', isDir: true }
    expect(downloadUrlFor(1, 'x', [file])).toBe('/api/m/files/file?area=1&path=x%2Fa.pdf&download=1')
    expect(downloadUrlFor(1, 'x', [dir])).toContain('/zipmulti?')
    expect(downloadUrlFor(1, 'x', [file, dir])).toBe('/api/m/files/zipmulti?area=1&path=x&item=a.pdf&item=b')
  })
})

describe('canDropInto', () => {
  const drag = { area: 1, paths: ['Fotos/a.jpg', 'Fotos/Juni'] }

  it('accepts other folders and other areas', () => {
    expect(canDropInto(drag, 1, 'Archiv')).toBe(true)
    expect(canDropInto(drag, 1, '')).toBe(true)
    expect(canDropInto(drag, 2, 'Fotos')).toBe(true)
  })

  it('refuses the item itself, its inside and the folder it already lies in', () => {
    expect(canDropInto(drag, 1, 'Fotos/Juni')).toBe(false)
    expect(canDropInto(drag, 1, 'Fotos/Juni/Tag 1')).toBe(false)
    expect(canDropInto(drag, 1, 'Fotos')).toBe(false)
    expect(canDropInto({ area: 1, paths: ['Fotos/a.jpg', 'b.txt'] }, 1, 'Fotos')).toBe(true)
  })

  it('refuses empty drags', () => {
    expect(canDropInto(null, 1, 'x')).toBe(false)
    expect(canDropInto({ area: 1, paths: [] }, 1, 'x')).toBe(false)
  })
})

describe('show in folder', () => {
  it('names the file in the address of its folder', () => {
    const r = revealRoute(7, 'Fotos 2024/ä#?%&=.jpg')
    expect(parseRest(r.slice('/m/files/'.length))).toEqual({ area: 7, path: 'Fotos 2024', select: 'ä#?%&=.jpg' })
    expect(parseRest(revealRoute(7, 'a.jpg').slice('/m/files/'.length))).toEqual({ area: 7, path: '', select: 'a.jpg' })
  })
  it('ignores names with a slash and keeps open apart', () => {
    expect(parseRest('7/x?select=a%2Fb')).toEqual({ area: 7, path: 'x' })
    expect(parseRest('7/x?open=a.jpg')).toEqual({ area: 7, path: 'x', open: 'a.jpg' })
  })
})

describe('homeInbox', () => {
  it('takes the oldest own inbox, else any readable one', () => {
    const list = [{ id: 9, own: true }, { id: 2, shared: true }, { id: 4, own: true }]
    expect(homeInbox(list).id).toBe(4)
    expect(homeInbox([{ id: 2, shared: true }]).id).toBe(2)
    expect(homeInbox([])).toBe(null)
    expect(homeInbox(null)).toBe(null)
  })
})
