// Hilfen für die Ablage, ohne Svelte und ohne Netz, damit sie für sich testbar sind.
import { srcsetOf } from './srcset.js'
import { parseCompareQuery } from './compare.js'
import { parseVersionsQuery } from './versions.js'

// Kamera-RAW: der Server liefert das eingebettete JPEG als Vorschau (internal/modules/files/raw.go).
const rawExts = [
  'cr2', 'cr3', 'nef', 'nrw', 'arw', 'sr2', 'dng', 'raf', 'orf', 'rw2', 'pef', 'srw', 'kdc', '3fr', 'iiq', 'rwl', 'erf', 'mrw',
  'srf', 'arq', 'fff', 'mef', 'mos', 'dcr', 'cap', 'raw', 'crw', 'x3f',
]

// Bildformate, die der Server über ffmpeg bzw. aus dem ZIP von Malprogrammen liest
// (internal/modules/files/thumbextra.go); Browser zeigen sie nicht selbst.
const extraImageExts = [
  'jxl', 'jp2', 'j2k', 'jph', 'j2c', 'jpc', 'jpf', 'jhc', 'psd', 'exr', 'hdr', 'rgbe', 'pfm',
  'wbmp', 'qoi', 'tga', 'dds', 'pcx', 'sgi', 'xbm', 'xpm', 'ras', 'ppm', 'pgm', 'pbm', 'pnm', 'pam',
  'ora', 'kra',
]

const kinds = {
  image: [
    'jpg', 'jpeg', 'jpe', 'jfif', 'jps', 'png', 'apng', 'gif', 'webp', 'avif', 'bmp', 'ico', 'svg', 'tif', 'tiff',
    'heic', 'heif', 'hif', ...rawExts, ...extraImageExts,
  ],
  video: ['mp4', 'm4v', 'webm', 'mov'],
  audio: ['mp3', 'm4a', 'ogg', 'oga', 'opus', 'flac', 'wav'],
  pdf: ['pdf'],
  markdown: ['md', 'markdown'],
  text: [
    'txt', 'text', 'csv', 'tsv', 'log', 'json', 'yaml', 'yml', 'toml', 'ini', 'conf', 'cfg',
    'xml', 'html', 'htm', 'sh', 'go', 'py', 'js', 'ts', 'sql', 'env',
  ],
  archive: ['zip', 'tar', 'gz', 'tgz', '7z', 'rar', 'xz', 'bz2'],
  // E-Books öffnet der Leser (files/BookReader.svelte).
  // Gespeicherte Mails zeigt der Leser des Mail-Clients (mail/EmlView.svelte).
  mail: ['eml'],
  book: ['epub', 'mobi', 'azw3', 'azw', 'cbz', 'cbr', 'cb7', 'fb2'],
}

const byExt = new Map()
for (const [kind, exts] of Object.entries(kinds)) for (const e of exts) byExt.set(e, kind)

// fileKind ordnet einen Dateinamen einer Art zu, nach der Betrachter und Symbol gewählt werden.
export function fileKind(name) {
  const i = name.lastIndexOf('.')
  if (i <= 0) return 'other'
  return byExt.get(name.slice(i + 1).toLowerCase()) ?? 'other'
}

// Arten, die der Betrachter selbst anzeigen kann.
export function canPreview(name) {
  return fileKind(name) !== 'other' && fileKind(name) !== 'archive'
}

export function joinPath(dir, name) {
  return dir ? `${dir}/${name}` : name
}

export function parentPath(p) {
  const i = p.lastIndexOf('/')
  return i < 0 ? '' : p.slice(0, i)
}

export function baseName(p) {
  return p.slice(p.lastIndexOf('/') + 1)
}

// isWithin: liegt p in base oder ist es base selbst? "" ist die Wurzel.
export function isWithin(p, base) {
  return base === '' || p === base || p.startsWith(base + '/')
}

