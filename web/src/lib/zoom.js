// Zoom eines Bildes im Betrachter (views/files/ZoomImage.svelte). Umformung
// translate(x, y) scale(s) mit Ursprung oben links; Punkte relativ zur Lage des Bildes ohne
// Umformung. Reine Rechnungen, damit sie sich prüfen lassen.

export const MIN_ZOOM = 1
export const MAX_ZOOM = 10

// zoomAt: neuer Zoom s, der Bildpunkt unter (px, py) bleibt an seiner Stelle.
export function zoomAt(z, s, px, py) {
  const ns = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, s))
  if (ns <= MIN_ZOOM + 0.001) return { s: MIN_ZOOM, x: 0, y: 0 }
  const ux = (px - z.x) / z.s
  const uy = (py - z.y) / z.s
  return { s: ns, x: px - ns * ux, y: py - ns * uy }
}

// clampPan: das gezoomte Bild verlässt den Rahmen nicht; ist es in einer Richtung kleiner als der
// Rahmen, steht es dort mittig. b: Lage und Größe ohne Umformung (left, top, w, h), c: Rahmen
// (left, top, width, height).
export function clampPan(z, b, c) {
  if (z.s <= MIN_ZOOM + 0.001) return { s: MIN_ZOOM, x: 0, y: 0 }
  return {
    s: z.s,
    x: axisClamp(z.x, b.left, b.w * z.s, c.left, c.width),
    y: axisClamp(z.y, b.top, b.h * z.s, c.top, c.height),
  }
}

function axisClamp(t, pos, scaled, cStart, cSize) {
  if (scaled <= cSize) return cStart + (cSize - scaled) / 2 - pos
  return Math.min(cStart - pos, Math.max(cStart + cSize - scaled - pos, t))
}

// quarterTurn: 90 und 270 Grad tauschen Breite und Höhe.
export const quarterTurn = (rotation) => rotation === 90 || rotation === 270

// rotatedFit passt ein um rotation Grad gedrehtes Bild (natürliche Größe natW x natH) in einen
// Rahmen boxW x boxH ein, ohne es zu vergrößern (wie max-width und max-height beim ungedrehten).
// w und h: Größe des gedrehten Bildes auf dem Bildschirm, also der Fläche, die Zoom und
// Verschieben bewegen; imgW und imgH: Größe des Bildes vor der Drehung.
export function rotatedFit(natW, natH, boxW, boxH, rotation = 0) {
  if (!natW || !natH || !boxW || !boxH) return { w: 0, h: 0, imgW: 0, imgH: 0 }
  const q = quarterTurn(rotation)
  const vw = q ? natH : natW
  const vh = q ? natW : natH
  const f = Math.min(1, boxW / vw, boxH / vh)
  return { w: vw * f, h: vh * f, imgW: natW * f, imgH: natH * f }
}
