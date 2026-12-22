// Schließen des Schreibfensters: erst laufendes Hochladen abwarten und speichern, dann schließen. Als
// eigene Funktionen, damit die Regel ohne Oberfläche prüfbar ist.

// saveBeforeClose speichert, solange etwas ungesichert ist (während des Speicherns kann weiter
// getippt werden). save liefert, ob es gelang. uploads (createUploads) sind die laufenden Anhänge:
// ohne sie fehlten sie im Entwurf. Ergebnis {ok, saved}: ok heißt, das Fenster darf zu; saved, dass
// dafür ein Entwurf gespeichert wurde.
export async function saveBeforeClose({ isDirty, save, uploads = null, rounds = 5 }) {
  let saved = false
  for (let i = 0; i < rounds && (uploads?.active || isDirty()); i++) {
    if (uploads?.active && !(await uploads.settled())) return { ok: false, saved }
    if (!isDirty()) continue
    if ((await save()) !== true) return { ok: false, saved }
    saved = true
  }
  return { ok: !uploads?.active && !isDirty(), saved }
}

// createUploads führt Buch über das laufende Hochladen. add nimmt ein Versprechen, das true (fertig
// oder vom Nutzer weggenommen) oder false (gescheitert) ergibt.
export function createUploads() {
  const running = new Set()
  const waiting = new Set()
  let failed = false

  function finish(ok) {
    for (const done of [...waiting]) done(ok)
    waiting.clear()
  }

  return {
    get active() {
      return running.size > 0
    },
    add(promise) {
      if (!running.size) failed = false
      running.add(promise)
      const end = (ok) => {
        running.delete(promise)
        if (!ok) failed = true
        if (!running.size) finish(!failed)
      }
      promise.then(end, () => end(false))
      return promise
    },
    // settled wartet auf alle; false, wenn eines scheiterte oder das Warten abgebrochen wurde.
    settled: () => (running.size ? new Promise((done) => waiting.add(done)) : Promise.resolve(true)),
    // cancelWait beendet nur das Warten, das Hochladen läuft weiter.
    cancelWait: () => finish(false),
  }
}
