// Angaben eines Fotos für die Details im Betrachter (Knopf i): aus der Sicht Fotos (/photos/item)
// und aus der Ablage (/info) in eine gemeinsame Form gebracht, daraus die Zeilen mit Bezeichnung
// links und Wert rechts. Leere Angaben fallen weg.
import { fileTypeOf, labelOf } from './photos.js'
import { parentPath } from './files.js'

// Ruhezeit der Maus, nach der die Leisten über einem Bild ausblenden. Mit dem Finger blenden sie
// nie von selbst aus, dort schaltet ein Tipp (wie in der Handy-Ansicht von FerrumPix).
export const chromeHideMs = 5000

// autoHides: blenden die Leisten nach der Ruhezeit aus? Nur mit der Maus und nie, solange die
// Details offen sind.
export const autoHides = (pointer, infoOpen) => pointer === 'mouse' && !infoOpen

const round = (n) => String(Math.round(n * 100) / 100)

// resolutionText: "6000 x 4000, 24 MP"; Megapixel ab 0,1, unter 10 mit einer Nachkommastelle.
export function resolutionText(w, h, lang) {
  if (!(w > 0 && h > 0)) return ''
  const mp = (w * h) / 1e6
  if (mp < 0.1) return `${w} x ${h}`
  const n = new Intl.NumberFormat(lang || undefined, { maximumFractionDigits: mp >= 10 ? 0 : 1 }).format(mp)
  return `${w} x ${h}, ${n} MP`
}

// exposureText: Blende, Belichtungszeit, ISO und Brennweite in einer Zeile.
export function exposureText(d) {
  return [
    d.aperture > 0 ? 'f/' + round(d.aperture) : '',
    d.exposure ? d.exposure + ' s' : '',
    d.iso > 0 ? 'ISO ' + d.iso : '',
    d.focal > 0 ? round(d.focal) + ' mm' : '',
  ]
    .filter(Boolean)
    .join(', ')
}

const folderOf = (areaName, path) => {
  const dir = parentPath(path || '')
  return [areaName, dir].filter(Boolean).join(' / ')
}

// photoDetails: Antwort von /photos/item. taken ist der fertige Text des Aufnahmedatums.
export function photoDetails(res, taken = '') {
  const it = res?.item || {}
  return {
    name: it.name || '',
    folder: folderOf(res?.areaName, it.path),
    w: it.w || 0,
    h: it.h || 0,
    size: it.size || 0,
    format: fileTypeOf(it.path),
    pair: it.pair || '',
    live: !!it.live,
    taken,
    takenSrc: res?.takenSrc || '',
    camera: res?.camera || [res?.make, res?.model].filter(Boolean).join(' '),
    lens: res?.lens || '',
    aperture: res?.aperture || 0,
    exposure: res?.exposure || '',
    iso: res?.iso || 0,
    focal: res?.focal || 0,
    keywords: (res?.keywords || []).map((k) => k.name).filter(Boolean),
    label: it.label || '',
    place: null,
  }
}

// fileDetails: Antwort von /info der Ablage zu einer Datei des Betrachters; areaName ist der Name
// des Bereichs für die Zeile Ordner.
export function fileDetails(info, file, taken = '', areaName = '') {
  const ex = info?.exif || {}
  return {
    name: file?.name || '',
    folder: folderOf(areaName, file?.path),
    w: info?.width || 0,
    h: info?.height || 0,
    size: file?.size ?? info?.size ?? 0,
    format: fileTypeOf(file?.path || file?.name),
    pair: '',
    live: false,
    taken,
    takenSrc: '',
    camera: [ex.make, ex.model].filter(Boolean).join(' '),
    lens: ex.lens || '',
    aperture: ex.fNumber || 0,
    exposure: ex.exposureTime || '',
    iso: ex.iso || 0,
    focal: ex.focalLength || 0,
    keywords: [],
    label: '',
    place: ex.gpsLat !== undefined && ex.gpsLon !== undefined ? { lat: ex.gpsLat, lon: ex.gpsLon } : null,
  }
}

// infoRows: Zeilen in der Reihenfolge der Handy-Ansicht von FerrumPix. type sagt, wie der Wert
// gezeigt wird: text, chips (Liste), label (Farbetikett mit Punkt), place (Link auf die Karte).
export function infoRows(d, t, lang, formatBytes) {
  if (!d) return []
  const rows = []
  const add = (id, label, value, type = 'text') => {
    if (value === undefined || value === null || value === '' || (Array.isArray(value) && !value.length)) return
    rows.push({ id, label, value, type })
  }
  add('folder', t('viewer.info.folder'), d.folder)
  add('resolution', t('viewer.info.resolution'), resolutionText(d.w, d.h, lang))
  add('size', t('viewer.info.size'), d.size > 0 ? formatBytes(d.size) : '')
  add('format', t('viewer.info.format'), [d.format, d.pair ? '+ ' + d.pair : ''].filter(Boolean).join(' '))
  if (d.live) add('live', t('viewer.info.motion'), 'Live Photo')
  const src = d.takenSrc === 'name' ? t('viewer.info.fromName') : d.takenSrc === 'mtime' ? t('viewer.info.fromFile') : ''
  add('taken', t('viewer.info.taken'), d.taken ? d.taken + (src ? ' (' + src + ')' : '') : '')
  add('camera', t('viewer.info.camera'), d.camera)
  add('lens', t('viewer.info.lens'), d.lens)
  add('exposure', t('viewer.info.exposure'), exposureText(d))
  if (d.place) add('place', t('viewer.info.place'), d.place, 'place')
  add('keywords', t('viewer.info.keywords'), d.keywords, 'chips')
  if (d.label) {
    const l = labelOf(d.label)
    add('label', t('viewer.info.label'), { hex: d.label, name: l ? t('photos.label.' + l.id) : d.label }, 'label')
  }
  return rows
}