// fileUrl ist die Adresse einer Datei für Anzeige oder Download.
export function fileUrl(area, path, download = false) {
  const q = new URLSearchParams({ area: String(area), path })
  if (download) q.set('download', '1')
  return `/api/m/files/file?${q}`
}

export function zipUrl(area, path) {
  return `/api/m/files/zip?${new URLSearchParams({ area: String(area), path })}`
}

// zipMultiUrl ist die Adresse, unter der mehrere Einträge eines Ordners als eine ZIP-Datei kommen.
export function zipMultiUrl(area, dir, names) {
  const q = new URLSearchParams({ area: String(area), path: dir })
  for (const n of names) q.append('item', n)
  return `/api/m/files/zipmulti?${q}`
}

// downloadUrlFor wählt für eine Auswahl den passenden Download: eine einzelne Datei direkt, alles
// andere (ein Ordner, mehrere Einträge) als ZIP. items stammen alle aus dem Ordner dir.
export function downloadUrlFor(area, dir, items) {
  if (items.length === 1 && !items[0].isDir) return fileUrl(area, items[0].path, true)
  return zipMultiUrl(area, dir, items.map((i) => i.name))
}

// Ziehen und Ablegen innerhalb der Ablage. Der eigene Datentyp unterscheidet es vom Ziehen von
// Dateien aus dem System (Typ "Files"), das hochlädt.
export const DRAG_TYPE = 'application/x-ferrumnix-items'

// canDropInto sagt, ob gezogene Einträge ({ area, paths }) in den Ordner targetPath des Bereichs
// targetArea abgelegt werden dürfen: nicht auf sich selbst, nicht in sich selbst und nicht
// dorthin, wo ohnehin alle schon liegen.
export function canDropInto(drag, targetArea, targetPath) {
  if (!drag || !drag.paths || drag.paths.length === 0) return false
  if (drag.area !== targetArea) return true
  if (drag.paths.some((p) => isWithin(targetPath, p))) return false
  return !drag.paths.every((p) => parentPath(p) === targetPath)
}

// crumbs zerlegt einen Pfad in Brotkrumen. Oberhalb des Einstiegspunkts darf das Konto nicht
// lesen; diese Teile erscheinen zusammengefasst als ein nicht anklickbarer Anfang.
export function crumbs(path, entryPoint = '') {
  const out = []
  const parts = path ? path.split('/') : []
  const entryDepth = entryPoint ? entryPoint.split('/').length : 0
  let acc = ''
  parts.forEach((part, i) => {
    acc = joinPath(acc, part)
    out.push({ name: part, path: acc, reachable: i + 1 >= entryDepth })
  })
  return out
}

// entryPointFor wählt den Einstiegspunkt, unter dem ein Pfad liegt.
export function entryPointFor(area, path) {
  if (!area) return ''
  const eps = area.entryPoints || ['']
  let best = null
  for (const ep of eps) if (isWithin(path, ep) && (best === null || ep.length > best.length)) best = ep
  return best ?? eps[0]
}

// Adresse in der Oberfläche: /m/files/<Bereich>/<Pfad>, jeder Teil einzeln kodiert.
export function routeFor(area, path) {
  const tail = path ? '/' + path.split('/').map(encodeURIComponent).join('/') : ''
  return `/m/files/${area}${tail}`
}

// revealRoute führt zu einer Datei in ihrem Ordner: die Ablage wählt sie dort aus (Abfrage select)
// und nimmt die Abfrage gleich wieder aus der Adresse. Anders als open öffnet das nichts.
export function revealRoute(area, path) {
  return routeFor(area, parentPath(path)) + '?select=' + encodeURIComponent(path.split('/').pop())
}

// Schnellfilter der linken Leiste: alle Fotos, Videos, Musik oder Dokumente über alle Bereiche.
export const filterKinds = ['image', 'video', 'audio', 'document']

