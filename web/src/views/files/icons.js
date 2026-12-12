// Symbol je Dateiart.
import { fileKind } from '../../lib/files.js'

const icons = {
  image: 'image',
  video: 'video',
  audio: 'audio',
  pdf: 'file-text',
  markdown: 'file-text',
  text: 'file-text',
  archive: 'archive',
  book: 'book',
  mail: 'mail',
}

export function iconFor(name) {
  // Reine Diagramme (.drawio) haben kein Vorschaubild; sie zeigen das Symbol des Diagramm-Editors.
  if (String(name ?? '').toLowerCase().endsWith('.drawio')) return 'diagram'
  return icons[fileKind(name)] ?? 'file'
}
