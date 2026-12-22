// Abläufe der rechten Hälfte, wenn sie eine Verbindung zeigt (Files.svelte ruft sie auf):
// Herunterladen in die Ablage und Hochladen auf den Server mit Konfliktdialog, dazu Umbenennen,
// neuer Ordner, Löschen und Verschieben auf dem Server. Übertragungen, Löschen und Verschieben
// laufen im Hintergrund auf dem Server; ihren Stand zeigt die gemeinsame Statusanzeige
// (progress.svelte.js, views/files/ProgressCard.svelte), samt Fehlern.
import { findConflicts, resolveConflicts } from './conflicts.js'
import { askConflict } from './conflicts.svelte.js'
import { askConfirm, askText } from './ask.svelte.js'
import { t } from './i18n.js'
import { trackTransfer } from './progress.svelte.js'
import {
  startTransfer,
  remoteConflicts,
  remoteMkdir,
  remoteRename,
  remoteDelete,
  remoteMove,
  conflictItemsDownload,
  conflictItemsUpload,
  downloadResolutions,
  withIncoming,
  validRemoteName,
  remoteErrorText,
} from './remote.js'

// run startet eine Übertragung; done(job) läuft nach dem Ende (Listen neu laden).
async function run(ref, body, done) {
  const res = await startTransfer(ref, body)
  trackTransfer(res.id).then((job) => done?.(job))
}

// download holt Einträge des Servers in den Ordner dir des Bereichs area. Belegte Namen klärt
// der Konfliktdialog (Prüfung über die Ablage, also mit deren Rechten).
export async function download(ref, items, area, dir, move, done) {
  const conflicts = await findConflicts(area, dir, conflictItemsDownload(items))
  let resolutions = {}
  if (conflicts.length) {
    const res = await resolveConflicts(conflicts, (c, i, n) => askConflict(c, i, n))
    if (!res) return false
    resolutions = downloadResolutions(res, items)
  }
  await run(ref, { direction: 'download', move, paths: items.map((i) => i.path), area, localDir: dir, resolutions }, done)
  return true
}

// upload schreibt Einträge der Ablage in den Ordner remoteDir des Servers; belegte Namen prüft
// der Server vorher.
export async function upload(ref, area, items, remoteDir, move, done) {
  const found = await remoteConflicts(ref, remoteDir, conflictItemsUpload(items))
  const conflicts = withIncoming(found?.conflicts || [], area)
  let resolutions = {}
  if (conflicts.length) {
    const res = await resolveConflicts(conflicts, (c, i, n) => askConflict(c, i, n))
    if (!res) return false
    resolutions = res
  }
  await run(ref, { direction: 'upload', move, paths: items.map((i) => i.path), area, remoteDir, resolutions }, done)
  return true
}

// rename fragt nach dem neuen Namen; true, wenn umbenannt wurde.
export async function rename(ref, it) {
  const name = await askText(t('files.rename'), it.name)
  if (!name?.trim() || name.trim() === it.name) return false
  if (!validRemoteName(name.trim())) throw Object.assign(new Error('invalid_name'), { code: 'invalid_name' })
  await remoteRename(ref, it.path, name.trim())
  return true
}

export async function mkdir(ref, dir) {
  const name = await askText(t('files.newFolder'), '')
  if (!name?.trim()) return false
  if (!validRemoteName(name.trim())) throw Object.assign(new Error('invalid_name'), { code: 'invalid_name' })
  await remoteMkdir(ref, dir, name.trim())
  return true
}

// remove löscht nach Rückfrage im Hintergrund; auf dem Server gibt es keinen Papierkorb. Das
// Versprechen erfüllt sich mit dem Ende ('' , Fehler zeigt die Statusanzeige; null bei Abbruch
// der Rückfrage). server ist der Name der Verbindung für die Rückfrage.
export async function remove(ref, items, server) {
  const msg = items.length === 1 ? t('remote.deleteOne', { name: items[0].name, server }) : t('remote.deleteMany', { n: items.length, server })
  if (!(await askConfirm(msg, { danger: true, okLabel: t('files.delete') }))) return null
  const res = await remoteDelete(
    ref,
    items.map((i) => i.path),
  )
  await trackTransfer(res.id)
  return ''
}

// moveWithin verschiebt Einträge in einen Ordner desselben Servers (Ziehen in der Hälfte), im
// Hintergrund wie Löschen.
export async function moveWithin(ref, paths, to) {
  const res = await remoteMove(ref, paths, to)
  await trackTransfer(res.id)
  return ''
}

export { remoteErrorText }