// docsRoute ist die Adresse der Ansicht Dokumente, mit Eingang der Eingangs-Modus.
// Mit view eine gespeicherte Ansicht.
// filter: { tag, correspondent, type } aus der linken Leiste (nur ohne Eingang und Ansicht).
export function docsRoute(inbox = null, view = null, filter = null) {
  if (view) return `/m/files/docs?view=${view}`
  if (inbox) return `/m/files/docs?inbox=${inbox}`
  if (filter?.tag) return `/m/files/docs?tag=${filter.tag}`
  if (filter?.correspondent) return `/m/files/docs?correspondent=${filter.correspondent}`
  if (filter?.type) return `/m/files/docs?type=${filter.type}`
  return '/m/files/docs'
}

// myInboxRoute: der persönliche Eingang, ohne seine Nummer zu kennen (Eintrag "Eingang" der
// Navigation); die Ablage leitet auf die Adresse mit Nummer weiter (homeInbox).
export const myInboxRoute = '/m/files/docs?inbox=mine'

// homeInbox wählt aus den lesbaren Eingängen (GET /docs/inboxes) den persönlichen: den ältesten, der
// dem Konto gehört, wie auf dem Server. Ohne eigenen der erste andere, ohne einen null.
export function homeInbox(inboxes) {
  const list = inboxes || []
  return list.filter((i) => i.own).sort((a, b) => a.id - b.id)[0] || list[0] || null
}

// Seiten unter "Verwalten" in der Sicht Dokumente, in der Reihenfolge der linken Leiste.
export const manageKinds = ['correspondents', 'tags', 'types', 'storagepaths', 'rules', 'inboxes', 'mailboxes', 'views']

// manageRoute ist die Adresse einer Seite unter "Verwalten"; mit grant öffnet die Seite gleich
// den Dialog "Zugriff" dieses Eintrags.
export function manageRoute(kind, grant = 0) {
  return `/m/files/docs/manage/${kind}` + (grant ? `?grant=${grant}` : '')
}

export function kindRoute(kind) {
  return `/m/files/kind/${kind}`
}

// trashRoute ist die Adresse des Papierkorbs; mit area der eines bestimmten Bereichs, ohne die
// Papierkörbe aller Bereiche zusammen (gelöschte Dokumente liegen im Bereich ihrer Datei).
export function trashRoute(area = null) {
  return '/m/files/trash' + (area ? `?area=${area}` : '')
}

// parseRest liest den Teil der Adresse nach /m/files/ zurück: { area, path } für einen Ordner
// oder { kind } für einen Schnellfilter.
export function parseRest(rest) {
  if (!rest) return { area: null, path: '' }
  const [pathPart, query] = rest.split('?')
  const parts = pathPart.split('/').filter(Boolean)
  if (parts.length === 0) return { area: null, path: '' }
  if (parts[0] === 'shares') return { area: null, path: '', shares: true }
  if (parts[0] === 'compare') {
    const pair = parseCompareQuery(query)
    return pair ? { area: null, path: '', compare: pair } : { area: null, path: '' }
  }
  if (parts[0] === 'versions') {
    const v = parseVersionsQuery(query)
    return v ? { area: null, path: '', versions: v } : { area: null, path: '' }
  }
  if (parts[0] === 'trash') {
    const a = Number(new URLSearchParams(query || '').get('area'))
    return { area: null, path: '', trash: true, trashArea: Number.isInteger(a) && a > 0 ? a : null }
  }
  if (parts[0] === 'docs' && parts[1] === 'manage') {
    const kind = manageKinds.includes(parts[2]) ? parts[2] : manageKinds[0]
    const out = { area: null, path: '', docs: true, manage: kind, inbox: null, view: null }
    const grant = Number(new URLSearchParams(query || '').get('grant'))
    if (Number.isInteger(grant) && grant > 0) out.grant = grant
    return out
  }
  if (parts[0] === 'docs') {
    const params = new URLSearchParams(query || '')
    const inbox = Number(params.get('inbox'))
    const view = Number(params.get('view'))
    const out = {
      area: null,
      path: '',
      docs: true,
      inbox: Number.isInteger(inbox) && inbox > 0 ? inbox : null,
      view: Number.isInteger(view) && view > 0 ? view : null,
    }
    if (params.get('inbox') === 'mine') out.myInbox = true
    // Filter aus der linken Leiste: nur dabei, wenn gesetzt (-1: ohne, withoutFilter in docsearch.js).
    const filterId = (n) => Number.isInteger(n) && (n > 0 || n === -1)
    const tag = Number(params.get('tag'))
    const corr = Number(params.get('correspondent'))
    const type = Number(params.get('type'))
    if (filterId(tag)) out.tag = tag
    if (filterId(corr)) out.correspondent = corr
    if (filterId(type)) out.type = type
    return out
  }
  if (parts[0] === 'kind') {
    return filterKinds.includes(parts[1]) ? { area: null, path: '', kind: parts[1] } : { area: null, path: '' }
  }
  const area = Number(parts[0])
  if (!Number.isInteger(area) || area <= 0) return { area: null, path: '' }
  // open: Name einer Datei im Ordner, die gleich im Betrachter erscheinen soll (Links aus der
  // Übersicht).
  // select: Name eines Eintrags, der ausgewählt werden soll (revealRoute).
  const extra = {}
  for (const k of ['open', 'select']) {
    const name = new URLSearchParams(query || '').get(k)
    if (name && !name.includes('/')) extra[k] = name
  }
  try {
    return { area, path: parts.slice(1).map(decodeURIComponent).join('/'), ...extra }
  } catch {
    return { area, path: '', ...extra }
  }
}

