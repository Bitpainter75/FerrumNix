// Kontakte: Aufrufe des Moduls contacts und Hilfen für Formular, Namen und Sortierung. Der
// Server liest und schreibt die vCard; die Oberfläche arbeitet mit den bekannten Feldern
// (fields) und lässt alles Übrige unberührt.
import { api, get, ApiError } from './api.js'

const base = '/m/contacts'

export const listBooks = () => get(`${base}/addressbooks`)
export const createBook = (name, color = '') => api('POST', `${base}/addressbooks`, { name, color })
export const updateBook = (id, body) => api('PUT', `${base}/addressbooks/${id}`, body)
export const deleteBook = (id) => api('DELETE', `${base}/addressbooks/${id}`)
export const setShares = (id, shares) => api('PUT', `${base}/addressbooks/${id}/shares`, { shares })
export const listPeople = () => get(`${base}/people`)

export function listContacts({ book = 0, q = '', group = '' } = {}) {
  const p = new URLSearchParams()
  if (book) p.set('book', String(book))
  if (q) p.set('q', q)
  if (group) p.set('group', group)
  const s = p.toString()
  return get(`${base}/contacts${s ? '?' + s : ''}`)
}
export const getContact = (id) => get(`${base}/contacts/${id}`)
export const createContact = (addressBookId, fields) => api('POST', `${base}/contacts`, { addressBookId, fields })
export const updateContact = (id, etag, fields, addressBookId = 0) => api('PUT', `${base}/contacts/${id}`, { etag, fields, addressBookId })
export const deleteContact = (id) => api('DELETE', `${base}/contacts/${id}`)
export const photoUrl = (c) => `/api${base}/contacts/${c.id}/photo?v=${encodeURIComponent(c.etag || '')}`
export const removePhoto = (id) => api('DELETE', `${base}/contacts/${id}/photo`)
export const exportUrl = (book) => `/api${base}/export?book=${book}`
export const birthdays = (days = 30) => get(`${base}/birthdays?days=${days}`)

// Rohe Körper (Foto, vCard-Datei) mit der CSRF-Kopfzeile wie jeder ändernde Aufruf.
async function sendRaw(method, path, body, type, fetchImpl = globalThis.fetch) {
  const res = await fetchImpl('/api' + path, {
    method,
    credentials: 'same-origin',
    headers: { 'X-FerrumNix': '1', 'Content-Type': type },
    body,
  })
  let data = null
  try {
    data = await res.json()
  } catch {
    data = null
  }
  if (!res.ok) throw new ApiError(res.status, data && data.error)
  return data
}

export const uploadPhoto = (id, file, fetchImpl) => sendRaw('PUT', `${base}/contacts/${id}/photo`, file, file.type || 'application/octet-stream', fetchImpl)
export const importVCards = (book, file, fetchImpl) => sendRaw('POST', `${base}/import?book=${book}`, file, 'text/vcard', fetchImpl)

// --- Mehrere Kontakte ---

// Aktion auf allen genannten Kontakten; Antwort {done, errors: [{id, name, error}]}.
const bulk = (ids, body) => api('POST', `${base}/contacts/bulk`, { ids, ...body })
export const deleteContacts = (ids) => bulk(ids, { action: 'delete' })
export const moveContacts = (ids, addressBookId) => bulk(ids, { action: 'move', addressBookId })
export const changeGroups = (ids, add, remove) => bulk(ids, { action: 'groups', add, remove })

// exportContacts holt die genannten Kontakte als eine vCard-Datei (Blob).
export async function exportContacts(ids, fetchImpl = globalThis.fetch) {
  const res = await fetchImpl(`/api${base}/export`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'X-FerrumNix': '1', 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids }),
  })
  if (!res.ok) throw new ApiError(res.status, (await res.json().catch(() => null))?.error)
  return res.blob()
}

// Zusammenführen: { ids, keep, pick: {Angabe: Kontakt}, etags: {Kontakt: etag} }.
export const previewMerge = (req) => api('POST', `${base}/contacts/merge/preview`, req)
export const mergeContacts = (req) => api('POST', `${base}/contacts/merge`, req)
export const etagsOf = (items) => Object.fromEntries(items.map((it) => [it.id, it.etag]))

export const listDuplicates = () => get(`${base}/duplicates`)
export const ignoreDuplicates = (ids) => api('POST', `${base}/duplicates/ignore`, { ids })
export const resetIgnored = () => api('DELETE', `${base}/duplicates/ignore`)

// rangeIds: die Nummern von from bis to in der Reihenfolge der Liste (ohne from nur to).
export function rangeIds(ids, from, to) {
  const a = ids.indexOf(from)
  const b = ids.indexOf(to)
  if (a < 0 || b < 0) return [to]
  return ids.slice(Math.min(a, b), Math.max(a, b) + 1)
}

