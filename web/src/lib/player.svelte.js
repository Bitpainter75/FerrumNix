// Zustand und Abspielwerk des Musik-Players. Lebt als Modul einmal im Browser-Fenster; die
// Audio-Elemente entstehen hier per Skript und nicht in einer Seite, deshalb läuft die Musik beim
// Blättern zwischen Ablage, Mail und anderen Seiten weiter. Abgespielt wird immer auf dem Gerät
// des Benutzers.
//
// Lückenlos: zwei Audio-Elemente im Wechsel. Etwa 15 Sekunden vor dem Ende lädt das zweite den
// nächsten Titel, beim Ende startet es sofort. Zum nächsten Titel geht es nur nach einem echten
// "ended" des laufenden Elements (oder wenn ein Titel sich gar nicht laden lässt); bricht ein Titel
// mittendrin ab, wird er an derselben Stelle neu geladen (Regeln in lib/playback.js).
import {
  streamUrl,
  opusSupported,
  effectiveVolume,
  rgModeFor,
  shuffleOrder,
  nextIndex,
  moveItem,
  indexAfterMove,
  trackKey,
  trackFromFile,
  getState,
  getTrack,
  mediaArtwork,
  queueItemOf,
  shouldCount,
  setRating,
  playableOf,
} from './music.js'
import { onEndedAction, onErrorAction, retryDelay, RETRY_RESET_SECONDS } from './playback.js'
import { writeOrQueue } from './offline.js'
import { buildPlaybackEvent, browserEnv, reportPlayback, STALL_MIN_MS } from './playbacklog.js'

const PRELOAD_SECONDS = 15
const SAVE_EVERY_MS = 10000
// Lange Warteschlangen (mehrere hundert KB) während der Wiedergabe seltener speichern; Pause und
// Titelwechsel speichern immer sofort.
const SAVE_EVERY_LONG_MS = 60000
const LONG_QUEUE = 1000

const initialState = () => ({
  queue: [], // [{area, path, enabled}] oder Lyrion [{source: 'lyrion', server, trackId, enabled}]
  index: -1,
  position: 0,
  duration: 0,
  playing: false,
  started: false, // in dieser Sitzung schon gespielt (sonst Knopf "Weiterhören")
  shuffle: false,
  repeat: 'off', // off | all | one
  replayGain: 'auto', // off | track | album | auto
  volume: 0.8,
  muted: false,
  view: 'bar', // bar | full | mini
  lastCompact: 'bar', // wohin die Volldarstellung zurückklappt
  error: '',
  loading: false,
  // Fernbedienung: gewähltes Lyrion-Gerät {server, playerId, name} oder null (dieser Browser).
  // Dann spiegeln playing, position, duration, volume, muted, shuffle und repeat das Gerät, und
  // remoteTrack ist sein laufender Titel (lib/lyrionremote.svelte.js).
  remote: null,
  remoteTrack: null,
})

export const player = $state(initialState())

// Angaben je Titel (Schlüssel Bereich:Pfad), gefüllt aus Album-Antworten; fehlt etwas, gilt der
// Dateiname.
export const tracks = $state({})

let order = []
let audios = null // [aktiv, vorgeladen]
let preloadedIndex = -1
let saveTimer = null
let lastSave = 0
let opusOk = true
let saver = null // Funktion zum Speichern, von außen gesetzt (Tests, kein Netz)
let closed = false // abgemeldet: nichts mehr abspielen, bis loadState neu beginnt
let playRequest = 0 // zählt jede Wahl, was spielen soll; siehe playLoaded
let session = 0 // zählt mit jedem Abmelden; Antworten von davor gelten danach nicht mehr

export function infoOf(item) {
  if (!item) return null
  if (item.source === 'lyrion') return tracks[trackKey(item)] || { ...item, title: '#' + item.trackId, name: '#' + item.trackId, artist: '', album: '' }
  return tracks[trackKey(item)] || trackFromFile(item.area, item.path)
}

export function currentTrack() {
  if (player.remote) return player.remoteTrack
  return infoOf(player.queue[player.index])
}

export function rememberTracks(list) {
  for (const t of list || []) if (t && (t.path || t.source === 'lyrion')) tracks[trackKey(t)] = t
}

