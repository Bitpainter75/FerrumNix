// Rückfragen im Stil von FerrumNix statt der Fenster des Browsers. Aufruf wie gewohnt, nur mit
// await:
//   if (!(await askConfirm(t('...')))) return
//   const name = await askText(t('...'), 'Vorgabe')   // null bei Abbruch
//   const i = await askChoice(titel, frage, ['a', 'b'])   // -1 bei Abbruch
// Angezeigt werden sie von AskHost.svelte, das einmal in App.svelte steht.

let current = $state(null)

export const asking = {
  get current() {
    return current
  },
}

const cancelValue = (c) => (c.kind === 'text' ? null : c.kind === 'choice' ? -1 : false)

function open(request) {
  return new Promise((resolve) => {
    // Eine offene Frage wird als abgebrochen beantwortet, bevor die neue erscheint.
    if (current) current.resolve(cancelValue(current))
    current = { ...request, resolve }
  })
}

// askConfirm: Rückfrage mit Ja und Abbrechen. title, details (weitere Zeilen unter der Frage)
// und cancelLabel sind wahlweise.
export function askConfirm(message, { okLabel = '', danger = false, title = '', details = '', cancelLabel = '' } = {}) {
  return open({ kind: 'confirm', message, okLabel, danger, title, details, cancelLabel })
}

// askChoice: eine Wahl aus einer Liste (die erste ist vorgewählt); Rückgabe die Stelle oder -1
// bei Abbruch.
export function askChoice(title, message, choices, { okLabel = '', cancelLabel = '' } = {}) {
  return open({ kind: 'choice', title, message, choices, okLabel, cancelLabel })
}

// askText: ein Wort oder Satz; code: Feld für einen Code der Authenticator-App. details steht über
// dem Feld.
export function askText(message, initial = '', { password = false, code = false, details = '', okLabel = '' } = {}) {
  return open({ kind: 'text', message, initial, password, code, details, okLabel })
}

// dismissAsk bricht eine offene Frage ab (etwa wenn der Passwort-Tresor sperrt und die Frage einen
// Eintrag nennt).
export function dismissAsk() {
  if (current) answer(cancelValue(current))
}

// answer schließt die Frage mit dem Ergebnis.
export function answer(value) {
  const c = current
  current = null
  c?.resolve(value)
}
