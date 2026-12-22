// Diagramm-Editor draw.io im Einbettungsmodus (embed=1, proto=json). Der Editor läuft
// abgeschottet in einem iframe mit sandbox ohne allow-same-origin (opake Herkunft: kein Zugriff
// auf Cookies, Speicher des Browsers oder die API von FerrumNix); seine Dateien liefert der
// Server unter /office/drawio/<Fassung>/ (internal/drawio). Diese Seite holt das Diagramm über die
// API, reicht es per postMessage hinein und lässt es sich beim Speichern zurückgeben; gespeichert
// wird über die vorhandenen Wege (Versionen, Konfliktschutz).

import { api } from '../../lib/api.js'

// Rechte des Rahmens wie beim Office-Editor: Skripte, Downloads (Export als Bild), Rückfragen
// und Drucken, neue Fenster (Links in Diagrammen, bleiben abgeschottet); nie allow-same-origin,
// allow-top-navigation oder allow-forms.
export const SANDBOX = 'allow-scripts allow-downloads allow-modals allow-popups'

// Größte Nachricht aus dem Rahmen (Server: 50 MB; Base64 macht Bilder ein Drittel größer).
export const MAX_CHARS = 80 << 20

let basePromise = null

// drawioBase nennt die Adresse der Editor-Dateien oder '' (nicht installiert).
export function drawioBase() {
  if (!basePromise) {
    basePromise = api('GET', '/m/files/office/drawio')
      .then((r) => (typeof r?.base === 'string' && /^\/office\/drawio\/[A-Za-z0-9._-]+\/$/.test(r.base) ? r.base : ''))
      .catch(() => '')
  }
  return basePromise
}

// drawioLang: Sprache der Oberfläche für draw.io. Portugiesisch ist in FerrumNix brasilianisch,
// Norwegisch (nb) heißt dort no.
export function drawioLang(lang) {
  const l = (lang || 'en').toLowerCase().split('-')[0]
  return { pt: 'pt-br', nb: 'no' }[l] ?? l
}

// drawioUrl baut die Adresse der Editor-Seite: eingebettet, ohne eigene Knöpfe zum Speichern und
// Schließen (das macht die Leiste der Office-Seite), ohne Cloud-Speicher und Dienste im Netz
// (offline, stealth), ohne Service Worker. Nur lesen: ohne Werkzeuge (chrome=0).
export function drawioUrl(base, { lang = 'en', dark = false, editable = true } = {}) {
  const q = new URLSearchParams({
    embed: '1', proto: 'json', spin: '1', noSaveBtn: '1', noExitBtn: '1', saveAndExit: '0',
    offline: '1', stealth: '1', pwa: '0', lang: drawioLang(lang), dark: dark ? '1' : '0',
  })
  if (!editable) q.set('chrome', '0')
  return `${base}index.html?${q}`
}

const events = new Set(['init', 'load', 'autosave', 'save', 'export', 'exit'])

// checkDrawioMessage prüft eine Nachricht aus dem Rahmen: nur vom eigenen Rahmen (source), JSON
// als Text mit bekanntem Ereignis, beim Export das Diagramm als Text und, außer beim Format xml,
// ein Bild als data:-Adresse. Liefert die Nachricht oder null (verwerfen).
export function checkDrawioMessage(ev, frameWindow) {
  if (!frameWindow || ev?.source !== frameWindow) return null
  if (typeof ev.data !== 'string' || ev.data.length > MAX_CHARS) return null
  let m
  try {
    m = JSON.parse(ev.data)
  } catch {
    return null
  }
  if (!m || typeof m !== 'object' || Array.isArray(m) || !events.has(m.event)) return null
  if (m.event !== 'export') return { event: m.event }
  if (typeof m.xml !== 'string') return null
  const format = typeof m.format === 'string' ? m.format : ''
  if (format === 'xml') return { event: 'export', format, data: '', xml: m.xml }
  if (typeof m.data !== 'string' || !/^data:image\/(svg\+xml|png)[;,]/.test(m.data)) return null
  return { event: 'export', format, data: m.data, xml: m.xml }
}

// dataUrlBytes liest die Bytes einer data:-Adresse (Base64 oder Prozent-kodiert).
export function dataUrlBytes(url) {
  const i = url.indexOf(',')
  if (i < 0) throw new Error('drawio_bad_export')
  const head = url.slice(0, i)
  const body = url.slice(i + 1)
  if (head.endsWith(';base64')) {
    const bin = atob(body)
    const out = new Uint8Array(bin.length)
    for (let j = 0; j < bin.length; j++) out[j] = bin.charCodeAt(j)
    return out
  }
  return new TextEncoder().encode(decodeURIComponent(body))
}

function base64(bytes) {
  let s = ''
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000))
  return btoa(s)
}

// loadMessage: Nachricht zum Öffnen. .drawio und .drawio.svg als Text (draw.io liest das
// Diagramm aus dem SVG selbst), .drawio.png als data:-Adresse.
export function loadMessage(kind, bytes, title) {
  if (kind === 'drawio-png') return { action: 'load', xmlpng: 'data:image/png;base64,' + base64(bytes), autosave: 1, title }
  return { action: 'load', xml: new TextDecoder().decode(bytes), autosave: 1, title }
}

