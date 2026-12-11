// PDF-Werkzeuge: Seiten drehen, löschen, umsortieren, teilen und zusammenführen, dazu der
// erweiterte Editor (Seiten aus mehreren Dateien, Zuschnitt,
// Hälften, Leerseiten, Metadaten, Export als Bild). Die Arbeit macht der Server (qpdf bzw.
// pikepdf); hier liegen die Aufrufe und die reinen Hilfen für den Dialog.
import { get, post } from './api.js'

const base = '/m/files'

let toolsPromise = null

// pdfTools fragt einmal je Seitenaufruf, ob der Server die Werkzeuge hat.
export function pdfTools() {
  if (!toolsPromise) toolsPromise = get(`${base}/pdf/tools`).catch(() => ({ available: false, preview: false }))
  return toolsPromise
}

// withDoc hängt die Nummer eines Dokuments an eine Adresse: dann gilt für genau dessen Datei das
// Recht aus der Sicht Dokumente (auch ohne Ordnerrecht). 0 heißt Ablage wie bisher.
export function withDoc(url, doc) {
  if (!doc) return url
  return url + (url.includes('?') ? '&' : '?') + 'asDoc=' + doc
}

export const pdfInfo = (area, path, doc = 0) =>
  get(withDoc(`${base}/pdf/info?${new URLSearchParams({ area: String(area), path })}`, doc))

export const editPdf = (body, doc = 0) => post(withDoc(`${base}/pdf/edit`, doc), body)
export const splitPdf = (body) => post(`${base}/pdf/split`, body)
export const mergePdf = (body) => post(`${base}/pdf/merge`, body)
export const buildPdf = (body, doc = 0) => post(withDoc(`${base}/pdf/build`, doc), body)
export const exportPdf = (body, doc = 0) => post(withDoc(`${base}/pdf/export`, doc), body)
export const autocrop = (area, path, page, doc = 0) =>
  get(withDoc(`${base}/pdf/autocrop?${new URLSearchParams({ area: String(area), path, page: String(page) })}`, doc))

// pdfPageUrl ist die Vorschau einer Seite. v (Änderungszeit) macht die Adresse neu, wenn sich die
// Datei ändert, denn der Browser speichert Vorschauen einen Tag lang.
export function pdfPageUrl(area, path, page, size = 256, v = 0, doc = 0) {
  const q = new URLSearchParams({ area: String(area), path, page: String(page), size: String(size) })
  if (v) q.set('v', String(v))
  return withDoc(`/api${base}/pdfpage?${q}`, doc)
}

export function isPdf(name) {
  return /\.pdf$/i.test(name || '')
}

// rotateBy dreht um delta Grad (90 oder -90) und bleibt bei 0, 90, 180 oder 270.
export function rotateBy(angle, delta) {
  return (((angle + delta) % 360) + 360) % 360
}

// newPages baut die Seitenliste für den Dialog: jede Seite mit eigener Kennung, damit Ziehen und
// Rückgängig auch nach dem Umsortieren die richtige Seite treffen.
// src ist die Nummer der Quelle (0 ist die geöffnete Datei), crop ein Zuschnitt in Anteilen der
// Seite ohne die Drehung aus dem Editor, blank eine Leerseite in Punkt.
export function newPages(count, src = 0, firstId = 1) {
  return Array.from({ length: count }, (_, i) => ({ id: firstId + i, src, n: i + 1, rotate: 0, crop: null, blank: null, deleted: false }))
}

// nextId ist eine noch freie Kennung für neue Seiten.
export function nextId(pages) {
  return pages.reduce((m, p) => Math.max(m, p.id), 0) + 1
}

// pagesBody wandelt die Liste in den Körper für den Server: Reihenfolge wie angezeigt, gelöschte
// Seiten fallen weg.
export function pagesBody(pages) {
  return pages.filter((p) => !p.deleted).map((p) => ({ n: p.n, rotate: p.rotate }))
}

// buildPages ist der Körper für POST /pdf/build: alle Angaben je Seite.
export function buildPages(pages) {
  return pages
    .filter((p) => !p.deleted)
    .map((p) => {
      if (p.blank) return { blank: { w: p.blank.w, h: p.blank.h }, rotate: p.rotate }
      const out = { src: p.src || 0, n: p.n, rotate: p.rotate }
      if (p.crop) out.crop = { ...p.crop }
      return out
    })
}

