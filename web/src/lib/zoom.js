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
