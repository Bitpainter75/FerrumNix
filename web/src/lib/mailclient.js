// Mail-Client: Aufrufe des Moduls mail (Lesen und Schreiben) und kleine Hilfen ohne Oberfläche.
import { api, get, ApiError } from './api.js'
import { sinceQuery } from './navseen.js'

const base = '/m/mail'

export const mailPath = '/mail'

export const listAccounts = () => get(`${base}/accounts`)
// since (Unix-Sekunden): zusätzlich fresh, die danach angekommenen (lib/navseen.js).
export const unreadCounts = (since) => get(sinceQuery(`${base}/unread`, since))
export const listFolders = (id) => get(`${base}/accounts/${id}/folders`)
export const createFolder = (id, parent, name) => api('POST', `${base}/accounts/${id}/folders`, { parent, name })
export const renameFolder = (id, path, name) => api('PUT', `${base}/accounts/${id}/folders`, { path, name })
export const deleteFolder = (id, path) => api('DELETE', `${base}/accounts/${id}/folders?${new URLSearchParams({ path })}`)
// emptyFolder löscht alle Mails im Spam- oder Papierkorb-Ordner endgültig.
export const emptyFolder = (id, path) => api('POST', `${base}/accounts/${id}/folders/empty?${new URLSearchParams({ path })}`)

// messagesPath: eine Seite der Liste (ohne /api davor, wie get() sie nimmt).
export function messagesPath(id, folder, offset = 0, limit = 50) {
  const q = new URLSearchParams({ folder, offset: String(offset), limit: String(limit) })
  return `${base}/accounts/${id}/messages?${q}`
}

export const listMessages = (id, folder, offset = 0, limit = 50) => get(messagesPath(id, folder, offset, limit))

// searchQuery baut die Abfrage der Suche aus dem Formular; leere Felder fallen weg.
export function searchQuery(folder, f) {
  const q = new URLSearchParams({ folder })
  for (const k of ['q', 'from', 'to', 'subject', 'since', 'before']) {
    const v = String(f[k] || '').trim()
    if (v) q.set(k, v)
  }
  if (f.unseen) q.set('unseen', '1')
  if (f.flagged) q.set('flagged', '1')
  if (f.all) q.set('all', '1')
  return q
}

export function searchActive(f) {
  return ['q', 'from', 'to', 'subject', 'since', 'before'].some((k) => String(f[k] || '').trim()) || !!f.unseen || !!f.flagged
}

export const searchMessages = (id, folder, f) => get(`${base}/accounts/${id}/search?${searchQuery(folder, f)}`)

// Vorbelegung eines Termins aus einer Mail (Titel, Datum aus dem Text, Ort, Notiz).
export const eventDraft = (id, folder, uid, lang = '') =>
  get(`${base}/accounts/${id}/event-draft?${new URLSearchParams({ folder, uid: String(uid), lang })}`)

// findMessage sucht eine Mail über ihre Message-ID in allen Ordnern ({folder, uid}).
export const findMessage = (id, messageId) => get(`${base}/accounts/${id}/find?${new URLSearchParams({ messageId })}`)

// parseMailQuery liest "?account=3&mid=..." (Mail aus einem Termin öffnen).
export function parseMailQuery(query) {
  const q = new URLSearchParams(query || '')
  const account = Number(q.get('account')) || 0
  const mid = (q.get('mid') || '').trim()
  if (account > 0 && mid) return { account, mid }
  // Direkt über Ordner und UID (Kachel "Neueste Mails").
  const folder = q.get('folder') || ''
  const uid = Number(q.get('uid')) || 0
  return account > 0 && folder && uid > 0 ? { account, folder, uid } : null
}

// mailOpenPath: Adresse, die im Mail-Client genau diese Mail öffnet.
export function mailOpenPath(account, folder, uid) {
  return `${mailPath}?${new URLSearchParams({ account: String(account), folder, uid: String(uid) })}`
}

// Neueste Mails der Posteingänge aller Postfächer (Kachel der Übersicht).
export const getLatestMails = (limit = 8) => get(`${base}/latest?limit=${limit}`)

