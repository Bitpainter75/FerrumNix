// Hilfen für Speicherpfade und die Kachelansicht der Sicht Dokumente (ohne Oberfläche, mit Vitest).

// Platzhalter zum Einfügen in eine Vorlage, in der Schreibweise von paperless. Die bisherigen
// {correspondent} {year} {month} {day} {title} {filename} gelten weiter.
export const placeholders = [
  'correspondent',
  'title',
  'created',
  'created_year',
  'created_year_short',
  'created_month',
  'created_month_name',
  'created_month_name_short',
  'created_day',
  'added',
  'added_year',
  'added_month',
  'added_day',
  'tag_list',
  'owner_username',
  'original_name',
  'document_type',
]

// placeholderToken ist der Text, der beim Einfügen entsteht.
export const placeholderToken = (name) => `{{ ${name} }}`

// insertAt setzt token an der Auswahl (start bis end) ein und gibt Text und neue Schreibmarke
// zurück.
export function insertAt(text, start, end, token) {
  const s = Math.max(0, Math.min(start ?? text.length, text.length))
  const e = Math.max(s, Math.min(end ?? s, text.length))
  return { text: text.slice(0, s) + token + text.slice(e), caret: s + token.length }
}

// Kachelgrößen der Sicht Dokumente: Breite einer Kachel in Pixeln.
export const tileSizes = { small: 170, medium: 220, large: 270, xlarge: 380 }

export function tileWidth(size) {
  return tileSizes[size] || tileSizes.medium
}

// layoutOf bestimmt die Ansichtsart: eine gespeicherte Ansicht bringt ihre eigene mit, sonst
// gilt die gemerkte (viewprefs: grid ist Kacheln, list ist Tabelle), sonst die Tabelle.
// docsPrefKey: Schlüssel, unter dem die Darstellung gemerkt wird; Eingänge getrennt von
// "Alle Dokumente".
export function docsPrefKey(inbox) {
  return inbox ? 'docs:inbox' : 'docs'
}

// docsSortDefault: Sortierung ohne eigene Wahl: im Eingang nach Ankunft, sonst nach Datum, je
// neueste zuerst.
export function docsSortDefault(inbox) {
  return { view: 'list', sort: inbox ? 'added' : 'date', desc: true }
}

export function layoutOf(view, pref) {
  if (view?.filter?.layout === 'tiles' || view?.filter?.layout === 'table') return view.filter.layout
  if (pref?.view === 'grid') return 'tiles'
  return 'table'
}

// storagePathName liefert den Namen eines Speicherpfads aus der Liste ("" ohne).
export function storagePathName(list, id) {
  return (list || []).find((s) => s.id === id)?.name || ''
}

// autoStoragePath: welcher Speicherpfad beim Ablegen ohne ausdrückliche Wahl gilt, in der
// Reihenfolge des Servers: am Dokument, aus dem Vorschlag einer Regel, am Korrespondenten, am
// Dokumententyp, am ersten Schlagwort (nach Namen) mit Speicherpfad, zuletzt der einzige
// Speicherpfad des Kontos, wenn es genau einen gibt. 0 heißt: keiner, dann wird nicht abgelegt.
// docTypeId: der gewählte Dokumententyp (fehlt er, gilt der am Dokument bzw. im Vorschlag).
export function autoStoragePath(doc, correspondentId, tagIds, data, docTypeId) {
  if (doc?.storagePathId) return doc.storagePathId
  if (doc?.suggestion?.storagePathId) return doc.suggestion.storagePathId
  const corr = (data?.correspondents || []).find((c) => c.id === correspondentId)
  if (corr?.storagePathId) return corr.storagePathId
  const typeId = docTypeId ?? (doc?.docTypeId || doc?.suggestion?.docTypeId || 0)
  const type = (data?.types || []).find((x) => x.id === typeId)
  if (type?.storagePathId) return type.storagePathId
  const tags = (data?.tags || []).filter((x) => (tagIds || []).includes(x.id) && x.storagePathId)
  tags.sort((a, b) => a.name.localeCompare(b.name))
  return tags[0]?.storagePathId || soleStoragePath(data?.storagePaths)
}

// soleStoragePath: Nummer des Speicherpfads, wenn die Liste genau einen enthält, sonst 0.
export function soleStoragePath(list) {
  return list?.length === 1 ? list[0].id : 0
}

// targetPreviewRequest baut den Körper für die Vorschau des Ablageorts (previewDocTarget) aus
// den Angaben einer Eingangskarte; null ohne Dokument oder ohne Speicherpfad (dann gibt es keine
// Vorschau). storagePathId ist der wirksame Speicherpfad (gewählt oder automatisch).
export function targetPreviewRequest(doc, { title, correspondentId, docTypeId, date, tagIds, storagePathId } = {}) {
  if (!doc || !storagePathId) return null
  const body = doc.id ? { docId: doc.id } : { area: doc.areaId, path: doc.path }
  return {
    ...body,
    storagePathId: Number(storagePathId),
    title: (title || '').trim(),
    correspondentId: correspondentId || 0,
    docTypeId: docTypeId || 0,
    date: date || '',
    tagIds: [...(tagIds || [])],
  }
}

// targetKey: gleicher Schlüssel heißt gleiche Anfrage (nicht erneut fragen).
export const targetKey = (req) => (req ? JSON.stringify(req) : '')

// targetDisplay teilt den Pfad einer Vorschau in Ordner und Dateiname.
export function targetDisplay(path) {
  const p = path || ''
  const i = p.lastIndexOf('/')
  return i < 0 ? { dir: '', file: p } : { dir: p.slice(0, i), file: p.slice(i + 1) }
}

// storagePathChoices: Speicherpfade, die eine Kategorie oder Regel als Vorgabe nehmen kann.
// Gemeinsame Einträge (shared) nehmen nur gemeinsame Speicherpfade, private auch private.
// onlyPrivate: es gibt Speicherpfade, aber keinen gemeinsamen; dann zeigt die Oberfläche einen
// Hinweis statt einer leeren Liste.
export function storagePathChoices(list, shared) {
  const all = list || []
  const choices = shared ? all.filter((sp) => !sp.private) : all
  return { choices, onlyPrivate: !!shared && choices.length === 0 && all.length > 0 }
}

// storagePathUses: aus der Antwort storage_path_in_use (409) die Arten mit Zahl, die einen
// gemeinsamen Speicherpfad noch nutzen, in fester Reihenfolge ohne die Nullen.
export const storagePathUseKinds = ['correspondents', 'tags', 'docTypes', 'rules', 'grants', 'documents']
export function storagePathUses(data) {
  return storagePathUseKinds.filter((k) => Number(data?.[k]) > 0).map((k) => ({ kind: k, n: Number(data[k]) }))
}
