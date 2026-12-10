// Dokumente aus der Sicht Dokumente auf einen Korrespondenten, ein Schlagwort oder einen
// Dokumententyp in der linken Leiste ziehen. Der Browser gibt die Daten erst beim Ablegen heraus,
// deshalb merkt sich die Seite hier, dass Dokumente gezogen werden (für Hervorhebung und
// dragover); die Zuweisung selbst macht die Sicht Dokumente über ihren Handler (Massenbearbeitung
// der Auswahl).

export const DOC_DRAG_TYPE = 'application/x-ferrumnix-docs'

export const docDrag = $state({ active: false })

let handler = null

export function startDocDrag(e, ids) {
  docDrag.active = true
  e.dataTransfer.effectAllowed = 'link'
  e.dataTransfer.setData(DOC_DRAG_TYPE, JSON.stringify(ids))
}

export function endDocDrag() {
  docDrag.active = false
}

// isDocDrag: wird gerade eine Auswahl von Dokumenten gezogen (nicht Dateien aus dem System)?
export function isDocDrag(e) {
  return docDrag.active && !!e.dataTransfer?.types?.includes(DOC_DRAG_TYPE)
}

// setDocDropHandler meldet die Sicht Dokumente an (fn(art, id), art correspondent, tag oder type);
// zurück kommt das Abmelden.
export function setDocDropHandler(fn) {
  handler = fn
  return () => {
    if (handler === fn) handler = null
  }
}

// docDropAction übersetzt das Ziel in die Massenbearbeitung.
export function docDropAction(kind, id) {
  if (kind === 'correspondent') return { action: 'setCorrespondent', fields: { correspondentId: id } }
  if (kind === 'tag') return { action: 'addTags', fields: { tagIds: [id] } }
  if (kind === 'type') return { action: 'setDocType', fields: { docTypeId: id } }
  return null
}

export function dropDocs(kind, id) {
  docDrag.active = false
  handler?.(kind, id)
}