// needsKit sagt, ob die Seiten nur mit pikepdf gebaut werden können (andere Quellen, Zuschnitt,
// Leerseiten); sonst genügt der einfache Weg über qpdf.
export function needsKit(pages) {
  return pages.some((p) => !p.deleted && (p.blank || p.crop || (p.src || 0) !== 0))
}

// moveItem verschiebt ein Element von Position from nach to.
export function moveItem(list, from, to) {
  if (from === to || from < 0 || to < 0 || from >= list.length || to >= list.length) return list
  const out = list.slice()
  const [it] = out.splice(from, 1)
  out.splice(to, 0, it)
  return out
}

// segments teilt die sichtbaren Seiten an Schnittmarken. marks sind Kennungen von Seiten, NACH
// denen geteilt wird; every heißt nach jeder Seite. Gelöschte Seiten zählen nicht.
export function segments(pages, marks = new Set(), every = false) {
  const visible = pages.filter((p) => !p.deleted)
  const out = []
  let cur = []
  visible.forEach((p, i) => {
    cur.push(p)
    if (every || (marks.has(p.id) && i < visible.length - 1)) {
      out.push(cur)
      cur = []
    }
  })
  if (cur.length) out.push(cur)
  return out
}

// selectedGroups liefert die ausgewählten, nicht gelöschten Seiten in Anzeigereihenfolge.
export function selectedPages(pages, selected) {
  return pages.filter((p) => !p.deleted && selected.has(p.id))
}

// changed sagt, ob der Dialog etwas zu speichern hat.
export function changed(pages) {
  return pages.some((p, i) => p.deleted || p.rotate !== 0 || p.n !== i + 1 || p.blank || p.crop || (p.src || 0) !== 0)
}

// --- Verlauf für Rückgängig und Wiederholen ---

// Ein Verlauf ist { past, present, future }; push legt einen neuen Stand ab und verwirft, was
// wiederholt werden könnte. Höchstens limit Schritte zurück.
export function historyNew(present) {
  return { past: [], present, future: [] }
}

export function historyPush(h, next, limit = 200) {
  const past = [...h.past, h.present]
  if (past.length > limit) past.shift()
  return { past, present: next, future: [] }
}

export function historyUndo(h) {
  if (!h.past.length) return h
  return { past: h.past.slice(0, -1), present: h.past[h.past.length - 1], future: [h.present, ...h.future] }
}

export function historyRedo(h) {
  if (!h.future.length) return h
  return { past: [...h.past, h.present], present: h.future[0], future: h.future.slice(1) }
}

// --- Auswahl ---

// parseRange liest "1-3, 7, 10-" (Positionen ab 1 unter count Seiten) in eine Menge von
// Positionen ab 0. Ungültiges ergibt null.
export function parseRange(text, count) {
  const out = new Set()
  const parts = (text || '').split(',').map((s) => s.trim()).filter(Boolean)
  if (!parts.length) return null
  for (const part of parts) {
    const m = /^(\d*)\s*(-)?\s*(\d*)$/.exec(part)
    if (!m || (!m[1] && !m[3])) return null
    const a = m[1] ? Number(m[1]) : 1
    const b = m[2] ? (m[3] ? Number(m[3]) : count) : a
    if (a < 1 || b < a || b > count) return null
    for (let i = a; i <= b; i++) out.add(i - 1)
  }
  return out
}

// selectBy liefert die Kennungen der sichtbaren Seiten nach Art: all, odd, even (nach Position
// ab 1) oder invert (bezogen auf current).
export function selectBy(pages, kind, current = new Set()) {
  const visible = pages.filter((p) => !p.deleted)
  const ids = visible.filter((p, i) => {
    if (kind === 'odd') return i % 2 === 0
    if (kind === 'even') return i % 2 === 1
    if (kind === 'invert') return !current.has(p.id)
    return true
  })
  return new Set(ids.map((p) => p.id))
}

// --- Anordnen ---

// arrange ordnet nur die sichtbaren Seiten neu; gelöschte bleiben an ihrem Platz in der Liste.
function arrange(pages, fn) {
  const visible = pages.filter((p) => !p.deleted)
  const order = fn(visible)
  let k = 0
  return pages.map((p) => (p.deleted ? p : order[k++]))
}

