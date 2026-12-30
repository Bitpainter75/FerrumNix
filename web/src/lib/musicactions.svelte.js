// Aktionen für Alben und Titel von überall (Musik-Seite, Warteschlange, Player): Tags bearbeiten,
// Konvertieren und die Tag-Einstellungen. Wie FerrumKix dafür die Wiedergabeliste durch den
// Tag-Bereich bzw. den Konverter ersetzt, öffnen sie eigene Seiten der Musik
// (/music?tab=tags|convert|tagprefs). Eine Auswahl von Titeln liegt hier im Speicher; ein Album
// oder eine Datei der Ablage steht in der Adresse (area, dir bzw. file).
import { navigate } from './router.svelte.js'
import { storageTracks } from './music.js'

// musicTask.tags und musicTask.convert: die Auswahl {items, from} für die nächste Seite; from ist
// die Adresse, zu der "Zurück" führt.
export const musicTask = $state({ tags: null, convert: null })

// Die Seiten gehören zur Musik: ihr Öffnen lässt gemerkte Filter in Ruhe, "Zurück" findet sie wieder.
const keep = { keep: true }
const here = () => (typeof location !== 'undefined' ? location.pathname + location.search : '/music')
const local = storageTracks

function placeQuery(tab, { area, dir = '', path = '' }) {
  const q = new URLSearchParams({ tab, area: String(area) })
  if (path) q.set('file', path)
  else q.set('dir', dir || '')
  return '/music?' + q
}

// openTags öffnet den Tag-Editor für eine Auswahl von Titeln (tracks, auch aus mehreren Alben),
// ein Album (area, dir) oder eine Datei (area, path).
export function openTags({ area, dir = '', path = '', tracks = null }) {
  const from = here()
  if (tracks) {
    const list = local(tracks)
    if (!list.length) return
    musicTask.tags = { items: list, from }
    navigate('/music?tab=tags', keep)
    return
  }
  if (!area) return
  musicTask.tags = { items: null, from }
  navigate(placeQuery('tags', { area, dir, path }), keep)
}

// openConvert öffnet den Konverter für Titel (items) oder ein Album bzw. eine Datei.
export function openConvert({ area, dir = '', path = '', items = null }) {
  const from = here()
  if (items) {
    const list = local(items)
    if (!list.length) return
    musicTask.convert = { items: list, from }
    navigate('/music?tab=convert', keep)
    return
  }
  if (!area) return
  musicTask.convert = { items: null, from }
  navigate(placeQuery('convert', { area, dir, path }), keep)
}

// openTagPrefs öffnet die Seite Tag-Einstellungen.
export function openTagPrefs() {
  navigate('/music?tab=tagprefs', keep)
}

// taskBack führt von Tag-Editor oder Konverter dorthin zurück, wo sie geöffnet wurden.
export function taskBack(kind) {
  const from = musicTask[kind]?.from
  navigate(from && !from.includes('tab=' + kind) ? from : '/music', { ...keep, back: true })
}

// musicChanged sagt offenen Seiten, dass sich Dateien geändert haben (nach dem Schreiben).
export function musicChanged(detail = {}) {
  if (typeof window !== 'undefined') window.dispatchEvent(new CustomEvent('fnx-music-changed', { detail }))
}
