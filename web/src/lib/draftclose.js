// Schließen des Schreibfensters: erst speichern, dann schließen. Als eigene Funktion, damit die
// Regel ohne Oberfläche prüfbar ist.

// saveBeforeClose speichert, solange etwas ungesichert ist (während des Speicherns kann weiter
// getippt werden). save liefert, ob es gelang. Ergebnis {ok, saved}: ok heißt, das Fenster darf
// zu; saved, dass dafür ein Entwurf gespeichert wurde.
export async function saveBeforeClose({ isDirty, save, rounds = 5 }) {
  let saved = false
  for (let i = 0; i < rounds && isDirty(); i++) {
    if ((await save()) !== true) return { ok: false, saved }
    saved = true
  }
  return { ok: !isDirty(), saved }
}
