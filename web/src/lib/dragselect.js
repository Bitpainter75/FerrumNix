// Auswahl und Ziehen mit der Maus: Schon wenige Pixel Bewegung zwischen Drücken und Loslassen machen aus
// einem Strg+Klick für den Browser ein Ziehen, und der Klick kommt nie an. Mit gehaltener Taste gilt der
// Eintrag deshalb beim Beginn des Ziehens als dazugewählt, statt die bisherige Auswahl zu ersetzen.

// keepsSelection: Strg, Befehl oder Umschalt gehalten, die bisherige Auswahl soll also bleiben.
export const keepsSelection = (e) => !!(e && (e.ctrlKey || e.metaKey || e.shiftKey))

// dragSelection ist die Auswahl zu Beginn des Ziehens von key: unverändert (dasselbe Set), wenn der
// Eintrag schon gewählt ist; mit gehaltener Taste ergänzt; sonst null (nur dieser Eintrag).
export function dragSelection(e, selected, key) {
  if (selected.has(key)) return selected
  return keepsSelection(e) ? new Set([...selected, key]) : null
}