// Fernbedienung: solange ein Lyrion-Gerät gewählt ist, gehen die Bedienbefehle an remote statt
// an die Audio-Elemente. remote kommt aus lib/lyrionremote.svelte.js (kein Import hier, damit
// der Player ohne Lyrion auskommt).
// own ist der eigene Stand dieses Browsers von vor der Wahl (Stelle, Lautstärke, Zufall usw.):
// player zeigt solange die Werte des Geräts, gespeichert wird weiter der eigene.
let remote = null
let own = null
export function setRemoteControl(r, state = null) {
  if (r) playRequest++
  remote = r
  own = r ? state : null
}

// pauseLocal hält die Wiedergabe im Browser an (beim Wechsel auf ein Lyrion-Gerät).
export function pauseLocal() {
  cancelRetry()
  if (audios && !audios[0].paused) audios[0].pause()
}

// fillInfo holt Angaben (Titel, Künstler, ReplayGain, Format) für Einträge, die nur den
// Dateinamen kennen, etwa aus der Ablage oder dem gespeicherten Zustand. Nacheinander und
// begrenzt, damit eine lange Warteschlange den Server nicht flutet.
let filling = false
export async function fillInfo(items, max = 40) {
  if (filling || typeof fetch === 'undefined') return
  filling = true
  const mine = session
  try {
    let n = 0
    for (const it of items || []) {
      if (n >= max || mine !== session) break
      if (!it || it.source === 'lyrion' || tracks[trackKey(it)]) continue
      n++
      try {
        const t = await getTrack(it.area, it.path)
        if (t && t.path && mine === session) tracks[trackKey(t)] = t
      } catch {
        // ohne Angaben bleibt der Dateiname
      }
    }
  } finally {
    if (mine === session) filling = false
  }
}

function ensureAudio() {
  if (audios || typeof globalThis.Audio === 'undefined') return audios
  opusOk = opusSupported()
  audios = [new Audio(), new Audio()]
  for (const a of audios) {
    a.preload = 'auto'
    a.addEventListener('timeupdate', () => onTime(a))
    a.addEventListener('durationchange', () => {
      if (a === audios[0]) player.duration = a.duration || 0
    })
    a.addEventListener('ended', () => onEnded(a))
    a.addEventListener('play', () => {
      if (a === audios[0]) player.playing = true
    })
    a.addEventListener('playing', () => {
      if (a === audios[0]) {
        recovery.played = true
        playedSrc = a.src
      }
      endStall(a)
    })
    a.addEventListener('seeking', () => {
      if (a === audios[0]) seekAt = Date.now()
    })
    a.addEventListener('waiting', () => beginStall(a))
    a.addEventListener('stalled', () => {
      if (a === audios[0] && !a.paused && recovery.played) diag('stalled', a)
    })
    a.addEventListener('pause', () => {
      if (a === audios[0] && !a.ended) {
        player.playing = false
        saveSoon(true)
      }
    })
    // Fehler des vorgeladenen Elements zählen hier nicht; onEnded lädt den Titel dann neu.
    a.addEventListener('error', () => {
      if (a === audios[0]) {
        if (a.getAttribute?.('src') && a.error?.code !== 1) diag('error', a)
        onError(a)
      } else if (a.getAttribute?.('src')) diag('switch', a, { reason: 'preload_error', item: player.queue[preloadedIndex] })
    })
  }
  return audios
}

// --- Diagnose der Wiedergabe (lib/playbacklog.js) ---

// diag meldet ein Ereignis des Elements a; nie mit Pfad oder Titel, nie mit Fehlern nach außen.
function diag(kind, a, extra = {}) {
  try {
    const item = extra.item !== undefined ? extra.item : player.queue[player.index]
    reportPlayback(
      buildPlaybackEvent(kind, {
        item: item ? infoOf(item) : null,
        el: a,
        src: a?.src,
        attempt: extra.attempt ?? recovery.attempts,
        stallMs: extra.stallMs || 0,
        ahead: extra.ahead ?? null,
        reason: extra.reason || '',
        env: browserEnv(),
      }),
    )
  } catch {
    // Diagnose stört die Wiedergabe nie
  }
}

// Aussetzer: "waiting" während der Wiedergabe (nicht beim Laden, nicht nach einem Sprung) bis
// "playing". Gemeldet ab STALL_MIN_MS mit dem Puffer im Augenblick des Beginns.
let stall = null
let playedSrc = '' // Adresse, mit der das laufende Element zuletzt "playing" gemeldet hat
let seekAt = 0