// messagePath: Adresse einer Mail. Ohne markSeen, images und prefetch ist es genau die Adresse,
// unter der "Offline lesen" die Mail speichert. prefetch: Vorausladen im Hintergrund; der Server
// nimmt dafür nur eine Verbindung, wenn keine andere in Gebrauch ist (wartet darauf kurz, sonst
// 429), und nur Mails bis 5 MB, damit es Liste und Öffnen nie aufhält.
export function messagePath(id, folder, uid, { markSeen = false, images = false, prefetch = false } = {}) {
  const q = new URLSearchParams({ folder, uid: String(uid) })
  if (markSeen) q.set('markSeen', '1')
  if (images) q.set('images', '1')
  if (prefetch) q.set('prefetch', '1')
  return `${base}/accounts/${id}/message?${q}`
}

// getMessage holt eine Mail; signal bricht ab, priority 'low' für Vorausladen im Hintergrund
// (zusammen mit prefetch: true).
export const getMessage = (id, folder, uid, opts = {}) => get(messagePath(id, folder, uid, opts), fetchWith(opts))

// pendingMessage: Kopf einer Mail aus ihrem Eintrag der Liste (Absender, Betreff, Datum), solange
// der Inhalt noch geladen wird; der Lesebereich zeigt ihn sofort statt nur "Wird geladen".
export function pendingMessage(item, folder) {
  return {
    uid: item.uid,
    folder: item.folder || folder,
    subject: item.subject || '',
    from: item.fromAddr || item.fromName ? [{ name: item.fromName || '', addr: item.fromAddr || '' }] : [],
    to: [],
    cc: [],
    replyTo: [],
    date: item.date || 0,
    seen: !!item.seen,
    flagged: !!item.flagged,
    text: '',
    html: '',
    attachments: [],
    events: [],
    pending: true,
  }
}

function fetchWith({ signal, priority } = {}) {
  if (!signal && !priority) return undefined
  return (url, init) => globalThis.fetch(url, { ...init, ...(signal ? { signal } : {}), ...(priority ? { priority } : {}) })
}

// --- Lesebereich: nach dem Entfernen und gegen veraltete Antworten ---

// pickAfterRemoval: welche Mail nach dem Entfernen der gezeigten erscheint. Die nächste der Liste
// (unter der gezeigten), die nicht mit entfernt wurde, sonst die vorige, sonst keine. items ist
// die Liste vor dem Entfernen, gone die Schlüssel der entfernten.
export function pickAfterRemoval(items, gone, shownKey, keyOf) {
  const i = items.findIndex((it) => keyOf(it) === shownKey)
  if (i < 0) return null
  for (let j = i + 1; j < items.length; j++) if (!gone.has(keyOf(items[j]))) return items[j]
  for (let j = i - 1; j >= 0; j--) if (!gone.has(keyOf(items[j]))) return items[j]
  return null
}

// vanishedFromList: ist die gezeigte Mail nach dem Neuladen der ersten Seite wirklich weg (von
// außen gelöscht oder verschoben), oder nur aus der Seite gerutscht? Weg ist sie, wenn die neue
// Liste vollständig ist oder eine ältere Mail enthält (sortiert nach Datum, dann UID, neueste
// zuerst).
export function vanishedFromList(oldItems, newItems, shownKey, keyOf, complete) {
  const shown = oldItems.find((it) => keyOf(it) === shownKey)
  if (!shown || newItems.some((it) => keyOf(it) === shownKey)) return false
  if (complete) return true
  return newItems.some((it) => (it.date || 0) < (shown.date || 0) || ((it.date || 0) === (shown.date || 0) && it.uid < shown.uid))
}

// latestRequest: nur die jüngste Anfrage zählt. begin bricht die vorige ab (AbortController) und
// liefert eine Kennung; current sagt, ob eine Antwort noch angezeigt werden darf.
export function latestRequest() {
  let seq = 0
  let ctrl = null
  return {
    begin() {
      ctrl?.abort()
      ctrl = typeof AbortController === 'undefined' ? null : new AbortController()
      return { id: ++seq, signal: ctrl?.signal }
    },
    cancel() {
      ctrl?.abort()
      ctrl = null
      seq++
    },
    current(tok) {
      return !!tok && tok.id === seq
    },
  }
}

