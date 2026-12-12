// Zustand des Hinweises "Neuer Stand" (lib/appupdate.js): jede Antwort der API meldet die
// Kennung des Servers (Haken in lib/api.js); dazu eine Prüfung beim Zurückkehren in das Fenster
// (höchstens alle 30 s) und alle 5 Minuten.
import { BUILD_HEADER, buildFromCookie, isOtherBuild } from './appupdate.js'
import { setBuildHook } from './api.js'

const CHECK_MS = 5 * 60_000
const FOCUS_MIN_MS = 30_000

// plugin ist der Name eines Plugins, dessen Oberfläche in diesem Fenster veraltet ist.
export const appUpdate = $state({ available: false, server: '', plugin: '' })

// Beim Laden der Seite gemerkt: spätere Seiten anderer Tabs überschreiben das Cookie.
const own = typeof document === 'undefined' ? '' : buildFromCookie(document.cookie)
let lastCheck = 0
let started = false

export function noteServerBuild(id) {
  if (appUpdate.available || !isOtherBuild(own, id)) return
  appUpdate.server = String(id).trim()
  appUpdate.available = true
}

async function check(minMs = 0) {
  const now = Date.now()
  if (!own || now - lastCheck < minMs) return
  lastCheck = now
  try {
    const res = await fetch('/api/health', { cache: 'no-store', credentials: 'same-origin', headers: { 'X-FerrumNix': '1' } })
    noteServerBuild(res.headers.get(BUILD_HEADER))
  } catch {
    // Server nicht erreichbar (Neustart): beim nächsten Anlass wieder.
  }
}

// startAppUpdate richtet die Prüfungen einmal ein (App.svelte).
export function startAppUpdate() {
  if (started || typeof window === 'undefined' || !own) return
  started = true
  setBuildHook(noteServerBuild)
  const onFocus = () => {
    if (document.visibilityState !== 'hidden') check(FOCUS_MIN_MS)
  }
  window.addEventListener('focus', onFocus)
  document.addEventListener('visibilitychange', onFocus)
  setInterval(() => check(), CHECK_MS)
}

export function reloadApp() {
  location.reload()
}