function beginStall(a) {
  if (!audios || a !== audios[0] || a.paused || a.seeking || stall) return
  // Nur mitten in der Wiedergabe: nicht beim ersten Laden eines Titels, nicht kurz nach einem Sprung.
  if (playedSrc !== a.src || Date.now() - seekAt < 2000) return
  let ahead = 0
  try {
    ahead = buildPlaybackEvent('stall', { el: a }).ahead
  } catch {
    ahead = 0
  }
  stall = { el: a, src: a.src, at: Date.now(), ahead }
}

function endStall(a) {
  if (!stall || stall.el !== a) return
  const s = stall
  stall = null
  const ms = Date.now() - s.at
  if (a.src === s.src && ms >= STALL_MIN_MS) diag('stall', a, { stallMs: ms, ahead: s.ahead })
}

// probeNetwork: ein kurzer Abruf über den Service Worker, damit er bemerkt, wenn der Server nicht
// erreichbar ist; dann holt das Neuladen offline gespeicherte Titel aus dem Speicher.
function probeNetwork() {
  try {
    if (typeof fetch === 'function' && globalThis.navigator?.serviceWorker?.controller) {
      fetch('/api/me', { headers: { 'X-FerrumNix': '1' }, credentials: 'same-origin', cache: 'no-store' }).catch(() => {})
    }
  } catch {
    // ohne Netzprobe
  }
}

function applyVolume() {
  if (!audios) return
  const t = currentTrack()
  const mode = rgModeFor(player.replayGain, player.queue, player.index, player.shuffle)
  audios[0].volume = player.muted ? 0 : effectiveVolume(player.volume, t, mode)
  audios[0].muted = player.muted
}

// Wiedergaben zählen: gehörte Zeit je Abspielvorgang (Springen zählt nicht), gemeldet einmal,
// sobald die Zählregel erfüllt ist. Offline geht die Meldung in die Warteschlange.
let listen = null

function startListen(item) {
  // Lyrion-Titel zählen nicht (der Server kennt sie nicht).
  listen = item && item.source !== 'lyrion' ? { area: item.area, path: item.path, seconds: 0, lastT: 0, reported: false } : null
}

function trackListen(a) {
  if (!listen || a.paused) return
  const now = a.currentTime || 0
  const dt = now - listen.lastT
  listen.lastT = now
  if (dt > 0 && dt < 2) listen.seconds += dt
  if (!listen.reported && shouldCount(listen.seconds, a.duration || infoOf(listen)?.duration)) {
    listen.reported = true
    const body = { area: listen.area, path: listen.path, at: Math.floor(Date.now() / 1000), listened: Math.round(listen.seconds) }
    const key = trackKey(listen)
    writeOrQueue('POST', '/m/music/played', body).catch(() => {})
    // Zahl gleich zeigen, ohne neu zu laden.
    const t = tracks[key]
    if (t) tracks[key] = { ...t, plays: (t.plays || 0) + 1, lastPlayed: body.at }
  }
}

// rateTrack setzt Sterne bzw. Herz eines Titels und zeigt das Ergebnis sofort.
export async function rateTrack(item, change) {
  if (!item || item.source === 'lyrion') return
  const key = trackKey(item)
  const before = tracks[key] || infoOf(item)
  tracks[key] = { ...before, ...change }
  try {
    const res = await setRating({ area: item.area, path: item.path }, change)
    tracks[key] = { ...tracks[key], rating: res.rating, favorite: res.favorite }
  } catch {
    tracks[key] = before
  }
}

// Wiederherstellen nach Abbrüchen, je Titel (Index): Zahl der Versuche, Stelle des letzten
// verfrühten Endes, ob der Titel schon gespielt hat.
let recovery = { index: -1, attempts: 0, lastStop: null, retryAt: 0, played: false }
let retryTimer = null

function resetRecovery(n) {
  recovery = { index: n, attempts: 0, lastStop: null, retryAt: 0, played: false }
}

function cancelRetry() {
  if (retryTimer) clearTimeout(retryTimer)
  retryTimer = null
}

// isLive: der Titel kommt als live umgewandelter Strom ohne Länge (ffmpeg auf dem Server).
function isLive(item) {
  return !!item && item.source !== 'lyrion' && playableOf(infoOf(item)) === 'transcode'
}

