// Kürzel-Abzeichen der dichten Liste (Gestaltung "Werkbank"): statt eines Symbols vorn ein
// kurzes Kürzel aus der Endung, eingefärbt nach Art. Reine Funktion, damit sie testbar ist.
import { fileKind } from './files.js'

// Art der Datei (lib/files.js) zur Farbe des Abzeichens.
const tones = {
  pdf: 'doc',
  text: 'doc',
  book: 'doc',
  mail: 'doc',
  markdown: 'note',
  image: 'image',
  audio: 'audio',
  video: 'video',
  archive: 'archive',
}

// badgeFor liefert { label, tone } für einen Eintrag { name, isDir }. label: "DIR" für Ordner,
// sonst die Endung in Großbuchstaben (höchstens 4 Zeichen), ohne Endung "FILE". tone: dir, doc,
// note, image, audio, video, archive oder other.
export function badgeFor(item) {
  if (!item) return { label: 'FILE', tone: 'other' }
  if (item.isDir) return { label: 'DIR', tone: 'dir' }
  const name = String(item.name ?? '')
  const i = name.lastIndexOf('.')
  const ext = i > 0 ? name.slice(i + 1).replace(/[^\p{L}\p{N}]/gu, '') : ''
  if (!ext) return { label: 'FILE', tone: 'other' }
  return { label: ext.slice(0, 4).toUpperCase(), tone: tones[fileKind(name)] ?? 'other' }
}
