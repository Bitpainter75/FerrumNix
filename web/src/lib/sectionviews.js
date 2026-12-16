// Gemerkte Sortierung und Ansicht der Bereiche außerhalb der Ordner (Musik, Bücher, Lesezeichen,
// Beobachten, Dokumente usw.), je Konto auf dem Server über die viewprefs der Ablage (Bereich 0,
// fester Schlüssel), damit sie auf jedem Gerät gilt. Die Schlüssel und ihre erlaubten Werte
// stehen im Server in internal/modules/files/viewkeys.go; diese Liste muss gleich sein (Vitest).
import { cachedPrefs, loadPrefs, rememberPref } from './viewprefs.js'

export const sectionViewKeys = {
  docs: { views: ['grid', 'list'], sorts: ['title', 'correspondent', 'date', 'added'] },
  'docs:inbox': { views: ['grid', 'list'], sorts: ['title', 'correspondent', 'date', 'added'] },
  'docs:manage:correspondents': { views: ['list'], sorts: ['name', 'count', 'access'] },
  'docs:manage:tags': { views: ['list'], sorts: ['name', 'count', 'access'] },
  'docs:manage:types': { views: ['list'], sorts: ['name', 'count', 'access'] },
  'docs:manage:storagepaths': { views: ['list'], sorts: ['name', 'access'] },
  'docs:manage:rules': { views: ['list'], sorts: ['name', 'position'] },
  'music:albums': { views: ['grid'], sorts: ['added', 'artist', 'album', 'year', 'played', 'rating', 'recentPlayed'] },
  'music:tracks': { views: ['list'], sorts: ['title', 'artist', 'album', 'year', 'duration', 'plays', 'rating', 'lastPlayed', 'added'] },
  lyrion: { views: ['grid'], sorts: ['added', 'artist', 'album', 'year'] },
  books: { views: ['grid'], sorts: ['title', 'author', 'added', 'read'] },
  photos: { views: ['day', 'month', 'year', 'camera', 'type', 'folder'], sorts: ['taken', 'name', 'size', 'rating', 'camera'] },
  'photos:tiles': { views: ['plain', 'type'], sorts: ['none'] },
  bookmarks: { views: ['list', 'grid'], sorts: ['created', 'title', 'url'] },
  watch: { views: ['list'], sorts: ['changed', 'name', 'checked', 'kind'] },
  remote: { views: ['list'], sorts: ['name', 'size', 'mtime'] },
  'backup:diff': { views: ['list'], sorts: ['path', 'size'] },
}

// sectionPrefOf liest den gespeicherten Eintrag eines Schlüssels und fällt je Feld still auf die
// Vorgabe zurück, wenn es den Wert (nicht mehr) gibt. Eine ungültige Sortierung nimmt auch die
// Richtung der Vorgabe, weil die Richtung zum Feld gehört.
export function sectionPrefOf(key, entry, defaults) {
  const spec = sectionViewKeys[key]
  const def = { view: spec?.views[0] || 'list', sort: spec?.sorts[0] || '', desc: false, ...defaults }
  if (!spec || !entry) return { ...def }
  const view = spec.views.includes(entry.view) ? entry.view : def.view
  if (!spec.sorts.includes(entry.sort)) return { view, sort: def.sort, desc: !!def.desc }
  return { view, sort: entry.sort, desc: !!entry.desc }
}

// sectionPrefFrom sucht den Eintrag des Schlüssels in der Liste von Bereich 0.
export function sectionPrefFrom(list, key, defaults) {
  return sectionPrefOf(key, (list || []).find((e) => e.path === key), defaults)
}

// useSectionViewPref meldet einen Bereich an: apply(pref) kommt sofort mit dem bekannten Stand
// (oder der Vorgabe) und noch einmal, wenn der Stand vom Server da ist, solange der Nutzer bis
// dahin nichts geändert hat. save(teil) übernimmt Änderungen (view, sort, desc), merkt sie sofort
// im Speicher und speichert sie gedrosselt auf dem Server; ohne Netz bleiben sie lokal. ready ist
// erfüllt, sobald ein Stand bekannt ist: wer damit wartet, lädt nicht zweimal.
export function useSectionViewPref(key, defaults, apply) {
  if (!sectionViewKeys[key]) throw new Error('unknown view key: ' + key)
  let current = sectionPrefFrom(cachedPrefs(0), key, defaults)
  let touched = false
  apply?.({ ...current })
  const known = !!cachedPrefs(0)
  const loaded = loadPrefs(0).then((list) => {
    if (touched) return
    const next = sectionPrefFrom(list, key, defaults)
    if (next.view === current.view && next.sort === current.sort && next.desc === current.desc) return
    current = next
    apply?.({ ...current })
  })
  return {
    ready: known ? Promise.resolve() : loaded,
    get current() {
      return { ...current }
    },
    save(patch) {
      touched = true
      current = sectionPrefOf(key, { ...current, ...patch }, defaults)
      rememberPref(0, key, current)
    },
  }
}
