// Rahmen des Euro-Office-Editors in FerrumNix. Läuft in einem iframe mit
// sandbox="allow-scripts allow-downloads allow-modals allow-popups" ohne allow-same-origin, also
// mit opaker Herkunft: kein Zugriff auf Cookies, Speicher des Browsers oder die API von
// FerrumNix. Datei hinein und hinaus nur über postMessage mit der Office-Seite (EoEngine.svelte).
//
// Aufbau im Rahmen:
//  - dieses Dokument (host.html) lädt api.js der Editoren (Build von CryptPad), spielt den Server
//    (connectMockServer) und wandelt mit x2t um (Worker aus blob:, Worker mit Adresse gehen in
//    einer opaken Herkunft nicht; x2t.js und x2t.wasm erlaubt der Server per CORS);
//  - den Rahmen des Editors (web-apps .../index.html) legt api.js als iframe an. Er bekommt in der
//    Sandbox eine eigene opake Herkunft (jeder Rahmen eine eigene, auch about:blank und srcdoc),
//    darf also nicht in dieses Dokument greifen und umgekehrt. Was der Build von CryptPad dafür
//    über window.parent.APP erledigt, macht frame.js im Rahmen des Editors selbst; zwischen den
//    beiden laufen nur Nachrichten (Bilder hinein, Dokument zum Speichern und Drucken heraus).
//  - Das Dokument im internen Format geht als data:-Adresse in die Konfiguration (blob:-Adressen
//    gelten nur in der eigenen Herkunft).
(function () {
  'use strict'

  const base = new URL('../', location.href).href
  const MAX = 120 << 20

  // ---------------------------------------------------------------- Speicher-Ersatz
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
  function shim(w) {
    for (const name of ['localStorage', 'sessionStorage']) {
      try {
        Object.defineProperty(w, name, { value: memoryStorage(), configurable: true })
      } catch {
        // bleibt gesperrt
      }
    }
    try {
      Object.defineProperty(w.document, 'cookie', { get: () => '', set: () => {}, configurable: true })
    } catch {
      // bleibt gesperrt
    }
  }
  shim(window)
  // ---------------------------------------------------------------- Nachrichten
  function post(msg, transfer) {
    window.parent.postMessage({ fnx: 'eo', ...msg }, '*', transfer || [])
  }

  // ---------------------------------------------------------------- x2t
  let worker = null
  let workerUrl = null
  let seq = 0
  const pending = new Map()
  async function getWorker() {
    if (!worker) {
      if (!workerUrl) {
        const src = await (await fetch(base + 'x2t/worker.js')).text()
        const blob = new Blob(['self.FNX_X2T_BASE=' + JSON.stringify(base + 'x2t/') + ';\n' + src], { type: 'text/javascript' })
        workerUrl = URL.createObjectURL(blob)
      }
      worker = new Worker(workerUrl)
      worker.onmessage = (ev) => {
        const p = pending.get(ev.data.id)
        if (!p) return
        pending.delete(ev.data.id)
        if (ev.data.error) p.reject(new Error(ev.data.error))
        else p.resolve(ev.data)
      }
      worker.onerror = (ev) => {
        for (const p of pending.values()) p.reject(new Error(ev.message || 'x2t_worker'))
        pending.clear()
        worker = null
      }
    }
    return worker
  }
  async function x2tConvert(msg) {
    const w = await getWorker()
    const id = ++seq
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject })
      w.postMessage({ id, ...msg })
    })
  }
  function releaseX2T() {
    if (worker && pending.size === 0) {
      worker.terminate()
      worker = null
    }
  }
  // x2tFonts holt die Schriften für PDF: die im Dokument verwendeten (Pfade aus frame.js), dazu
  // Liberation Sans und DejaVu Sans als Ersatz; ohne Angabe alle der Schriftliste. Geladene
  // bleiben im Speicher, der Browser hält sie ohnehin im Zwischenspeicher.
  const fontCache = new Map()
  let allPaths = null
  async function x2tFonts(used) {
    let paths = Array.isArray(used) ? used.filter((p) => typeof p === 'string' && /^\/?(fonts|user)\/[^?#]+$/.test(p) && !p.includes('..')) : null
    if (!paths) {
      if (!allPaths) {
        const list = await (await fetch(base + 'sdkjs/common/AllFonts.js')).text()
        const start = list.indexOf('[', list.indexOf('__fonts_files') + 16)
        const files = list.slice(start, list.indexOf(']', start))
        allPaths = [...new Set([...files.matchAll(/"\/?((?:fonts|user)\/[^"]+)"/g)].map((m) => m[1]))]
      }
      paths = allPaths
    }
    paths = [...new Set([...paths.map((p) => p.replace(/^\//, '')), 'fonts/LiberationSans-Regular.ttf', 'fonts/DejaVuSans.ttf'])]
    const out = {}
    await Promise.all(
      paths.map(async (p, i) => {
        if (!fontCache.has(p)) {
          fontCache.set(p, fetch(base + 'fonts/' + p.split('/').map(encodeURIComponent).join('/')).then((r) => (r.ok ? r.arrayBuffer() : null)).catch(() => null))
        }
        const buf = await fontCache.get(p)
        if (!buf) return
        let n = p.split('/').pop()
        if (out[n]) n = i + '-' + n
        out[n] = new Uint8Array(buf.slice(0))
      }),
    )
    return out
  }

  // ---------------------------------------------------------------- Editor
  const editorType = { sheet: 'cell', ods: 'cell', xls97: 'cell', csv: 'cell', doc: 'word', odt: 'word', doc97: 'word', rtf: 'word', slide: 'slide', odp: 'slide', ppt97: 'slide' }
  const binKind = { sheet: 'sheet', ods: 'sheet', xls97: 'sheet', csv: 'sheet', doc: 'doc', odt: 'doc', doc97: 'doc', rtf: 'doc', slide: 'slide', odp: 'slide', ppt97: 'slide' }
  const extOf = (n) => {
    const i = n.lastIndexOf('.')
    return i > 0 ? n.slice(i + 1).toLowerCase() : ''
  }
  function randomId() {
    const a = new Uint8Array(8)
    crypto.getRandomValues(a)
    return [...a].map((b) => b.toString(16).padStart(2, '0')).join('')
  }
  // api.js nimmt Nachrichten des Editors nur an, wenn ihre Herkunft gleich der Herkunft der
  // Adresse des Rahmens ist (frameOrigin, im Konstruktor aus iframe.src gesetzt). In der Sandbox
  // kommen sie mit der Herkunft "null". Der Konstruktor legt frameOrigin auf einem inneren Objekt
  // ab, das von außen nicht erreichbar ist; deshalb fängt ein Setter auf Object.prototype genau
  // diese Zuweisung ab und setzt "null". Ohne Änderung an api.js.
  Object.defineProperty(Object.prototype, 'frameOrigin', {
    configurable: true,
    get() {
      return undefined
    },
    set() {
      Object.defineProperty(this, 'frameOrigin', { value: 'null', writable: true, configurable: true, enumerable: true })
    },
  })

  let apiPromise = null
  function loadApi() {
    if (!apiPromise) {
      apiPromise = new Promise((resolve, reject) => {
        const s = document.createElement('script')
        s.src = base + 'web-apps/apps/api/documents/api.js'
        s.onload = () => resolve()
        s.onerror = () => reject(new Error('eo_api_missing'))
        document.head.appendChild(s)
      })
    }
    return apiPromise
  }

  const frameWin = () => document.querySelector('iframe[name="frameEditor"]')?.contentWindow
  const toFrame = (m, transfer) => frameWin()?.postMessage({ fnx: 'eoframe', ...m }, '*', transfer || [])

  let doc = null // {opts, ext, media, mediaUrls, binUrl, editor}

  // window.APP: connectMockServer der api.js von CryptPad setzt dort getImageURL; die Bilder
  // löst frame.js im Rahmen des Editors auf.
  window.APP = { urlArgs: '' }

  function toBase64(u8) {
    let s = ''
    for (let i = 0; i < u8.length; i += 0x8000) s += String.fromCharCode.apply(null, u8.subarray(i, i + 0x8000))
    return btoa(s)
  }

  function create(editable) {
    const o = doc.opts
    const me = { id: String(o.user?.id || 1), name: o.user?.name || 'FerrumNix' }
    let ready = false
    const config = {
      document: {
        fileType: doc.ext,
        key: 'fnx-' + randomId(),
        title: o.name,
        url: doc.binUrl,
        isForm: false,
        permissions: { edit: editable, download: false, print: true, review: editable, comment: editable, chat: false, protect: false },
      },
      documentType: editorType[o.kind],
      type: o.mobile ? 'embedded' : 'desktop',
      width: '100%',
      height: '100%',
      editorConfig: {
        mode: editable ? 'edit' : 'view',
        lang: o.lang === 'de' ? 'de' : 'en',
        region: o.lang === 'de' ? 'de-DE' : 'en-US',
        user: me,
        coEditing: { mode: 'fast', change: false },
        customization: {
          compactHeader: true,
          // Kein Reiter Zusammenarbeit (Mitbearbeiter, Chat, Kommentare in Echtzeit): es gibt nur
          // ein Konto je Dokument. Kommentare und nachverfolgte Änderungen bleiben im Dokument.
          layout: { toolbar: { collaboration: false } },
          uiTheme: o.dark ? 'theme-dark' : 'theme-light',
          chat: false,
          help: false,
          feedback: false,
          plugins: false,
          macros: false,
          about: false,
          comments: true,
          autosave: false,
          forcesave: false,
          logo: { visible: false },
          features: { spellcheck: { mode: true, change: true }, featuresTips: false },
        },
      },
      events: {
        onAppReady: () => {
          doc.timing.appReady = performance.now()
        },
        onDocumentReady: () => {
          doc.timing.docReady = performance.now()
          ready = true
          releaseX2T()
          const t = doc.timing
          post({ type: 'ready', timing: { converted: t.converted - t.start, appReady: t.appReady - t.start, docReady: t.docReady - t.start } })
        },
        onDocumentStateChange: (ev) => {
          if (ready && ev?.data && !doc.quiet) post({ type: 'dirty' })
        },
        onError: (ev) => post({ type: 'error', code: 'eo_error_' + (ev?.data?.errorCode ?? '') }),
      },
    }
    const ph = document.createElement('div')
    ph.id = 'eo-' + randomId()
    document.getElementById('host').replaceChildren(ph)
    const editor = new window.DocsAPI.DocEditor(ph.id, config)
    doc.editor = editor
    editor.connectMockServer({
      getParticipants: () => ({
        index: 1,
        list: [{ id: me.id + '1', idOriginal: me.id, username: me.name, indexUser: 1, connectionId: 'fnx-' + me.id, isCloseCoAuthoring: false, view: !editable }],
      }),
      getImageURL: async () => '',
      onMessage: (msg) => {
        const send = (m) => editor.sendMessageToOO(m)
        switch (msg?.type) {
          case 'isSaveLock':
            send({ type: 'saveLock', saveLock: false })
            break
          case 'getLock': {
            const b = msg.block
            const list = Array.isArray(b) ? b : b ? [b] : []
            const lock = (x) => ({ time: Date.now(), user: me.id + '1', block: x })
            if (editorType[o.kind] === 'cell') send({ type: 'getLock', locks: list.map(lock) })
            else {
              const locks = {}
              for (const x of list) if (typeof x === 'string') locks[x] = lock(x)
              send({ type: 'getLock', locks })
            }
            break
          }
          case 'saveChanges':
            send({ type: 'unSaveLock', index: 0, time: Date.now() })
            if (!doc.quiet) post({ type: 'dirty' })
            break
          case 'getMessages':
            send({ type: 'message' })
            break
        }
      },
    })
  }

  // zipEntry liest einen Eintrag eines ZIP-Pakets (für die Prüfung der Sprache), sonst null.
  async function zipEntry(u8, name) {
    const dv = new DataView(u8.buffer, u8.byteOffset, u8.byteLength)
    let e = u8.length - 22
    while (e >= 0 && dv.getUint32(e, true) !== 0x06054b50) e--
    if (e < 0) return null
    let p = dv.getUint32(e + 16, true)
    const n = dv.getUint16(e + 10, true)
    const dec = new TextDecoder()
    for (let i = 0; i < n && p + 46 <= u8.length; i++) {
      const method = dv.getUint16(p + 10, true)
      const size = dv.getUint32(p + 20, true)
      const nl = dv.getUint16(p + 28, true)
      const xl = dv.getUint16(p + 30, true)
      const cl = dv.getUint16(p + 32, true)
      const off = dv.getUint32(p + 42, true)
      if (dec.decode(u8.subarray(p + 46, p + 46 + nl)) === name) {
        const start = off + 30 + dv.getUint16(off + 26, true) + dv.getUint16(off + 28, true)
        const raw = u8.subarray(start, start + size)
        if (method === 0) return dec.decode(raw)
        if (method !== 8) return null
        const ds = new Blob([raw]).stream().pipeThrough(new DecompressionStream('deflate-raw'))
        return dec.decode(await new Response(ds).arrayBuffer())
      }
      p += 46 + nl + xl + cl
    }
    return null
  }

  // needsDefaultLang: hat das Textdokument keine eigene Grundsprache, gilt für neuen Text die
  // Sprache der Oberfläche (sonst bliebe Englisch (USA)). Gespeicherte Sprachen bleiben.
  async function needsDefaultLang(ext, u8) {
    try {
      if (ext === 'docx') {
        const st = await zipEntry(u8, 'word/styles.xml')
        const d = st && /<w:docDefaults>[\s\S]*?<\/w:docDefaults>/.exec(st)
        return !(d && /<w:lang\b/.test(d[0]))
      }
      if (ext === 'odt') {
        const st = await zipEntry(u8, 'styles.xml')
        return !(st && /<style:default-style[^>]*style:family="paragraph"[\s\S]*?fo:language=/.test(st))
      }
    } catch {
      // im Zweifel nichts ändern
    }
    return false
  }

  async function open(o) {
    const timing = { start: performance.now() }
    const ext = extOf(o.name)
    let data = new Uint8Array(o.bytes)
    let csv = null
    let inName = 'doc.' + ext
    if (ext === 'csv') {
      const p = csvPrepare(data)
      csv = p.options
      doc0Name = o.name.replace(/\.[^.]+$/, '').slice(0, 31).replace(/[\\/?*[\]:]/g, '_')
      data = csvToXlsx(p.text, csv.delimiter)
      inName = 'doc.xlsx'
    }
    const [imported] = await Promise.all([x2tConvert({ fileName: inName, outputFormat: 'bin', data }), loadApi()])
    timing.converted = performance.now()
    const bin = imported.data
    const binUrl = typeof bin === 'string' ? 'data:application/octet-stream,' + encodeURIComponent(bin) : 'data:application/octet-stream;base64,' + toBase64(bin)
    doc = { opts: o, ext, csv, media: imported.media || {}, binUrl, timing, editor: null, setLang: await needsDefaultLang(ext, new Uint8Array(o.bytes)) }
    // Das Setzen der Grundsprache gilt nicht als Änderung durch den Nutzer: bis zur ersten Eingabe
    // im Editor (frame.js meldet langSet) bleibt die Seite still.
    doc.quiet = doc.setLang
    create(!!o.editable)
  }

  // Speichern: frame.js liefert das Dokument im internen Format samt Bildern, x2t macht daraus
  // die Datei.
  let exportSeq = 0
  const exporting = new Map()
  // csvPrepare erkennt Zeichensatz (UTF-8, sonst Windows-1252) und Trennzeichen (das häufigste von
  // ; , Tab in den ersten Zeilen außerhalb von Anführungszeichen). Beim Speichern als CSV schreibt
  // x2t UTF-8 mit diesem Trennzeichen (Nummern aus sdkjs: Zeichensatz 46 UTF-8; Trennzeichen
  // 1 Tab, 2 Semikolon, 4 Komma); x2t im Browser liest selbst nur UTF-8.
  function csvPrepare(data) {
    let text
    let source = 'utf-8'
    try {
      text = new TextDecoder('utf-8', { fatal: true }).decode(data)
    } catch {
      source = 'windows-1252'
      text = new TextDecoder('windows-1252').decode(data)
    }
    const counts = { ';': 0, ',': 0, '\t': 0 }
    let quoted = false
    let lines = 0
    for (const ch of text.slice(0, 65536)) {
      if (ch === '"') quoted = !quoted
      else if (!quoted && ch in counts) counts[ch]++
      else if (!quoted && ch === '\n' && ++lines >= 20) break
    }
    const best = Object.entries(counts).sort((x, y) => y[1] - x[1])[0]
    const delimiter = best[1] === 0 ? 4 : { ';': 2, ',': 4, '\t': 1 }[best[0]]
    const bytes = source === 'utf-8' ? data : new TextEncoder().encode(text)
    return { bytes, text, options: { encoding: 46, delimiter }, source }
  }

  // CSV öffnen: x2t im Browser verliert beim Weg über XLSX die Texte (aus CSV entstehen
  // Zellen mit Inline-Text, die beim Umwandeln in das Format des Editors alle zum ersten Text
  // werden, ausprobiert). Deshalb liest diese Seite die CSV selbst und baut eine kleine XLSX mit
  // gemeinsamen Texten (ZIP ohne Kompression). Zahlen werden Zahlen (Dezimalkomma, wenn das
  // Trennzeichen das Semikolon ist), alles andere Text.
  function parseCSV(text, sep) {
    const rows = []
    let row = []
    let cell = ''
    let quoted = false
    for (let i = 0; i < text.length; i++) {
      const ch = text[i]
      if (quoted) {
        if (ch === '"' && text[i + 1] === '"') {
          cell += '"'
          i++
        } else if (ch === '"') quoted = false
        else cell += ch
      } else if (ch === '"' && cell === '') quoted = true
      else if (ch === sep) {
        row.push(cell)
        cell = ''
      } else if (ch === '\n' || ch === '\r') {
        if (ch === '\r' && text[i + 1] === '\n') i++
        row.push(cell)
        rows.push(row)
        row = []
        cell = ''
      } else cell += ch
    }
    if (cell !== '' || row.length) {
      row.push(cell)
      rows.push(row)
    }
    return rows
  }
  const xmlEsc = (t) => t.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f]/g, '')
  function colName(i) {
    let n = ''
    for (i++; i > 0; i = Math.floor((i - 1) / 26)) n = String.fromCharCode(65 + ((i - 1) % 26)) + n
    return n
  }
  function csvToXlsx(text, delimiter) {
    const sep = { 1: '\t', 2: ';', 4: ',' }[delimiter] || ','
    const rows = parseCSV(text.replace(/^﻿/, ''), sep)
    const strings = []
    const index = new Map()
    const num = sep === ';' ? /^-?\d+(,\d+)?$/ : /^-?\d+(\.\d+)?$/
    let sheet = ''
    rows.forEach((r, y) => {
      sheet += '<row r="' + (y + 1) + '">'
      r.forEach((v, x) => {
        if (v === '') return
        const ref = colName(x) + (y + 1)
        if (num.test(v) && v.length < 16) sheet += '<c r="' + ref + '"><v>' + v.replace(',', '.') + '</v></c>'
        else {
          if (!index.has(v)) {
            index.set(v, strings.length)
            strings.push(v)
          }
          sheet += '<c r="' + ref + '" t="s"><v>' + index.get(v) + '</v></c>'
        }
      })
      sheet += '</row>'
    })
    const ns = 'http://schemas.openxmlformats.org/'
    const files = {
      '[Content_Types].xml': '<?xml version="1.0" encoding="UTF-8"?><Types xmlns="' + ns + 'package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/sharedStrings.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sharedStrings+xml"/></Types>',
      '_rels/.rels': '<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="' + ns + 'package/2006/relationships"><Relationship Id="rId1" Type="' + ns + 'officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>',
      'xl/workbook.xml': '<?xml version="1.0" encoding="UTF-8"?><workbook xmlns="' + ns + 'spreadsheetml/2006/main" xmlns:r="' + ns + 'officeDocument/2006/relationships"><sheets><sheet name="' + xmlEsc(doc0Name || 'Sheet1') + '" sheetId="1" r:id="rId1"/></sheets></workbook>',
      'xl/_rels/workbook.xml.rels': '<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="' + ns + 'package/2006/relationships"><Relationship Id="rId1" Type="' + ns + 'officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="' + ns + 'officeDocument/2006/relationships/sharedStrings" Target="sharedStrings.xml"/></Relationships>',
      'xl/worksheets/sheet1.xml': '<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="' + ns + 'spreadsheetml/2006/main"><sheetData>' + sheet + '</sheetData></worksheet>',
      'xl/sharedStrings.xml': '<?xml version="1.0" encoding="UTF-8"?><sst xmlns="' + ns + 'spreadsheetml/2006/main" count="' + strings.length + '" uniqueCount="' + strings.length + '">' + strings.map((t) => '<si><t xml:space="preserve">' + xmlEsc(t) + '</t></si>').join('') + '</sst>',
    }
    return storedZip(files)
  }
  let doc0Name = ''
  const crcTable = (() => {
    const t = new Uint32Array(256)
    for (let n = 0; n < 256; n++) {
      let c = n
      for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
      t[n] = c >>> 0
    }
    return t
  })()
  function crc32(b) {
    let c = 0xffffffff
    for (let i = 0; i < b.length; i++) c = crcTable[(c ^ b[i]) & 0xff] ^ (c >>> 8)
    return (c ^ 0xffffffff) >>> 0
  }
  // storedZip: ZIP-Paket ohne Kompression.
  function storedZip(files) {
    const enc = new TextEncoder()
    const parts = []
    const central = []
    let offset = 0
    for (const [name, text] of Object.entries(files)) {
      const n = enc.encode(name)
      const d = enc.encode(text)
      const crc = crc32(d)
      const h = new DataView(new ArrayBuffer(30))
      h.setUint32(0, 0x04034b50, true)
      h.setUint16(4, 20, true)
      h.setUint32(14, crc, true)
      h.setUint32(18, d.length, true)
      h.setUint32(22, d.length, true)
      h.setUint16(26, n.length, true)
      parts.push(new Uint8Array(h.buffer), n, d)
      const c = new DataView(new ArrayBuffer(46))
      c.setUint32(0, 0x02014b50, true)
      c.setUint16(4, 20, true)
      c.setUint16(6, 20, true)
      c.setUint32(16, crc, true)
      c.setUint32(20, d.length, true)
      c.setUint32(24, d.length, true)
      c.setUint16(28, n.length, true)
      c.setUint32(42, offset, true)
      central.push(new Uint8Array(c.buffer), n)
      offset += 30 + n.length + d.length
    }
    const size = central.reduce((s, x) => s + x.length, 0)
    const e = new DataView(new ArrayBuffer(22))
    e.setUint32(0, 0x06054b50, true)
    e.setUint16(8, Object.keys(files).length, true)
    e.setUint16(10, Object.keys(files).length, true)
    e.setUint32(12, size, true)
    e.setUint32(16, offset, true)
    const all = [...parts, ...central, new Uint8Array(e.buffer)]
    const out = new Uint8Array(all.reduce((s, x) => s + x.length, 0))
    let p = 0
    for (const x of all) {
      out.set(x, p)
      p += x.length
    }
    return out
  }

  // onsnapshot läuft, sobald der Stand feststeht: spätere Änderungen fehlen in der Datei.
  function exportFile(format, onsnapshot) {
    const id = ++exportSeq
    return new Promise((resolve, reject) => {
      exporting.set(id, { resolve, reject })
      toFrame({ type: 'export', id })
      setTimeout(() => exporting.delete(id) && reject(new Error('eo_export_timeout')), 60000)
    }).then(async (r) => {
      onsnapshot()
      const to = targets.includes(format) ? format : doc.ext
      // CSV schreibt x2t als UTF-8 mit dem erkannten Trennzeichen (nur das erste Blatt).
      const csv = to === 'csv' ? { encoding: 46, delimiter: doc.csv?.delimiter || 2 } : null
      const res = await x2tConvert({ fileName: 'document.bin', outputFormat: to, data: r.bin, media: r.media, type: binKind[doc.opts.kind], csv })
      if (to !== 'csv') return res.data
      // x2t im Browser schreibt CSV trotz Angabe UTF-8 mit einem Byte je Zeichen (Windows-1252,
      // ausprobiert); hier wird es UTF-8, wie FerrumNix es speichert.
      try {
        new TextDecoder('utf-8', { fatal: true }).decode(res.data)
        return res.data
      } catch {
        const d = res.data
        const bom = d[0] === 0xef && d[1] === 0xbb && d[2] === 0xbf
        return new TextEncoder().encode((bom ? '﻿' : '') + new TextDecoder('windows-1252').decode(bom ? d.subarray(3) : d))
      }
    })
  }

  // Nachrichten aus dem Rahmen des Editors (frame.js): nur von dort, festes Format.
  window.addEventListener('message', async (ev) => {
    if (!doc || ev.source !== frameWin()) return
    const m = ev.data
    if (!m || typeof m !== 'object' || m.fnx !== 'eoframe' || typeof m.type !== 'string') return
    const okMedia = (x) => x && typeof x === 'object' && Object.values(x).every((v) => v instanceof Uint8Array || v instanceof ArrayBuffer)
    const okBin = (x) => (typeof x === 'string' && x.length < MAX) || (x instanceof Uint8Array && x.byteLength < MAX)
    if (m.type === 'hello') {
      const media = {}
      const transfer = []
      for (const [n, u8] of Object.entries(doc.media)) {
        const copy = u8.slice().buffer
        media[n] = copy
        transfer.push(copy)
      }
      toFrame({ type: 'media', media, defaultLang: doc.setLang ? (doc.opts.lang === 'de' ? 1031 : 1033) : 0 }, transfer)
    } else if (m.type === 'langSet') {
      doc.quiet = false
    } else if (m.type === 'save') {
      post({ type: 'save' })
    } else if (m.type === 'bin' && Number.isInteger(m.id)) {
      const w = exporting.get(m.id)
      exporting.delete(m.id)
      if (!w) return
      if (m.error || !okBin(m.bin) || !okMedia(m.media)) w.reject(new Error(m.error || 'eo_bad_bin'))
      else w.resolve({ bin: m.bin, media: m.media })
    } else if (m.type === 'print' && Number.isInteger(m.id)) {
      try {
        if (!okBin(m.bin) || !okMedia(m.media)) throw new Error('eo_bad_print')
        const fonts = await x2tFonts(m.fonts)
        const res = await x2tConvert({ fileName: 'document.bin', outputFormat: 'pdf', data: m.bin, pdfData: m.drawn, fonts, media: m.media, type: binKind[doc.opts.kind] })
        post({ type: 'pdf', bytes: res.data.buffer }, [res.data.buffer])
      } catch {
        post({ type: 'error', code: 'eo_print_failed' })
      }
      toFrame({ type: 'printed', id: m.id })
    }
  })

  // Nachrichten nur von der Office-Seite (window.parent), festes Format, unbekannte verworfen.
  const kinds = Object.keys(editorType)
  const targets = ['docx', 'xlsx', 'pptx', 'odt', 'ods', 'odp', 'csv']
  window.addEventListener('message', async (ev) => {
    if (ev.source !== window.parent) return
    const m = ev.data
    if (!m || typeof m !== 'object' || m.fnx !== 'eo' || typeof m.type !== 'string') return
    try {
      if (m.type === 'open' && !doc) {
        if (!(m.bytes instanceof ArrayBuffer) || m.bytes.byteLength > MAX || typeof m.name !== 'string' || m.name.length > 255 || !kinds.includes(m.kind)) return
        await open({
          name: m.name,
          kind: m.kind,
          bytes: m.bytes,
          editable: m.editable === true,
          mobile: m.mobile === true,
          dark: m.dark === true,
          lang: m.lang === 'de' ? 'de' : 'en',
          user: { id: String(m.user?.id ?? '1').slice(0, 40), name: String(m.user?.name ?? '').slice(0, 100) },
        })
      } else if (m.type === 'export' && doc && Number.isInteger(m.id)) {
        const data = await exportFile(typeof m.format === 'string' ? m.format : '', () => post({ type: 'snapshot', id: m.id }))
        post({ type: 'file', id: m.id, bytes: data.buffer }, [data.buffer])
      } else if (m.type === 'setEditable' && doc) {
        try {
          doc.editor?.destroyEditor()
        } catch {
          // schon weg
        }
        create(m.editable === true)
      }
    } catch (e) {
      post({ type: 'error', id: Number.isInteger(m.id) ? m.id : undefined, code: m.type !== 'export' ? 'doc_load_failed' : e?.message === 'eo_input_open' ? 'eo_input_open' : 'doc_export_failed', detail: String(e?.message || e).slice(0, 200) })
    }
  })

  post({ type: 'hello' })
})()
