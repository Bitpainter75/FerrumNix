// Gemeinsame Navigation aller linken Leisten: welche Einträge es gibt (nach den Modulen des
// Servers) und welcher gerade aktiv ist (nach der Route). Ohne Svelte, damit testbar.
import { overviewPath } from './overview.js'
import { booksPath } from './books.js'
import { calendarPath } from './calendar.js'
import { mailPath } from './mailclient.js'
import { bookmarksPath } from './bookmarks.js'
import { watchPath } from './watch.js'
import { docsRoute, myInboxRoute } from './files.js'
import { wikiRoute } from './wiki.js'
import { backupPath } from './backup.js'
import { sectionOn } from './sections.js'
import { railPluginEntries } from './plugins.js'

// activeNav bestimmt aus einer zerlegten Route (parseRoute) den aktiven Eintrag.
export function activeNav(route) {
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
    case 'account':
      return route.view
    case 'wiki':
      return 'wiki:' + route.id
    case 'plugin':
      return 'x:' + route.id
    case 'module': {
      if (route.id === 'files') {
        const rest = route.rest || ''
        if (!rest.startsWith('docs')) return 'files'
        // Eingang und gespeicherte Ansicht haben eigene Einträge; Filter aus der Leiste gehören
        // zu "Alle Dokumente".
        const q = new URLSearchParams(rest.split('?')[1] || '')
        if (q.get('inbox')) return 'docs:inbox:' + q.get('inbox')
        if (q.get('view')) return 'docs:view:' + q.get('view')
        return 'docs'
      }
      return route.id
    }
    default:
      return ''
  }
}

export { overviewPath }

// inboxNav: Kennung des Eintrags "Eingang" (auth.NavInbox), in der Vorgabe ausgeschaltet.
export const inboxNav = 'inbox'

