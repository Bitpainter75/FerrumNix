// Bildbearbeitung im Betrachter: drehen, spiegeln, zuschneiden, Größe ändern. Die Arbeit macht
// der Server (POST /image/edit); hier liegen die Aufrufe und die reinen Rechnungen für den
// Editor: Zuschnittrahmen mit festem Seitenverhältnis, Größe nach den Schritten, Vorschläge für
// die neue Größe. Zuschnitte sind Anteile (0 bis 1) des Bildes, wie es gerade angezeigt wird;
// Pixel rechnen Server und Oberfläche gleich (Math.round je Kante).
import { get, post } from './api.js'
import { withDoc } from './pdf.js'

const base = '/m/files'

export const imageInfo = (area, path, doc = 0) => get(withDoc(`${base}/image/info?${new URLSearchParams({ area: String(area), path })}`, doc))
export const editImage = (body, doc = 0) => post(withDoc(`${base}/image/edit`, doc), body)

const editable = /\.(jpe?g|png|gif|webp|bmp)$/i

// isEditableImage: Formate, die der Editor öffnet (der Server prüft den Inhalt noch einmal).
export function isEditableImage(name) {
  return editable.test(name || '')
}

// Seitenverhältnisse des Zuschnitts: frei, wie das Bild, dazu übliche quer und hoch.
export const aspectPresets = [
  { id: 'free', ratio: 0 },
  { id: 'original', ratio: -1 },
  { id: '1:1', ratio: 1 },
  { id: '4:3', ratio: 4 / 3 },
  { id: '3:4', ratio: 3 / 4 },
  { id: '3:2', ratio: 3 / 2 },
  { id: '2:3', ratio: 2 / 3 },
  { id: '16:9', ratio: 16 / 9 },
  { id: '9:16', ratio: 9 / 16 },
]

// ratioOf ist das Verhältnis Breite zu Höhe in Pixeln für eine Vorgabe (0 heißt frei).
export function ratioOf(id, w, h) {
  const p = aspectPresets.find((a) => a.id === id)
  if (!p) return 0
  return p.ratio === -1 ? w / h : p.ratio
}

export const fullRect = () => ({ x0: 0, y0: 0, x1: 1, y1: 1 })

// presetRect: größter Rahmen mit dem Verhältnis, mittig im Bild (w x h Pixel).
export function presetRect(ratio, w, h) {
  if (!ratio) return fullRect()
  const rf = (ratio * h) / w // Verhältnis in Anteilen
  const fw = rf >= 1 ? 1 : rf
  const fh = rf >= 1 ? 1 / rf : 1
  return { x0: (1 - fw) / 2, y0: (1 - fh) / 2, x1: (1 + fw) / 2, y1: (1 + fh) / 2 }
}

const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v))

// dragCrop rechnet den Rahmen beim Ziehen eines Griffs. handle: l, r, t, b, tl, tr, bl, br oder
// move; u, v ist der Zeiger in Anteilen; start ist der Rahmen beim Beginn, u0, v0 der Zeiger
// beim Beginn (für move). Mit ratio (Pixel, Breite zu Höhe) bleibt das Verhältnis fest: an den
// Ecken bleibt die gegenüberliegende Ecke stehen, an den Kanten die Mitte der anderen Richtung.
export function dragCrop(start, handle, u, v, { ratio = 0, w = 1, h = 1, min = 0.02, u0 = 0, v0 = 0 } = {}) {
  u = clamp(u, 0, 1)
  v = clamp(v, 0, 1)
  if (handle === 'move') {
    const fw = start.x1 - start.x0
    const fh = start.y1 - start.y0
    const x0 = clamp(start.x0 + u - u0, 0, 1 - fw)
    const y0 = clamp(start.y0 + v - v0, 0, 1 - fh)
    return { x0, y0, x1: x0 + fw, y1: y0 + fh }
  }
  const left = handle.includes('l')
  const right = handle.includes('r')
  const top = handle.includes('t')
  const bottom = handle.includes('b')
  if (!ratio) {
    const r = { ...start }
    if (left) r.x0 = Math.min(u, r.x1 - min)
    if (right) r.x1 = Math.max(u, r.x0 + min)
    if (top) r.y0 = Math.min(v, r.y1 - min)
    if (bottom) r.y1 = Math.max(v, r.y0 + min)
    return r
  }
  const rf = (ratio * h) / w
  const horizontal = left || right
  const vertical = top || bottom
  if (horizontal && vertical) {
    const ax = left ? start.x1 : start.x0
    const ay = top ? start.y1 : start.y0
    const maxW = left ? ax : 1 - ax
    const maxH = top ? ay : 1 - ay
    // Die Ecke folgt dem Zeiger in der Richtung, in der er weiter vom Anker weg ist.
    let fw = Math.max(Math.abs(u - ax), Math.abs(v - ay) * rf)
    fw = clamp(fw, min, maxW)
    let fh = fw / rf
    if (fh > maxH) {
      fh = maxH
      fw = fh * rf
    }
    const x0 = left ? ax - fw : ax
    const y0 = top ? ay - fh : ay
    return { x0, y0, x1: x0 + fw, y1: y0 + fh }
  }
  if (horizontal) {
    const ax = left ? start.x1 : start.x0
    const cy = (start.y0 + start.y1) / 2
    let fw = clamp(Math.abs(u - ax), min, left ? ax : 1 - ax)
    let fh = fw / rf
    const maxH = 2 * Math.min(cy, 1 - cy)
    if (fh > maxH) {
      fh = maxH
      fw = fh * rf
    }
    const x0 = left ? ax - fw : ax
    return { x0, y0: cy - fh / 2, x1: x0 + fw, y1: cy + fh / 2 }
  }
  const ay = top ? start.y1 : start.y0
  const cx = (start.x0 + start.x1) / 2
  let fh = clamp(Math.abs(v - ay), min, top ? ay : 1 - ay)
  let fw = fh * rf
  const maxW = 2 * Math.min(cx, 1 - cx)
  if (fw > maxW) {
    fw = maxW
    fh = fw / rf
  }
  const y0 = top ? ay - fh : ay
  return { x0: cx - fw / 2, y0, x1: cx + fw / 2, y1: y0 + fh }
}

