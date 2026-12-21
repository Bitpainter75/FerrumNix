// Welche Einträge das Kontextmenü der Ablage zeigt, als reine Funktion: die einfache Ansicht und
// jede Hälfte der Zwei-Fenster-Ansicht fragen dieselbe Liste, nur mit ihrem eigenen Ort, ihren
// Rechten und ihrer Auswahl. Die Seite (Files.svelte) macht aus den Schlüsseln die Menüeinträge.
//
// c: { multi, isDir, canWrite, canManage, sharesEnabled, pdfOk, isPdf, allPdf, isArchive,
//      isImage (Bild, das der Editor bearbeiten kann), offline, wiki: 'open' | 'mark' | '', kind (Schnellfilter), dual (Hälfte),
//      isAudio (Audiodatei: abspielen und zur Warteschlange; Ordner bekommen das immer),
//      tagEditable (Audiodatei, deren Tags der Server schreiben kann),
//      tabs (Reiter der Werkbank sichtbar: Ordner "In neuem Reiter öffnen"),
//      create (Ordner im Ordnerbaum, in den geschrieben werden darf: darin anlegen und hochladen),
//      root (Einstieg eines Bereichs im Ordnerbaum: nicht umzubenennen, zu verschieben, zu löschen),
//      deploy (Administrator mit Modul deploy: Ordner "Auf Server übertragen"),
//      office (Datei, die der Office-Editor öffnet; auch nur zum Lesen),
//      compare (genau zwei Dateien oder zwei Ordner, auch je einer aus beiden Hälften: Vergleichen),
//      versions (Datei, von der beim Speichern Versionen entstehen: Seite Versionen, lib/versions.js),
//      sections (eingeschaltete Bereiche des Kontos, lib/sections.js; ohne Angabe alle) }
import { sectionOn } from './sections.js'

// keySection: Einträge, die zu einem eigenen Bereich gehören; ist er für das Konto aus, fehlen sie.
const keySection = {
  play: 'music',
  queue: 'music',
  playFolder: 'music',
  queueFolder: 'music',
  musicTags: 'music',
  musicConvert: 'music',
  openWiki: 'wiki',
  markWiki: 'wiki',
  event: 'calendar',
}

export function menuKeys(c) {
  const keys = baseKeys(c)
  if (!Array.isArray(c.sections)) return keys
  return keys.filter((k) => !keySection[k] || sectionOn(c.sections, keySection[k]))
}

// In einem Ordner des Ordnerbaums anlegen und in ihn hochladen.
const createKeys = ['newFolder', 'newNote', 'uploadFiles', 'uploadFolder']

// Der Einstieg eines Bereichs (Meine Dateien, gemeinsamer Bereich, Serverordner).
function rootKeys(c) {
  const out = ['open']
  if (c.tabs) out.push('newTab')
  out.push('downloadZip')
  if (c.create) out.push('-', ...createKeys)
  const rest = []
  if (c.canManage) rest.push('rights')
  if (c.wiki) rest.push(c.wiki === 'open' ? 'openWiki' : 'markWiki')
  if (rest.length) out.push('-', ...rest)
  return out
}

function baseKeys(c) {
  if (c.kind) return ['open', 'download', 'showInFolder', 'details']
  if (c.root) return rootKeys(c)
  const out = []
  if (!c.multi) {
    out.push('open')
    if (c.isDir && c.tabs) out.push('newTab')
    if (c.isDir) out.push('playFolder', 'queueFolder')
    else if (c.isAudio) out.push('play', 'queue')
    // Musik: Tags bearbeiten (nur mit Schreibrecht und schreibbarem Format) und Umwandeln.
    if (c.isDir || c.isAudio) {
      if ((c.canWrite || c.create) && (c.isDir || c.tagEditable)) out.push('musicTags')
      out.push('musicConvert')
    }
    if (c.canWrite && c.editable) out.push('edit')
    if (c.office && !c.isDir) out.push('office')
    out.push(c.isDir ? 'downloadZip' : 'download')
    out.push('-')
    if (c.create) out.push(...createKeys, '-')
    if (c.canWrite) out.push('rename')
  }
  if (c.dual) {
    // In der Zwei-Fenster-Ansicht zuerst die andere Hälfte als Ziel, wie F5 und F6.
    out.push('copyOther')
    if (c.canWrite) out.push('moveOther')
  }
  if (c.canWrite) out.push('move')
  out.push('copy')
  if (c.compare) out.push('compare')
  if (!c.multi && !c.isDir && c.versions) out.push('versions')
  if (!c.multi && c.canManage && c.sharesEnabled) out.push('share')
  if (!c.multi && c.isDir && c.canManage) out.push('rights')
  if (!c.multi && c.isDir && c.wiki) out.push(c.wiki === 'open' ? 'openWiki' : 'markWiki')
  if (!c.multi && c.isDir && c.deploy) out.push('deploy')
  if (!c.multi && c.pdfOk && c.canWrite && !c.isDir && c.isPdf) out.push('pdfEdit')
  if (!c.multi && c.canWrite && !c.isDir && c.isImage) out.push('imageEdit')
  if (c.multi && c.pdfOk && c.canWrite && c.allPdf) out.push('pdfMerge')
  if (!c.multi && !c.isDir && c.canWrite && c.isArchive) out.push('extract')
  if (c.canWrite) out.push('saveZip')
  if (!c.multi && !c.isDir) out.push('event')
  if (!c.multi && c.offline) out.push('offline')
  if (!c.multi) out.push('details')
  if (c.canWrite) out.push('-', 'delete')
  return out
}
