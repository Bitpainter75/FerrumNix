// Laden von foliate-js (web/vendor/foliate-js) als eigener Teil, erst wenn ein Buch geöffnet
// wird, wie lib/cm.js für den Editor. Dazu die Absicherung der Buchseiten.
import { dangerousElements, isDangerousAttribute } from './books.js'

let loaded = null

// loadReader lädt foliate-js einmal. makeBook öffnet eine Datei als Buch (vor dem Anzeigen,
// damit secureBook greift, bevor die erste Seite lädt); Overlayer zeichnet Markierungen.
export function loadReader() {
  if (!loaded) {
    loaded = Promise.all([import('../../vendor/foliate-js/view.js'), import('../../vendor/foliate-js/overlayer.js')]).then(
      ([view, ov]) => ({ makeBook: view.makeBook, Overlayer: ov.Overlayer }),
    )
  }
  return loaded
}

const htmlTypes = ['application/xhtml+xml', 'text/html', 'image/svg+xml']

// sanitizeBookDocument entfernt aus einer Buchseite alles, was Code ausführen oder fremde
// Inhalte einbetten könnte. Ungereinigt geht nie etwas zurück: eine fehlerhafte XHTML-Seite wird
// nachsichtig als HTML gelesen, gereinigt und als XHTML geschrieben; ein fehlerhaftes SVG oder
// ein anderer Fehler ergibt eine leere Seite.
export function sanitizeBookDocument(str, type) {
  if (typeof str !== 'string' || !htmlTypes.includes(type) || typeof DOMParser === 'undefined') return str
  try {
    let doc = new DOMParser().parseFromString(str, type)
    if (doc.querySelector('parsererror')) {
      if (type !== 'application/xhtml+xml') return ''
      doc = new DOMParser().parseFromString(str, 'text/html')
    }
    for (const el of doc.querySelectorAll(dangerousElements.join(','))) el.remove()
    for (const el of doc.querySelectorAll('*')) {
      for (const attr of [...el.attributes]) {
        if (isDangerousAttribute(attr.name, attr.value)) el.removeAttribute(attr.name)
      }
    }
    if (type === 'text/html') return '<!DOCTYPE html>' + doc.documentElement.outerHTML
    return new XMLSerializer().serializeToString(doc)
  } catch {
    return ''
  }
}

// secureBook hängt sich an die Ladeereignisse eines Buchs: Skript-Ressourcen werden gar nicht
// erst geladen, Seiten werden vor dem Anzeigen gereinigt.
export function secureBook(book) {
  const target = book?.transformTarget
  if (!target) return
  target.addEventListener('load', (e) => {
    if (e.detail?.isScript) e.detail.allow = false
  })
  target.addEventListener('data', (e) => {
    const d = e.detail
    const type = d.type
    d.data = Promise.resolve(d.data)
      .then((data) => (typeof data === 'string' ? sanitizeBookDocument(data, type) : data))
      .catch(() => '')
  })
}
