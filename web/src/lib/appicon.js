// Symbol der installierten App aus einem SVG-Logo: der Server kann SVG nicht rastern, deshalb
// zeichnet es der Browser des Administrators und schickt eine PNG-Fassung nach.
import { ApiError } from './api.js'
import { logoUrl } from './instance.svelte.js'

export const iconEdge = 1024

// svgSize liest das Seitenverhältnis aus viewBox bzw. width und height und liefert die Maße, in
// denen gezeichnet wird (längere Kante iconEdge). Ohne Angaben quadratisch.
export function svgSize(viewBox, width, height, edge = iconEdge) {
  const box = String(viewBox || '').trim().split(/[\s,]+/).map(Number)
  let w = box.length === 4 ? box[2] : 0
  let h = box.length === 4 ? box[3] : 0
  if (!(w > 0 && h > 0)) {
    const px = (v) => (/^\s*[\d.]+\s*(px)?\s*$/.test(v || '') ? parseFloat(v) : 0)
    w = px(width)
    h = px(height)
  }
  if (!(w > 0 && h > 0)) w = h = 1
  const f = edge / Math.max(w, h)
  return { w: Math.max(1, Math.round(w * f)), h: Math.max(1, Math.round(h * f)), viewBox: box.length === 4 && box.every(Number.isFinite) ? '' : `0 0 ${w} ${h}` }
}

async function rasterize(blob) {
  let src = blob
  const text = blob.type.includes('svg') ? await blob.text() : ''
  let size = null
  if (text) {
    const doc = new DOMParser().parseFromString(text, 'image/svg+xml')
    const el = doc.documentElement
    // Ohne feste Maße zeichnet Firefox ein SVG gar nicht auf eine Leinwand.
    size = svgSize(el.getAttribute('viewBox'), el.getAttribute('width'), el.getAttribute('height'))
    if (size.viewBox && size.viewBox !== '0 0 1 1') el.setAttribute('viewBox', size.viewBox)
    el.setAttribute('width', size.w)
    el.setAttribute('height', size.h)
    src = new Blob([new XMLSerializer().serializeToString(doc)], { type: 'image/svg+xml' })
  }
  const url = URL.createObjectURL(src)
  try {
    const img = new Image()
    img.src = url
    await img.decode()
    const f = Math.min(1, iconEdge / Math.max(img.naturalWidth, img.naturalHeight, 1))
    const w = size?.w || Math.max(1, Math.round(img.naturalWidth * f))
    const h = size?.h || Math.max(1, Math.round(img.naturalHeight * f))
    const canvas = document.createElement('canvas')
    canvas.width = w
    canvas.height = h
    canvas.getContext('2d').drawImage(img, 0, 0, w, h)
    return await new Promise((ok, fail) => canvas.toBlob((b) => (b ? ok(b) : fail(new Error('canvas'))), 'image/png'))
  } finally {
    URL.revokeObjectURL(url)
  }
}

// sendAppIcon holt das Logo mit dieser Version, zeichnet es und schickt die PNG-Fassung.
export async function sendAppIcon(version, fetchImpl = globalThis.fetch, draw = rasterize) {
  const logo = await fetchImpl(logoUrl(version), { credentials: 'same-origin' })
  if (!logo.ok) throw new ApiError(logo.status, 'not_found')
  const png = await draw(await logo.blob())
  const res = await fetchImpl(`/api/admin/settings/logo/icon?v=${encodeURIComponent(version)}`, {
    method: 'PUT',
    credentials: 'same-origin',
    headers: { 'X-FerrumNix': '1' },
    body: png,
  })
  const data = await res.json().catch(() => null)
  if (!res.ok) throw new ApiError(res.status, data?.error)
  return !!data?.appIcon
}
