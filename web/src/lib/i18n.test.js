import { describe, it, expect, afterEach, beforeAll } from 'vitest'
import { t, pickLanguage, setLanguage, errorText, _messages, currentLanguage, browserLanguage, languages, loadAllLanguages, loadLanguage } from './i18n.js'

beforeAll(() => loadAllLanguages())

afterEach(() => setLanguage('en'))

describe('i18n', () => {
  it('picks the first known browser language', () => {
    expect(pickLanguage(['xx-XX', 'de-AT', 'en'])).toBe('de')
    expect(pickLanguage(['pt-PT'])).toBe('pt')
    expect(pickLanguage(['pt-BR'])).toBe('pt')
    expect(pickLanguage(['en-GB'])).toBe('en')
    expect(pickLanguage(['nb-NO'])).toBe('nb')
    expect(pickLanguage(['no'])).toBe('nb')
    expect(pickLanguage(['nn-NO'])).toBe('nb')
    expect(pickLanguage(['ru-RU'])).toBe('ru')
    expect(pickLanguage(['xx'])).toBe('en')
    expect(pickLanguage(undefined)).toBe('en')
  })

  it('translates and falls back to English, then to the key', () => {
    setLanguage('de')
    expect(t('login.title')).toBe('Anmelden')
    expect(t('does.not.exist')).toBe('does.not.exist')
    // Unbekannte Sprache oder leer: es gilt die Sprache des Browsers.
    setLanguage('xx')
    expect(currentLanguage()).toBe(browserLanguage())
    setLanguage('')
    expect(currentLanguage()).toBe(browserLanguage())
    setLanguage('en')
    expect(t('login.title')).toBe('Sign in')
  })

  it('prefers exact tags and knows every listed language', () => {
    expect(pickLanguage(['DE-at'])).toBe('de')
    for (const l of languages) {
      expect(pickLanguage([l.code])).toBe(l.code)
      expect(l.name.length).toBeGreaterThan(0)
    }
  })

  it('fills in parameters', () => {
    expect(t('system.every', { n: 60 })).toBe('every 60 min')
  })

  it('turns API errors into sentences', () => {
    expect(errorText({ code: 'invalid_code' })).toBe(_messages.en['error.invalid_code'])
    expect(errorText({ code: 'something_new' })).toBe(_messages.en['error.unknown'])
    expect(errorText(null)).toBe(_messages.en['error.unknown'])
  })

  it('has every English text in every complete language', () => {
    const keys = Object.keys(_messages.en)
    for (const l of languages.filter((x) => x.complete)) {
      const missing = keys.filter((k) => !(k in l.messages))
      expect(missing, `missing in ${l.code}`).toEqual([])
    }
  })

  it('has no stale keys and the same placeholders in every language', () => {
    const ph = (s) => [...String(s).matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort().join()
    for (const l of languages) {
      const stale = Object.keys(l.messages).filter((k) => !(k in _messages.en))
      expect(stale, `stale in ${l.code}`).toEqual([])
      const wrong = Object.keys(l.messages).filter((k) => ph(l.messages[k]) !== ph(_messages.en[k]))
      expect(wrong, `placeholders in ${l.code}`).toEqual([])
      for (const v of Object.values(l.messages)) expect(typeof v).toBe('string')
    }
  })

  it('loads further languages on demand', async () => {
    expect(await loadLanguage('xx')).toBe(null)
    expect(await setLanguage('fr')).toBe(_messages.fr)
    expect(t('login.title')).toBe(_messages.fr['login.title'])
    expect(languages.every((l) => l.messages)).toBe(true)
  })

  it('falls back to English for texts a language does not have yet', () => {
    const partial = languages.find((l) => !l.complete)
    if (!partial) return
    const key = 'login.title'
    const saved = partial.messages[key]
    delete partial.messages[key]
    try {
      setLanguage(partial.code)
      expect(t(key)).toBe(_messages.en[key])
    } finally {
      if (saved !== undefined) partial.messages[key] = saved
      setLanguage('en')
    }
  })
})