export function reversePages(pages) {
  return arrange(pages, (v) => v.slice().reverse())
}

// swapPairs tauscht 1 mit 2, 3 mit 4 und so weiter (ungerade und gerade Seiten tauschen).
export function swapPairs(pages) {
  return arrange(pages, (v) => {
    const out = v.slice()
    for (let i = 0; i + 1 < out.length; i += 2) [out[i], out[i + 1]] = [out[i + 1], out[i]]
    return out
  })
}

// interleave verzahnt einen beidseitig gescannten Stapel: zuerst alle Vorderseiten, danach die
// Rückseiten in umgekehrter Reihenfolge (so kommt der umgedrehte Stapel aus dem Einzug).
// Ergebnis: Vorderseite 1, Rückseite 1, Vorderseite 2, ...
export function interleave(pages) {
  return arrange(pages, (v) => {
    const front = v.slice(0, Math.ceil(v.length / 2))
    const back = v.slice(front.length).reverse()
    const out = []
    front.forEach((p, i) => {
      out.push(p)
      if (back[i]) out.push(back[i])
    })
    return out
  })
}

// --- Zuschnitt ---

const full = { x0: 0, y0: 0, x1: 1, y1: 1 }
const round4 = (v) => Math.round(v * 10000) / 10000

// toUnrotated rechnet ein Rechteck aus der Ansicht mit Drehung rotate (im Uhrzeigersinn) in die
// Ansicht ohne Drehung um, fromUnrotated zurück. Anteile 0 bis 1, oben links 0, 0.
export function toUnrotated(r, rotate) {
  const map = (u, v) => {
    if (rotate === 90) return [v, 1 - u]
    if (rotate === 180) return [1 - u, 1 - v]
    if (rotate === 270) return [1 - v, u]
    return [u, v]
  }
  const [a, b] = map(r.x0, r.y0)
  const [c, d] = map(r.x1, r.y1)
  return { x0: round4(Math.min(a, c)), y0: round4(Math.min(b, d)), x1: round4(Math.max(a, c)), y1: round4(Math.max(b, d)) }
}

export function fromUnrotated(r, rotate) {
  return toUnrotated(r, (360 - rotate) % 360)
}

// composeCrop setzt einen inneren Zuschnitt (Anteile des schon zugeschnittenen Bereichs) in den
// äußeren ein; ohne äußeren gilt die ganze Seite.
export function composeCrop(outer, inner) {
  const o = outer || full
  const w = o.x1 - o.x0
  const h = o.y1 - o.y0
  return {
    x0: round4(o.x0 + inner.x0 * w),
    y0: round4(o.y0 + inner.y0 * h),
    x1: round4(o.x0 + inner.x1 * w),
    y1: round4(o.y0 + inner.y1 * h),
  }
}

// isFullCrop sagt, ob ein Zuschnitt nichts abschneidet.
export function isFullCrop(c) {
  return !c || (c.x0 <= 0 && c.y0 <= 0 && c.x1 >= 1 && c.y1 >= 1)
}

// halves teilt eine Seite so, wie sie angezeigt wird (mit Drehung), in zwei Hälften: vertical
// heißt linke und rechte, sonst obere und untere. Ergebnis sind zwei Zuschnitte für die Seite.
export function halves(page, vertical) {
  const parts = vertical
    ? [{ x0: 0, y0: 0, x1: 0.5, y1: 1 }, { x0: 0.5, y0: 0, x1: 1, y1: 1 }]
    : [{ x0: 0, y0: 0, x1: 1, y1: 0.5 }, { x0: 0, y0: 0.5, x1: 1, y1: 1 }]
  return parts.map((r) => composeCrop(page.crop, toUnrotated(r, page.rotate || 0)))
}

// clipStyle ist das CSS für die Vorschau eines Zuschnitts.
export function clipStyle(c) {
  if (isFullCrop(c)) return ''
  const pct = (v) => (v * 100).toFixed(2) + '%'
  return `clip-path: inset(${pct(c.y0)} ${pct(1 - c.x1)} ${pct(1 - c.y1)} ${pct(c.x0)})`
}

// baseName ohne Endung.
export function stem(name) {
  return (name || '').replace(/\.pdf$/i, '')
}
