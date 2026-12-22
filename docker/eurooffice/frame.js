// Erstes Skript im Rahmen des Editors (web-apps .../index.html), eingefügt beim Ausliefern
// (internal/eurooffice). Der Rahmen hat wie host.html eine eigene opake Herkunft (Sandbox ohne
// allow-same-origin); jeder Rahmen in der Sandbox bekommt eine eigene, also kann der Build von
// CryptPad window.parent.APP nicht mehr direkt erreichen. Dieses Skript:
//  - ersetzt localStorage und sessionStorage durch Speicher im Arbeitsspeicher und liefert
//    document.cookie leer (in der Sandbox würfe schon der Zugriff);
//  - ersetzt window.parent (im Standard ersetzbar) durch ein Objekt mit postMessage an den echten
//    Elternrahmen (host.html, für die Nachrichten von api.js) und APP, das hier im Rahmen selbst
//    umgesetzt ist: Bilder des Dokuments (Bytes kommen von host.html), eingefügte Bilder,
//    Drucken (host.html macht mit x2t das PDF);
//  - liefert host.html auf Anfrage das Dokument im internen Format samt Bildern zum Speichern;
//  - meldet STRG+S (Cmd+S) als Wunsch zu speichern: gespeichert wird allein über die Leiste der
//    Office-Seite, das eigene Speichern des Editors ginge nur an den nachgebauten Server.
// Nachrichten nur vom echten Elternrahmen, festes Format, unbekannte verworfen.
(function () {
  'use strict'
  const real = window.parent
  if (!real || real === window) return

  function memoryStorage() {
    const m = new Map()
    return {
      get length() {
        return m.size
      },
      key: (i) => [...m.keys()][i] ?? null,
      getItem: (k) => (m.has(String(k)) ? m.get(String(k)) : null),
      setItem: (k, v) => void m.set(String(k), String(v)),
      removeItem: (k) => void m.delete(String(k)),
      clear: () => m.clear(),
    }
  }
  for (const name of ['localStorage', 'sessionStorage']) {
    try {
      Object.defineProperty(window, name, { value: memoryStorage(), configurable: true })
    } catch {
      // bleibt gesperrt
    }
  }
  try {
    Object.defineProperty(document, 'cookie', { get: () => '', set: () => {}, configurable: true })
  } catch {
    // bleibt gesperrt
  }
  // Service Worker gibt es in der Sandbox nicht; schon das Lesen von navigator.serviceWorker
  // würfe und hielte die Seite an. Der Ersatz lehnt jede Anmeldung ab.
  try {
    const none = () => Promise.reject(new Error('no service worker in the sandbox'))
    const sw = { register: none, getRegistration: () => Promise.resolve(undefined), getRegistrations: () => Promise.resolve([]), addEventListener() {}, removeEventListener() {}, controller: null, ready: new Promise(() => {}) }
    Object.defineProperty(Navigator.prototype, 'serviceWorker', { get: () => sw, configurable: true })
  } catch {
    // bleibt gesperrt
  }

  // Worker mit Adresse gehen in einer opaken Herkunft nicht (die Adresse gilt als fremd). Der
  // Ersatz startet sie aus blob: und lädt dort das eigentliche Skript; Emscripten-Module finden
  // ihre Dateien über Module.locateFile im Ordner des Skripts.
  try {
    const NativeWorker = window.Worker
    const Wrapped = function (url, opts) {
      const u = new URL(String(url), location.href)
      if (u.origin === location.origin && !(opts && opts.type === 'module')) {
        const dir = u.href.slice(0, u.href.lastIndexOf('/') + 1)
        // Relative Adressen im Worker (etwa Wörterbücher) gelten vom Ordner des Skripts aus.
        const src =
          'var __d=' + JSON.stringify(dir) + ';' +
          'var __r=function(x){try{return new URL(String(x),__d).href}catch(e){return x}};' +
          'var __o=XMLHttpRequest.prototype.open;XMLHttpRequest.prototype.open=function(m,x){arguments[1]=__r(x);return __o.apply(this,arguments)};' +
          'var __f=self.fetch;self.fetch=function(x,o){return __f.call(self,typeof x==="string"?__r(x):x,o)};' +
          'self.Module=self.Module||{};self.Module.locateFile=function(f){return __d+f};importScripts(' + JSON.stringify(u.href) + ');'
        return new NativeWorker(URL.createObjectURL(new Blob([src], { type: 'text/javascript' })), opts)
      }
      return new NativeWorker(url, opts)
    }
    Wrapped.prototype = NativeWorker.prototype
    window.Worker = Wrapped
  } catch {
    // bleibt
  }

  // Der Editor nimmt Nachrichten von api.js nur an, wenn ihre Herkunft parentOrigin ist (aus der
  // Adresse); in der Sandbox ist sie "null". So passt sie.
  try {
    Object.defineProperty(window, 'parentOrigin', { get: () => 'null', set: () => {}, configurable: true })
  } catch {
    // bleibt
  }

  const post = (m, transfer) => real.postMessage({ fnx: 'eoframe', ...m }, '*', transfer || [])
  const mimeOf = { png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', bmp: 'image/bmp', svg: 'image/svg+xml', emf: 'image/x-emf', wmf: 'image/x-wmf', tif: 'image/tiff', tiff: 'image/tiff', webp: 'image/webp' }
  const extOf = (n) => {
    const i = n.lastIndexOf('.')
    return i > 0 ? n.slice(i + 1).toLowerCase() : ''
  }
  function randomId() {
    const a = new Uint8Array(8)
    crypto.getRandomValues(a)
    return [...a].map((b) => b.toString(16).padStart(2, '0')).join('')
  }
  const sdk = () => window.editor || window.editorCell

  // Bilder: Name im Dokument (media/<Name>) zu blob:-Adresse in diesem Rahmen; Bytes zum Speichern.
  const media = {}
  const mediaUrls = {}
  let mediaReady = false
  const waitingImages = []
  function register(name, url) {
    try {
      window.AscCommon?.g_oDocumentUrls?.addImageUrl(name, url)
    } catch {
      // trägt der Editor selbst ein
    }
  }
  function resolveImage(src) {
    if (!src || /^(data:|blob:)/.test(src)) return ''
    const m = /(?:^|\/)media\/([^/?#]+)$/.exec(src) || /([^/?#]+)$/.exec(src)
    const url = m && mediaUrls['media/' + m[1]]
    if (url) register(m[1], url)
    return url || ''
  }
  function addImageFile(f) {
    const e = extOf(f.name || '') || (f.type.split('/')[1] || 'png').replace('jpeg', 'jpg')
    const name = 'image_' + randomId() + '.' + e
    const url = URL.createObjectURL(f)
    mediaUrls['media/' + name] = url
    f.arrayBuffer().then((b) => (media[name] = new Uint8Array(b)))
    register(name, url)
    return { name, url }
  }
  async function currentMedia() {
    const out = { ...media }
    let urls = {}
    try {
      urls = window.AscCommon?.g_oDocumentUrls?.getUrls() || {}
    } catch {
      urls = {}
    }
    const all = { ...mediaUrls, ...urls }
    await Promise.all(
      Object.entries(all).map(async ([local, url]) => {
        const n = local.replace(/^media\//, '')
        if (!n || n.includes('/') || n.endsWith('.bin') || out[n] || !/^(blob:|data:)/.test(String(url))) return
        try {
          out[n] = new Uint8Array(await (await fetch(url)).arrayBuffer())
        } catch {
          // fehlt es, schreibt x2t das Bild nicht
        }
      }),
    )
    return out
  }

  // usedFonts: Dateien der im Dokument verwendeten Schriften (für das PDF), sonst null.
  function usedFonts() {
    try {
      const fl = sdk().FontLoader
      const files = fl.fontFiles
      const out = new Set()
      for (const f of fl.fontInfos) {
        if (!f.NeedStyles) continue
        for (const k of ['indexR', 'indexI', 'indexB', 'indexBI']) {
          const i = f[k]
          if (typeof i === 'number' && i >= 0 && files[i] && typeof files[i].Id === 'string') out.add(files[i].Id)
        }
      }
      return out.size ? [...out] : null
    } catch {
      return null
    }
  }

  let printSeq = 0
  const printing = new Map()
  const APP = {
    urlArgs: '',
    getImageURL(src, cb) {
      if (mediaReady) return cb(resolveImage(src))
      waitingImages.push(() => cb(resolveImage(src)))
    },
    UploadImageFiles(files, _d, _u, _j, cb) {
      cb(null, Array.from(files || []).map((f) => addImageFile(f).url))
    },
    AddImage(ok, fail) {
      const input = document.createElement('input')
      input.type = 'file'
      input.accept = 'image/png,image/jpeg,image/gif'
      input.onchange = () => {
        const f = input.files?.[0]
        if (!f) return fail?.()
        ok(addImageFile(f))
      }
      input.click()
    },
    // Drucken: host.html macht aus den gezeichneten Seiten mit x2t ein PDF.
    printPdf(container, cb) {
      const id = ++printSeq
      printing.set(id, cb)
      currentMedia().then((m) => post({ type: 'print', id, bin: sdk().asc_nativeGetFile(), drawn: container?.data, media: m, fonts: usedFonts() }))
    },
    changeTheme() {},
    remoteTheme() {},
    onFastChange() {},
    openURL(url) {
      if (/^https?:\/\//.test(url)) window.open(url, '_blank', 'noopener,noreferrer')
    },
  }
  const parentProxy = {
    APP,
    postMessage: (msg, origin, transfer) => real.postMessage(msg, origin || '*', transfer),
  }
  window.parent = parentProxy

  // Logo des Herstellers im Kopf der schlanken Ansicht ausblenden und den Reiter Zusammenarbeit
  // (Mitbearbeiter, Chat; customization.logo und customization.layout wirken nur mit Lizenz).
  // Kommentare bleiben über die linke Leiste erreichbar, nachverfolgte Änderungen im Dokument.
  document.addEventListener('DOMContentLoaded', () => {
    const st = document.createElement('style')
    st.textContent = '#header-logo, .brand-logo { display: none !important; } li.ribtab:has(> a[data-tab="review"]) { display: none !important; }'
    document.head.appendChild(st)
  })

  // STRG+S: dieses Skript läuft als erstes, sein Empfänger am Fenster kommt also vor denen des
  // Editors. Bei nichtlateinischer Tastatur zählt die Taste (keyCode 83) wie im Editor selbst.
  window.addEventListener(
    'keydown',
    (e) => {
      if (!(e.ctrlKey || e.metaKey) || e.altKey) return
      const k = String(e.key || '').toLowerCase()
      if (k !== 's' && !(e.keyCode === 83 && !/^[a-z]$/.test(k))) return
      e.preventDefault()
      e.stopImmediatePropagation()
      if (!e.repeat) post({ type: 'save' })
    },
    true,
  )

  // Der Editor meldet nach jeder Übergabe an den nachgebauten Server "Alle Änderungen gespeichert",
  // obwohl die Datei noch nicht gespeichert ist. Ohne Text zeigt seine Statusleiste nichts. Sein
  // eigenes Speichern (Knopf, Menü Datei; das automatische ruft asc_Save(true)) geht ebenfalls über
  // die Leiste der Office-Seite.
  let handOver = null
  function routeSaving() {
    const s = sdk()
    const save = s.asc_Save
    if (typeof save === 'function') {
      handOver = () => save.call(s, true)
      s.asc_Save = function (auto) {
        if (!auto) post({ type: 'save' })
        return save.apply(this, arguments)
      }
    }
    for (const n of ['DE', 'SSE', 'PE']) {
      try {
        const c = window[n]?.getController?.('Main')
        if (c) c.textChangesSaved = c.saveTextText = ''
      } catch {
        // schlanke Ansicht ohne diese Leiste
      }
    }
  }

  // finishInput übernimmt eine offene Eingabe (Tabellenzelle) ins Dokument, sonst fehlte sie in der
  // Datei. Bleibt die Zelle offen (etwa eine fehlerhafte Formel, der Editor zeigt den Grund), wird
  // nicht gespeichert.
  async function finishInput() {
    const s = sdk()
    if (!s?.asc_closeCellEditor || !s.asc_getCellEditMode?.()) return
    s.asc_closeCellEditor()
    for (let i = 0; i < 30 && s.asc_getCellEditMode(); i++) await new Promise((r) => setTimeout(r, 50))
    if (s.asc_getCellEditMode()) throw new Error('eo_input_open')
  }

  // flushChanges übergibt offene Änderungen gleich an den nachgebauten Server. Sonst täte es der
  // Editor von selbst erst nach dem Speichern, und die Office-Seite zeigte wieder "Ungespeichert".
  async function flushChanges() {
    const s = sdk()
    // Tabellen nennen es asc_isDocumentModified, Texte und Präsentationen isDocumentModified.
    const modified = () => !!(s.asc_isDocumentModified || s.isDocumentModified)?.call(s)
    if (!handOver || !modified()) return
    handOver()
    for (let i = 0; i < 20 && modified(); i++) await new Promise((r) => setTimeout(r, 50))
  }

  window.addEventListener('message', async (ev) => {
    if (ev.source !== real) return
    const m = ev.data
    if (!m || typeof m !== 'object' || m.fnx !== 'eoframe' || typeof m.type !== 'string') return
    if (m.type === 'media' && !mediaReady && m.media && typeof m.media === 'object') {
      for (const [n, buf] of Object.entries(m.media)) {
        if (!(buf instanceof ArrayBuffer) || n.includes('/')) continue
        media[n] = new Uint8Array(buf)
        mediaUrls['media/' + n] = URL.createObjectURL(new Blob([buf], { type: mimeOf[extOf(n)] || 'application/octet-stream' }))
      }
      mediaReady = true
      const quiet = () => (sdk()?.isDocumentLoadComplete ? routeSaving() : setTimeout(quiet, 100))
      quiet()
      // Grundsprache für neuen Text und die Rechtschreibprüfung (nur ohne eigene im Dokument).
      if (Number.isInteger(m.defaultLang) && m.defaultLang > 0) {
        const setLang = () => {
          const s = sdk()
          if (s && s.asc_setDefaultLanguage && s.isDocumentLoadComplete) {
            s.asc_setDefaultLanguage(m.defaultLang)
            // Erst die erste Eingabe gilt als Änderung (die Grundsprache allein nicht).
            const first = () => {
              for (const t of ['keydown', 'paste', 'drop', 'mousedown']) window.removeEventListener(t, first, true)
              post({ type: 'langSet' })
            }
            for (const t of ['keydown', 'paste', 'drop', 'mousedown']) window.addEventListener(t, first, true)
          }
          else setTimeout(setLang, 100)
        }
        setLang()
      }
      const add = () => {
        const u = window.AscCommon?.g_oDocumentUrls
        if (u) u.addUrls(mediaUrls)
        else setTimeout(add, 50)
      }
      add()
      waitingImages.splice(0).forEach((f) => f())
    } else if (m.type === 'export' && Number.isInteger(m.id)) {
      try {
        await finishInput()
        await flushChanges()
        post({ type: 'bin', id: m.id, bin: sdk().asc_nativeGetFile(), media: await currentMedia() })
      } catch (e) {
        post({ type: 'bin', id: m.id, error: String(e?.message || e).slice(0, 200) })
      }
    } else if (m.type === 'printed' && Number.isInteger(m.id)) {
      const cb = printing.get(m.id)
      printing.delete(m.id)
      cb?.()
    }
  })
  post({ type: 'hello' })
})()
