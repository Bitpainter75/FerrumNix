// Sicht Dokumente: alle Aufrufe an den Server an einer Stelle (Vertrag in docs/dokumente-api.md)
// und kleine Hilfen für die Anzeige. Weicht der Server vom Vertrag ab, wird nur hier angepasst.
import { mergePlans } from './inboxfiling.js'
import { pluginNoteText } from './plugins.js'
import { api } from './api.js'
import { isEditableImage } from './imageedit.js'
import { currentLanguage, errorText } from './i18n.js'
import { formatBytes, formatDateTime } from './format.js'
import { srcsetOf } from './srcset.js'

const q = (o) => {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(o)) {
    if (v === undefined || v === null || v === '') continue
    if (Array.isArray(v)) for (const x of v) p.append(k, String(x))
    else p.set(k, String(v))
  }
  const s = p.toString()
  return s ? '?' + s : ''
}

// --- Eingänge ---
export const listInboxes = () => api('GET', '/m/files/docs/inboxes')
export const createInbox = (area, path, name) => api('POST', '/m/files/docs/inboxes', { area, path, name })
export const deleteInbox = (id) => api('DELETE', `/m/files/docs/inboxes/${id}`)

// --- Dokumente ---
// filter: { status, inbox, tag: [ids], correspondent, type, q, arrived, sort, desc, limit, offset }.
// Aufsteigend ausdrücklich als 0: ohne Angabe nimmt der Server bei Datum und Ankunft absteigend.
export const listDocs = (filter = {}) =>
  api('GET', '/m/files/docs' + q({ ...filter, desc: filter.desc === undefined ? undefined : filter.desc ? 1 : 0 }))
export const getDoc = (area, path) => api('GET', '/m/files/docs/item' + q({ area, path }))
// fields: nur die Angaben, die sich ändern sollen (title, correspondentId, docTypeId, date, tagIds)
export const updateDoc = (area, path, fields) => api('POST', '/m/files/docs/item', { area, path, ...fields })
// Über die Nummer: für Dokumente, die das Konto nur über Rechte an Kategorien sieht (ohne
// Ordnerrecht kennt die Ablage den Pfad nicht als lesbar).
export const getDocById = (id) => api('GET', '/m/files/docs/item' + q({ id }))
export const updateDocById = (id, fields) => api('POST', '/m/files/docs/item', { id, ...fields })
export const fileDoc = (body) => api('POST', '/m/files/docs/file', body)
export const reprocessDoc = (area, path) => api('POST', '/m/files/docs/reprocess', { area, path })

// Gründe einer gescheiterten Texterkennung, wie der Server sie am Dokument (ocrError) und im
// Hinweis ocr_failed meldet; übersetzt unter docs.ocrReason.<Schlüssel>.
export const ocrReasonCodes = ['ocr_timeout', 'ocr_input', 'ocr_missing', 'ocr_output', 'ocr_access', 'ocr_has_text',
  'ocr_tool', 'ocr_encrypted', 'ocr_config', 'ocr_language', 'ocr_interrupted', 'ocr_not_pdf', 'ocr_convert', 'ocr_other']

// ocrReasonText: der übersetzte Grund einer gescheiterten Texterkennung, leer ohne bekannten Grund.
export function ocrReasonText(doc, tr) {
  const code = doc?.ocrError
  return code && ocrReasonCodes.includes(code) ? tr('docs.ocrReason.' + code) : ''
}
// Zahlen je Schlagwort, Korrespondent und Dokumententyp für die linke Leiste.
export const docFacets = () => api('GET', '/m/files/docs/facets')
// bulkDocs: action addTags, removeTags (tagIds), changeTags (addTagIds, removeTagIds, takeSuggested), setCorrespondent (correspondentId), setDocType
// (docTypeId), setDate
// (date), file (bulkFilingFields in lib/inboxfiling.js), delete. Antwort {done, errors}.
// Der Server nimmt höchstens BULK_MAX Dokumente je Anfrage (maxBulkDocs); größere Auswahlen gehen
// nacheinander in Teilen, die Antworten werden zusammengezählt.
export const BULK_MAX = 500
// previewFiling: wohin "file" die Dokumente legen würde und was liegen bliebe: {ready, filed,
// targets: [{areaId, area, dir, count, file, taken}], skipped: [{id, error}]}.
export async function previewFiling(ids, fields, post = (body) => api('POST', '/m/files/docs/bulk/preview', body)) {
  const plans = []
  for (let i = 0; i < ids.length; i += BULK_MAX) plans.push(await post({ ids: ids.slice(i, i + BULK_MAX), action: 'file', ...fields }))
  return mergePlans(plans)
}

