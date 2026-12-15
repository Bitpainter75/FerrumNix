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

// nextInInbox: welches Dokument nach dem Ablegen an der Reihe ist: das nächste im Eingang hinter
// dem (letzten) abgelegten, am Ende der Liste das davor, sonst keins. gone: eine Nummer oder mehrere.
export function nextInInbox(list, gone) {
  const ids = new Set([gone].flat())
  const i = (list || []).findLastIndex((d) => ids.has(d.id))
  if (i < 0) return null
  const waits = (d) => d.id && d.status === 'inbox' && !ids.has(d.id)
  return list.slice(i + 1).find(waits) || list.slice(0, i).reverse().find(waits) || null
}

// bulkFilingFields: Angaben für "file" der Massenbearbeitung und ihre Vorschau, gleich für
// Detailleiste und Dialog. skipped: Dokumente, deren vorgeschlagene Schlagworte verworfen sind.
export function bulkFilingFields(docs, skipped = new Set(), { storagePathId = 0, useSuggestion = true } = {}) {
  return { useSuggestion, storagePathId: Number(storagePathId) || 0, skipSuggested: docs.filter((d) => skipped.has(d.id)).map((d) => d.id) }
}

// mergePlans fügt die Vorschauen mehrerer Anfragen zusammen: gleiche Zielordner zählen zusammen,
// die häufigsten stehen vorn.
export function mergePlans(plans) {
  const out = { ready: 0, filed: 0, targets: [], skipped: [] }
  const at = new Map()
  for (const p of plans) {
    out.ready += p.ready
    out.filed += p.filed
    out.skipped.push(...p.skipped)
    for (const x of p.targets) {
      const key = x.areaId + ':' + x.dir
      if (at.has(key)) at.get(key).count += x.count
      else {
        at.set(key, { ...x })
        out.targets.push(at.get(key))
      }
    }
  }
  out.targets.sort((a, b) => b.count - a.count)
  return out
}

// skipReasons fasst zusammen, was nicht abgelegt wird: je Grund die Zahl und die ersten Titel.
// Fehlende Rechte am Dokument und am Ziel sind für den Benutzer dasselbe.
const sameReason = { refile_forbidden: 'forbidden' }
export function skipReasons(skipped, titleOf, max = 3) {
  const by = new Map()
  for (const s of skipped || []) {
    const code = sameReason[s.error] || s.error
    if (!by.has(code)) by.set(code, { code, count: 0, titles: [], more: false })
    const r = by.get(code)
    r.count++
    const title = titleOf(s.id)
    if (title && r.titles.length < max) r.titles.push(title)
    else if (title) r.more = true
  }
  return [...by.values()].sort((a, b) => b.count - a.count)
}

// skipText schreibt die Gründe als Text ("Dublette (2): A, B"); t ist die Übersetzung.
export const ownReasons = ['duplicate_doc', 'storage_path_required', 'forbidden']
export function skipText(r, t) {
  const label = ownReasons.includes(r.code) ? t('docbulk.reason.' + r.code) : t('error.' + r.code)
  return `${label} (${r.count})` + (r.titles.length ? ': ' + r.titles.join(', ') + (r.more ? ', ...' : '') : '')
}
