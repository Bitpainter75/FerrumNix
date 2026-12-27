// Barcodes mit der Kamera oder aus einem Foto lesen: mit BarcodeDetector, wo der Browser ihn hat, sonst
// mit dem eigenen Leser (barcode.js, erst hier geladen). Alles bleibt im Browser.

import { normalizeBarcode } from './gtin.js'

const formats = ['ean_13', 'ean_8', 'upc_a', 'upc_e']

let detector = null
async function nativeDetector() {
  if (detector !== null) return detector
  detector = false
  try {
    const list = await globalThis.BarcodeDetector?.getSupportedFormats?.()
    if (list?.includes('ean_13')) detector = new globalThis.BarcodeDetector({ formats: formats.filter((f) => list.includes(f)) })
  } catch {
    detector = false
  }
  return detector
}

let reader = null
const loadReader = () => (reader ||= import('./barcode.js').catch((err) => ((reader = null), Promise.reject(err))))

// prepareReader lädt den Leser schon beim Öffnen des Dialogs.
export async function prepareReader() {
  await Promise.all([nativeDetector(), loadReader()]).catch(() => {})
}

// readCanvas liefert {code, sure} oder null. sure: ein Bild genügt (BarcodeDetector); beim eigenen
// Leser soll ein zweites Bild dasselbe sagen.
export async function readCanvas(canvas) {
  const det = await nativeDetector()
  if (det) {
    try {
      for (const f of await det.detect(canvas)) {
        const code = normalizeBarcode(f.rawValue, f.format === 'upc_e' ? 'upc_e' : '')
        if (code) return { code, sure: true }
      }
      return null
    } catch {
      detector = false
    }
  }
  const { decodePixels } = await loadReader()
  const { data, width, height } = canvas.getContext('2d', { willReadFrequently: true }).getImageData(0, 0, canvas.width, canvas.height)
  const r = decodePixels(data, width, height)
  return r ? { code: r.code, sure: false } : null
}

// drawFrame zeichnet den mittleren Ausschnitt eines Kamerabilds: dort liegt der Rahmen im Dialog.
export function drawFrame(video, canvas, part = 0.86, edge = 1280) {
  const w = video.videoWidth * part
  const h = video.videoHeight * part
  const scale = Math.min(1, edge / Math.max(w, h))
  canvas.width = Math.round(w * scale)
  canvas.height = Math.round(h * scale)
  canvas.getContext('2d', { willReadFrequently: true }).drawImage(video, (video.videoWidth - w) / 2, (video.videoHeight - h) / 2, w, h, 0, 0, canvas.width, canvas.height)
}

// openCamera: die Rückkamera, scharf genug für schmale Striche, wo möglich mit laufendem Fokus.
export async function openCamera() {
  const stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: { ideal: 'environment' }, width: { ideal: 1280 }, height: { ideal: 720 } }, audio: false })
  const track = stream.getVideoTracks()[0]
  const can = track?.getCapabilities?.() || {}
  if (can.focusMode?.includes?.('continuous')) track.applyConstraints({ advanced: [{ focusMode: 'continuous' }] }).catch(() => {})
  return { stream, torch: !!can.torch, setTorch: (on) => track.applyConstraints({ advanced: [{ torch: on }] }), stop: () => stream.getTracks().forEach((t) => t.stop()) }
}

// shrinkImage verkleinert ein Foto auf edge und kodiert es als JPEG; die Drehung aus dem Foto ist dann
// angewendet, Aufnahmeort und andere Angaben bleiben zurück.
export async function shrinkImage(blob, edge = 1024) {
  const bmp = await createImageBitmap(blob)
  const scale = Math.min(1, edge / Math.max(bmp.width, bmp.height))
  const canvas = document.createElement('canvas')
  canvas.width = Math.max(1, Math.round(bmp.width * scale))
  canvas.height = Math.max(1, Math.round(bmp.height * scale))
  const ctx = canvas.getContext('2d')
  ctx.fillStyle = '#fff'
  ctx.fillRect(0, 0, canvas.width, canvas.height)
  ctx.drawImage(bmp, 0, 0, canvas.width, canvas.height)
  bmp.close?.()
  return new Promise((res, rej) => canvas.toBlob((b) => (b ? res(b) : rej(new Error('image'))), 'image/jpeg', 0.86))
}
