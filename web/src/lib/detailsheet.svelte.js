// Detailleiste einer Liste mit Auswahl (Ablage, Dokumente, Bücher). Auf breiten Fenstern steht sie neben
// der Liste, an oder aus wie im Browser gemerkt (key). Bis 1100 px ist sie ein Blatt von unten, das die
// Liste verdeckt: dort öffnet sie nur ein ausdrücklicher Griff (Knopf Details in der Auswahlleiste,
// Kontextmenü), nie das Auswählen, und gemerkt wird das nicht.
import { loadPref, savePref } from './theme.js'

const mq = typeof matchMedia === 'undefined' ? null : matchMedia('(max-width: 1100px)')
const view = $state({ sheet: !!mq?.matches })
mq?.addEventListener?.('change', (e) => (view.sheet = e.matches))

export function createDetails(key, fallback) {
  let side = $state(loadPref(key, fallback))
  let up = $state(false)
  const set = (on) => {
    if (view.sheet) up = on
    else savePref(key, (side = on))
  }
  return {
    get sheet() {
      return view.sheet
    },
    get on() {
      return view.sheet ? up : side
    },
    toggle: () => set(view.sheet ? !up : !side),
    open: () => set(true),
    // picked: jemand hat einen Eintrag gewählt oder abgewählt. Das Blatt geht dabei zu, damit die Liste zu
    // sehen ist; rückt die Auswahl von selbst weiter (nach dem Ablegen), bleibt es offen.
    picked: () => (up = false),
  }
}