// retryAt lädt den laufenden Titel nach kurzer Pause an der Stelle pos neu.
function retryAt(pos, reason = 'error') {
  cancelRetry()
  const n = player.index
  const delay = retryDelay(recovery.attempts)
  recovery.attempts++
  if (audios) diag('retry', audios[0], { reason })
  probeNetwork()
  recovery.retryAt = pos
  retryTimer = setTimeout(() => {
    retryTimer = null
    if (!remote && player.index === n) playIndex(n, pos, true)
  }, delay)
}

function onError(a) {
  if (!a.getAttribute?.('src') || player.index < 0) return
  const code = a.error?.code || 0
  const pos = a.currentTime || player.position || 0
  const played = recovery.played || (a.currentTime || 0) > 0
  const action = onErrorAction({ code, played, attempts: recovery.attempts })
  if (action === 'ignore') return
  player.error = 'play_failed'
  if (action === 'retry') return retryAt(pos)
  if (action === 'skip') {
    diag('skip', a)
    // Datei fehlt oder lässt sich nicht abspielen: weiter zum nächsten Titel.
    const n = nextIndex(player.queue, player.index, { shuffle: player.shuffle, order, repeat: player.repeat === 'all' ? 'all' : 'off' })
    if (n >= 0 && n !== player.index) playIndex(n)
    else haltAt(a, pos)
    return
  }
  diag('giveup', a)
  haltAt(a, pos)
}

// haltAt hält an der Stelle an; Abspielen lädt den Titel dort neu (togglePlay sieht den Fehler).
function haltAt(a, pos) {
  cancelRetry()
  a.pause()
  player.playing = false
  player.position = pos
  saveSoon(true)
}

function onTime(a) {
  if (!audios || a !== audios[0]) return
  if ((a.currentTime || 0) > 0) recovery.played = true
  if (recovery.attempts && (a.currentTime || 0) - recovery.retryAt > RETRY_RESET_SECONDS) {
    recovery.attempts = 0
    recovery.lastStop = null
  }
  trackListen(a)
  player.position = a.currentTime || 0
  updatePositionState()
  // Nächsten Titel vorladen.
  const left = (a.duration || 0) - (a.currentTime || 0)
  if (a.duration && left < PRELOAD_SECONDS && player.repeat !== 'one') {
    const n = nextIndex(player.queue, player.index, { shuffle: player.shuffle, order, repeat: player.repeat })
    if (n >= 0 && n !== preloadedIndex) {
      preloadedIndex = n
      audios[1].src = streamUrl(infoOf(player.queue[n]), opusOk)
      audios[1].load()
    }
  }
  saveSoon(false)
}

function onEnded(a) {
  if (!audios || a !== audios[0]) return
  // Ende vor der Zeit (abgerissener Strom): an der Stelle neu laden statt weiterzuspringen.
  const item = player.queue[player.index]
  const pos = a.currentTime || 0
  const action = onEndedAction({
    position: pos,
    elementDuration: a.duration,
    trackDuration: infoOf(item)?.duration,
    live: isLive(item),
    attempts: recovery.attempts,
    lastStop: recovery.lastStop,
  })
  if (action === 'retry') {
    recovery.lastStop = pos
    return retryAt(pos, 'ended_early')
  }
  if (player.repeat === 'one') {
    a.currentTime = 0
    startListen(player.queue[player.index])
    a.play().catch(() => {})
    return
  }
  const n = nextIndex(player.queue, player.index, { shuffle: player.shuffle, order, repeat: player.repeat })
  if (n < 0) {
    player.playing = false
    player.position = 0
    saveSoon(true)
    return
  }
  // Vorgeladenes Element übernimmt ohne Lücke, aber nur, wenn es wirklich Daten hat (readyState ab
  // HAVE_FUTURE_DATA) und nicht mit einem Fehler steht; sonst und wenn play() scheitert, wird der
  // Titel wie bei einem Klick neu geladen. Vorher blieb der Player dann stumm stehen.
  const pre = audios[1]
  if (n === preloadedIndex && !pre.error && pre.readyState >= 3) {
    clearPendingSeek()
    cancelRetry()
    audios.reverse()
    player.index = n
    resetRecovery(n)
    startListen(player.queue[n])
    player.position = 0
    player.duration = audios[0].duration || 0
    preloadedIndex = -1
    applyVolume()
    const started = audios[0]
    started.play().catch((err) => {
      if (err?.name !== 'AbortError' && audios[0] === started && player.index === n) {
        diag('switch', started, { reason: 'play_rejected' })
        playIndex(n)
      }
    })
    unload(audios[1])
    updateMediaSession()
    saveSoon(true)
  } else {
    // Vorgeladenes Element nicht bereit: der Übergang hat eine Lücke.
    // Fehler des vorgeladenen Elements sind schon gemeldet.
    if (n === preloadedIndex && !pre.error) diag('switch', pre, { reason: 'not_ready', item: player.queue[n], attempt: 0 })
    playIndex(n)
  }
}

