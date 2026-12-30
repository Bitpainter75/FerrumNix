// parseRoute zerlegt einen Pfad in die Ansicht und ihre Angaben:
//   "/"           ergibt { view: 'home' }
//   "/overview"   ergibt { view: 'overview' } (Übersicht)
//   "/books"      ergibt { view: 'books' } (Bibliothek der E-Books)
//   "/photos"     ergibt { view: 'photos', query } (Fotos; die Abfrage wählt Ansicht und Filter)
//   "/music"      ergibt { view: 'music', query } (Musik; die Abfrage wählt Album, Künstler, Liste)
//   "/contacts"   ergibt { view: 'contacts' } (Kontakte)
//   "/mail"       ergibt { view: 'mail' } (Mail-Client)
//   "/calendar"   ergibt { view: 'calendar', query } (Kalender; die Abfrage wählt Tag und Termin)
//   "/shopping"   ergibt { view: 'shopping', query } (Einkaufsliste; die Abfrage wählt die Liste)
//   "/m/<id>/..." ergibt { view: 'module', id, rest }
//   "/account/<seite>" ergibt { view: 'account', page } (Konto: Erscheinungsbild, Geräte usw.)
//   Unterseiten eines Abschnitts (statt Dialogen aus dessen Leiste oder Menü) tragen sub:
//   "/overview/customize", "/mail/accounts", "/contacts/books", "/contacts/duplicates", "/calendar/setup",
//   "/shopping/products", "/shopping/household"; andere
//   Namen ergeben notfound
//   "/wiki/<n>/<pfad>" ergibt { view: 'wiki', id: n, page: pfad } (Wiki-Ansicht); "?tab=publish"
//                 bzw. "?tab=broken" zeigt statt der Seite Veröffentlichen bzw. defekte Links (tab)
//   "/m/areas"    Seite Bereiche unter Einstellungen; die alte Adresse "/m/files/areas" zeigt sie
//                 ebenfalls, legacyPath nennt die neue
//   "/x/<id>/..." ergibt { view: 'plugin', id, rest } (Seite eines Plugins, internal/plugins)
//   alles andere  ergibt { view: 'notfound' }
// Eine Abfrage ("?inbox=3") hängt unverändert am Ende von rest, damit das Modul sie selbst
// auswerten kann.
// Abschnitte mit Unterseiten (sub) und welche es gibt; withQuery: Abschnitte, deren Abfrage die
// Seite selbst auswertet.
const subPages = {
  overview: ['customize'],
  contacts: ['books', 'duplicates'],
  mail: ['accounts'],
  calendar: ['setup'],
  shopping: ['products', 'household'],
}
const withQuery = ['mail', 'calendar', 'shopping']

// Unterseiten der Wiki-Ansicht (?tab=).
export const wikiTabs = ['publish', 'broken']

export function parseRoute(pathname) {
  const [path, query] = (pathname || '/').split('?')
  const parts = path.split('/').filter(Boolean)
  if (parts.length === 0) return { view: 'home' }
  if (parts.length <= 2 && Object.hasOwn(subPages, parts[0])) {
    const sub = parts[1] || ''
    if (sub && !subPages[parts[0]].includes(sub)) return { view: 'notfound' }
    const out = { view: parts[0] }
    if (withQuery.includes(parts[0])) out.query = query || ''
    if (sub) out.sub = sub
    return out
  }
  if (parts.length === 1 && parts[0] === 'books') return { view: 'books', query: query || '' }
  if (parts.length === 1 && parts[0] === 'photos') return { view: 'photos', query: query || '' }
  if (parts.length === 1 && parts[0] === 'music') return { view: 'music', query: query || '' }
  if (parts[0] === 'account' && parts.length <= 2) return { view: 'account', page: parts[1] || '' }
  if (parts[0] === 'wiki' && /^[1-9][0-9]{0,15}$/.test(parts[1] || '')) {
    let page = ''
    try {
      page = parts.slice(2).map(decodeURIComponent).join('/')
    } catch {
      page = ''
    }
    const out = { view: 'wiki', id: Number(parts[1]), page }
    const tab = new URLSearchParams(query || '').get('tab')
    if (wikiTabs.includes(tab)) out.tab = tab
    return out
  }
  if (parts[0] === 'x' && parts.length >= 2 && /^[a-z][a-z0-9-]{0,31}$/.test(parts[1])) {
    return { view: 'plugin', id: parts[1], rest: parts.slice(2).join('/') + (query ? '?' + query : '') }
  }
  if (parts[0] === 'm' && parts[1] === 'files' && parts[2] === 'areas' && parts.length === 3) return { view: 'module', id: 'areas', rest: '' }
  if (parts[0] === 'm' && parts.length >= 2 && /^[a-z][a-z0-9-]{0,31}$/.test(parts[1])) {
    return { view: 'module', id: parts[1], rest: parts.slice(2).join('/') + (query ? '?' + query : '') }
  }
  return { view: 'notfound' }
}

// legacyPath nennt zu einer alten Adresse die heutige (sonst ''), damit die Adresszeile sie zeigt.
export function legacyPath(pathname) {
  const path = (pathname || '').split('?')[0].replace(/\/+$/, '')
  return path === '/m/files/areas' ? '/m/areas' : ''
}

export function modulePath(id) {
  return `/m/${id}`
}