// exportFormats: Exporte je Art. Das Format xml liefert das Diagramm unkomprimiert; den
// SVG-Export schreibt draw.io immer mit komprimiertem Diagramm, deshalb kommt bei .drawio.svg
// das lesbare Diagramm aus einem zweiten Export dazu (svgWithDiagram). Im PNG steht es schon
// unkomprimiert. Der erste Export ist immer xml: er kommt sofort, damit gilt alles, was der Editor
// danach meldet, als nicht enthalten (das Zeichnen eines Bildes dauert).
export function exportFormats(kind) {
  if (kind === 'drawio') return ['xml']
  if (kind === 'drawio-svg') return ['xml', 'xmlsvg']
  return ['xml', 'xmlpng']
}

// svgWithDiagram setzt das Diagramm in das Attribut content des äußeren svg-Elements.
export function svgWithDiagram(svgText, xml) {
  const doc = new DOMParser().parseFromString(svgText, 'image/svg+xml')
  const root = doc.documentElement
  if (!root || root.nodeName !== 'svg' || doc.getElementsByTagName('parsererror').length) throw new Error('drawio_bad_export')
  root.setAttribute('content', xml)
  return new XMLSerializer().serializeToString(doc)
}

// fileFromExport: die zu speichernden Bytes aus den Antworten auf die Exporte (exportFormats).
export function fileFromExport(kind, msgs) {
  const last = msgs[msgs.length - 1]
  if (kind === 'drawio') {
    if (!last.xml.trim()) throw new Error('drawio_bad_export')
    return new TextEncoder().encode(last.xml)
  }
  const want = kind === 'drawio-png' ? 'data:image/png' : 'data:image/svg+xml'
  if (!last.data.startsWith(want)) throw new Error('drawio_bad_export')
  const bytes = dataUrlBytes(last.data)
  if (kind !== 'drawio-svg') return bytes
  const xml = msgs[0].xml
  if (!xml.trim()) throw new Error('drawio_bad_export')
  return new TextEncoder().encode(svgWithDiagram(new TextDecoder().decode(bytes), xml))
}

// mountDrawioFrame verbindet die Seite mit dem Rahmen.
//   opts: base, name, kind, bytes (Uint8Array), editable, lang, dark,
//         onready(), ondirty(), onsave(), onerror(err)
export function mountDrawioFrame(container, opts) {
  let frame = null
  let editable = !!opts.editable
  let loaded = false
  let pending = null

  function send(m) {
    frame?.contentWindow?.postMessage(JSON.stringify(m), '*')
  }

  function onmessage(ev) {
    const m = checkDrawioMessage(ev, frame?.contentWindow)
    if (!m) return
    switch (m.event) {
      case 'init':
        send(loadMessage(opts.kind, opts.bytes, opts.name))
        break
      case 'load':
        if (!loaded) {
          loaded = true
          opts.onready?.()
        }
        break
      case 'autosave':
        opts.ondirty?.()
        break
      case 'save':
        // STRG+S im Editor: die Seite speichert wie mit ihrem Knopf.
        opts.onsave?.()
        break
      case 'export':
        if (pending) {
          const p = pending
          pending = null
          p.onsnapshot?.()
          p.resolve(m)
        }
        break
    }
  }

  function mount() {
    frame?.remove()
    frame = document.createElement('iframe')
    frame.setAttribute('sandbox', SANDBOX)
    frame.setAttribute('referrerpolicy', 'no-referrer')
    frame.setAttribute('allow', 'clipboard-read; clipboard-write')
    frame.title = opts.name
    frame.src = drawioUrl(opts.base, { lang: opts.lang, dark: opts.dark, editable })
    container.replaceChildren(frame)
  }

  // request: ein Export, beantwortet mit dem Ereignis export (eins zur Zeit).
  function request(format, onsnapshot) {
    return new Promise((resolve, reject) => {
      pending = { resolve, reject, onsnapshot }
      send({ action: 'export', format, spinKey: 'saving' })
      setTimeout(() => {
        if (pending?.resolve === resolve) {
          pending = null
          reject(new Error('drawio_export_timeout'))
        }
      }, 120000)
    })
  }

  window.addEventListener('message', onmessage)
  mount()

  return {
    // exportFile: die geänderte Datei in ihrem Format (Bytes).
    async exportFile(onsnapshot) {
      if (pending) throw new Error('drawio_busy')
      const msgs = []
      for (const format of exportFormats(opts.kind)) {
        msgs.push(await request(format, msgs.length ? null : onsnapshot))
      }
      return fileFromExport(opts.kind, msgs)
    },
    // setEditable: der Rahmen entsteht neu mit bzw. ohne Werkzeuge (nur beim Wechsel aus der
    // Ansicht ohne Werkzeuge, also vor jeder Änderung).
    setEditable(v) {
      if (!!v === editable) return
      editable = !!v
      loaded = false
      mount()
    },
    destroy() {
      window.removeEventListener('message', onmessage)
      pending?.reject(new Error('drawio_closed'))
      pending = null
      frame?.remove()
      frame = null
    },
  }
}