// unload leert ein Element ganz. removeAttribute allein bricht einen laufenden Abruf nicht ab;
// ein vergessenes Vorladen hielte sonst die Verbindung (und bei Umwandlung einen ffmpeg-Platz).
function unload(el) {
  if (!el.getAttribute?.('src') && !el.src) return
  el.removeAttribute('src')
  try {
    el.load()
  } catch {
    // ohne load (Tests)
  }
}

// pendingSeek: Sprung an eine gemerkte Stelle, sobald die Angaben des Titels geladen sind.
let pendingSeek = null

function clearPendingSeek() {
  if (!pendingSeek) return
  pendingSeek.el.removeEventListener('loadedmetadata', pendingSeek.fn)
  pendingSeek = null
}

// playIndex: Titel n der Warteschlange von vorn (oder ab at) abspielen. retry: Neuladen nach
// einem Abbruch, die Zählung der Versuche bleibt.
export function playIndex(n, at = 0, retry = false) {
  if (closed) return
  // Wer im Browser abspielt, wählt damit den Browser als Ausgabe.
  if (remote) remote.release()
  const a = ensureAudio()
  if (!a || n < 0 || n >= player.queue.length) return
  cancelRetry()
  stall = null
  if (!retry || recovery.index !== n) resetRecovery(n)
  player.index = n
  player.error = ''
  player.position = at
  player.started = true
  preloadedIndex = -1
  startListen(player.queue[n])
  if (listen) listen.lastT = at
  const t = infoOf(player.queue[n])
  // Ein noch offener Sprung eines früheren Starts darf den neuen Titel nicht treffen (sonst
  // begann er mittendrin).
  clearPendingSeek()
  a[0].src = streamUrl(t, opusOk)
  unload(a[1])
  if (at > 0) {
    const el = a[0]
    const src = el.src
    const seekOnce = () => {
      clearPendingSeek()
      if (el.src === src) el.currentTime = at
    }
    pendingSeek = { el, fn: seekOnce }
    el.addEventListener('loadedmetadata', seekOnce)
  }
  applyVolume()
  a[0].play().catch(() => {
    player.playing = false
  })
  updateMediaSession()
  saveSoon(true)
}

export function togglePlay() {
  if (remote) return remote.togglePlay()
  const a = ensureAudio()
  if (!a) return
  if (!player.queue.length) return
  // Wartet der Player gerade auf ein Neuladen, heißt der Knopf "Pause".
  if (retryTimer) {
    cancelRetry()
    player.playing = false
    saveSoon(true)
    return
  }
  if (!player.started || !a[0].src) {
    playIndex(Math.max(0, player.index), player.position)
    return
  }
  // Steht das Element mit einem Fehler oder ohne Daten (etwa eine abgerissene Verbindung), hilft
  // ein bloßes play() nicht: dann an derselben Stelle neu laden.
  if (a[0].paused) {
    if (a[0].error || a[0].networkState === 3) return playIndex(player.index, a[0].currentTime || player.position || 0)
    // Nach einem Abbruch vor der Zeit steht das Element auf "ended"; play() finge von vorn an.
    if (a[0].ended && player.position > 0) return playIndex(player.index, player.position)
    a[0].play().catch((err) => {
      if (err?.name !== 'AbortError') playIndex(player.index, a[0].currentTime || 0)
    })
  } else a[0].pause()
}

export function stop() {
  if (remote) return remote.stop()
  cancelRetry()
  if (!audios) return
  audios[0].pause()
  audios[0].currentTime = 0
  player.position = 0
  player.playing = false
  saveSoon(true)
}

export function next() {
  if (remote) return remote.next()
  const n = nextIndex(player.queue, player.index, { shuffle: player.shuffle, order, repeat: player.repeat === 'off' ? 'off' : 'all' })
  if (n >= 0) playIndex(n)
}

