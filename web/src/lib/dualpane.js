// Zwei Fenster wie im Norton Commander: Tastenbelegung, gemerkter Zustand und die Bewegung des
// Zeigers in einer Hälfte. Reine Funktionen ohne Oberfläche, damit sie sich prüfen lassen.

// Funktionstasten und ihre Aktionen; die Tastenleiste am unteren Rand zeigt dieselbe Liste.
export const fkeys = [
  { key: 'F2', action: 'rename' },
  { key: 'F3', action: 'view' },
  { key: 'F4', action: 'edit' },
  { key: 'F5', action: 'copy' },
  { key: 'F6', action: 'move' },
  { key: 'F7', action: 'mkdir' },
  { key: 'F8', action: 'delete' },
]

// keyAction übersetzt einen Tastendruck in eine Aktion der Zwei-Fenster-Ansicht, sonst null.
// Mit STRG, Alt oder Befehlstaste gehören Tasten dem Browser (etwa STRG+F5).
export function keyAction(e) {
  if (e.ctrlKey || e.metaKey || e.altKey) return null
  const f = fkeys.find((k) => k.key === e.key)
  if (f) return f.action
  switch (e.key) {
    case 'Tab':
      return 'switch'
    case 'ArrowDown':
      return 'down'
    case 'ArrowUp':
      return 'up'
    case 'ArrowLeft':
      return 'left'
    case 'ArrowRight':
      return 'right'
    case 'PageDown':
      return 'pagedown'
    case 'PageUp':
      return 'pageup'
    case 'Home':
      return 'first'
    case 'End':
      return 'last'
    case 'Enter':
      return 'open'
    case 'Backspace':
      return 'parent'
    case 'Insert':
      return 'mark'
    case 'Delete':
      return 'delete'
    default:
      return null
  }
}

// moveCursor liefert den Schlüssel, auf dem der Zeiger nach einer Bewegung steht. keys ist die
// Reihenfolge der Einträge, delta die Zahl der Zeilen (Infinity und -Infinity für Ende und Anfang).
export function moveCursor(keys, current, delta) {
  if (!keys.length) return null
  let i = keys.indexOf(current)
  if (i < 0) return keys[delta < 0 ? keys.length - 1 : 0]
  if (delta === Infinity) return keys[keys.length - 1]
  if (delta === -Infinity) return keys[0]
  i = Math.min(keys.length - 1, Math.max(0, i + delta))
  return keys[i]
}

// targetsOf: worauf eine Aktion wirkt. Markierte Einträge gehen vor, sonst der Eintrag unter dem
// Zeiger, wie im Commander.
export function targetsOf(items, marks, cursor) {
  if (marks && marks.size) return items.filter((i) => marks.has(i.key))
  const it = items.find((i) => i.key === cursor)
  return it ? [it] : []
}

// marksAfterLoad: Markierungen nach dem Laden einer Liste. Nur beim Neuladen desselben Orts bleiben
// die noch vorhandenen; in einem anderen Ordner wären gleichnamige Einträge sonst ungewollt markiert.
export function marksAfterLoad(marks, names, same) {
  return new Set(same ? [...marks].filter((k) => names.has(k)) : [])
}

// placedItems macht aus einer geladenen Liste Einträge mit dem Ort, von dem sie stammt (listed:
// { area, path }), nicht dem gerade gewählten: solange der nächste Ordner lädt, zeigte ein Eintrag
// sonst auf einen gleichnamigen an anderer Stelle.
export function placedItems(entries, listed) {
  return entries.map((e) => ({
    key: e.name,
    name: e.name,
    isDir: e.isDir,
    size: e.size,
    mtime: e.mtime,
    area: listed.area,
    path: listed.path ? listed.path + '/' + e.name : e.name,
  }))
}

// toggleMark schaltet die Markierung eines Eintrags um und gibt eine neue Menge zurück.
export function toggleMark(marks, key) {
  const s = new Set(marks)
  if (key == null) return s
  s.has(key) ? s.delete(key) : s.add(key)
  return s
}

// Zielpfad aus dem Feld der Rückfrage: führender und abschließender Schrägstrich fallen weg,
// doppelte ebenso; ".." ist nicht erlaubt (null).
export function cleanTargetPath(text) {
  const parts = String(text ?? '')
    .split('/')
    .map((p) => p.trim())
    .filter(Boolean)
  if (parts.some((p) => p === '..' || p === '.')) return null
  return parts.join('/')
}

const STORE_KEY = 'fnx-dual'

const emptyState = { on: false, active: 0, details: false, panes: [null, null], remote: null }

// Ein Ort ist { area: Zahl, path: Text } oder null.
function cleanLoc(l) {
  if (!l || typeof l !== 'object') return null
  const area = Number(l.area)
  if (!Number.isInteger(area) || area <= 0) return null
  return { area, path: typeof l.path === 'string' ? l.path : '' }
}

// Die rechte Hälfte kann statt eines Ordners der Ablage eine Verbindung zeigen (nur
// Administratoren, lib/remote.js): { ref: "c12" oder "t3", path: absoluter Pfad oder "" für den
// Startordner }, sonst null.
function cleanRemote(r) {
  if (!r || typeof r !== 'object' || typeof r.ref !== 'string' || !/^[ct][1-9][0-9]{0,15}$/.test(r.ref)) return null
  const path = typeof r.path === 'string' && r.path.startsWith('/') ? r.path : ''
  return { ref: r.ref, path }
}

// normalizeState bringt einen gelesenen Zustand in die erwartete Form; Unsinn ergibt die Vorgabe.
export function normalizeState(raw) {
  if (!raw || typeof raw !== 'object') return { ...emptyState, panes: [null, null], remote: null }
  const panes = Array.isArray(raw.panes) ? raw.panes : []
  return {
    on: !!raw.on,
    active: raw.active === 1 ? 1 : 0,
    details: !!raw.details,
    panes: [cleanLoc(panes[0]), cleanLoc(panes[1])],
    remote: cleanRemote(raw.remote),
  }
}

// loadDualState liest den Zustand je Browser; ohne Speicher (privates Fenster) gilt die Vorgabe.
export function loadDualState(storage = globalThis.localStorage) {
  try {
    const v = storage?.getItem(STORE_KEY)
    return normalizeState(v ? JSON.parse(v) : null)
  } catch {
    return normalizeState(null)
  }
}

export function saveDualState(state, storage = globalThis.localStorage) {
  try {
    storage?.setItem(STORE_KEY, JSON.stringify(normalizeState(state)))
  } catch {
    // nicht gemerkt, gilt bis zum Neuladen
  }
}

// uploadTarget: wohin Dateien aus dem System gehen, die auf eine Hälfte gezogen werden. Über einer
// Ordnerzeile in diesen Ordner, sonst an den Ort der Hälfte.
export function uploadTarget(row, pane) {
  if (row && row.isDir) return { area: row.area, path: row.path }
  return { area: pane.area, path: pane.path }
}

// tabSwitches: Tab wechselt die Hälfte nur, wenn der Fokus in einer Hälfte oder auf der Seite
// selbst liegt (body, kein Element). Auf Knöpfen der Werkzeug- oder Tastenleiste gilt Tab wie
// üblich und springt zum nächsten Knopf.
export function tabSwitches(el) {
  if (!el || el.tagName === 'BODY' || el.tagName === 'HTML') return true
  return !!el.closest?.('[data-pane]')
}
