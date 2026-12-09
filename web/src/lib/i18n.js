// Texte der Oberfläche. Englisch ist die Grundsprache, wie bei FerrumPix und FerrumKix; fehlt
// ein Text in einer Sprache, gilt der englische, fehlt er ganz, erscheint der Schlüssel.
//
// Eine neue Sprache: Datei unter locales/ anlegen (alle Schlüssel aus en.js, der Test prüft das)
// und hier in "languages" eintragen. Mehr ist nicht zu tun; die Auswahl im Kontomenü und die
// Erkennung der Browsersprache nehmen sie von selbst auf.
import en from './locales/en.js'
import de from './locales/de.js'
import nl from './locales/nl.js'
import { langState } from './lang.svelte.js'

// Verfügbare Sprachen mit ihrem Namen in der eigenen Sprache, in der Reihenfolge der Auswahl.
export const languages = [
  { code: 'en', name: 'English', messages: en },
  { code: 'de', name: 'Deutsch', messages: de },
  { code: 'nl', name: 'Nederlands', messages: nl },
]

const byCode = Object.fromEntries(languages.map((l) => [l.code, l.messages]))

// pickLanguage wählt aus den Sprachen des Browsers die erste, die es gibt. Genaue Kennungen
// ("zh-CN") gehen vor der Grundsprache ("zh").
export function pickLanguage(preferred) {
  for (const tag of preferred || []) {
    const t = String(tag)
    const exact = languages.find((l) => l.code.toLowerCase() === t.toLowerCase())
    if (exact) return exact.code
    const base = t.toLowerCase().split('-')[0]
    if (byCode[base]) return base
  }
  return 'en'
}

export function browserLanguage() {
  return pickLanguage(typeof navigator === 'undefined' ? [] : navigator.languages)
}

// setLanguage schaltet um; "" oder eine unbekannte Sprache heißt: Sprache des Browsers.
export function setLanguage(code) {
  const lang = code && byCode[code] ? code : browserLanguage()
  langState.current = lang
  if (typeof document !== 'undefined') document.documentElement.lang = lang
}

export function currentLanguage() {
  return langState.current
}

export function t(key, params) {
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

// Für Tests: alle Texte je Sprache.
export const _messages = byCode

setLanguage('')