// previous: nach den ersten drei Sekunden zurück an den Anfang, sonst der Titel davor.
export function previous() {
  if (remote) return remote.previous()
  if (audios && audios[0].currentTime > 3) {
    seek(0)
    return
  }
  const n = nextIndex(player.queue, player.index, { shuffle: player.shuffle, order, repeat: player.repeat === 'off' ? 'off' : 'all', dir: -1 })
  if (n >= 0) playIndex(n)
  else seek(0)
}

export function seek(sec) {
  if (remote) return remote.seek(sec)
  player.position = sec
  if (audios && audios[0].src) audios[0].currentTime = sec
  updatePositionState()
}

export function setVolume(v) {
  if (remote) return remote.setVolume(v)
  player.volume = Math.min(1, Math.max(0, v))
  if (player.volume > 0) player.muted = false
  applyVolume()
  saveSoon(false)
}

export function toggleMute() {
  if (remote) return remote.toggleMute()
  player.muted = !player.muted
  applyVolume()
}

export function setReplayGain(mode) {
  player.replayGain = mode
  applyVolume()
  saveSoon(false)
}

export function toggleShuffle() {
  if (remote) return remote.toggleShuffle()
  player.shuffle = !player.shuffle
  order = player.shuffle ? shuffleOrder(player.queue.length, Math.max(0, player.index)) : []
  preloadedIndex = -1
  applyVolume()
  saveSoon(false)
}

export function cycleRepeat() {
  if (remote) return remote.cycleRepeat()
  player.repeat = player.repeat === 'off' ? 'all' : player.repeat === 'all' ? 'one' : 'off'
  preloadedIndex = -1
  saveSoon(false)
}

// --- Warteschlange ---

function itemsOf(list) {
  return list.map(queueItemOf)
}

// playList: Liste ersetzen und ab start spielen; shuffle mischt dabei.
export function playList(list, start = 0, { shuffle = null } = {}) {
  if (closed) return
  playRequest++
  // Ein gewähltes Lyrion-Gerät schon hier loslassen: dabei kommt der eigene Stand des Browsers
  // zurück und überschriebe sonst die eben gewählte Zufallswiedergabe.
  if (remote && list.length) remote.release()
  rememberTracks(list.filter((t) => t.title !== undefined))
  player.queue = itemsOf(list)
  if (shuffle !== null) player.shuffle = shuffle
  let first = Math.max(0, Math.min(start, player.queue.length - 1))
  if (player.shuffle) {
    order = shuffleOrder(player.queue.length, shuffle ? Math.floor(Math.random() * player.queue.length) : first)
    if (shuffle) first = order[0]
  } else order = []
  if (player.queue.length) playIndex(first)
  fillInfo(player.queue.slice(first))
}

// playLoaded: wie playList, die Titel kommen aber erst mit load(). Wählt man inzwischen etwas
// anderes (andere Liste, Titel, Lyrion-Gerät, Warteschlange geleert, abgemeldet), verfällt die
// Antwort samt Fehler. Liefert die Zahl der Titel, null bei einer verfallenen Antwort; eine leere
// Liste lässt die laufende Warteschlange stehen.
export async function playLoaded(load, start = 0, opts = {}) {
  if (closed) return null
  const mine = ++playRequest
  unlockAudio()
  let list
  try {
    list = await load()
  } catch (err) {
    if (mine !== playRequest) return null
    throw err
  }
  if (mine !== playRequest) return null
  if (list?.length) playList(list, start, opts)
  return list?.length || 0
}

// unlockAudio: noch leere Audio-Elemente während des Klicks anfassen. Safari erlaubt play() sonst
// nur kurz nach dem Klick; kommt die Titelliste später, bliebe die Musik beim ersten Mal stumm.
function unlockAudio() {
  for (const a of ensureAudio() || []) {
    if (a.getAttribute?.('src') || a.src) continue
    try {
      a.load()
    } catch {
      // ohne load (Tests)
    }
  }
}

export function enqueue(list) {
  if (closed) return
  rememberTracks(list.filter((t) => t.title !== undefined))
  const add = itemsOf(list)
  const startIdx = player.queue.length
  player.queue = [...player.queue, ...add]
  if (player.shuffle) order = [...order, ...add.map((_, i) => startIdx + i)]
  if (player.index < 0 && player.queue.length) player.index = 0
  preloadedIndex = -1
  saveSoon(true)
  fillInfo(add)
}

