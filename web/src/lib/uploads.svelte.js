// Hochladen aus dem Browser in die Ablage. Liste und Ablauf liegen im Modul, nicht in der Seite
// der Ablage: so läuft das Hochladen beim Wechsel in einen anderen Bereich nicht nur weiter, die
// Statusanzeige (views/files/ProgressCard.svelte, eingehängt in Shell.svelte) zeigt es auch dort.
// Nach jeder fertigen Datei meldet das Fenster-Ereignis uploadedEvent {area, dir}, damit eine
// offene Ablage ihre Liste auffrischt.
import { uploadFile } from './upload.js'
import { errorText } from './i18n.js'

export const uploadedEvent = 'fnx-uploaded'
const parallel = 3
const closeAfterMs = 4000

const isOpen = (u) => u.state === 'running' || u.state === 'queued'

// uploadStatsOf fasst die Liste zusammen; share ist der Anteil nach Bytes.
export function uploadStatsOf(list) {
  let total = 0
  let loaded = 0
  let done = 0
  let failed = 0
  for (const u of list) {
    const size = u.size || 1
    total += size
    loaded += size * (u.state === 'done' ? 1 : u.progress)
    if (u.state === 'done') done++
    if (u.state === 'error') failed++
  }
  return { done, failed, count: list.length, share: total ? loaded / total : 0, active: list.some(isOpen) }
}

let list = $state([])
const stats = $derived(uploadStatsOf(list))
let seq = 0
let closeTimer
let abort = new AbortController()

export const uploads = {
  get list() {
    return list
  },
  get stats() {
    return stats
  },
}

// Geändert wird immer über die beobachtete Liste, nie über das ursprüngliche Objekt, sonst merkt
// Svelte die Änderung nicht.
function patch(id, fields) {
  const it = list.find((u) => u.id === id)
  if (it) Object.assign(it, fields)
}

// startUploads lädt Dateien ({file, name, params}) in einen Ordner, drei gleichzeitig. Das
// Versprechen erfüllt sich, wenn alle durch sind; Fehler stehen am Eintrag der Liste. onfile wird
// nach jeder gelungenen Datei gerufen.
export async function startUploads(target, chosen, onfile) {
  const { area, dir } = target
  const signal = abort.signal
  const jobs = chosen.map((x) => ({ ...x, id: ++seq }))
  list = [...list, ...jobs.map(({ id, name, file }) => ({ id, name, size: file.size || 0, progress: 0, state: 'queued', error: '' }))]
  clearTimeout(closeTimer)
  async function worker() {
    while (jobs.length && !signal.aborted) {
      const { id, file, name, params } = jobs.shift()
      patch(id, { state: 'running' })
      try {
        await uploadFile({ area, dir, name, file, ...params, signal, onProgress: (p) => patch(id, { progress: p }) })
        patch(id, { progress: 1, state: 'done' })
      } catch (err) {
        patch(id, { state: 'error', error: errorText(err) })
        continue
      }
      onfile?.()
      globalThis.window?.dispatchEvent(new CustomEvent(uploadedEvent, { detail: { area, dir } }))
    }
  }
  await Promise.all(Array.from({ length: parallel }, worker))
  // Ohne Fehler und ohne weitere laufende Uploads verschwindet die Liste nach kurzer Zeit.
  if (!signal.aborted && !list.some((u) => isOpen(u) || u.state === 'error')) {
    clearTimeout(closeTimer)
    closeTimer = setTimeout(clearUploads, closeAfterMs)
  }
}

// clearUploads nimmt Fertiges und Gescheitertes aus der Liste.
export function clearUploads() {
  list = list.filter(isOpen)
}

// stopUploads bricht alles ab und leert die Liste (Abmelden: das nächste Konto soll weder Namen
// sehen noch unter seiner Sitzung weiterladen).
export function stopUploads() {
  abort.abort()
  abort = new AbortController()
  clearTimeout(closeTimer)
  list = []
}
