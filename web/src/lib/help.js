// Hilfe: das Handbuch steckt im Programm und liegt unter /help/<sprache>/. Reine Funktionen ohne
// Oberfläche, damit sie sich prüfen lassen.
import { activeNav, railActive } from './appnav.js'
import { routeSection, sectionOn } from './sections.js'

// Sprachen, in denen es das Handbuch gibt; alle anderen bekommen das englische.
export const helpLanguages = ['de', 'en']

// Kapitel je Eintrag der Symbolleiste (railActive). Seiten ohne eigenes Kapitel öffnen die
// Startseite des Handbuchs.
const chapters = {
  overview: '02-overview.html',
  files: '03-files.html',
  docs: '04-documents.html',
  wiki: '07-wiki.html',
  mail: '05-mail.html',
  contacts: '06-contacts-calendar.html',
  calendar: '06-contacts-calendar.html',
  shopping: '19-shopping.html',
  music: '10-music.html',
  books: '08-books.html',
  photos: '09-photos.html',
  bookmarks: '11-bookmarks-watch.html',
  watch: '11-bookmarks-watch.html',
  vault: '12-passwords.html',
  admin: '14-administration.html',
  backup: '14-administration.html',
  plugins: '16-plugins.html',
}

// Seiten des Kontos (lib/account.js): beschrieben sind sie dort, wo die Funktion erklärt wird.
const accountChapters = {
  appearance: '01-welcome.html',
  language: '01-welcome.html',
  navigation: '01-welcome.html',
  recovery: '01-welcome.html',
  notifications: '13-mobile.html',
  offline: '13-mobile.html',
  devices: '06-contacts-calendar.html',
  security: '01-welcome.html',
  password: '01-welcome.html',
  passkeys: '01-welcome.html',
  about: '14-administration.html',
}

// Abschnitte für die eigenen Seiten der Musik und der Bücher (tab in der Adresse), je Sprache des
// Handbuchs mit dem Anker der Überschrift.
const sections = {
  music: {
    roots: { de: 'musikordner-wählen', en: 'choosing-your-music-folders' },
    tags: { de: 'tags-bearbeiten', en: 'editing-tags' },
    tagprefs: { de: 'tag-einstellungen', en: 'tag-settings' },
    convert: { de: 'konvertieren', en: 'converting' },
    conversions: { de: 'konvertieren', en: 'converting' },
  },
  books: {
    roots: { de: 'bücherordner-wählen', en: 'choosing-your-book-folders' },
  },
  photos: {
    roots: { de: 'fotoordner-wählen', en: 'choosing-your-photo-folders' },
  },
}

// Abschnitt der Ablage für die Seite Vergleichen (/m/files/compare).
const compareSection = { de: 'dateien-und-ordner-vergleichen', en: 'comparing-files-and-folders' }
// Abschnitt der Ablage für die Seite Versionen (/m/files/versions).
const versionsSection = { de: 'bearbeiten-und-versionen', en: 'editing-and-versions' }

// helpSection nennt den Anker zur Seite einer Route ('' heißt keiner).
export function helpSection(lang, route) {
  const view = route?.view
  if (view === 'module' && route.id === 'files' && /^compare(\?|$)/.test(route.rest || '')) return compareSection[helpLang(lang)]
  if (view === 'module' && route.id === 'files' && /^versions(\?|$)/.test(route.rest || '')) return versionsSection[helpLang(lang)]
  if (view !== 'music' && view !== 'books' && view !== 'photos') return ''
  const tab = new URLSearchParams(route.query || '').get('tab') || ''
  return sections[view][tab]?.[helpLang(lang)] || ''
}

// helpChapter nennt die Seite des Handbuchs zu einem Eintrag der Symbolleiste ('' heißt Startseite).
export function helpChapter(railId) {
  return chapters[railId] || ''
}

// helpLang wählt die Sprache des Handbuchs zur Sprache der Oberfläche.
export function helpLang(lang) {
  const l = String(lang || '').toLowerCase().split('-')[0]
  return helpLanguages.includes(l) ? l : 'en'
}

// helpUrl ist die Adresse einer Seite des Handbuchs in der Sprache lang.
export function helpUrl(lang, page = '') {
  return `/help/${helpLang(lang)}/${page}`
}

// helpUrlForRoute: die Hilfe zur gerade offenen Seite (Route aus parseRoute).
// Die Seite Bereiche (unter Einstellungen) ist bei der Verwaltung beschrieben.
// enabled: die eingeschalteten Bereiche des Kontos; für einen abgeschalteten Bereich führt die
// Hilfe zum Willkommen statt zu dessen Kapitel.
// Eigene Kapitel einzelner Plugins; "linux" ist die ID von FerrumTix.
const pluginChapters = { linux: '17-ferrumtix.html', ferrumfix: '18-downloads.html' }

export function helpUrlForRoute(lang, route, enabled = null) {
  const sec = routeSection(route)
  if (sec && !sectionOn(enabled, sec)) return helpUrl(lang, '01-welcome.html')
  if (route?.view === 'account') return helpUrl(lang, accountChapters[route.page] || accountChapters.appearance)
  if (route?.view === 'module' && route.id === 'areas') return helpUrl(lang, chapters.admin)
  // Plugins: Seiten mit eigenem Kapitel dorthin, die übrigen und die Verwaltung (/m/plugins) zum
  // Kapitel Plugins.
  if (route?.view === 'plugin' && pluginChapters[route.id]) return helpUrl(lang, pluginChapters[route.id])
  if ((route?.view === 'module' && route.id === 'plugins') || route?.view === 'plugin') return helpUrl(lang, chapters.plugins)
  const page = helpChapter(railActive(activeNav(route)))
  const anchor = helpSection(lang, route)
  return helpUrl(lang, page + (anchor ? '#' + anchor : ''))
}

// isHelpKey: F1 ohne Umschalt, STRG, Alt oder Befehlstaste öffnet die Hilfe.
export function isHelpKey(e) {
  return !!e && e.key === 'F1' && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey
}
