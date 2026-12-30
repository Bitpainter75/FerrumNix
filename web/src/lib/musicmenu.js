// Kontextmenüs für Alben und Titel der Musik (Rechtsklick, langes Drücken). Oben stehen die
// Einträge von FerrumKix in dessen Reihenfolge und Wortlaut (Titel: Abspielen, Konvertieren...,
// Tags bearbeiten...; Album: Album abspielen, Album konvertieren..., Tags bearbeiten..., Auf- oder
// zuklappen), "Aus Liste entfernen" wie dort nach einem Trenner ganz unten. Dazwischen, durch
// einen Trenner abgesetzt, was es nur in FerrumNix gibt (Zufall, Warteschlange,
// Wiedergabeliste, Album öffnen, Ordner, Cover speichern unter). Objekte für
// files/ContextMenu.svelte.
import { t } from './i18n.js'
import { playList, playLoaded, enqueue } from './player.svelte.js'
import { openTags, openConvert } from './musicactions.svelte.js'
import { navigate } from './router.svelte.js'
import { routeFor } from './files.js'
import { showInFolder } from './reveal.js'
import { isTagEditable, storageTracks } from './music.js'
import { coverOriginalUrl } from './musickix.js'

// Nur Titel der Ablage lassen sich konvertieren, taggen oder im Ordner zeigen; Lyrion-Titel
// (source 'lyrion', ohne Bereich und Pfad) nie, auch nicht in einer gemischten Auswahl.
//
// trackMenuItems: Menü für einen Titel oder eine Auswahl. extra: play (statt alles abspielen),
// inQueue (kein "Zur Warteschlange"), addToList, remove (mit removeLabel), album (Album öffnen).
export function trackMenuItems(list, extra = {}) {
  const local = storageTracks(list)
  const editable = local.filter((x) => isTagEditable(x.path || x.name))
  const items = [{ icon: 'play', label: t('music.menu.play'), action: extra.play || (() => playList(list.map((x) => ({ ...x, enabled: true })), 0)) }]
  if (local.length) items.push({ icon: 'convert', label: t('music.menu.convert'), action: () => openConvert({ items: local }) })
  if (editable.length) items.push({ icon: 'tag', label: t('music.menu.tags'), action: () => openTags({ tracks: editable }) })
  const more = []
  if (!extra.inQueue) more.push({ icon: 'queue-music', label: t('music.addQueue'), action: () => enqueue(list) })
  if (extra.addToList && local.length) more.push({ icon: 'plus', label: t('music.addList'), action: () => extra.addToList(local) })
  if (extra.album) more.push({ icon: 'disc', label: t('music.menu.openAlbum'), action: extra.album })
  if (local.length === 1) more.push({ icon: 'folder', label: t('files.showInFolder'), action: () => showInFolder(local[0].area, local[0].path) })
  if (more.length) items.push({ divider: true }, ...more)
  if (extra.remove) items.push({ divider: true }, { icon: 'close', label: extra.removeLabel || t('music.menu.remove'), danger: true, action: extra.remove })
  return items
}

// playAllItems: "Abspielen" und "Zufällig" für alles hinter einer Kachel oder Zeile (Interpret,
// Genre, Jahr, Jahrzehnt). play(shuffle) startet die Wiedergabe.
export function playAllItems(play) {
  return [
    { icon: 'play', label: t('music.playAll'), action: () => play(false) },
    { icon: 'shuffle', label: t('music.shufflePlay'), action: () => play(true) },
  ]
}

// albumMenuItems: Menü für ein Album {area, dir, title}. tracks() liefert die Titel (bei Kacheln
// erst beim Klick geladen). extra: addToList, toggle (Gruppe auf- oder zuklappen), remove
// (Album aus der Warteschlange), open (Album öffnen), queued (Album steht in der Warteschlange,
// dann kein "Zur Warteschlange"), offline {marked, busy, toggle} (offline verfügbar machen).
export function albumMenuItems(album, tracks, extra = {}) {
  const local = album.source !== 'lyrion' && !!album.area
  const run = (fn) => async () => fn(await tracks())
  const items = [{ icon: 'play', label: t('music.menu.playAlbum'), action: extra.play || (() => playLoaded(tracks)) }]
  if (local) {
    items.push(
      { icon: 'convert', label: t('music.menu.convertAlbum'), action: run((l) => openConvert({ items: storageTracks(l) })) },
      { icon: 'tag', label: t('music.menu.tags'), action: run((l) => openTags({ tracks: storageTracks(l) })) },
    )
  }
  if (extra.toggle) items.push({ icon: 'chevron-down', label: t('music.menu.toggle'), action: extra.toggle })
  const more = [{ icon: 'shuffle', label: t('music.shufflePlay'), action: () => playLoaded(tracks, 0, { shuffle: true }) }]
  if (!extra.queued) more.push({ icon: 'queue-music', label: t('music.addQueue'), action: run((l) => enqueue(l)) })
  if (extra.addToList && local) more.push({ icon: 'plus', label: t('music.addList'), action: run((l) => extra.addToList(storageTracks(l))) })
  if (extra.offline) more.push({ icon: 'download', label: extra.offline.marked ? t('offline.unmark') : t('offline.mark'), disabled: extra.offline.busy, action: extra.offline.toggle })
  if (extra.open) more.push({ icon: 'disc', label: t('music.menu.openAlbum'), action: extra.open })
  if (local) {
    more.push(
      { icon: 'folder', label: t('files.showInFolder'), action: () => navigate(routeFor(album.area, album.dir)) },
      { icon: 'download', label: t('tags.coverSaveAs'), href: coverOriginalUrl(album.area, album.dir) },
    )
  }
  items.push({ divider: true }, ...more)
  if (extra.remove) items.push({ divider: true }, { icon: 'close', label: t('music.menu.removeAlbum'), danger: true, action: extra.remove })
  return items
}
