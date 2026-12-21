// Versionen einer Datei: reine Hilfen ohne Oberfläche (Adresse, Auswahl der beiden Seiten, welche
// Seite bearbeitbar ist). Die Seite steht in views/files/VersionsPage.svelte, den Text einer Version
// bzw. des aktuellen Stands liefert der Server (internal/modules/files/versions.go).
import { fileKind } from './files.js'
import { officeKindOf } from './office.js'

// CURRENT steht für den aktuellen Stand der Datei statt einer Version.
export const CURRENT = 'current'

// versionsRoute ist die Adresse der Seite Versionen; left und right sind Nummern von Versionen
// oder CURRENT (ohne Angabe wählt die Seite selbst).
export function versionsRoute(area, path, left = null, right = null) {
  const q = new URLSearchParams({ area: String(area), path: path || '' })
  if (left !== null && left !== undefined && left !== '') q.set('left', String(left))
  if (right !== null && right !== undefined && right !== '') q.set('right', String(right))
  return '/m/files/versions?' + q.toString()
}

// sideRef liest eine Seite aus der Abfrage: Nummer einer Version, CURRENT oder null.
function sideRef(v) {
  if (v === CURRENT) return CURRENT
  const n = Number(v)
  return Number.isInteger(n) && n > 0 ? n : null
}

// parseVersionsQuery liest die Abfrage der Seite; ohne Bereich oder Pfad null.
export function parseVersionsQuery(query) {
  const p = new URLSearchParams(query || '')
  const area = Number(p.get('area'))
  const path = p.get('path') || ''
  if (!Number.isInteger(area) || area <= 0 || !path) return null
  return { area, path, left: sideRef(p.get('left')), right: sideRef(p.get('right')) }
}

// mayHaveVersions: Dateien, von denen FerrumNix beim Speichern Versionen anlegt (Text, Markdown,
// Office und Diagramme). Das Kontextmenü bietet "Versionen" nur dort an.
export function mayHaveVersions(name) {
  if (!name) return false
  if (['text', 'markdown'].includes(fileKind(name))) return true
  return !!officeKindOf(name)
}

// pickSides ergänzt fehlende Seiten: links die neueste Version, rechts der aktuelle Stand. Nummern,
// die es nicht (mehr) gibt, fallen auf diese Vorgabe zurück. versions: neueste zuerst.
export function pickSides(versions, left, right) {
  const ids = new Set((versions || []).map((v) => v.id))
  const ok = (s) => s === CURRENT || ids.has(s)
  const newest = versions?.length ? versions[0].id : CURRENT
  let l = ok(left) ? left : null
  let r = ok(right) ? right : null
  if (r === null) r = CURRENT
  if (l === null) l = r === CURRENT ? newest : CURRENT
  return { left: l, right: r }
}

// editableSide: welche Seite bearbeitet werden darf ('left', 'right' oder ''): nur bei Textdateien,
// nur der aktuelle Stand, nur mit Schreibrecht und nie, wenn beide Seiten der aktuelle Stand sind.
export function editableSide(kind, left, right, canWrite) {
  if (kind !== 'text' || !canWrite || left === right) return ''
  if (right === CURRENT) return 'right'
  if (left === CURRENT) return 'left'
  return ''
}

// versionLabel: kurze Bezeichnung einer Version für Auswahl und Kopf (Zeit, Konto, Größe, Notiz).
// fmt: { time(seconds), bytes(n), note(key), unknown, current }
export function versionLabel(v, fmt) {
  if (!v || v === CURRENT) return fmt.current
  const parts = [fmt.time(v.createdAt), v.author || fmt.unknown, fmt.bytes(v.size)]
  if (v.note) parts.push(fmt.note(v.note))
  return parts.join(' · ')
}
