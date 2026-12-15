// Ablegen aus dem Eingang, gemeinsam für die Eingangskarte und die Detailleiste (ohne Oberfläche).

// inboxDraft: Startwerte der Eingangskarte. Was am Dokument gesetzt ist, sonst der Vorschlag.
// storage ist 'auto' (am Dokument, aus Regel, Korrespondent, Typ oder Schlagwort) oder eine Nummer.
export function inboxDraft(doc) {
  const s = doc.suggestion || {}
  return {
    title: doc.title || s.title || '',
    correspondentId: doc.correspondentId || s.correspondentId || 0,
    docTypeId: doc.docTypeId || s.docTypeId || 0,
    date: doc.date || s.date || '',
    tagIds: doc.tagIds?.length ? doc.tagIds : s.tagIds || [],
    storage: doc.storagePathId || s.storagePathId || 'auto',
  }
}

// filingBody baut die Anfrage zum Ablegen (fileDoc).
export function filingBody(doc, draft) {
  const { title, correspondentId, docTypeId, date, tagIds, storage, note } = draft
  return {
    area: doc.areaId,
    path: doc.path,
    title,
    correspondentId,
    docTypeId,
    date,
    tagIds,
    note,
    storagePathId: storage === 'auto' ? undefined : Number(storage),
  }
}

// openTagSuggestion: vorgeschlagene Schlagworte, die am Dokument noch fehlen. auto: sie werden
// beim Ablegen ohne weiteres Zutun gesetzt, wie auf der Karte nur, solange keins gesetzt ist.
// skipped: der Vorschlag wurde verworfen.
export function openTagSuggestion(doc, skipped = false) {
  const has = doc?.tagIds || []
  const ids = skipped || doc?.status !== 'inbox' ? [] : (doc.suggestion?.tagIds || []).filter((id) => !has.includes(id))
  return { ids, auto: ids.length > 0 && has.length === 0 }
}

// filingDraft: Angaben zum Ablegen aus der Detailleiste. Dort ist jede Angabe schon gespeichert,
// es gilt also, was dasteht; nur Schlagworte können noch Vorschlag sein.
export function filingDraft(doc, skipped = false) {
  const sug = openTagSuggestion(doc, skipped)
  return {
    title: doc.title || '',
    correspondentId: doc.correspondentId || 0,
    docTypeId: doc.docTypeId || 0,
    date: doc.date || '',
    tagIds: sug.auto ? sug.ids : doc.tagIds || [],
    storage: doc.storagePathId || 'auto',
  }
}

// nextInInbox: welches Dokument nach dem Ablegen von id an der Reihe ist: das nächste im Eingang,
// am Ende der Liste das davor, sonst keins.
export function nextInInbox(list, id) {
  const i = (list || []).findIndex((d) => d.id === id)
  if (i < 0) return null
  const waits = (d) => d.id && d.status === 'inbox'
  return list.slice(i + 1).find(waits) || list.slice(0, i).reverse().find(waits) || null
}
