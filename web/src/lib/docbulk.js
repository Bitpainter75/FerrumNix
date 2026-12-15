import { openTagSuggestion } from './inboxfiling.js'

// Angaben einer Auswahl von Dokumenten (Massenbearbeitung): was bei allen gleich ist, was
// verschieden und wie oft jedes Schlagwort vorkommt. Gesetztes und im Eingang nur
// Vorgeschlagenes bleiben getrennt. Reine Funktionen, für sich testbar.

// tally zählt Werte, häufigste zuerst.
function tally(values) {
  const m = new Map()
  for (const v of values) m.set(v, (m.get(v) || 0) + 1)
  return [...m].map(([id, count]) => ({ id, count })).sort((a, b) => b.count - a.count)
}

// fieldState: value gilt bei allen, wenn same; counts nennt jeden Wert samt leerem (0 bzw. '');
// suggested die Vorschläge der Dokumente im Eingang, bei denen nichts gesetzt ist.
export function fieldState(docs, key, empty = 0) {
  const counts = tally(docs.map((d) => d[key] || empty))
  const open = docs.filter((d) => !d[key] && d.status === 'inbox' && d.suggestion?.[key])
  return {
    same: counts.length <= 1,
    value: counts.length === 1 ? counts[0].id : empty,
    counts,
    suggested: tally(open.map((d) => d.suggestion[key])),
  }
}

// tagState: gesetzte Schlagworte mit Zahl, dazu die vorgeschlagenen der Dokumente im Eingang, die
// noch keine gesetzten haben (nur dort gelten sie beim Ablegen) und deren Vorschlag niemand
// verworfen hat (skipped: Menge der Nummern). open: diese Dokumente.
export function tagState(docs, skipped = new Set()) {
  const open = docs.filter((d) => openTagSuggestion(d, skipped.has(d.id)).auto)
  return {
    set: tally(docs.flatMap((d) => [...new Set(d.tagIds || [])])),
    suggested: tally(open.flatMap((d) => [...new Set(d.suggestion.tagIds)])),
    open: open.map((d) => d.id),
  }
}

// emptied: Dokumente im Eingang, denen diese Änderung das letzte Schlagwort nimmt. Ihr Vorschlag
// soll danach nicht wieder von selbst gelten.
export function emptied(docs, remove) {
  return docs.filter((d) => d.status === 'inbox' && d.tagIds?.length && d.tagIds.every((id) => remove.includes(id))).map((d) => d.id)
}

export function bulkSummary(docs, skipped) {
  return {
    count: docs.length,
    readonly: docs.filter((d) => (d.level || 0) < 2).length,
    tags: tagState(docs, skipped),
    correspondent: fieldState(docs, 'correspondentId'),
    docType: fieldState(docs, 'docTypeId'),
    date: fieldState(docs, 'date', ''),
    storagePath: fieldState(docs, 'storagePathId'),
  }
}

// countList: "Stadtwerke (3), ohne (2)"; mehr als max Werte kürzt es mit "...".
export function countList(counts, nameOf, max = 5) {
  const parts = counts.slice(0, max).map((c) => `${nameOf(c.id)} (${c.count})`)
  return parts.join(', ') + (counts.length > max ? ', ...' : '')
}

// Kästchen je Schlagwort: all, some oder none. Ein Klick schaltet zwischen allen und keinem; ein
// gemischtes kommt beim dritten Klick auf seinen Ausgangsstand zurück.
export function nextChoice(before, now) {
  if (now === 'all') return 'none'
  if (now === 'none' && before === 'some') return 'some'
  return 'all'
}

// tagChanges: nur, was sich gegenüber vorher geändert hat.
export function tagChanges(before, choice) {
  const add = []
  const remove = []
  for (const id of Object.keys(choice)) {
    const was = before[id] || 'none'
    if (choice[id] === was) continue
    if (choice[id] === 'all') add.push(Number(id))
    else if (choice[id] === 'none') remove.push(Number(id))
  }
  return { add, remove }
}