// snippetParts zerlegt einen Suchauszug mit den Marken \x02 und \x03 in Stücke mit und ohne
// Hervorhebung. Die Oberfläche setzt sie als Text ein; es entsteht nie HTML aus Dateiinhalt.
export function snippetParts(snippet) {
  const out = []
  let rest = snippet || ''
  while (rest) {
    const s = rest.indexOf('\x02')
    if (s < 0) {
      out.push({ text: rest, mark: false })
      break
    }
    if (s > 0) out.push({ text: rest.slice(0, s), mark: false })
    const e = rest.indexOf('\x03', s + 1)
    if (e < 0) {
      out.push({ text: rest.slice(s + 1), mark: true })
      break
    }
    out.push({ text: rest.slice(s + 1, e), mark: true })
    rest = rest.slice(e + 1)
  }
  return out
}

// Dateien mit Vorschaubild; dieselbe Liste wie thumbSourceByExt in
// internal/modules/files/thumbformats.go. SVG rastert der Server nicht: dafür zeigt die Kachel die
// Datei selbst (als <img> laufen nie Skripte).
const thumbExts = new Set([
  'jpg', 'jpeg', 'jpe', 'jfif', 'jps', 'png', 'apng', 'gif', 'webp', 'bmp', 'pdf',
  'epub', 'cbz', 'cbr', 'cb7', 'mobi', 'azw3', 'azw',
  'mp4', 'm4v', 'mov', 'mkv', 'webm', 'avi', '3gp', 'mts', 'm2ts', 'wmv', 'flv', 'mpg', 'mpeg',
  'heic', 'heif', 'hif', 'avif', 'tif', 'tiff', 'ico', 'cur',
  'mp3', 'm4a', 'm4b', 'flac', 'ogg', 'oga', 'opus',
  'odt', 'ods', 'odp', 'odg', 'docx', 'xlsx', 'pptx',
  // erste Seite über x2t (Euro-Office) auf dem Server; ohne x2t zeigt die Oberfläche das Symbol
  'doc', 'xls', 'ppt', 'rtf', 'txt',
  'svg', ...rawExts, ...extraImageExts,
])

// Bildformate, die Browser nicht selbst zeigen: der Betrachter holt ein großes JPEG über /preview
// (hasPreview im Server).
const previewExts = new Set(['tif', 'tiff', 'heic', 'heif', 'hif', ...rawExts, ...extraImageExts])