export function moveQueue(from, to) {
  player.queue = moveItem(player.queue, from, to)
  player.index = indexAfterMove(player.index, from, to)
  if (player.shuffle) order = shuffleOrder(player.queue.length, player.index)
  preloadedIndex = -1
  saveSoon(true)
}

export function toggleEnabled(i) {
  const q = player.queue.slice()
  q[i] = { ...q[i], enabled: q[i].enabled === false }
  player.queue = q
  preloadedIndex = -1
  saveSoon(true)
}

export function removeAt(i) {
  const q = player.queue.slice()
  q.splice(i, 1)
  const wasCurrent = i === player.index
  player.queue = q
  if (i < player.index) player.index--
  if (player.shuffle) order = shuffleOrder(q.length, Math.max(0, player.index))
  preloadedIndex = -1
  if (!q.length) clearQueue()
  else if (wasCurrent) {
    player.index = Math.min(i, q.length - 1)
    if (own) own.position = own.duration = 0
    if (player.playing && !remote) playIndex(player.index)
    else {
      // Pausiert: den entfernten Titel aus dem Element nehmen, sonst spielte "Abspielen" ihn weiter.
      cancelRetry()
      if (audios) unload(audios[0])
      if (!remote) player.position = player.duration = 0
    }
  }
  saveSoon(true)
}

export function clearQueue() {
  playRequest++
  cancelRetry()
  if (audios) {
    audios[0].pause()
    unload(audios[0])
    unload(audios[1])
  }
  player.queue = []
  player.index = -1
  player.position = 0
  player.duration = 0
  if (own) own.position = own.duration = 0
  player.playing = false
  player.started = false
  order = []
  if (player.view === 'full') player.view = player.lastCompact === 'mini' ? 'mini' : 'bar'
  saveSoon(true)
}

// --- Ansicht ---

export function openFull() {
  if (player.view !== 'full') player.lastCompact = player.view
  player.view = 'full'
}

// closeFull klappt zurück in den vorherigen Zustand; war es der Miniplayer, öffnet goMini ihn
// wieder (als eigenes Fenster, wo der Browser es kann; Zuklappen ist eine Benutzeraktion).
export function closeFull() {
  if (player.lastCompact === 'mini') goMini()
  else player.view = 'bar'
}

export function setCompact(v) {
  player.lastCompact = v
  if (player.view !== 'full') player.view = v
}

// Der Miniplayer als eigenes Fenster (Document Picture-in-Picture) braucht eine Benutzeraktion;
// PlayerHost meldet hier, wie er geöffnet wird.
let miniOpener = null
export function setMiniOpener(fn) {
  miniOpener = fn
}

export function goMini() {
  player.lastCompact = 'mini'
  player.view = 'mini'
  if (miniOpener) miniOpener()
}

export function goBar() {
  player.lastCompact = 'bar'
  player.view = 'bar'
}

// --- Zustand je Konto ---

// Lyrion-Titel kennt der Server von FerrumNix nicht; sie bleiben aus dem gemerkten Stand
// draußen, der laufende Titel zählt dann auf den nächsten Titel aus der Ablage.
export function stateBody() {
  const queue = []
  let index = -1
  player.queue.forEach((q, i) => {
    if (q.source === 'lyrion') return
    if (i <= player.index || index < 0) index = queue.length
    queue.push(q)
  })
  if (!queue.length) index = -1
  const s = own || player
  return {
    queue: queue.slice(0, 5000),
    index: Math.min(index, 4999),
    position: Math.round((s.position || 0) * 10) / 10,
    shuffle: s.shuffle,
    repeat: s.repeat,
    replayGain: player.replayGain,
    volume: s.volume,
  }
}

export function setSaver(fn) {
  saver = fn
}

function saveSoon(force) {
  if (!saver) return
  const now = Date.now()
  const every = player.queue.length > LONG_QUEUE ? SAVE_EVERY_LONG_MS : SAVE_EVERY_MS
  clearTimeout(saveTimer)
  if (force || now - lastSave > every) {
    lastSave = now
    saver(stateBody())
  } else saveTimer = setTimeout(() => saveSoon(true), every - (now - lastSave))
}

// saveNow beim Verlassen der Seite.
export function saveNow() {
  if (saver && player.queue.length) saver(stateBody(), true)
}

