// Fernbedienung eines Lyrion-Geräts ("Wiedergabe auf"). Ist ein Gerät gewählt, spielt es selbst;
// der Player im Browser hält an, seine Leiste zeigt den Zustand des Geräts und schickt die
// Bedienbefehle dorthin (setRemoteControl in lib/player.svelte.js). Der Zustand wird etwa jede
// Sekunde abgefragt, solange die Seite sichtbar ist; dazwischen läuft die Zeit lokal weiter.
// Die Wahl merkt sich der Browser.
import { player, setRemoteControl, pauseLocal, updateMediaSession } from './player.svelte.js'
import { getPlayerStatus, controlPlayer, loadTarget, saveTarget, repeatFromLyrion, repeatToLyrion, estimatePosition } from './lyrion.js'

const POLL_MS = 1000

export const remoteState = $state({ error: '', busy: false })

let timer = null
let tick = null
let last = null // letzter Zustand des Geräts
let lastAt = 0
let saved = null // Stand des Browser-Players vor dem Wechsel
let seq = 0

function target() {
  return player.remote
}

function apply(st) {
  if (!st || !player.remote) return
  last = st
  lastAt = Date.now()
  player.playing = st.mode === 'play'
  player.duration = Number(st.duration) || 0
  player.position = Number(st.time) || 0
  player.volume = Math.min(1, Math.max(0, (Number(st.volume) || 0) / 100))
  player.muted = !!st.muted
  player.shuffle = !!st.shuffle
  player.repeat = repeatFromLyrion(st.repeat)
  const tr = st.track
  const key = tr ? `${player.remote.server}:${tr.id}` : ''
  if (!tr) player.remoteTrack = null
  else if (!player.remoteTrack || player.remoteTrack.key !== key) {
    player.remoteTrack = {
      key,
      source: 'lyrion',
      server: player.remote.server,
      trackId: String(tr.id),
      title: tr.title || '',
      name: tr.title || '',
      artist: tr.artist || '',
      album: tr.album || '',
      albumId: tr.albumId || '',
      coverId: tr.coverId || '',
    }
    updateMediaSession()
  }
  const ms = globalThis.navigator?.mediaSession
  if (ms) {
    try {
      ms.playbackState = player.playing ? 'playing' : 'paused'
    } catch {
      // alte Browser
    }
  }
}

async function poll() {
  const t = target()
  if (!t) return
  if (globalThis.document?.visibilityState === 'hidden') return
  const n = seq
  try {
    const st = await getPlayerStatus(t.server, t.playerId)
    if (n !== seq || target() !== t) return
    remoteState.error = ''
    apply(st)
  } catch (err) {
    if (n === seq) remoteState.error = err?.code || 'lyrion_connect_failed'
  }
}

function startPolling() {
  stopPolling()
  poll()
  timer = setInterval(poll, POLL_MS)
  // Zwischen zwei Abfragen die Zeit fortschreiben, damit der Fortschritt flüssig läuft.
  tick = setInterval(() => {
    if (last && player.remote && last.mode === 'play') player.position = estimatePosition(last, Date.now() - lastAt)
  }, 250)
}

function stopPolling() {
  clearInterval(timer)
  clearInterval(tick)
  timer = null
  tick = null
}

async function send(body) {
  const t = target()
  if (!t) return
  seq++
  remoteState.busy = true
  try {
    const st = await controlPlayer(t.server, t.playerId, body)
    if (target() === t) {
      remoteState.error = ''
      apply(st)
    }
  } catch (err) {
    remoteState.error = err?.code || 'lyrion_connect_failed'
  } finally {
    remoteState.busy = false
  }
}

const control = {
  togglePlay: () => send({ action: player.playing ? 'pause' : 'play' }),
  stop: () => send({ action: 'stop' }),
  next: () => send({ action: 'next' }),
  previous: () => send({ action: 'previous' }),
  seek: (sec) => {
    player.position = Math.max(0, sec)
    return send({ action: 'seek', value: Math.max(0, sec) })
  },
  setVolume: (v) => {
    const vol = Math.min(1, Math.max(0, v))
    player.volume = vol
    return sendVolume(vol)
  },
  toggleMute: () => send({ action: 'mute', on: !player.muted }),
  toggleShuffle: () => send({ action: 'shuffle', on: !player.shuffle }),
  cycleRepeat: () => {
    const next = player.repeat === 'off' ? 'all' : player.repeat === 'all' ? 'one' : 'off'
    return send({ action: 'repeat', value: repeatToLyrion(next) })
  },
  // Abspielen im Browser: zurück auf den Browser als Ausgabe.
  release: () => useBrowser(),
  detach: () => detachDevice(),
}

// Lautstärke beim Ziehen am Regler nicht mit jedem Schritt schicken.
let volTimer = null
function sendVolume(vol) {
  clearTimeout(volTimer)
  volTimer = setTimeout(() => send({ action: 'volume', value: Math.round(vol * 100) }), 150)
}

// useDevice: ein Lyrion-Gerät als Ausgabe wählen.
export function useDevice(server, playerId, name = '') {
  if (!server || !playerId) return useBrowser()
  if (!player.remote) {
    pauseLocal()
    saved = { position: player.position, duration: player.duration, volume: player.volume, muted: player.muted, shuffle: player.shuffle, repeat: player.repeat }
  }
  seq++
  last = null
  player.remote = { server: Number(server), playerId, name }
  player.remoteTrack = null
  player.playing = false
  setRemoteControl(control, saved)
  saveTarget(player.remote)
  remoteState.error = ''
  startPolling()
}

// useBrowser: zurück zur Wiedergabe in diesem Browser.
export function useBrowser() {
  if (!player.remote) return
  stopPolling()
  seq++
  setRemoteControl(null)
  player.remote = null
  player.remoteTrack = null
  player.playing = false
  last = null
  if (saved) {
    Object.assign(player, saved)
    saved = null
  }
  saveTarget(null)
  remoteState.error = ''
  updateMediaSession()
}

// detachDevice: beim Abmelden nur loslassen. Das Gerät spielt weiter, die gemerkte Wahl bleibt.
function detachDevice() {
  stopPolling()
  clearTimeout(volTimer)
  seq++
  setRemoteControl(null)
  player.remote = null
  player.remoteTrack = null
  last = null
  saved = null
  remoteState.error = ''
}

// playAlbumOn: ein Lyrion-Album auf dem gewählten Gerät abspielen, ab Titel start.
export function playAlbumOn(albumId, start = 0) {
  return send({ action: 'loadAlbum', albumId: String(albumId), value: start })
}

export function addAlbumOn(albumId) {
  return send({ action: 'addAlbum', albumId: String(albumId) })
}

// restoreDevice: beim Start die gemerkte Wahl wieder aufnehmen.
export function restoreDevice() {
  const t = loadTarget()
  if (t && !player.remote) useDevice(t.server, t.playerId, t.name)
}

// Sichtbar werden: sofort abfragen.
if (typeof document !== 'undefined') {
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible' && player.remote) poll()
  })
}