// cropPixels: Größe des Zuschnitts in Pixeln, gerundet wie auf dem Server.
export function cropPixels(r, w, h) {
  return { w: Math.round(r.x1 * w) - Math.round(r.x0 * w), h: Math.round(r.y1 * h) - Math.round(r.y0 * h) }
}

// snapCrop legt den Beginn des Zuschnitts auf das Blockraster der JPEG (gx x gy Pixel), damit
// der Server ohne Verlust zuschneiden kann. Rechte und untere Kante bleiben.
export function snapCrop(r, w, h, gx, gy) {
  if (!gx || !gy) return r
  const x0 = Math.floor(Math.round(r.x0 * w) / gx) * gx
  const y0 = Math.floor(Math.round(r.y0 * h) / gy) * gy
  return { ...r, x0: x0 / w, y0: y0 / h }
}

// opsSize: Größe des Bildes nach den Schritten (w x h so, wie es angezeigt wird), dazu ob es um
// eine Viertel- oder Dreivierteldrehung liegt (turned) und ob schon skaliert wurde.
export function opsSize(w, h, ops) {
  let turned = false
  let resized = false
  for (const op of ops) {
    if (op.op === 'rotate' && Math.abs(op.deg) % 180 === 90) {
      ;[w, h] = [h, w]
      turned = !turned
    } else if (op.op === 'crop') {
      const p = cropPixels(op, w, h)
      w = p.w
      h = p.h
    } else if (op.op === 'resize') {
      w = op.w
      h = op.h
      resized = true
    }
  }
  return { w, h, turned, resized }
}

// grid: Blockraster für einen verlustfreien Zuschnitt in der aktuellen Lage, oder null.
export function grid(info, ops) {
  if (!info?.lossless || !info.mcu?.[0]) return null
  const s = opsSize(info.width, info.height, ops)
  if (s.resized) return null
  return s.turned ? { x: info.mcu[1], y: info.mcu[0] } : { x: info.mcu[0], y: info.mcu[1] }
}

// Größe ändern: höchstens doppelt so groß (wie der Server), Vorschläge nie größer als jetzt.
export const maxScale = 2
export const percentPresets = [25, 50, 75]
export const edgePresets = [1024, 1600, 2048, 3840]

export function scaleTo(w, h, { width = 0, height = 0, percent = 0, edge = 0 } = {}) {
  if (percent) return { w: Math.max(1, Math.round((w * percent) / 100)), h: Math.max(1, Math.round((h * percent) / 100)) }
  if (edge) return w >= h ? scaleTo(w, h, { width: edge }) : scaleTo(w, h, { height: edge })
  if (width) return { w: width, h: Math.max(1, Math.round((h * width) / w)) }
  if (height) return { w: Math.max(1, Math.round((w * height) / h)), h: height }
  return { w, h }
}

// resizePresets: Prozent und lange Kanten, die das Bild verkleinern.
export function resizePresets(w, h) {
  const out = percentPresets.map((p) => ({ kind: 'percent', value: p, ...scaleTo(w, h, { percent: p }) }))
  for (const e of edgePresets) if (e < Math.max(w, h)) out.push({ kind: 'edge', value: e, ...scaleTo(w, h, { edge: e }) })
  return out
}

// resizeCheck prüft eine Größe: '' heißt in Ordnung, sonst der Grund.
export function resizeCheck(w, h, nw, nh) {
  if (!Number.isInteger(nw) || !Number.isInteger(nh) || nw < 1 || nh < 1) return 'invalid'
  if (nw > w * maxScale || nh > h * maxScale) return 'tooLarge'
  if (nw === w && nh === h) return 'same'
  return ''
}