// railEntries liefert die Einträge der Symbolleiste ganz links (Gestaltung "Werkbank"): je
// Abschnitt ein Symbol. Wikis sind ein Eintrag mit Liste (menu). badge nennt den Abschnitt, dessen
// Zahl (neu seit dem letzten Besuch, lib/navseen.js) am Symbol steht. admin: Backup nur für
// Administratoren (der Server meldet das Modul ohnehin nur ihnen). enabled: die für das Konto
// eingeschalteten Bereiche (GET /api/me, lib/sections.js); null heißt alle.
// plugins: die Plugins des Kontos (GET /api/plugins) mit ihrer Sprache lang; sie stehen vor der
// Verwaltung.
export function railEntries(mods, wikis = [], enabled = null, plugins = null, lang = 'en') {
  const on = (id) => sectionOn(enabled, id)
  const has = (id) => !!mods && mods.includes(id) && on(id)
  const out = []
  if (on('overview')) out.push({ id: 'overview', icon: 'dashboard', label: 'overview.title', path: overviewPath })
  if (on('files')) out.push({ id: 'files', icon: 'folder', label: 'files.myFiles', path: '/' })
  if (on('docs')) out.push({ id: 'docs', icon: 'file-text', label: 'docs.section', path: docsRoute(), badge: 'docs' })
  // "Eingang" (Issue 36) gehört zu den Dokumenten und steht nur im Hauptmenü, wenn das Konto ihn
  // einschaltet (isNavShown).
  if (on('docs')) out.push({ id: inboxNav, icon: 'inbox-in', label: 'docs.inbox', hint: 'nav.inboxHint', path: myInboxRoute, badge: 'docs' })
  if (has('mail')) out.push({ id: 'mail', icon: 'mail', label: 'mailclient.title', path: mailPath, badge: 'mail' })
  if (has('calendar')) out.push({ id: 'calendar', icon: 'calendar', label: 'calendar.title', path: calendarPath })
  if (has('contacts')) out.push({ id: 'contacts', icon: 'contacts', label: 'contacts.title', path: '/contacts' })
  if (has('shopping')) out.push({ id: 'shopping', icon: 'shopping-cart', label: 'shopping.title', path: '/shopping' })
  const list = on('wiki') ? wikis || [] : []
  if (list.length) {
    out.push({
      id: 'wiki',
      icon: 'book-open',
      label: 'nav.wikis',
      path: wikiRoute(list[0].id),
      menu: list.map((w) => ({ id: w.id, text: w.alias, path: wikiRoute(w.id), published: !!w.site })),
    })
  }
  if (mods && on('books')) out.push({ id: 'books', icon: 'book', label: 'books.title', path: booksPath })
  if (mods && on('photos')) out.push({ id: 'photos', icon: 'image', label: 'photos.title', path: '/photos' })
  if (has('music')) out.push({ id: 'music', icon: 'music', label: 'music.title', path: '/music' })
  if (has('bookmarks')) out.push({ id: 'bookmarks', icon: 'bookmark', label: 'bookmarks.title', path: bookmarksPath(null) })
  if (has('vault')) out.push({ id: 'vault', icon: 'key', label: 'vault.title', path: '/m/vault' })
  if (has('watch')) out.push({ id: 'watch', icon: 'eye', label: 'watch.title', path: watchPath(), badge: 'watch' })
  // Verwaltung (nur Administratoren, der Server meldet ihnen die Module): "Backup" (Patrick,
  // 2026-12-11: eigener Eintrag über den Einstellungen, öffnet die Übersicht, Symbol der Pläne) und
  // "Einstellungen", dessen Leiste Einstellungen, Konten, Auf Server übertragen und System nennt.
  // Verwaltung ist kein Bereich und bleibt Administratoren immer.
  out.push(...railPluginEntries(plugins, lang))
  const admin = (id) => !!mods && mods.includes(id)
  if (admin('backup')) out.push({ id: 'backup', icon: 'backup', label: 'module.backup', path: backupPath('') })
  if (admin('settings') || admin('accounts')) {
    out.push({ id: 'admin', icon: 'settings', label: 'module.settings', path: admin('settings') ? '/m/settings' : '/m/accounts' })
  }
  return out
}

// fixedNav: Einträge am Ende der Symbolleiste in fester Reihenfolge (Backup, dann Einstellungen),
// weder verschiebbar noch ausblendbar.
export const fixedNav = ['backup', 'admin']
export const isFixedNav = (id) => fixedNav.includes(id)

// Eigene Anordnung der Symbolleiste je Konto (GET/PUT /api/me/nav-layout): order nennt die
// Kennungen der Einträge in der gewünschten Reihenfolge, hidden die ausgeblendeten. Die
// Kennungen sind die Bereiche (lib/sections.js); "Einstellungen" (admin) steht immer zuletzt und
// lässt sich weder verschieben noch ausblenden. Die Übersicht (overview) steht immer zuerst und
// lässt sich nicht verschieben, wohl aber ausblenden (Patrick, 2026-12-04); dann steht der
// nächste Eintrag oben. Die Wikis sind ein Eintrag (die Liste als Block).
// bottom ist die eigene Auswahl der unteren Leiste auf dem Handy (Issue 42), unabhängig von order
// und hidden; leer heißt "wie das Hauptmenü". inbox schaltet den Eintrag "Eingang" im Hauptmenü ein.

// pinnedNav: die Kennung, die immer an erster Stelle steht.
export const pinnedNav = 'overview'

// emptyNavLayout ist die Vorgabe.
export function emptyNavLayout() {
  return { order: [], hidden: [], bottom: [], inbox: false }
}

// normalizeNavLayout macht aus einer Antwort des Servers (oder nichts) eine gültige Anordnung.
export function normalizeNavLayout(l) {
  const list = (v) => (Array.isArray(v) ? v.filter((x, i) => typeof x === 'string' && v.indexOf(x) === i) : [])
  return { order: list(l?.order), hidden: list(l?.hidden), bottom: list(l?.bottom), inbox: l?.inbox === true }
}