// recentlyRemoved merkt sich eben entfernte Mails eine Weile: eine Liste, die vor dem Löschen
// angefragt wurde und danach ankommt, zeigt sie sonst wieder an.
export function createRemovedSet(ttlMs = 60000, now = () => Date.now()) {
  const m = new Map()
  const prune = () => {
    const t = now()
    for (const [k, until] of m) if (until <= t) m.delete(k)
  }
  return {
    add(keys) {
      const until = now() + ttlMs
      for (const k of keys) m.set(k, until)
    },
    filter(list, keyOf) {
      prune()
      return m.size ? list.filter((it) => !m.has(keyOf(it))) : list
    },
    has(k) {
      prune()
      return m.has(k)
    },
  }
}

export function attachmentUrl(id, folder, uid, index, download = false) {
  const q = new URLSearchParams({ folder, uid: String(uid), index: String(index) })
  if (download) q.set('download', '1')
  return `/api${base}/accounts/${id}/attachment?${q}`
}

// previewName: der Betrachter wählt die Darstellung nach der Endung; passt sie nicht zum
// erkannten Typ (etwa "Rechnung" ohne Endung, als octet-stream geschickt), wird sie ergänzt.
const previewExt = { 'image/png': '.png', 'image/jpeg': '.jpg', 'image/gif': '.gif', 'image/webp': '.webp', 'application/pdf': '.pdf', 'text/plain': '.txt' }
export function previewName(a) {
  const ext = previewExt[a.preview]
  if (!ext) return a.name
  const lower = (a.name || '').toLowerCase()
  const ok = ext === '.jpg' ? /\.(jpe?g)$/.test(lower) : lower.endsWith(ext)
  return ok ? a.name : (a.name || 'anhang') + ext
}

// emlSource sind die Wege für eine .eml-Datei statt einer Mail im Postfach: aus der Ablage über
// Bereich und Pfad, aus der Sicht Dokumente über die Nummer des Dokuments.
export function emlSource({ area, path, docId = 0 }) {
  const root = base + (docId ? '/docfile' : '/file')
  const q = (more = {}) => new URLSearchParams({ ...(docId ? { doc: String(docId) } : { area: String(area), path }), ...more })
  return {
    load: (images = false) => get(`${root}/message?${q(images ? { images: '1' } : {})}`),
    attachment: (index, download = false) => `/api${root}/attachment?${q({ index: String(index), ...(download ? { download: '1' } : {}) })}`,
    save: (body) => api('POST', `${root}/save-attachments?${q()}`, body),
  }
}

export function sourceUrl(id, folder, uid) {
  return `/api${base}/accounts/${id}/source?${new URLSearchParams({ folder, uid: String(uid) })}`
}

export const setFlags = (id, folder, uids, flags) => api('POST', `${base}/accounts/${id}/flags`, { folder, uids, ...flags })
export const moveMessages = (id, folder, uids, to, copy = false) => api('POST', `${base}/accounts/${id}/move`, { folder, uids, to, copy })
export const deleteMessages = (id, folder, uids) => api('POST', `${base}/accounts/${id}/delete`, { folder, uids })
export const trustSender = (address) => api('POST', `${base}/trusted`, { address })

// displayAddress zeigt einen Absender: Name, sonst Adresse.
export function displayAddress(a) {
  if (!a) return ''
  return a.name || a.addr || ''
}

// addressList zeigt mehrere Empfänger ("Anna <anna@x>, Ben").
export function addressList(list, full = false) {
  return (list || []).map((a) => (full && a.name && a.addr ? `${a.name} <${a.addr}>` : displayAddress(a))).join(', ')
}

// senderDomain ist "@beispiel.de" einer Adresse, für "Bilder von dieser Domain immer zeigen".
export function senderDomain(addr) {
  const i = String(addr || '').lastIndexOf('@')
  return i > 0 ? String(addr).slice(i).toLowerCase() : ''
}

