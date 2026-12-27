// Bereiche je Konto: was ein Administrator für ein Konto ein- und ausschalten kann. Spiegel von
// internal/auth/sections.go (ein Test vergleicht beide). Der Server meldet in GET /api/me unter
// sections die wirksam eingeschalteten Bereiche (Abhängigkeiten eingerechnet) und setzt sie auf
// seinen Wegen durch; die Oberfläche blendet nur aus. Verwaltung und die Seiten des Kontos sind
// keine Bereiche und bleiben immer.

// sections in der Reihenfolge der Symbolleiste.
export const sections = ['overview', 'files', 'docs', 'wiki', 'books', 'photos', 'music', 'bookmarks', 'watch', 'mail', 'contacts', 'calendar', 'shopping', 'vault']

// sectionNeeds: Dokumente, Wiki, Bücher und Fotos sind Sichten auf die Ablage.
export const sectionNeeds = { docs: ['files'], wiki: ['files'], books: ['files'], photos: ['files'] }

// sectionIcons für die Schalter der Kontenverwaltung.
export const sectionIcons = {
  overview: 'dashboard',
  files: 'folder',
  docs: 'file-text',
  wiki: 'book-open',
  books: 'book',
  photos: 'image',
  music: 'music',
  bookmarks: 'bookmark',
  watch: 'eye',
  mail: 'mail',
  contacts: 'contacts',
  calendar: 'calendar',
  shopping: 'shopping-cart',
  vault: 'key',
}

// sectionOn: ist der Bereich in der Liste der wirksam eingeschalteten? Ohne Liste (noch nicht
// geladen, älterer Server) gilt alles als an; der Server sperrt ohnehin selbst.
export function sectionOn(enabled, id) {
  if (!Array.isArray(enabled)) return true
  return enabled.includes(id)
}

// effectiveSections rechnet aus den abgeschalteten Bereichen die wirksam eingeschalteten (wie
// auth.EnabledSectionsWith), etwa für die Schalter, bevor gespeichert ist.
export function effectiveSections(disabled) {
  const off = new Set(disabled || [])
  return sections.filter((s) => !off.has(s) && !(sectionNeeds[s] || []).some((n) => off.has(n)))
}

// blockedBy nennt den abgeschalteten Bereich, ohne den ein Bereich nicht geht ('' wenn keiner).
export function blockedBy(disabled, id) {
  const off = new Set(disabled || [])
  return (sectionNeeds[id] || []).find((n) => off.has(n)) || ''
}

// toggleSection schaltet einen Bereich in der Liste der abgeschalteten um (Reihenfolge wie sections).
export function toggleSection(disabled, id) {
  const off = new Set(disabled || [])
  if (off.has(id)) off.delete(id)
  else off.add(id)
  return sections.filter((s) => off.has(s))
}

// routeSection ordnet eine zerlegte Route (parseRoute) ihrem Bereich zu; '' heißt: gehört zu
// keinem Bereich (Verwaltung, Konto) und ist immer erreichbar.
export function routeSection(route) {
  if (!route) return ''
  switch (route.view) {
    case 'home':
      return 'files'
    case 'overview':
    case 'books':
    case 'photos':
    case 'music':
    case 'contacts':
    case 'mail':
    case 'calendar':
    case 'shopping':
    case 'wiki':
      return route.view
    case 'module': {
      if (route.id === 'files') {
        const rest = (route.rest || '').split('?')[0]
        if (rest === 'docs' || rest.startsWith('docs/')) return 'docs'
        if (rest === 'areas') return ''
        return 'files'
      }
      if (['bookmarks', 'watch', 'vault'].includes(route.id)) return route.id
      return ''
    }
    default:
      return ''
  }
}

// offlineKindSection: zu welchem Bereich ein Offline-Eintrag (lib/offline.js) gehört. Abgeschaltete
// Bereiche werden nicht neu offline gespeichert und nicht aufgefrischt; Gespeichertes bleibt.
const offlineKinds = { file: 'files', folder: 'files', book: 'books', doc: 'docs', view: 'docs', wiki: 'wiki', album: 'music', bookmarks: 'bookmarks', mail: 'mail', shopping: 'shopping' }
export function offlineKindSection(kind) {
  return offlineKinds[kind] || ''
}

// startPath ist die Startseite: die Ablage, wenn an, sonst die Übersicht, sonst der erste Eintrag
// der Symbolleiste (railEntries, Verwaltung zuletzt). '' heißt: gar nichts ist freigeschaltet.
// entries sind die sichtbaren Einträge (visibleRail in lib/appnav.js): hat das Konto die Ablage
// bzw. die Übersicht ausgeblendet, gilt der nächste sichtbare Eintrag.
export function startPath(entries, enabled) {
  const list = entries || []
  const byId = (id) => list.find((e) => e.id === id)
  if (sectionOn(enabled, 'files') && byId('files')) return '/'
  // Ablage an, aber ausgeblendet: der erste sichtbare Eintrag in der eigenen Reihenfolge.
  if (sectionOn(enabled, 'files') && list.some((e) => e.id !== 'admin')) return list.find((e) => e.id !== 'admin').path
  if (sectionOn(enabled, 'overview') && byId('overview')) return byId('overview').path
  const first = list.find((e) => e.id !== 'admin') || byId('admin')
  return first ? first.path : ''
}
