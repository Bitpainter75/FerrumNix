// Ungespeicherte Änderungen eines Editors, der die Datei nur auf Anfrage herausgibt: während des
// Hochladens kann weitergeschrieben werden, und beim Herausgeben meldet der Editor seine letzten
// Änderungen selbst noch einmal. Gespeichert ist deshalb genau, was bis zum herausgegebenen Stand
// gemeldet war (mark), nicht alles bis zum Ende des Hochladens.
export function createSaveState() {
  let changes = 0
  let saved = 0
  return {
    change: () => void changes++,
    mark: () => changes,
    saved: (mark) => (saved = Math.max(saved, mark)),
    reset: () => (saved = changes),
    get dirty() {
      return changes > saved
    },
  }
}