export async function bulkDocs(ids, action, fields = {}, post = (body) => api('POST', '/m/files/docs/bulk', body)) {
  const out = { done: 0, errors: [], warnings: [] }
  for (let i = 0; i < ids.length; i += BULK_MAX) {
    const res = await post({ ids: ids.slice(i, i + BULK_MAX), action, ...fields })
    out.done += res?.done || 0
    out.errors.push(...(res?.errors || []))
    out.warnings.push(...(res?.warnings || []))
  }
  return out
}

// --- Schlagworte und Korrespondenten ---
export const listTags = () => api('GET', '/m/files/docs/tags')
export const createTag = (name, color, isPrivate) => api('POST', '/m/files/docs/tags', { name, color, private: isPrivate })
// fields kann zusätzlich storagePathId enthalten (0: keiner).
export const updateTag = (id, name, color, fields = {}) => api('POST', `/m/files/docs/tags/${id}`, { name, color, ...fields })
export const deleteTag = (id) => api('DELETE', `/m/files/docs/tags/${id}`)

export const listCorrespondents = () => api('GET', '/m/files/docs/correspondents')
export const createCorrespondent = (name) => api('POST', '/m/files/docs/correspondents', { name })
export const updateCorrespondent = (id, name, fields = {}) => api('POST', `/m/files/docs/correspondents/${id}`, { name, ...fields })
export const deleteCorrespondent = (id) => api('DELETE', `/m/files/docs/correspondents/${id}`)

// --- Dokumententypen (etwa Rechnung, Angebot); ändern und löschen nur Administratoren ---
// Eintrag: {id, name, storagePathId, count, grantCount}
export const listDocTypes = () => api('GET', '/m/files/docs/types')
export const createDocType = (name, fields = {}) => api('POST', '/m/files/docs/types', { name, ...fields })
export const updateDocType = (id, name, fields = {}) => api('PUT', `/m/files/docs/types/${id}`, { name, ...fields })
export const deleteDocType = (id) => api('DELETE', `/m/files/docs/types/${id}`)
export const docTypeAffected = (id, fields) => api('GET', `/m/files/docs/types/${id}/affected` + q(fields))

// --- Rechte an Kategorien (nur Administratoren) ---
// kind: tag, correspondent, storage_path, doc_type. Antwort {grants:[{userId|groupId, name,
// level}]}; level 1 Lesen, 2 Bearbeiten. Speichern ersetzt alle Rechte der Kategorie.
export const grantKinds = ['tag', 'correspondent', 'storage_path', 'doc_type']
export const getGrants = (kind, id) => api('GET', '/m/files/docs/grants' + q({ kind, id }))
export const saveGrants = (kind, id, grants) => api('PUT', '/m/files/docs/grants' + q({ kind, id }), { grants })

// --- Speicherpfade ---
export const listStoragePaths = () => api('GET', '/m/files/docs/storagepaths')
export const createStoragePath = (body) => api('POST', '/m/files/docs/storagepaths', body)
export const updateStoragePath = (id, body) => api('PUT', `/m/files/docs/storagepaths/${id}`, body)
export const deleteStoragePath = (id) => api('DELETE', `/m/files/docs/storagepaths/${id}`)
// Vorschau des Pfads an einem Beispiel oder einem Dokument; Antwort {path} oder {error}.
export const previewStoragePath = (template, docId = 0) => api('POST', '/m/files/docs/storagepaths/preview', { template, docId })
// Ziel eines Dokuments vor dem Ablegen mit ungespeicherten Angaben (Körper aus
// targetPreviewRequest): {path, area, areaId, taken, storagePathId, storagePathName}; path leer
// ohne Speicherpfad.
export const previewDocTarget = (body) => api('POST', '/m/files/docs/storagepaths/preview', body)
// Welche Dokumente eine Änderung verschieben würde: {count, examples:[{id, from, to}]}.
export const storagePathAffected = (id, template, areaId) =>
  api('GET', `/m/files/docs/storagepaths/${id}/affected` + q({ template, areaId }))
export const correspondentAffected = (id, fields) => api('GET', `/m/files/docs/correspondents/${id}/affected` + q(fields))
export const tagAffected = (id, fields) => api('GET', `/m/files/docs/tags/${id}/affected` + q(fields))

