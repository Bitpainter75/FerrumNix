// Texte der Oberfläche. Englisch ist die Grundsprache, wie bei FerrumPix und FerrumKix; fehlt
// ein Text in einer Sprache, gilt der englische, fehlt er ganz, erscheint der Schlüssel.
//
// Englisch und Deutsch sind vollständig (complete, der Test prüft jeden Schlüssel) und fest
// eingebunden. Weitere Sprachen dürfen nachhinken: fehlende Texte erscheinen englisch,
// `npm run i18n:missing` listet sie. Für alle gilt: keine Schlüssel, die es in en.js nicht gibt,
// und dieselben Platzhalter. Sie werden erst geladen, wenn sie gebraucht werden (je Sprache rund
// 230 KB); bis dahin zeigt t() Englisch, danach zeichnet langState.loaded alles neu.
//
// Eine neue Sprache: Datei unter locales/ anlegen und hier in "languages" mit load eintragen,
// dazu die Kennung in DefaultLanguage (internal/settings/schema.go). Die Auswahl im Kontomenü und
// die Erkennung der Browsersprache nehmen sie von selbst auf.
import en from './locales/en.js'
import de from './locales/de.js'
import { langState } from './lang.svelte.js'

// Verfügbare Sprachen mit ihrem Namen in der eigenen Sprache, in der Reihenfolge der Auswahl.
export const languages = [
  { code: 'en', name: 'English', messages: en, complete: true },
  { code: 'de', name: 'Deutsch', messages: de, complete: true },
  { code: 'nl', name: 'Nederlands', load: () => import('./locales/nl.js') },
  { code: 'fr', name: 'Français', load: () => import('./locales/fr.js') },
  { code: 'es', name: 'Español', load: () => import('./locales/es.js') },
  { code: 'it', name: 'Italiano', load: () => import('./locales/it.js') },
  { code: 'pt', name: 'Português', load: () => import('./locales/pt.js') },
  { code: 'pl', name: 'Polski', load: () => import('./locales/pl.js') },
  { code: 'da', name: 'Dansk', load: () => import('./locales/da.js') },
  { code: 'sv', name: 'Svenska', load: () => import('./locales/sv.js') },
  { code: 'cs', name: 'Čeština', load: () => import('./locales/cs.js') },
  { code: 'fi', name: 'Suomi', load: () => import('./locales/fi.js') },
  { code: 'nb', name: 'Norsk bokmål', load: () => import('./locales/nb.js') },
  { code: 'tr', name: 'Türkçe', load: () => import('./locales/tr.js') },
  { code: 'id', name: 'Bahasa Indonesia', load: () => import('./locales/id.js') },
  { code: 'ru', name: 'Русский', load: () => import('./locales/ru.js') },
]

// Kennungen, die Browser für dieselbe Sprache senden (Norwegisch als "no", "nb" oder "nn").
const aliases = { no: 'nb', nn: 'nb', in: 'id' }

const known = new Set(languages.map((l) => l.code))
// byCode: die schon geladenen Texte je Sprache.
const byCode = Object.fromEntries(languages.filter((l) => l.messages).map((l) => [l.code, l.messages]))
const loading = {}

// loadLanguage lädt die Texte einer Sprache (einmal) und liefert sie; unbekannte ergeben null.
export function loadLanguage(code) {
  if (byCode[code]) return Promise.resolve(byCode[code])
  const l = languages.find((x) => x.code === code)
  if (!l?.load) return Promise.resolve(null)
  loading[code] ??= l
    .load()
    .then((m) => {
      byCode[code] = m.default
      l.messages = m.default
      langState.loaded++
      return m.default
    })
    .catch(() => {
      delete loading[code]
      return null
    })
  return loading[code]
}

// pickLanguage wählt aus den Sprachen des Browsers die erste, die es gibt. Genaue Kennungen
// ("zh-CN") gehen vor der Grundsprache ("zh").
export function pickLanguage(preferred) {
  for (const tag of preferred || []) {
    const t = String(tag)
    const exact = languages.find((l) => l.code.toLowerCase() === t.toLowerCase())
    if (exact) return exact.code
    let base = t.toLowerCase().split('-')[0]
    base = aliases[base] || base
    if (known.has(base)) return base
  }
  return 'en'
}

export function browserLanguage() {
  return pickLanguage(typeof navigator === 'undefined' ? [] : navigator.languages)
}

// setLanguage schaltet um; "" oder eine unbekannte Sprache heißt: Sprache des Browsers.
// Die Sprache gilt sofort; noch nicht geladene Texte erscheinen bis zum Laden englisch. Das
// Versprechen erfüllt sich, sobald die Texte da sind.
export function setLanguage(code) {
  const lang = code && known.has(code) ? code : browserLanguage()
  langState.current = lang
  if (typeof document !== 'undefined') document.documentElement.lang = lang
  return loadLanguage(lang)
}

export function currentLanguage() {
  return langState.current
}

export function t(key, params) {
  void langState.loaded
  let s = byCode[langState.current]?.[key] ?? en[key] ?? key
  if (params) {
    for (const [k, v] of Object.entries(params)) s = s.replaceAll(`{${k}}`, String(v))
  }
  return s
}

// errorText macht aus einem Fehler der API einen lesbaren Satz.
export function errorText(err) {
  const key = 'error.' + (err && err.code)
  return en[key] ? t(key) : t('error.unknown')
}

// Für Tests: die geladenen Texte je Sprache (loadAllLanguages lädt alle).
export const _messages = byCode
export function loadAllLanguages() {
  return Promise.all(languages.map((l) => loadLanguage(l.code)))
}

setLanguage('')
