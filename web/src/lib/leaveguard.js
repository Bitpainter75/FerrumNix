// Ungespeicherte Eingaben beim Verlassen: ein Formular oder Editor meldet sich hier an, Router und
// Seiten fragen vor jedem Wechsel nach. So gilt dieselbe Rückfrage für Klicks in der Seite, die
// Navigation und die Zurück-Taste.
//   unsaved()  gibt es ungespeicherte Eingaben
//   ask()      Rückfrage, true heißt verwerfen (darf vorher ein laufendes Speichern abwarten)
//   leave()    schließen; danach ist unsaved() falsch

let guards = []

// registerLeaveGuard meldet an und liefert die Abmeldung.
export function registerLeaveGuard(guard) {
  guards.push(guard)
  return () => {
    guards = guards.filter((g) => g !== guard)
  }
}

export const hasUnsaved = () => guards.some((g) => g.unsaved())

// leaveGuards schließt alles Angemeldete ohne Rückfrage (nur ohne ungespeicherte Eingaben rufen).
export function leaveGuards() {
  for (const g of [...guards].reverse()) g.leave()
}

// mayLeave fragt, soweit nötig, und schließt dann. false: bleiben, nichts wurde geschlossen.
export async function mayLeave() {
  for (const g of [...guards].reverse()) if (g.unsaved() && !(await g.ask())) return false
  leaveGuards()
  return true
}

// holdPop behandelt die Zurück- und Vorwärts-Taste bei ungespeicherten Eingaben: die Adresse der
// offenen Seite kommt sofort wieder in den Verlauf, erst nach dem Verwerfen geht es dorthin, wohin die
// Taste führte. false: nichts offen, der Wechsel läuft weiter. settled wartet, bis die Rückfrage ihren
// eigenen Verlaufseintrag (lib/backlayer.js) zurückgenommen hat.
export function holdPop(history, openPath, settled) {
  if (!hasUnsaved()) {
    leaveGuards()
    return false
  }
  history.pushState(null, '', openPath)
  mayLeave().then((ok) => ok && settled(() => history.back()))
  return true
}