// orderRail ordnet die Einträge nach order. Einträge ohne Platz in order (neue Bereiche späterer
// Fassungen, eben erst eingeschaltete) kommen an ihre Stelle aus der Vorgabe: direkt hinter den
// nächsten Vorgänger der Vorgabe, der schon steht, sonst an den Anfang. Die Übersicht immer
// zuerst, "Einstellungen" zuletzt, egal was in order steht.
export function orderRail(entries, layout) {
  const list = (entries || []).filter((e) => !isFixedNav(e.id) && e.id !== pinnedNav)
  const admin = fixedNav.map((id) => (entries || []).find((e) => e.id === id)).filter(Boolean)
  const first = (entries || []).filter((e) => e.id === pinnedNav)
  const order = layout?.order || []
  const out = order.map((id) => list.find((e) => e.id === id)).filter(Boolean)
  list.forEach((e, i) => {
    if (out.includes(e)) return
    let at = 0
    for (let j = i - 1; j >= 0; j--) {
      const k = out.indexOf(list[j])
      if (k >= 0) {
        at = k + 1
        break
      }
    }
    out.splice(at, 0, e)
  })
  return [...first, ...out, ...admin]
}

// isNavShown: steht der Eintrag im Hauptmenü? Alles außer dem Ausgeblendeten, "Eingang" nur
// eingeschaltet.
export function isNavShown(id, layout) {
  if (id === inboxNav) return layout?.inbox === true
  return isFixedNav(id) || !(layout?.hidden || []).includes(id)
}

// showNavEntry liefert die Änderung der Anordnung, die einen Eintrag ausblendet bzw. zeigt; ids ist
// die gezeigte Reihenfolge.
export function showNavEntry(id, show, layout, ids) {
  if (id === inboxNav) return { inbox: show }
  const rest = (layout?.hidden || []).filter((x) => x !== id)
  return { order: ids, hidden: show ? rest : [...rest, id] }
}

// visibleRail: die Einträge, die in Symbolleiste und Schublade stehen. Wäre kein
// Eintrag außer "Einstellungen" mehr sichtbar, gilt hidden nicht (mindestens einer bleibt).
export function visibleRail(entries, layout) {
  const ordered = orderRail(entries, layout)
  const shown = ordered.filter((e) => isNavShown(e.id, layout))
  return shown.some((e) => !isFixedNav(e.id)) ? shown : ordered.filter((e) => e.id !== inboxNav)
}

// moveWithin verschiebt in der Liste ids den Eintrag id an die Stelle to, höchstens bis an die
// Grenzen min und max (Stellen in der Liste ohne ihn), und liefert die neue Liste.
function moveWithin(ids, id, to, min = 0, max = ids.length - 1) {
  const out = ids.filter((x) => x !== id)
  out.splice(Math.max(min, Math.min(to, max)), 0, id)
  return out
}

// moveNavEntry verschiebt einen Eintrag des Hauptmenüs (für Ziehen und die Pfeilknöpfe der Seite
// "Navigation"). Übersicht und "Einstellungen" bewegen sich nicht, nichts kommt vor die Übersicht
// und nichts hinter die Einstellungen.
export function moveNavEntry(ids, id, to) {
  if (!ids.includes(id) || id === pinnedNav || isFixedNav(id)) return ids.slice()
  const rest = ids.filter((x) => x !== id)
  let max = rest.length
  while (max > 0 && isFixedNav(rest[max - 1])) max--
  return moveWithin(ids, id, to, rest[0] === pinnedNav ? 1 : 0, max)
}

// bottomMax: so viele Einträge stehen neben "Mehr" in der unteren Leiste (auth.MaxBottomNav).
export const bottomMax = 4