// groupState: die Gruppen einer Auswahl mit der Zahl der Kontakte, ohne Groß/Klein.
export function groupState(items) {
  const found = new Map()
  for (const it of items) {
    for (const g of new Set((it.groups || []).map((x) => x.toLowerCase()))) {
      if (!found.has(g)) found.set(g, { name: it.groups.find((x) => x.toLowerCase() === g), count: 0 })
      found.get(g).count++
    }
  }
  return [...found.values()].sort((a, b) => a.name.localeCompare(b.name))
}

// groupChanges: rows [{name, before, now}] mit all, some oder none; nur Geändertes zählt.
export function groupChanges(rows) {
  const to = (v) => rows.filter((r) => r.now === v && r.before !== v).map((r) => r.name)
  return { add: to('all'), remove: to('none') }
}

// App-Kennwörter für DAV-Programme (Kontomenü "Geräte und App-Kennwörter").
export const listAppPasswords = () => get('/me/app-passwords')
export const createAppPassword = (name, password) => api('POST', '/me/app-passwords', { name, password })
export const revokeAppPassword = (id) => api('DELETE', `/me/app-passwords/${id}`)

// Arten für Telefon, Mail, Adresse und Website, wie die vCard sie kennt.
export const phoneTypes = ['cell', 'home', 'work', 'fax', 'pager', 'main', 'other']
export const emailTypes = ['home', 'work', 'other']
export const addressTypes = ['home', 'work', 'other']
export const urlTypes = ['home', 'work', 'other']

// emptyFields ist ein leerer Kontakt für das Formular.
export function emptyFields() {
  return {
    formattedName: '',
    prefix: '',
    given: '',
    middle: '',
    family: '',
    suffix: '',
    nickname: '',
    org: '',
    department: '',
    title: '',
    phones: [],
    emails: [],
    addresses: [],
    urls: [],
    birthday: '',
    anniversary: '',
    note: '',
    groups: [],
  }
}

// formOf macht aus den Feldern des Servers ein Formular: Listen kopiert, fehlende Felder leer,
// Geburtstag ohne Jahr ("--05-01") getrennt in Datum und Schalter.
export function formOf(fields) {
  const f = { ...emptyFields(), ...(fields || {}) }
  for (const k of ['phones', 'emails', 'urls']) f[k] = (f[k] || []).map((x) => ({ type: x.type || 'other', value: x.value || '' }))
  f.addresses = (f.addresses || []).map((a) => ({ type: a.type || 'home', street: '', extended: '', pobox: '', city: '', region: '', postalCode: '', country: '', ...a }))
  f.groups = [...(f.groups || [])]
  return f
}

// saveContact speichert Felder und Foto in zwei Schritten. known ist { contact, sent }: der Stand des
// Servers und die von hier zuletzt gespeicherten Felder samt Adressbuch. Nach dem ersten Schritt
// meldet onstep den neuen Stand: scheitert dann nur das Foto, geht der nächste Versuch an denselben
// Kontakt mit dem neuen etag, statt einen zweiten anzulegen oder am alten etag zu scheitern. photo ist
// die neue Datei, drop entfernt das vorhandene Foto.
export async function saveContact(known, { book, fields, photo = null, drop = false }, onstep, calls = { createContact, updateContact, uploadPhoto, removePhoto }) {
  const sent = JSON.stringify([book, fields])
  let contact = known.contact
  if (!contact || known.sent !== sent) {
    contact = contact ? await calls.updateContact(contact.id, contact.etag, fields, book) : await calls.createContact(book, fields)
    onstep({ contact, sent })
  }
  if (photo) contact = await calls.uploadPhoto(contact.id, photo)
  else if (drop && contact.hasPhoto) contact = await calls.removePhoto(contact.id)
  return contact
}

// fieldsOf macht aus dem Formular wieder Felder: leere Einträge fallen weg, Text getrimmt.
export function fieldsOf(form) {
  const trim = (s) => (s || '').trim()
  const out = {}
  for (const k of ['formattedName', 'prefix', 'given', 'middle', 'family', 'suffix', 'nickname', 'org', 'department', 'title', 'birthday', 'anniversary']) out[k] = trim(form[k])
  out.note = (form.note || '').trim()
  for (const k of ['phones', 'emails', 'urls']) out[k] = (form[k] || []).filter((x) => trim(x.value)).map((x) => ({ type: x.type || 'other', value: trim(x.value) }))
  out.addresses = (form.addresses || [])
    .map((a) => ({ type: a.type || 'home', street: trim(a.street), extended: trim(a.extended), pobox: trim(a.pobox), city: trim(a.city), region: trim(a.region), postalCode: trim(a.postalCode), country: trim(a.country) }))
    .filter((a) => a.street || a.extended || a.pobox || a.city || a.region || a.postalCode || a.country)
  out.groups = splitGroups(form.groups)
  return out
}

// splitGroups nimmt eine Liste oder Text mit Kommas und liefert Gruppen ohne Doppel.
export function splitGroups(v) {
  const list = Array.isArray(v) ? v : String(v || '').split(',')
  const seen = new Set()
  const out = []
  for (let g of list) {
    g = String(g).trim()
    if (g && !seen.has(g.toLowerCase())) {
      seen.add(g.toLowerCase())
      out.push(g)
    }
  }
  return out
}

