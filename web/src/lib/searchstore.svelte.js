// Das eine Suchfeld der App, ganz oben in der Bereichsleiste (auf dem Handy in der Schublade).
// Bereiche mit eigener Liste (Mail, Musik, Bücher, Kontakte, Lesezeichen, Beobachten, Lyrion)
// melden sich mit useSectionSearch an: dann sucht das Feld dort und die Treffer erscheinen in der
// Liste des Bereichs. Sonst führt die Ablage die Suche aus: sie beobachtet seq und übernimmt
// query; von anderen Seiten aus führt Enter in die Ablage.
import { untrack } from 'svelte'

export const globalSearch = $state({ query: '', seq: 0, section: null })

// Suchwort für den nächsten Bereich, der sich anmeldet ("Alle anzeigen" der Suche in der
// Übersicht): er übernimmt es und sucht gleich.
let pending = ''

export function searchInSection(q) {
  pending = q
}

// Angemeldete Bereiche als Stapel: der zuletzt angemeldete gilt (Lyrion innerhalb der Musik).
let sections = []

function topSection() {
  globalSearch.section = sections.length ? sections[sections.length - 1] : null
}

// takePendingSearch gibt dieses Suchwort genau einmal heraus.
export function takePendingSearch() {
  const q = pending
  pending = ''
  return q
}

// useSectionSearch meldet einen Bereich an. label: Platzhalter des Feldes (Funktion, damit die
// Sprache stimmt), onquery(q): neue Eingabe, text(): das Suchwort, das im Bereich schon gilt (gemerkt,
// sectionmemory.js). Liefert die Abmeldung (für $effect). Beim Wechsel zeigt das Feld dieses Wort.
export function useSectionSearch(owner, label, onquery, text = () => '') {
  untrack(() => {
    sections = [...sections.filter((x) => x.owner !== owner), { owner, label, onquery, text }]
    const q = takePendingSearch()
    globalSearch.query = q || text()
    topSection()
    if (q) setTimeout(() => onquery(q), 0)
  })
  return () =>
    untrack(() => {
      const top = sections[sections.length - 1]
      sections = sections.filter((x) => x.owner !== owner)
      if (top?.owner === owner) globalSearch.query = sections[sections.length - 1]?.text() || ''
      topSection()
    })
}

// submitSearch setzt das Suchwort und stößt die Suche der Ablage an.
let submitted = null
export function submitSearch(q) {
  globalSearch.query = q
  submitted = q
  globalSearch.seq++
}

// takeSubmittedSearch: das abgeschickte Suchwort, einmal; null, wenn keins wartet. Ein Wort, das auf
// einer anderen Seite nur im Feld stand, sucht in der Ablage also nicht.
export function takeSubmittedSearch() {
  const q = submitted
  submitted = null
  return q
}

// clearSearchField leert das Feld beim Verlassen der Ablage, wenn kein Bereich es übernommen hat.
export function clearSearchField() {
  if (!globalSearch.section) globalSearch.query = ''
}

// setSearchText übernimmt ein Suchwort, das die Ablage selbst gesetzt hat (etwa beim Leeren),
// ohne eine neue Suche anzustoßen.
export function setSearchText(q) {
  globalSearch.query = q
}

// focusSearch setzt den Fokus in das sichtbare Suchfeld (Taste "/"); ein sichtbares Feld mit
// data-search-primary (Suchfeld in der Kopfleiste der Übersicht) geht vor.
export function focusSearch() {
  if (typeof document === 'undefined') return
  const fields = [...document.querySelectorAll('input[data-search-primary]'), ...document.querySelectorAll('input[data-global-search]')]
  for (const el of fields) {
    if (el.offsetParent !== null) {
      el.focus()
      el.select?.()
      return
    }
  }
}