// --- Regeln ---
export const listRules = () => api('GET', '/m/files/docs/rules')
export const createRule = (rule) => api('POST', '/m/files/docs/rules', rule)
export const saveRule = (rule) => api('PUT', `/m/files/docs/rules/${rule.id}`, rule)
export const deleteRule = (id) => api('DELETE', `/m/files/docs/rules/${id}`)
export const testRule = (rule, area, path) => api('POST', '/m/files/docs/rules/test', { rule, area, path })

// --- Dateien eines Dokuments ---
// Die Sicht Dokumente holt Datei, Vorschau und Seiten über die Nummer des Dokuments: Konten mit
// einem Recht nur an einer Kategorie (Schlagwort, Korrespondent, ...) haben kein Recht am Ordner.
const docBase = (id) => `/api/m/files/docs/${Number(id)}`

export function docFileUrl(id, download = false) {
  return docBase(id) + '/file' + (download ? '?download=1' : '')
}

// docThumbUrl: v (Änderungszeit) macht die Adresse neu, wenn sich die Datei ändert.
export function docThumbUrl(id, size = 256, v = 0) {
  const p = new URLSearchParams({ size: String(size) })
  if (v) p.set('v', String(v))
  return docBase(id) + '/thumb?' + p
}

// docThumbSrcset: alle Kanten eines Vorschaubilds für srcset (lib/srcset.js).
export function docThumbSrcset(id, v = 0, opts = {}) {
  return srcsetOf((e) => docThumbUrl(id, e, v), opts)
}

export function docPdfPageUrl(id, page, size = 256, v = 0) {
  const p = new URLSearchParams({ page: String(page), size: String(size) })
  if (v) p.set('v', String(v))
  return docBase(id) + '/pdfpage?' + p
}

export function docInfoUrl(id) {
  return docBase(id) + '/info'
}

// docUrls: Adressen für den Betrachter (files/Viewer.svelte, Eintrag urls). file und download
// nehmen wie bei Freigaben einen Pfad, der hier keine Rolle spielt.
export function docUrls(id, mtime = 0) {
  return {
    file: () => docFileUrl(id),
    download: () => docFileUrl(id, true),
    pdfPage: (page, size) => docPdfPageUrl(id, page, size, mtime),
    pdfInfo: () => docInfoUrl(id),
    preview: () => docBase(id) + '/preview' + (mtime ? '?v=' + mtime : ''),
  }
}

// docViewerItem macht aus einem Dokument der Liste einen Eintrag für den Betrachter; ohne
// Nummer (Datei ohne Dokumenteintrag) gelten die Adressen der Ablage.
export function docViewerItem(d) {
  const name = d.name || (d.path || '').split('/').pop()
  const it = { key: d.areaId + ':' + d.path, name, size: d.size, mtime: d.mtime, area: d.areaId, path: d.path }
  if (d.id) it.urls = docUrls(d.id, d.mtime || 0)
  if (d.id) it.docId = d.id
  // Löschen im Betrachter nur mit Bearbeiten-Recht am Dokument (level 2).
  it.canDelete = (d.level || 0) >= 2
  // Link teilen ebenso (Recht Bearbeiten am Dokument genügt).
  it.canShare = !!d.id && (d.level || 0) >= 2
  // PDF- und Bildeditor ebenso (über asDoc, siehe docEditKind).
  it.canEditDoc = !!d.id && (d.level || 0) >= 2
  return it
}

// docEditKind sagt, mit welchem Editor sich die Datei eines Dokuments bearbeiten lässt: 'pdf',
// 'image' oder null. Nur mit Nummer und Recht Bearbeiten; PDF nur, wenn der Server die
// Werkzeuge hat (pdfOk). Gespeichert wird über das Recht am Dokument (asDoc).
export function docEditKind(d, pdfOk) {
  if (!d?.id || (d.level || 0) < 2) return null
  const name = d.name || (d.path || '').split('/').pop()
  if (/\.pdf$/i.test(name)) return pdfOk ? 'pdf' : null
  return isEditableImage(name) ? 'image' : null
}

// --- Hinweise (Kern) ---
export const listNotifications = (limit = 30) => api('GET', '/notifications' + q({ limit }))
export const markNotificationsRead = (ids) =>
  api('POST', '/notifications/read', ids === 'all' ? { all: true } : { ids })
// deleteNotifications entfernt Hinweise (Nummern oder 'all'), höchstens bis zum Zeitpunkt until des
// neuesten gezeigten: was seither kam, bleibt.
export const deleteNotifications = (ids, until) =>
  api('POST', '/notifications/delete', ids === 'all' ? { all: true, until } : { ids, until })