// folderTree baut aus der flachen Liste des Servers einen Baum nach dem Trennzeichen. Fehlende
// Zwischenebenen entstehen als nicht wählbare Knoten. Sonderordner behalten ihre Reihenfolge
// (der Server sortiert sie nach oben), sonst alphabetisch.
export function folderTree(folders) {
  const roots = []
  const byPath = new Map()
  const ensure = (path, name, delim) => {
    if (byPath.has(path)) return byPath.get(path)
    const node = { path, name, delim, special: '', total: 0, unseen: 0, noSelect: true, children: [] }
    byPath.set(path, node)
    attach(node)
    return node
  }
  const attach = (node) => {
    const d = node.delim
    const i = d ? node.path.lastIndexOf(d) : -1
    if (i > 0) ensure(node.path.slice(0, i), node.path.slice(0, i).split(d).pop(), d).children.push(node)
    else roots.push(node)
  }
  for (const f of folders || []) {
    if (byPath.has(f.path)) {
      Object.assign(byPath.get(f.path), { ...f, noSelect: !!f.noSelect, children: byPath.get(f.path).children })
      continue
    }
    const node = { ...f, children: [] }
    byPath.set(f.path, node)
    attach(node)
  }
  return roots
}

// rangeSelect wählt bei Umschalt-Klick alle UIDs zwischen anchor und uid in der Reihenfolge der Liste.
export function rangeSelect(items, anchor, uid) {
  const keys = items.map((i) => i.uid)
  const a = keys.indexOf(anchor)
  const b = keys.indexOf(uid)
  if (a < 0 || b < 0) return [uid]
  const [lo, hi] = a < b ? [a, b] : [b, a]
  return keys.slice(lo, hi + 1)
}

// srcdocFor baut das Dokument für den Rahmen einer HTML-Mail. Der Rahmen läuft in einer Sandbox
// ohne Skripte und ohne gleiche Herkunft; die eigene Inhaltsrichtlinie verbietet zusätzlich jedes
// Nachladen (Bilder nur als data-Adressen, die der Server eingebettet hat).
export function srcdocFor(html) {
  return (
    '<!doctype html><html><head><meta charset="utf-8">' +
    '<meta http-equiv="Content-Security-Policy" content="default-src \'none\'; img-src data:; style-src \'unsafe-inline\'; font-src data:">' +
    '<base target="_blank">' +
    '<style>html{color-scheme:light}body{margin:16px;font:14px/1.5 system-ui,sans-serif;color:#1d2228;background:#fff;word-wrap:break-word}' +
    'img{max-width:100%;height:auto}img[data-fnx-remote]{display:inline-block;min-width:16px;min-height:16px;background:#eee;outline:1px dashed #bbb}' +
    'pre{white-space:pre-wrap}table{max-width:100%}</style></head><body>' +
    (html || '') +
    '</body></html>'
  )
}