const extOf = (name) => {
  const i = (name || '').lastIndexOf('.')
  return i > 0 ? name.slice(i + 1).toLowerCase() : ''
}

export function hasThumb(name) {
  return thumbExts.has(extOf(name))
}

// Comics als RAR oder 7z liest der Browser nicht selbst: der Server liefert sie als CBZ umgepackt.
export const needsComicRepack = (name) => ['cbr', 'cb7'].includes(extOf(name))

export function comicUrl(area, path) {
  return `/api/m/files/books/comic?${new URLSearchParams({ area: String(area), path })}`
}

export const isSvg = (name) => extOf(name) === 'svg'

// needsPreview: Bild, das der Betrachter über /preview statt über die Datei zeigt.
export function needsPreview(name) {
  return previewExts.has(extOf(name))
}

// previewUrl ist die Adresse der großen Vorschau für den Betrachter.
export function previewUrl(area, path, v = 0) {
  const q = new URLSearchParams({ area: String(area), path })
  if (v) q.set('v', String(v))
  return `/api/m/files/preview?${q}`
}

// thumbUrl: v (Änderungszeit) gehört in die Adresse, weil der Browser Vorschaubilder einen Tag
// lang zwischenspeichert; ändert sich die Datei, ändert sich so auch die Adresse. Bei SVG ist es
// die Datei selbst.
export function thumbUrl(area, path, size = 256, v = 0) {
  if (isSvg(path)) {
    const q = new URLSearchParams({ area: String(area), path })
    if (v) q.set('v', String(v))
    return `/api/m/files/file?${q}`
  }
  const q = new URLSearchParams({ area: String(area), path, size: String(size) })
  if (v) q.set('v', String(v))
  return `/api/m/files/thumb?${q}`
}

// thumbSrcset: alle Kanten eines Vorschaubilds für srcset (lib/srcset.js); SVG hat nur eine Adresse.
export function thumbSrcset(area, path, v = 0, opts = {}) {
  if (isSvg(path)) return ''
  return srcsetOf((e) => thumbUrl(area, path, e, v), opts)
}

// sortEntries sortiert eine Ordnerliste: Ordner immer zuerst, dann nach Name, Datum oder
// Größe, auf- oder absteigend. Namen natürlich sortiert ("2" vor "10"), ohne Groß/Klein.
const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

export function sortEntries(entries, by = 'name', desc = false) {
  const dir = desc ? -1 : 1
  return [...entries].sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1
    let c = 0
    if (by === 'mtime') c = a.mtime - b.mtime
    else if (by === 'size') c = (a.size || 0) - (b.size || 0)
    if (c === 0) c = collator.compare(a.name, b.name)
    return c * dir
  })
}

// Stufen der Rechte, wie sie der Server kennt.
export const Level = { none: 0, read: 1, write: 2, manage: 3 }

// Bildquellen im Betrachter (Patrick, 2026-12-11: Blättern war langsam, jedes Foto kam als ganzes
// Original von mehreren MB). Große JPEG zeigt er in der Fassung mit Kante 2048 (Zwischenspeicher
// des Servers), das Original erst beim stärkeren Zoomen; davor steht sofort die Kachel 512.
// Andere Formate und kleine Dateien kommen wie bisher als Original.
export const VIEWER_SCREEN_EDGE = 2048
const screenMinBytes = 1_000_000

export function viewerImage(area, file, original) {
  const big = /\.(jpe?g|jpe|jfif)$/i.test(file.name || file.path || '') && (file.size || 0) > screenMinBytes
  return {
    src: big ? thumbUrl(area, file.path, VIEWER_SCREEN_EDGE, file.mtime) : original,
    full: big ? original : '',
    placeholder: hasThumb(file.name || file.path || '') ? thumbUrl(area, file.path, 512, file.mtime) : '',
  }
}