// emptyRule ist eine neue Regel mit allen Feldern des Vertrags.
export function emptyRule() {
  return {
    name: '',
    shared: false,
    enabled: true,
    position: 0,
    match: 'any',
    contentContains: '',
    filenameContains: '',
    // Art der Bedingung: words (eines der Wörter), phrase (genau so), regex (regulärer Ausdruck).
    contentMode: 'words',
    filenameMode: 'words',
    // Absender aus dem Mailabruf: Adressen oder Domains, mit Komma getrennt.
    senderIs: '',
    correspondentId: 0,
    tagIds: [],
    targetAreaId: 0,
    targetPathTemplate: '',
    titleTemplate: '',
    // Speicherpfad, den die Regel vorschlägt (0: keiner).
    storagePathId: 0,
    // Dokumententyp, den die Regel vorschlägt (0: keiner).
    docTypeId: 0,
  }
}

// Vorgaben für Farben neuer Schlagworte, gut unterscheidbar auf hellem und dunklem Grund.
export const tagPalette = ['#f08a1a', '#3b82f6', '#22c55e', '#e5534b', '#a855f7', '#14b8a6', '#eab308', '#ec4899', '#64748b']

// nextTagColor wählt die erste Farbe der Palette, die noch kein Schlagwort trägt.
export function nextTagColor(tags) {
  const used = new Set(tags.map((t) => (t.color || '').toLowerCase()))
  return tagPalette.find((c) => !used.has(c)) ?? tagPalette[tags.length % tagPalette.length]
}

// textOn gibt die besser lesbare Schriftfarbe (schwarz oder weiß) auf einer Hintergrundfarbe.
export function textOn(hex) {
  const m = /^#?([0-9a-f]{6})$/i.exec(hex || '')
  if (!m) return '#ffffff'
  const n = parseInt(m[1], 16)
  const lum = (0.2126 * ((n >> 16) & 255) + 0.7152 * ((n >> 8) & 255) + 0.0722 * (n & 255)) / 255
  return lum > 0.6 ? '#111827' : '#ffffff'
}

// fillTemplate setzt die Platzhalter einer Vorlage ein, wie es der Server beim Vorschlag tut:
// {correspondent} {year} {month} {day} {title} {filename}. Unbekannte Platzhalter bleiben stehen,
// leere Werte fallen weg; doppelte und führende Schrägstriche werden bereinigt.
export function fillTemplate(template, values) {
  const date = /^(\d{4})-(\d{2})-(\d{2})$/.exec(values.date || '')
  const map = {
    correspondent: values.correspondent || '',
    year: date ? date[1] : '',
    month: date ? date[2] : '',
    day: date ? date[3] : '',
    title: values.title || '',
    filename: values.filename || '',
  }
  // Schreibweise von paperless: {{ correspondent }}, {{ created_year }} usw.
  Object.assign(map, {
    created: date ? date[0] : '',
    created_year: map.year,
    created_year_short: map.year.slice(2),
    created_month: map.month,
    created_day: map.day,
    original_name: map.filename,
  })
  const sub = (all, key) => (key in map ? map[key].replace(/\//g, '-') : all)
  const filled = (template || '').replace(/\{\{\s*(\w+)\s*\}\}/g, sub).replace(/\{(\w+)\}/g, sub)
  return filled
    .split('/')
    .map((s) => s.trim())
    .filter(Boolean)
    .join('/')
}

// formatDocDate zeigt ein Dokumentdatum ("YYYY-MM-DD") in der Sprache der Oberfläche.
export function formatDocDate(value, locale = currentLanguage()) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value || '')
  if (!m) return ''
  const d = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])))
  return d.toLocaleDateString(locale, { year: 'numeric', month: '2-digit', day: '2-digit', timeZone: 'UTC' })
}

// docTitle ist der angezeigte Titel: der gesetzte, sonst der Dateiname ohne Endung.
export function docTitle(doc) {
  if (doc.title) return doc.title
  const name = doc.name || ''
  const i = name.lastIndexOf('.')
  return i > 0 ? name.slice(0, i) : name
}

// Notiz an einem Dokument: Höchstlänge wie auf dem Server (maxDocNote), Höhe des Felds nach den
// Zeilen (lange Zeilen brechen um, grob 45 Zeichen) und der Anfang für den Tooltip.
export const docNoteMax = 4000