// linkify macht aus Adressen in reinem Text klickbare Teile: Liste von {text} und {href}.
export function linkify(text) {
  const out = []
  const re = /\bhttps?:\/\/[^\s<>"']+[^\s<>"'.,;:!?)\]]/g
  let last = 0
  let m
  while ((m = re.exec(text || ''))) {
    if (m.index > last) out.push({ text: text.slice(last, m.index) })
    out.push({ text: m[0], href: m[0] })
    last = m.index + m[0].length
  }
  if (last < (text || '').length) out.push({ text: text.slice(last) })
  return out
}

// isToday sagt, ob ein Zeitpunkt (Sekunden) heute war; die Liste zeigt dann nur die Uhrzeit.
export function isToday(sec, now = new Date()) {
  const d = new Date(sec * 1000)
  return d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()
}

// mailDragType ist der Typ beim Ziehen von Mails auf einen Ordner (nur innerhalb von FerrumNix).
export const mailDragType = 'application/x-ferrumnix-mail'

// --- Schreiben (Etappe 2) ---

// composeFrom holt die Vorbelegung für Antworten (reply, replyAll), Weiterleiten (forward,
// forwardAttachment) und das Öffnen eines Entwurfs (draft).
export function composeFrom(id, mode, folder, uid, lang = '') {
  const q = new URLSearchParams({ mode, folder, uid: String(uid) })
  if (lang) q.set('lang', lang)
  return get(`${base}/accounts/${id}/compose?${q}`)
}
export const sendMail = (id, body) => api('POST', `${base}/accounts/${id}/send`, body)
export const saveDraft = (id, body) => api('POST', `${base}/accounts/${id}/drafts`, body)
// discardDraft löscht einen gespeicherten Entwurf in dem Postfach, in dem er liegt (draft.account,
// nicht das gewählte "Von"); uidValidity und messageId belegen dem Server, dass es noch derselbe ist.
export const discardDraft = (draft) =>
  api(
    'DELETE',
    `${base}/accounts/${draft.account}/drafts?${new URLSearchParams({ folder: draft.folder, uid: String(draft.uid), uidValidity: String(draft.uidValidity || 0), messageId: draft.messageId || '' })}`,
  )
export const suggestRecipients = (q) => get(`${base}/recipients?${new URLSearchParams({ q })}`)
export const attachFromFiles = (area, path) => api('POST', `${base}/uploads/files`, { area, path })
// attachFromDoc hängt die Datei eines Dokuments der Sicht Dokumente an (Recht Lesen am Dokument).
export const attachFromDoc = (id) => api('POST', `${base}/uploads/docs`, { id })
export const deleteUpload = (id) => api('DELETE', `${base}/uploads/${id}`)

// uploadAttachment lädt einen Anhang mit Fortschritt hoch (XMLHttpRequest, wie in der Ablage). signal
// bricht ab.
export function uploadAttachment(file, onProgress, signal = null) {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(new ApiError(0, 'aborted'))
    const xhr = new XMLHttpRequest()
    xhr.open('POST', `/api${base}/uploads?${new URLSearchParams({ name: file.name || 'Anhang' })}`)
    xhr.setRequestHeader('X-FerrumNix', '1')
    if (file.type) xhr.setRequestHeader('Content-Type', file.type)
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && onProgress) onProgress(e.loaded / e.total)
    }
    xhr.onload = () => {
      let data = null
      try {
        data = JSON.parse(xhr.responseText)
      } catch {
        data = null
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(data)
      else reject(new ApiError(xhr.status, data && data.error))
    }
    xhr.onerror = () => reject(new ApiError(0, 'network'))
    xhr.onabort = () => reject(new ApiError(0, 'aborted'))
    signal?.addEventListener('abort', () => xhr.abort())
    xhr.send(file)
  })
}

// validAddress prüft eine einzelne Adresse grob wie der Server (ohne Namen).
export function validAddress(addr) {
  const a = String(addr || '')
  if (!a || a.length > 320 || /[\s<>,;]/.test(a)) return false
  const at = a.lastIndexOf('@')
  return at > 0 && at < a.length - 1 && !a.slice(at + 1).startsWith('.') && a.slice(at + 1).includes('.')
}

// parseAddresses zerlegt Eingaben wie "Anna <anna@x.de>, ben@y.de; \"Muster, Eva\" <eva@z.de>"
// in Adressen. Was keine gültige Adresse ist, landet in bad.
export function parseAddresses(text) {
  const parts = []
  let cur = ''
  let quoted = false
  let angle = false
  for (const ch of String(text || '')) {
    if (ch === '"') quoted = !quoted
    else if (ch === '<') angle = true
    else if (ch === '>') angle = false
    if ((ch === ',' || ch === ';' || ch === '\n') && !quoted && !angle) {
      parts.push(cur)
      cur = ''
    } else cur += ch
  }
  parts.push(cur)
  const list = []
  const bad = []
  for (let p of parts) {
    p = p.trim()
    if (!p) continue
    const m = p.match(/^(.*?)<([^<>]+)>\s*$/)
    let name = ''
    let addr = p
    if (m) {
      name = m[1].trim().replace(/^"(.*)"$/, '$1').trim()
      addr = m[2].trim()
    }
    if (validAddress(addr)) list.push({ name, addr })
    else bad.push(p)
  }
  return { list, bad }
}

// formatAddress zeigt eine Adresse für einen Chip: "Name <adresse>" bzw. nur die Adresse.
export function formatAddress(a) {
  if (!a) return ''
  return a.name ? `${a.name} <${a.addr}>` : a.addr
}