// bottomChoice: die Einträge der eigenen Auswahl, die es für das Konto gerade gibt, in ihrer
// Reihenfolge. Abgeschaltete Bereiche und verschwundene Plugins fehlen, aufgefüllt wird nicht.
// Im Hauptmenü Ausgeblendetes zählt mit, die festen Einträge der Verwaltung nie.
export function bottomChoice(entries, layout) {
  return (layout?.bottom || []).map((id) => (entries || []).find((e) => e.id === id && !isFixedNav(id))).filter(Boolean)
}

// bottomTabs: die Einträge der unteren Leiste auf dem Handy aus allen Einträgen des Kontos
// (railEntries): die eigene Auswahl, sonst (auch wenn von ihr nichts übrig ist) die ersten vier
// sichtbaren des Hauptmenüs ohne "Einstellungen" (die stehen in der Schublade).
export function bottomTabs(entries, layout) {
  const own = bottomChoice(entries, layout)
  if (own.length) return own
  return visibleRail(entries, layout).filter((e) => !isFixedNav(e.id)).slice(0, bottomMax)
}

// toggleBottomEntry nimmt id in die eigene Auswahl auf (ans Ende) oder heraus und liefert die neue
// Auswahl. available sind die Kennungen, die es gerade gibt: nur sie zählen für "höchstens vier"
// und "der letzte bleibt". Was gerade fehlt, bleibt gespeichert, bis sein Platz gebraucht wird.
export function toggleBottomEntry(bottom, id, available) {
  const here = bottom.filter((x) => available.includes(x))
  if (bottom.includes(id)) return here.length > 1 ? bottom.filter((x) => x !== id) : bottom.slice()
  if (here.length >= bottomMax) return bottom.slice()
  const out = [...bottom, id]
  while (out.length > bottomMax) out.splice(out.findLastIndex((x) => !available.includes(x) && x !== id), 1)
  return out
}

// moveBottomEntry verschiebt id an die Stelle to unter den verfügbaren Einträgen; was gerade fehlt,
// behält seinen Platz.
export function moveBottomEntry(bottom, id, to, available) {
  const here = bottom.filter((x) => available.includes(x))
  if (!here.includes(id)) return bottom.slice()
  const moved = moveWithin(here, id, to)
  return bottom.map((x) => (available.includes(x) ? moved.shift() : x))
}

// Module der Verwaltung, die unter dem Eintrag "Einstellungen" liegen ("deploy" ist die Seite
// "Auf Server übertragen", "areas" die Seite Bereiche ohne eigenes Modul unter /m/areas).
const adminIds = ['settings', 'accounts', 'areas', 'system', 'deploy']

// railActive ordnet den aktiven Eintrag der Navigation (activeNav) einem Eintrag der
// Symbolleiste zu: alle Dokument-Ansichten gehören zu "docs", jedes Wiki zu "wiki".
export function railActive(active) {
  if (!active) return ''
  if (active === 'docs' || active.startsWith('docs:')) return 'docs'
  if (active.startsWith('wiki:')) return 'wiki'
  if (adminIds.includes(active)) return 'admin'
  return active
}

// barActive ist der hervorgehobene Eintrag einer Leiste mit den Einträgen entries: in einem Eingang
// "Eingang", wenn er in dieser Leiste steht, sonst wie railActive. Je Leiste verschieden.
export function barActive(active, entries) {
  if (String(active || '').startsWith('docs:inbox:') && (entries || []).some((e) => e.id === inboxNav)) return inboxNav
  return railActive(active)
}

// logoPath: Ziel des Logos oben links (Patrick, 2026-12-04): der erste sichtbare Eintrag der
// eigenen Reihenfolge, die Übersicht und die Einstellungen übersprungen. Gibt es keinen solchen,
// der übergebene Rückfall (Startseite).
export function logoPath(visible, fallback = '/') {
  const e = (visible || []).find((x) => x.id !== 'overview' && !isFixedNav(x.id) && x.path)
  return e ? e.path : fallback
}
