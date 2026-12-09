// Rechtsklick oder langes Drücken in einem Eingabefeld behält das Menü des Browsers (Einfügen,
// Rechtschreibung); das Kontextmenü der Zeile erscheint dann nicht.
export function nativeTarget(e) {
  const el = e?.target
  if (!el || typeof el.closest !== 'function') return false
  return !!el.closest('input:not([type=checkbox]):not([type=radio]):not([type=color]), select, textarea, [contenteditable="true"]')
}
