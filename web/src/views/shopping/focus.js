// focusFirst setzt den Fokus in ein Feld eines eben geöffneten Dialogs. autofocus allein wirkt nicht, solange
// der Fokus noch auf dem Knopf steht, der ihn geöffnet hat.
export function focusFirst(node, on = true) {
  if (!on) return
  const timer = setTimeout(() => node.focus())
  return { destroy: () => clearTimeout(timer) }
}
