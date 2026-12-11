// Bibliotheksordner, die Administratoren zentral zuweisen (Musik, Bücher und Fotos), und ihre Anzeige
// in der Kontenverwaltung und im Dialog der Musik- bzw. Bücherordner. Reine Hilfen ohne Oberfläche.
import { get, post, api } from './api.js'

const base = '/m/files/admin/libroots'

export const libraryKinds = ['music', 'books', 'photos']

export const listLibRoots = (kind = '') => get(base + (kind ? `?kind=${encodeURIComponent(kind)}` : ''))
export const createLibRoot = (kind, area, path, targets) => post(base, { kind, area, path: path || '', ...targetBody(targets) })
export const updateLibRoot = (id, targets) => api('PUT', `${base}/${id}`, targetBody(targets))
export const deleteLibRoot = (id) => api('DELETE', `${base}/${id}`)

// targetBody baut den Körper für Ziele: alle Konten, Gruppen und Konten ohne doppelte Nummern.
export function targetBody(t = {}) {
  const uniq = (l) => [...new Set((l || []).map(Number).filter((n) => Number.isInteger(n) && n > 0))]
  return { all: !!t.all, groups: uniq(t.groups), users: uniq(t.users) }
}

// targetsOf liest die Ziele einer Zuweisung aus der Antwort des Servers (für den Dialog).
export function targetsOf(root) {
  return {
    all: !!root?.all,
    groups: (root?.groups || []).map((g) => g.id),
    users: (root?.users || []).map((u) => u.id),
  }
}

// hasTargets: gilt die Zuweisung für irgendwen?
export function hasTargets(t) {
  return !!t && (t.all || (t.groups || []).length > 0 || (t.users || []).length > 0)
}

// rootState sagt, was die Verwaltung zu einer Zuweisung meldet: 'folder' (Ordner fehlt),
// 'none' (gilt für niemanden, auch bei einer leeren Gruppe), 'rights' (manchen fehlt das Leserecht), sonst 'ok'.
export function rootState(root) {
  if (!root.exists) return 'folder'
  if (!root.all && !(root.groups || []).length && !(root.users || []).length) return 'none'
  // Ziele gesetzt, aber niemand darunter (etwa eine leere Gruppe).
  if (root.accounts === 0) return 'none'
  if ((root.missing || []).length) return 'rights'
  return 'ok'
}

// toggleId nimmt eine Nummer in eine Liste auf oder heraus.
export function toggleId(list, id, on) {
  const rest = (list || []).filter((x) => x !== id)
  return on ? [...rest, id] : rest
}

// hiddenIds: Kennungen der ausgeblendeten Zuweisungen aus der Antwort von GET /roots.
export function hiddenIds(assigned) {
  return (assigned || []).filter((a) => a.hidden).map((a) => a.id)
}

// hasActiveRoots: zählt für das Konto mindestens ein Ordner (eigener oder zugewiesener, nicht
// ausgeblendeter, lesbarer)?
export function hasActiveRoots(roots, assigned) {
  return (roots || []).some((r) => r.ok) || (assigned || []).some((a) => a.ok && !a.hidden)
}

// assignmentAt sucht die Zuweisung für genau diesen Ort (Bereich und Pfad) in der Liste der
// Verwaltung; ohne Treffer null.
export function assignmentAt(list, area, path) {
  const p = path || ''
  return (list || []).find((r) => Number(r.area) === Number(area) && (r.path || '') === p) || null
}