// displayName wie der Server: Anzeigename, sonst aus den Namensteilen, sonst Firma, Mail, Telefon.
export function displayName(f) {
  if (!f) return ''
  if ((f.formattedName || '').trim()) return f.formattedName.trim()
  const parts = [f.prefix, f.given, f.middle, f.family, f.suffix].map((s) => (s || '').trim()).filter(Boolean)
  if (parts.length) return parts.join(' ')
  if ((f.org || '').trim()) return f.org.trim()
  if (f.emails?.[0]?.value) return f.emails[0].value
  if (f.phones?.[0]?.value) return f.phones[0].value
  return ''
}

// hasName: ohne Namen (oder Firma, Mail, Telefon) speichert der Server nicht.
export const hasName = (form) => displayName(fieldsOf(form)) !== ''

// initials für den Platzhalter ohne Foto: erste Buchstaben von zwei Wörtern.
export function initials(name) {
  const words = String(name || '').trim().split(/\s+/).filter(Boolean)
  if (!words.length) return '?'
  const first = [...words[0]][0] || ''
  const last = words.length > 1 ? [...words[words.length - 1]][0] || '' : ''
  return (first + last).toUpperCase()
}

// letterOf ist der Buchstabe für die Buchstabenleiste: A bis Z, Umlaute wie ihr Grundbuchstabe,
// alles andere "#".
export function letterOf(sortKey) {
  const c = String(sortKey || '').trim().charAt(0)
  if (!c) return '#'
  const plain = c.normalize('NFD').replace(/[̀-ͯ]/g, '').toUpperCase()
  return /^[A-Z]$/.test(plain) ? plain : '#'
}

// groupByLetter teilt eine sortierte Liste in Abschnitte je Buchstabe.
export function groupByLetter(items) {
  const out = []
  for (const it of items) {
    const l = letterOf(it.sortKey || it.name)
    if (!out.length || out[out.length - 1].letter !== l) out.push({ letter: l, items: [] })
    out[out.length - 1].items.push(it)
  }
  return out
}

// sortContacts sortiert nach sortKey mit deutscher Sortierfolge (Umlaute richtig).
export function sortContacts(items, locale = 'de') {
  const coll = new Intl.Collator(locale, { sensitivity: 'base', numeric: true })
  return [...items].sort((a, b) => coll.compare(a.sortKey || a.name || '', b.sortKey || b.name || ''))
}

// splitBirthday: "1980-05-01" ergibt {date:"1980-05-01", noYear:false}; "--05-01" ergibt
// {date:"2000-05-01", noYear:true} für ein Datumsfeld. joinBirthday macht es rückgängig.
export function splitBirthday(v) {
  if (!v) return { date: '', noYear: false }
  if (v.startsWith('--')) return { date: '2000-' + v.slice(2), noYear: true }
  return { date: v, noYear: false }
}

export function joinBirthday(date, noYear) {
  if (!date) return ''
  return noYear ? '--' + date.slice(5) : date
}

// formatBirthday zeigt ein Datum lesbar, ohne Jahr nur Tag und Monat.
export function formatBirthday(v, lang = 'de') {
  if (!v) return ''
  const noYear = v.startsWith('--')
  const iso = noYear ? '2000-' + v.slice(2) : v
  const d = new Date(iso + 'T12:00:00')
  if (Number.isNaN(d.getTime())) return v
  return d.toLocaleDateString(lang, noYear ? { day: 'numeric', month: 'long' } : { day: 'numeric', month: 'long', year: 'numeric' })
}

// addressLines baut die Zeilen einer Anschrift für die Anzeige.
export function addressLines(a) {
  const lines = []
  if (a.street) lines.push(a.street)
  if (a.extended) lines.push(a.extended)
  if (a.pobox) lines.push(a.pobox)
  const city = [a.postalCode, a.city].filter(Boolean).join(' ')
  if (city) lines.push(city)
  if (a.region) lines.push(a.region)
  if (a.country) lines.push(a.country)
  return lines
}

// telHref und mailHref für Links zum Anrufen und Schreiben.
export const telHref = (v) => 'tel:' + String(v || '').replace(/[^\d+*#,;]/g, '')
export const mailHref = (v) => 'mailto:' + encodeURIComponent(String(v || '').trim()).replace(/%40/g, '@')

// davUrls sind die Adressen für die Einrichtung in DAVx5, iOS und Thunderbird.
export function davUrls(origin, username) {
  const o = String(origin || '').replace(/\/+$/, '')
  return {
    base: o + '/dav/',
    principal: `${o}/dav/principals/${encodeURIComponent(username)}/`,
    carddav: `${o}/dav/addressbooks/${encodeURIComponent(username)}/`,
    caldav: `${o}/dav/calendars/${encodeURIComponent(username)}/`,
    secure: o.startsWith('https://'),
  }
}
