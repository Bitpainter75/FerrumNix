// Tastaturwahl in Auswahlfeldern mit Anlegen (Korrespondent, Schlagworte): Enter nimmt immer den
// hervorgehobenen Eintrag, nie stillschweigend einen Teiltreffer statt eines neuen Namens.

// Vorauswahl: ein genauer Treffer, sonst der erste Teiltreffer, sonst der erste Eintrag (Anlegen).
export function initialActive(opts, query) {
  const q = (query || '').trim().toLowerCase()
  if (!opts.length) return -1
  const exact = opts.findIndex((o) => o.name != null && o.name.toLowerCase() === q)
  return exact >= 0 ? exact : 0
}

// Pfeiltasten: zyklisch durch die Einträge.
export function stepActive(active, count, dir) {
  if (count <= 0) return -1
  if (active < 0) return dir > 0 ? 0 : count - 1
  return (active + dir + count) % count
}
