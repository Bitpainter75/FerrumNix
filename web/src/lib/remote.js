// Verbindungen (SFTP) in der Zwei-Fenster-Ansicht der Ablage, nur für Administratoren (Modul
// deploy): Aufrufe und reine Hilfen ohne Svelte, damit sie sich prüfen lassen. Die rechte Hälfte
// zeigt dann einen Ordner auf einem Server; Quellen sind gespeicherte Verbindungen ("c<id>") und
// die Ziele von "Auf Server übertragen" ("t<id>"). Pfade auf dem Server sind absolut.
import { api } from './api.js'
import { hostValid } from './deploy.js'

const base = '/m/deploy'

export const listConnections = () => api('GET', `${base}/connections`)
export const createConnection = (body) => api('POST', `${base}/connections`, body)
export const updateConnection = (id, body) => api('PUT', `${base}/connections/${id}`, body)
export const deleteConnection = (id) => api('DELETE', `${base}/connections/${id}`)
export const testConnection = (body) => api('POST', `${base}/connections/test`, body)
export const listSources = () => api('GET', `${base}/remote/sources`)

export function listRemote(ref, path = '') {
  const q = path ? '?' + new URLSearchParams({ path }) : ''
  return api('GET', `${base}/remote/${ref}/list${q}`)
}
export const remoteMkdir = (ref, path, name) => api('POST', `${base}/remote/${ref}/mkdir`, { path, name })
export const remoteRename = (ref, path, name) => api('POST', `${base}/remote/${ref}/rename`, { path, name })
// Verschieben und Löschen auf dem Server laufen im Hintergrund (Antwort {id} wie eine Übertragung).
export const remoteMove = (ref, paths, to) => api('POST', `${base}/remote/${ref}/move`, { paths, to, background: true })
export const remoteDelete = (ref, paths) => api('POST', `${base}/remote/${ref}/delete`, { paths, background: true })
export const remoteConflicts = (ref, dir, items) => api('POST', `${base}/remote/${ref}/conflicts`, { dir, items })
export const startTransfer = (ref, body) => api('POST', `${base}/remote/${ref}/transfer`, body)
export const getTransfer = (id) => api('GET', `${base}/transfers/${id}`)
export const cancelTransfer = (id) => api('POST', `${base}/transfers/${id}/cancel`)

// Seite "Verbindungen" unter Einstellungen.
export const connectionsPath = '/m/deploy/connections'

// isRef prüft eine Quelle: "c" oder "t" und eine Nummer.
export function isRef(ref) {
  return typeof ref === 'string' && /^[ct][1-9][0-9]{0,15}$/.test(ref)
}

// remoteJoin hängt einen Namen an einen Pfad des Servers.
export function remoteJoin(dir, name) {
  if (!dir || dir === '/') return '/' + name
  return dir + '/' + name
}

// remoteParent ist der Ordner darüber; "/" bleibt "/".
export function remoteParent(p) {
  if (!p || p === '/') return '/'
  const i = p.lastIndexOf('/')
  return i <= 0 ? '/' : p.slice(0, i)
}

export function remoteBase(p) {
  return String(p || '').split('/').pop()
}

// remoteCrumbs zerlegt einen Pfad in Brotkrumen ab der Wurzel: [{name, path}], die Wurzel als "/".
export function remoteCrumbs(p) {
  const out = [{ name: '/', path: '/' }]
  let cur = ''
  for (const part of String(p || '').split('/')) {
    if (!part) continue
    cur += '/' + part
    out.push({ name: part, path: cur })
  }
  return out
}

// validRemoteName wie der Server: nicht leer, nicht "." oder "..", ohne Schrägstrich und
// Steuerzeichen, höchstens 255 Byte.
export function validRemoteName(n) {
  n = String(n ?? '')
  if (!n || n === '.' || n === '..' || n.includes('/') || /[\u0000-\u001f\u007f]/.test(n)) return false
  return new TextEncoder().encode(n).length <= 255
}

// cleanRemoteInput macht aus einer Eingabe im Feld einen Pfad: absolut, ohne doppelte und
// abschließende Schrägstriche; "." und ".." sind nicht erlaubt (null).
export function cleanRemoteInput(text) {
  const parts = String(text ?? '')
    .split('/')
    .map((p) => p.trim())
    .filter(Boolean)
  if (parts.some((p) => p === '.' || p === '..')) return null
  return '/' + parts.join('/')
}

// sortRemote: Ordner zuerst, dann nach Feld (name, size, mtime) und Richtung.
export function sortRemote(entries, by = 'name', desc = false) {
  const coll = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })
  const list = [...(entries || [])]
  list.sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1
    let d = 0
    if (by === 'size') d = (a.size || 0) - (b.size || 0)
    else if (by === 'mtime') d = (a.mtime || 0) - (b.mtime || 0)
    if (d === 0) d = coll.compare(a.name, b.name)
    return desc ? -d : d
  })
  return list
}

// sourceText ist "benutzer@rechner" (Port nur, wenn nicht 22).
export function sourceText(s) {
  if (!s) return ''
  const host = String(s.host || '').includes(':') ? `[${s.host}]` : s.host
  const port = s.port && Number(s.port) !== 22 ? ':' + s.port : ''
  return `${s.username}@${host}${port}`
}

// percent des Fortschritts einer Übertragung (Bytes, sonst Dateien), 0 bis 100.
export function percent(tr) {
  if (!tr) return 0
  if (tr.totalBytes > 0) return Math.min(100, Math.round((tr.bytes / tr.totalBytes) * 100))
  if (tr.totalFiles > 0) return Math.min(100, Math.round((tr.files / tr.totalFiles) * 100))
  return 0
}

