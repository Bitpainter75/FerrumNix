// Euro-Office-Editor ohne Document Server. Die Editoren laufen abgeschottet in
// einem iframe mit sandbox ohne allow-same-origin (opake Herkunft: kein Zugriff auf Cookies,
// Speicher des Browsers oder die API von FerrumNix), siehe docker/eurooffice/host.js. Diese
// Seite holt die Datei über die API, reicht die Bytes per postMessage hinein und bekommt beim
// Speichern die neue Datei zurück; gespeichert wird über die vorhandenen Wege (Versionen,
// Konfliktschutz).

import { api } from '../../lib/api.js'

// Rechte des Rahmens: Skripte, Downloads, Rückfragen und neue Fenster; nie allow-same-origin,
// allow-top-navigation oder allow-forms. allow-popups braucht das Öffnen von Links aus einem
// Dokument (openURL in docker/eurooffice/frame.js, nur http und https, noopener); bewusst ohne
// allow-popups-to-escape-sandbox, das neue Fenster bleibt also ebenfalls abgeschottet.
export const SANDBOX = 'allow-scripts allow-downloads allow-modals allow-popups'

// Größte Datei, die durch den Rahmen geht (Server: 50 MB, beim Speichern etwas Luft).
export const MAX_BYTES = 120 << 20

let basePromise = null

// eoBase nennt die Adresse der Editor-Dateien samt Schlüssel oder '' (nicht installiert).
export function eoBase() {
  if (!basePromise) {
    basePromise = api('GET', '/m/files/office/eo')
      .then((r) => (typeof r?.base === 'string' && r.base.startsWith('/office/eo/') ? r.base : ''))
      .catch(() => '')
  }
  return basePromise
}

const types = new Set(['hello', 'ready', 'dirty', 'error', 'snapshot', 'file', 'pdf', 'save'])

// checkHostMessage prüft eine Nachricht aus dem Rahmen: nur vom eigenen Rahmen (source), festes
// Format mit Typfeld, Bytes als ArrayBuffer bis MAX_BYTES, kurze Texte. Liefert die Nachricht
// oder null (verwerfen).
export function checkHostMessage(ev, frameWindow) {
  if (!frameWindow || ev?.source !== frameWindow) return null
  const m = ev.data
  if (!m || typeof m !== 'object' || Array.isArray(m) || m.fnx !== 'eo' || !types.has(m.type)) return null
  switch (m.type) {
    case 'file':
      if (!Number.isInteger(m.id) || !(m.bytes instanceof ArrayBuffer) || m.bytes.byteLength === 0 || m.bytes.byteLength > MAX_BYTES) return null
      return { type: 'file', id: m.id, bytes: m.bytes }
    case 'snapshot':
      return Number.isInteger(m.id) ? { type: 'snapshot', id: m.id } : null
    case 'pdf':
      if (!(m.bytes instanceof ArrayBuffer) || m.bytes.byteLength === 0 || m.bytes.byteLength > MAX_BYTES) return null
      return { type: 'pdf', bytes: m.bytes }
    case 'error':
      if (typeof m.code !== 'string' || m.code.length > 64) return null
      return { type: 'error', code: m.code, id: Number.isInteger(m.id) ? m.id : null, detail: typeof m.detail === 'string' ? m.detail.slice(0, 200) : '' }
    case 'ready': {
      const t = m.timing && typeof m.timing === 'object' ? m.timing : {}
      const num = (x) => (Number.isFinite(x) ? Math.round(x) : null)
      return { type: 'ready', timing: { converted: num(t.converted), appReady: num(t.appReady), docReady: num(t.docReady) } }
    }
    default:
      return { type: m.type }
  }
}

// EoFrame verbindet die Seite mit dem Rahmen.
//   opts: base, name, kind, bytes (ArrayBuffer), editable, mobile, lang, dark, user {id, name},
//         onready(timing), ondirty(), onsave() (STRG+S im Editor), onerror(err), onpdf(bytes)
export function mountEoFrame(container, opts) {
  const frame = document.createElement('iframe')
  frame.setAttribute('sandbox', SANDBOX)
  frame.setAttribute('referrerpolicy', 'no-referrer')
  frame.setAttribute('allow', 'clipboard-read; clipboard-write')
  frame.title = opts.name
  frame.src = opts.base + 'fnx/host.html'
  let seq = 0
  const waiting = new Map()
  let bytes = opts.bytes
  const send = (m, transfer) => frame.contentWindow?.postMessage({ fnx: 'eo', ...m }, '*', transfer || [])

  function onmessage(ev) {
    const m = checkHostMessage(ev, frame.contentWindow)
    if (!m) return
    switch (m.type) {
      case 'hello':
        if (bytes) {
          const b = bytes
          bytes = null
          send({ type: 'open', name: opts.name, kind: opts.kind, bytes: b, editable: !!opts.editable, mobile: !!opts.mobile, lang: opts.lang, dark: !!opts.dark, user: opts.user }, [b])
        }
        break
      case 'ready':
        opts.onready?.(m.timing)
        break
      case 'dirty':
        opts.ondirty?.()
        break
      case 'save':
        opts.onsave?.()
        break
      case 'pdf':
        opts.onpdf?.(m.bytes)
        break
      case 'snapshot':
        waiting.get(m.id)?.onsnapshot?.()
        break
      case 'file': {
        const w = waiting.get(m.id)
        waiting.delete(m.id)
        w?.resolve(new Uint8Array(m.bytes))
        break
      }
      case 'error': {
        const w = m.id != null && waiting.get(m.id)
        if (w) {
          waiting.delete(m.id)
          w.reject(new Error(m.code))
        } else opts.onerror?.(new Error(m.code + (m.detail ? ': ' + m.detail : '')))
        break
      }
    }
  }
  window.addEventListener('message', onmessage)
  container.replaceChildren(frame)

  return {
    frame,
    // exportFile: die geänderte Datei (aus dem Rahmen), im Format format (Endung ohne Punkt,
    // etwa docx für ein altes .doc) oder dem der geöffneten. onsnapshot läuft, sobald ihr Inhalt
    // feststeht; alles, was der Rahmen danach als geändert meldet, fehlt darin.
    exportFile(format, onsnapshot) {
      const id = ++seq
      return new Promise((resolve, reject) => {
        waiting.set(id, { resolve, reject, onsnapshot })
        send({ type: 'export', id, format: typeof format === 'string' ? format : '' })
        setTimeout(() => {
          if (waiting.delete(id)) reject(new Error('eo_export_timeout'))
        }, 120000)
      })
    },
    setEditable(v) {
      send({ type: 'setEditable', editable: !!v })
    },
    destroy() {
      window.removeEventListener('message', onmessage)
      for (const w of waiting.values()) w.reject(new Error('eo_closed'))
      waiting.clear()
      frame.remove()
    },
  }
}