// closePlayer beendet die Wiedergabe beim Abmelden und setzt den Player auf den Anfang zurück: kein
// Speichern, kein Nachladen, keine Abfrage eines Lyrion-Geräts mehr (das Gerät spielt weiter).
export function closePlayer() {
  closed = true
  session++
  playRequest++
  saver = null
  clearTimeout(saveTimer)
  lastSave = 0
  cancelRetry()
  clearPendingSeek()
  remote?.detach?.()
  if (audios) {
    audios[0].pause()
    unload(audios[0])
    unload(audios[1])
  }
  stall = null
  listen = null
  filling = false
  order = []
  preloadedIndex = -1
  resetRecovery(-1)
  Object.assign(player, initialState())
  for (const k of Object.keys(tracks)) delete tracks[k]
  try {
    if (globalThis.navigator?.mediaSession) globalThis.navigator.mediaSession.metadata = null
  } catch {
    // alte Browser
  }
}

// saveAndClose: vor dem Abmelden den letzten Stand speichern, solange die Sitzung noch gilt.
export async function saveAndClose() {
  const save = saver
  const body = save && player.queue.length ? stateBody() : null
  closePlayer()
  if (body) await save(body)
}

// loadState: gemerkten Stand holen, aber nicht abspielen (Browser verbieten Autoplay; die Leiste
// zeigt dann "Weiterhören").
export async function loadState(fetchState = getState) {
  closed = false
  const mine = session
  try {
    const s = await fetchState()
    if (mine !== session) return
    if (!s || !Array.isArray(s.queue) || !s.queue.length) return
    if (player.queue.length) return
    player.queue = s.queue.map((q) => ({ area: q.area, path: q.path, enabled: q.enabled !== false }))
    player.index = Math.min(Math.max(0, s.index || 0), player.queue.length - 1)
    // Ein beim Start wieder gewähltes Lyrion-Gerät kann schon seine Werte zeigen.
    const to = own || player
    to.position = Number(s.position) || 0
    to.shuffle = !!s.shuffle
    to.repeat = ['off', 'all', 'one'].includes(s.repeat) ? s.repeat : 'off'
    player.replayGain = ['off', 'track', 'album', 'auto'].includes(s.replayGain) ? s.replayGain : 'auto'
    if (Number.isFinite(Number(s.volume))) to.volume = Math.min(1, Math.max(0, Number(s.volume)))
    order = to.shuffle ? shuffleOrder(player.queue.length, player.index) : []
    fillInfo(player.queue.slice(player.index))
  } catch {
    // ohne Stand: leer
  }
}

// --- Media Session ---

export function updateMediaSession() {
  const ms = globalThis.navigator?.mediaSession
  if (!ms) return
  const t = currentTrack()
  if (!t) return
  try {
    const origin = globalThis.location?.origin || ''
    const art = mediaArtwork(t, origin)
    ms.metadata = new globalThis.MediaMetadata({ title: t.title || t.name, artist: t.artist || '', album: t.album || '', artwork: art })
  } catch {
    // ohne MediaMetadata
  }
}

let lastPos = 0
function updatePositionState() {
  const ms = globalThis.navigator?.mediaSession
  if (!ms?.setPositionState || !audios || remote) return
  const now = Date.now()
  if (now - lastPos < 1000) return
  lastPos = now
  const d = audios[0].duration
  if (!Number.isFinite(d) || d <= 0) return
  try {
    ms.setPositionState({ duration: d, playbackRate: audios[0].playbackRate || 1, position: Math.min(d, audios[0].currentTime || 0) })
  } catch {
    // alte Browser
  }
}

export function initMediaSession() {
  const ms = globalThis.navigator?.mediaSession
  if (!ms) return
  const set = (name, fn) => {
    try {
      ms.setActionHandler(name, fn)
    } catch {
      // nicht unterstützt
    }
  }
  set('play', () => togglePlayIf(true))
  set('pause', () => togglePlayIf(false))
  set('stop', stop)
  set('previoustrack', previous)
  set('nexttrack', next)
  set('seekto', (d) => d && d.seekTime != null && seek(d.seekTime))
  set('seekbackward', (d) => seek(Math.max(0, player.position - ((d && d.seekOffset) || 10))))
  set('seekforward', (d) => seek(player.position + ((d && d.seekOffset) || 10)))
}

function togglePlayIf(wantPlay) {
  if (wantPlay !== player.playing) togglePlay()
}

// Für Tests: Reihenfolge setzen.
export function _order() {
  return order
}