export function finished(tr) {
  return !!tr && tr.finishedAt > 0
}

// --- Formular einer Verbindung ---

export function emptyConnForm() {
  return { name: '', host: '', port: 22, username: '', auth: 'key', sshKeyId: 0, password: '', startPath: '', hostKeyFingerprint: '' }
}

export function connFormOf(c) {
  return {
    name: c.name,
    host: c.host,
    port: c.port,
    username: c.username,
    auth: c.auth,
    sshKeyId: c.sshKeyId || 0,
    password: '',
    startPath: c.startPath || '',
    hostKeyFingerprint: '',
  }
}

export function connBodyOf(f) {
  const body = {
    name: String(f.name || '').trim(),
    host: String(f.host || '').trim(),
    port: Number(f.port) || 22,
    username: String(f.username || '').trim(),
    auth: f.auth === 'password' ? 'password' : 'key',
    sshKeyId: f.auth === 'password' ? 0 : Number(f.sshKeyId) || 0,
    password: f.auth === 'password' ? String(f.password || '') : '',
    startPath: String(f.startPath || '').trim(),
    hostKeyFingerprint: f.hostKeyFingerprint || '',
  }
  if (body.startPath.length > 1) body.startPath = body.startPath.replace(/\/+$/, '')
  return body
}

const userRe = /^[A-Za-z0-9._][A-Za-z0-9._@+-]{0,99}$/

// connFormErrors nennt die ungültigen Felder. hasPassword: beim Bearbeiten darf das Kennwort
// leer bleiben (das gespeicherte gilt weiter).
export function connFormErrors(f, hasPassword = false) {
  const bad = []
  if (!String(f.name || '').trim()) bad.push('name')
  if (!hostValid(f.host)) bad.push('host')
  const port = Number(f.port)
  if (!Number.isInteger(port) || port < 1 || port > 65535) bad.push('port')
  if (!userRe.test(String(f.username || '').trim())) bad.push('username')
  if (f.auth === 'password') {
    if (!f.password && !hasPassword) bad.push('password')
  } else if (!Number(f.sshKeyId)) bad.push('sshKeyId')
  const sp = String(f.startPath || '').trim()
  if (sp && (cleanRemoteInput(sp) === null || !sp.startsWith('/') || /[\u0000-\u001f\u007f]/.test(sp))) bad.push('startPath')
  return bad
}

// --- Übertragen zwischen den Hälften ---

// remoteItems macht aus einer geladenen Liste Einträge mit der Verbindung und dem Ordner, von denen
// sie stammt (listed: { ref, path }). Aktionen nehmen die Verbindung immer von hier, nie die gerade
// gewählte: sonst träfe Löschen nach einem Wechsel denselben Pfad auf dem falschen Server.
export function remoteItems(entries, listed) {
  if (!listed.ref) return []
  return entries.map((e) => ({
    key: e.name,
    name: e.name,
    isDir: e.isDir,
    size: e.size,
    mtime: e.mtime,
    link: !!e.link,
    remote: listed.ref,
    path: remoteJoin(listed.path, e.name),
  }))
}

// conflictItemsUpload beschreibt Einträge der Ablage für die Konfliktprüfung auf dem Server; der
// Schlüssel ist der Pfad in der Ablage (wie bei /m/files/move).
export function conflictItemsUpload(items) {
  return items.map((i) => ({ key: i.path, name: i.name, size: i.isDir ? 0 : i.size || 0, modified: i.mtime || 0, isDir: !!i.isDir }))
}

// conflictItemsDownload beschreibt Einträge des Servers für /m/files/conflicts (wie Dateien aus
// dem Browser, mit Ordnern); der Schlüssel dort ist der Name.
export function conflictItemsDownload(items) {
  return items.map((i) => ({ name: i.name, size: i.isDir ? 0 : i.size || 0, modified: i.mtime || 0, isDir: !!i.isDir }))
}

// downloadResolutions übersetzt Entscheidungen nach Namen (aus /m/files/conflicts) in
// Entscheidungen nach Pfad auf dem Server.
export function downloadResolutions(byName, items) {
  const out = {}
  for (const i of items) if (byName[i.name]) out[i.path] = byName[i.name]
  return out
}

// withIncoming ergänzt bei Konflikten vor dem Hochladen die kommende Seite um Bereich und Pfad
// der Ablage, damit der Dialog ein Vorschaubild zeigen kann.
export function withIncoming(conflicts, area) {
  return conflicts.map((c) => ({ ...c, incoming: { ...c.incoming, area, path: c.key } }))
}

// transferErrors fasst die Fehler einer beendeten Übertragung für eine Meldung zusammen.
export function transferErrors(tr, t) {
  if (!tr?.errors?.length) return ''
  const list = tr.errors.slice(0, 5).map((e) => `${remoteBase(e.path) || e.path}: ${codeText(e.error, t)}`)
  if (tr.errors.length > 5) list.push('+' + (tr.errors.length - 5))
  return list.join(', ')
}

// codeText übersetzt einen Code des Servers (Meldung eines Tests oder einer Übertragung); was
// keinen Text hat (etwa eine Meldung von SSH), bleibt, wie es ist.
export function codeText(code, t) {
  if (!code) return ''
  const key = 'error.' + code
  const text = t(key)
  return text === key ? code : text
}

// remoteErrorText ist der Text eines Fehlers einer Anfrage samt kurzer Meldung des Servers
// (nur Administratoren bekommen sie, etwa bei remote_connect_failed).
export function remoteErrorText(err, t) {
  const text = codeText(err?.code, t) || t('error.unknown')
  const msg = err?.data?.message
  return msg ? `${text} (${msg})` : text
}