// addUnique hängt Adressen an, ohne doppelte (ohne Groß/Klein).
export function addUnique(list, more) {
  const seen = new Set(list.map((a) => a.addr.toLowerCase()))
  const out = [...list]
  for (const a of more) {
    const k = a.addr.toLowerCase()
    if (!seen.has(k)) {
      seen.add(k)
      out.push(a)
    }
  }
  return out
}

const replyRe = /^\s*((re|aw|antw|sv|vs)\s*(\[\d+\])?\s*:\s*)+/i
const forwardRe = /^\s*((fwd?|wg|tr|wtrlt)\s*(\[\d+\])?\s*:\s*)+/i

// replySubject und forwardSubject setzen "Re: " bzw. "Fwd: " davor, ohne zu verdoppeln (wie der
// Server; die Oberfläche braucht es für "Antworten" ohne Abruf).
export const replySubject = (s) => 'Re: ' + String(s || '').replace(replyRe, '').trim()
export const forwardSubject = (s) => 'Fwd: ' + String(s || '').replace(forwardRe, '').trim()

// quoteText zitiert einen Text mit "> ".
export function quoteText(s) {
  return String(s || '')
    .replace(/\r\n?/g, '\n')
    .replace(/[\n ]+$/, '')
    .split('\n')
    .map((l) => (l.startsWith('>') ? '>' + l : l === '' ? '>' : '> ' + l))
    .join('\n')
}

const entities = { amp: '&', lt: '<', gt: '>', quot: '"', '#39': "'", nbsp: ' ', apos: "'" }