export function noteRows(note, focused = false) {
  const lines = (note || '').split('\n').reduce((n, l) => n + 1 + Math.floor(l.length / 45), 0)
  return Math.min(10, Math.max(focused ? 3 : 1, lines))
}

export function noteTip(note, max = 200) {
  const s = (note || '').trim()
  return s.length > max ? s.slice(0, max).trimEnd() + '...' : s
}

// byId baut aus einer Liste eine Nachschlagetabelle nach id.
export function byId(list) {
  return Object.fromEntries((list || []).map((x) => [x.id, x]))
}

// notificationText baut aus einem Hinweis Überschrift und Satz in der Sprache der Oberfläche.
// Der Server liefert nur Angaben (siehe docs/dokumente-api.md, Präzisierungen): bei "inbox"
// den Namen des Eingangs und die Zahl neuer Dokumente, bei "ocr_failed" den Dateinamen und die
// Meldung des Werkzeugs. Unbekannte Arten erscheinen so, wie sie kommen.
export function notificationText(n, tr) {
  switch (n.kind) {
    case 'plugin':
      // Hinweis eines Plugins (internal/plugins): Texte je Sprache stehen in der Angabe.
      return pluginNoteText(n.body, currentLanguage())
    case 'inbox': {
      const count = Number(n.body) || 1
      return {
        title: tr('notify.inboxTitle', { name: n.title }),
        body: count === 1 ? tr('notify.inboxOne') : tr('notify.inboxMany', { n: count }),
      }
    }
    case 'ocr_failed': {
      // Angabe: Grund (ocr_timeout usw.), Zeilenumbruch, Detailzeile; ältere Hinweise: Fehlertext.
      const [code, ...rest] = String(n.body || '').split('\n')
      const detail = rest.join(' ')
      const reason = ocrReasonCodes.includes(code) ? tr('docs.ocrReason.' + code) : null
      return {
        title: tr('notify.ocrFailedTitle', { name: n.title }),
        body: reason ? (detail ? `${reason} (${detail})` : reason) : n.body,
      }
    }
    case 'mail_failed':
      return {
        title: tr('notify.mailFailedTitle', { name: n.title }),
        body: n.body === 'mail_connect_failed' ? tr('error.mail_connect_failed') : n.body,
      }
    case 'backup_failed':
      return { title: tr('notify.backupFailedTitle', { name: n.title }), body: n.body }
    case 'backup_warning':
      return { title: tr('notify.backupWarningTitle', { name: n.title }), body: n.body }
    case 'deploy_failed':
      return { title: tr('notify.deployFailedTitle', { name: n.title }), body: n.body }
    case 'deploy_warning':
      return { title: tr('notify.deployWarningTitle', { name: n.title }), body: n.body }
    case 'watch_release':
      return { title: tr('notify.watchReleaseTitle', { name: n.title }), body: n.body }
    case 'watch_change':
      return { title: tr('notify.watchChangeTitle', { name: n.title }), body: n.body || tr('notify.watchChangeBody') }
    case 'watch_failed':
      return { title: tr('notify.watchFailedTitle', { name: n.title }), body: n.body }
    case 'watch_no_match': {
      // title: Name der Beobachtung, body: Tag, Zeilenumbruch, Namen der vorhandenen Dateien.
      const text = String(n.body || '')
      const cut = text.indexOf('\n')
      const tag = cut < 0 ? text : text.slice(0, cut)
      const names = cut < 0 ? '' : text.slice(cut + 1)
      return {
        title: tr('notify.watchNoMatchTitle', { name: n.title }),
        body: tr('notify.watchNoMatchBody', { tag }) + (names ? ' ' + tr('notify.watchNoMatchFiles', { names }) : ''),
      }
    }
    case 'music_convert_done':
      // title: Zielordner, body: Zahl umgewandelter Titel.
      return { title: tr('notify.convertDoneTitle', { name: n.title }), body: tr('notify.convertDoneBody', { n: Number(n.body) || 0 }) }
    case 'music_convert_failed': {
      // title: Zielordner, body: "fertig|fehlgeschlagen".
      const [done, failed] = String(n.body || '').split('|')
      return { title: tr('notify.convertFailedTitle', { name: n.title }), body: tr('notify.convertFailedBody', { done: Number(done) || 0, failed: Number(failed) || 0 }) }
    }
    case 'docs_refiled': {
      // title: Zahl verschobener Dokumente, body: Zahl derer, die nicht gingen.
      const failed = Number(n.body) || 0
      return { title: tr('notify.refiledTitle', { n: Number(n.title) || 0 }), body: failed ? tr('notify.refiledFailed', { n: failed }) : '' }
    }
    case 'lyrion_mirror': {
      // title: Name des Lyrion-Servers, body: "kopiert|entfernt|fehlgeschlagen|Zustand[|Fehler]".
      const [copied, removed, failed, phase, code] = String(n.body || '').split('|')
      if (phase === 'failed') return { title: tr('notify.lyrionMirrorFailed', { name: n.title }), body: code ? errorText({ code }) : '' }
      const body = tr('lyrion.mirrorResult', { copied: Number(copied) || 0, removed: Number(removed) || 0, failed: Number(failed) || 0 })
      if (phase === 'cancelled') return { title: tr('notify.lyrionMirrorCancelled', { name: n.title }), body }
      return { title: tr('notify.lyrionMirrorTitle', { name: n.title }), body }
    }
    case 'diag_hang':
      return { title: tr('notify.diagHangTitle'), body: n.body }
    case 'calendar_reminder': {
      // body: Beginn als RFC 3339 oder, ganztägig, als JJJJ-MM-TT.
      const allDay = /^\d{4}-\d{2}-\d{2}$/.test(n.body || '')
      const when = allDay ? new Date(n.body + 'T00:00:00').toLocaleDateString(currentLanguage()) : formatDateTime(n.body)
      return {
        title: n.title,
        body: when ? (allDay ? tr('notify.calendarAllDay', { date: when }) : tr('notify.calendarStarts', { time: when })) : '',
      }
    }
    case 'calendar_birthday': {
      // body: Art|Datum|Alter (Alter 0: unbekannt).
      const [kind, , age] = String(n.body || '').split('|')
      const years = Number(age) || 0
      return {
        title: tr(kind === 'anniversary' ? 'notify.calendarAnniversaryTitle' : 'notify.calendarBirthdayTitle', { name: n.title }),
        body: years ? tr('calendar.turns', { n: years }) : '',
      }
    }
    case 'share_upload':
      return { title: tr('notify.shareUploadTitle', { name: n.title }), body: tr('notify.shareUploadBody', { n: Number(n.body) || 0 }) }
    case 'shopping_invite':
      return { title: tr('notify.shoppingInviteTitle', { name: n.title }), body: tr('notify.shoppingInviteBody', { user: n.body }) }
    case 'shopping_going':
      return { title: tr('notify.shoppingGoingTitle', { user: n.body }), body: tr('notify.shoppingList', { name: n.title }) }
    case 'shopping_done':
      return { title: tr('notify.shoppingDoneTitle', { name: n.title }), body: tr('notify.shoppingDoneBody', { user: n.body }) }
    case 'recovery_code_used':
      return { title: tr('notify.recoveryUsedTitle'), body: tr('notify.recoveryUsedBody', { n: Number(n.body) || 0 }) }
    case 'backup_success':
      return { title: tr('notify.backupSuccessTitle', { name: n.title }), body: tr('notify.backupSuccessBody') }
    case 'login_new': {
      // body: Adresse|Browser.
      const from = String(n.body || '').split('|').filter(Boolean).join(', ')
      return { title: tr('notify.loginNewTitle'), body: tr('notify.loginNewBody', { from }) }
    }
    case 'login_locked':
      // title: Konto (leer: unbekannt), body: Adresse.
      return { title: n.title ? tr('notify.loginLockedName', { name: n.title }) : tr('notify.loginLockedTitle'), body: tr('notify.loginLockedBody', { from: n.body }) }
    case 'admin_added':
      return { title: tr('notify.adminAddedTitle', { name: n.title }), body: tr('notify.adminAddedBody', { name: n.body }) }
    case 'disk_low': {
      // title: Namen der Bereiche (leer: Datenordner), body: frei|gesamt in Byte.
      const [free, total] = String(n.body || '').split('|')
      return {
        title: tr('notify.diskLowTitle', { name: n.title || tr('notify.diskLowData') }),
        body: tr('notify.diskLowBody', { free: formatBytes(Number(free) || 0), total: formatBytes(Number(total) || 0) }),
      }
    }
    case 'job_failed':
      return { title: tr('notify.jobFailedTitle', { name: n.title }), body: n.body }
    case 'vault_reset':
      return { title: tr('notify.vaultResetTitle'), body: tr('notify.vaultResetBody') }
    default:
      return { title: n.title, body: n.body }
  }
}