// htmlToText macht aus dem HTML des Schreibfensters Text (Umschalten auf reinen Text): Absätze
// und Umbrüche bleiben, Listen bekommen "- ", Zitate "> ", Links die Adresse in Klammern.
export function htmlToText(html) {
  let s = String(html || '')
  s = s.replace(/<(script|style|head)[^>]*>[\s\S]*?<\/\1>/gi, '')
  s = s.replace(/<a\b[^>]*href=["'](https?:[^"']+)["'][^>]*>([\s\S]*?)<\/a>/gi, (_, href, text) => {
    const t = text.replace(/<[^>]+>/g, '')
    return t && t !== href ? `${t} (${href})` : href
  })
  // Zitate: Inhalt mit Markierung, die nach dem Entfernen der Tags zu "> " wird.
  let guard = 0
  while (/<blockquote\b/i.test(s) && guard++ < 20) {
    s = s.replace(/<blockquote\b[^>]*>((?:(?!<blockquote\b)[\s\S])*?)<\/blockquote>/i, (_, inner) => {
      const text = htmlToText(inner)
      return '\n' + quoteText(text) + '\n'
    })
  }
  s = s.replace(/<br\s*\/?>/gi, '\n')
  s = s.replace(/<li\b[^>]*>/gi, '\n- ')
  s = s.replace(/<\/(p|div|h[1-6]|ul|ol|tr|table|pre)>/gi, '\n')
  s = s.replace(/<(p|div|h[1-6]|ul|ol|tr|table|pre)\b[^>]*>/gi, '\n')
  s = s.replace(/<[^>]+>/g, '')
  s = s.replace(/&(#?\w+);/g, (m, e) => entities[e] ?? (e.startsWith('#') ? String.fromCodePoint(Number(e.slice(1)) || 32) : m))
  return s
    .split('\n')
    .map((l) => l.replace(/[ \t]+/g, ' ').replace(/ +$/, ''))
    .join('\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

// textToHtml macht aus Text schlichtes HTML (Umschalten auf Formatierung).
export function textToHtml(text) {
  const esc = String(text || '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
  return esc
    .split(/\n{2,}/)
    .map((p) => '<p>' + (p.replace(/\n/g, '<br>') || '<br>') + '</p>')
    .join('')
}

// signatureFor ist der Signaturblock eines Postfachs für Text oder HTML ("-- " davor wie üblich).
export function signatureFor(acc, html) {
  if (!acc) return ''
  if (html) {
    if (acc.signatureHtml) return '<div class="signature">-- <br>' + acc.signatureHtml + '</div>'
    if (acc.signatureText) return '<div class="signature">-- <br>' + textToHtml(acc.signatureText).replace(/^<p>|<\/p>$/g, '') + '</div>'
    return ''
  }
  const text = acc.signatureText || (acc.signatureHtml ? htmlToText(acc.signatureHtml) : '')
  return text ? '-- \n' + text : ''
}

// --- Querverbindungen (Etappe 3) ---

export const saveAttachments = (id, body) => api('POST', `${base}/accounts/${id}/save-attachments`, body)
export const mailToInbox = (id, body) => api('POST', `${base}/accounts/${id}/to-inbox`, body)
export const answerInvite = (id, body) => api('POST', `${base}/accounts/${id}/invite`, body)
export const lookupContact = (email) => get(`${base}/contact?${new URLSearchParams({ email })}`)
export const addContact = (email, name, addressBookId = 0) => api('POST', `${base}/contacts`, { email, name, addressBookId })

// expandSuggestion macht aus einem Vorschlag die Adressen für die Chips: eine Gruppe setzt alle
// Mitglieder ein, sonst die eine Adresse.
export function expandSuggestion(s) {
  if (!s) return []
  if (s.group) return (s.members || []).filter(validAddress).map((addr) => ({ name: '', addr }))
  return s.addr ? [{ name: s.name || '', addr: s.addr }] : []
}

// suggestionKey ist ein eindeutiger Schlüssel für die Liste der Vorschläge.
export const suggestionKey = (s) => (s.group ? 'g:' + s.group : 'a:' + (s.addr || ''))

// inviteKind ordnet eine Einladung für die Karte ein: request (zusagen, vielleicht, absagen),
// reply (Antwort auf eine eigene Einladung), cancel (Absage des Organisators).
export function inviteKind(inv) {
  if (!inv) return ''
  const m = (inv.method || '').toUpperCase()
  if (m === 'REPLY') return 'reply'
  if (m === 'CANCEL') return 'cancel'
  return 'request'
}

// partstatKey ist der Textschlüssel zu einem Teilnahmestatus.
export function partstatKey(st) {
  const s = (st || '').toUpperCase()
  return ['ACCEPTED', 'TENTATIVE', 'DECLINED', 'DELEGATED'].includes(s) ? 'mailclient.invite.status.' + s.toLowerCase() : 'mailclient.invite.status.pending'
}

// eventCalendars sind die Kalender, in die eine Einladung als Termin darf (Schreibrecht, Art
// Termine oder beides).
export function eventCalendars(cals) {
  return (cals || []).filter((c) => (c.level || 0) >= 2 && c.kind !== 'todo')
}

// inviteWhen zeigt Beginn und Ende einer Einladung (ganztägig als Datum).
export function inviteWhen(inv, fmt) {
  if (!inv?.start) return ''
  if (inv.allDay) return inv.end && inv.end !== inv.start ? `${inv.start} - ${inv.end}` : inv.start
  const a = fmt(inv.start)
  const b = inv.end ? fmt(inv.end) : ''
  return b && b !== a ? `${a} - ${b}` : a
}

// attachmentItems beschreibt Anhänge für die Konfliktprüfung der Ablage (Name und Größe).
export function attachmentItems(atts) {
  return (atts || []).map((a) => ({ name: a.name, size: a.size || 0 }))
}

// extendSelection erweitert die Auswahl per Umschalt+Pfeil um eine Zeile (dir 1 oder -1).
// anchor 0 heißt: neu beginnen an der Zeile start (uid, 0: keine). Rückgabe {anchor, cursor,
// selected} oder null bei leerer Liste.
export function extendSelection(items, anchor, start, dir) {
  if (!items.length) return null
  let i = items.findIndex((x) => x.uid === start)
  if (i < 0) i = dir > 0 ? -1 : items.length
  const j = Math.min(Math.max(i + dir, 0), items.length - 1)
  const from = i >= 0 && i < items.length ? items[i].uid : items[j].uid
  const a = anchor || from
  return { anchor: a, cursor: items[j].uid, selected: rangeSelect(items, a, items[j].uid) }
}
