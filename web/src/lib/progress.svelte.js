// Zustand der gemeinsamen Statusanzeige (views/files/ProgressCard.svelte): laufende und gerade
// beendete Aktionen der Ablage und auf Servern. Der Zustand liegt im Modul, nicht in einer
// Seite: die Karte bleibt beim Blättern in der Ablage stehen, und eine Aktion läuft weiter, wenn
// die Seite gewechselt wird. Wer eine Aktion startet, bekommt ein Versprechen auf ihr Ergebnis.
import { api, get, post } from './api.js'
import { fromFileOp, fromTransfer, isFinished, autoClose } from './progress.js'

const pollMs = 700
// Läuft eine Aktion auf einem Server kürzer als das, erscheint sie gar nicht erst. Aktionen der
// Ablage hat der Server schon so lange abgewartet (siehe ops.go).
const showAfterMs = 500
const closeAfterMs = 4000

let list = $state([])
let lift = $state(false)
const waiters = new Map() // key: { resolve, raw }
const timers = new Map()

export const activities = {
  get list() {
    return list
  },
  // lift: über der Tastenleiste der Zwei-Fenster-Ansicht.
  get lift() {
    return lift
  },
}

export function setProgressLift(on) {
  lift = on
}

function upsert(entry) {
  const i = list.findIndex((a) => a.key === entry.key)
  if (i >= 0) list[i] = entry
  else list = [...list, entry]
}

function settle(entry, raw) {
  const w = waiters.get(entry.key)
  waiters.delete(entry.key)
  w?.resolve(raw)
  if (autoClose(entry)) {
    setTimeout(() => closeActivity(entry.key), closeAfterMs)
  }
}

function schedule(key, fn, ms = pollMs) {
  clearTimeout(timers.get(key))
  timers.set(key, setTimeout(fn, ms))
}

function pollFile(id) {
  const key = 'f' + id
  schedule(key, async () => {
    let op
    try {
      op = await get(`/m/files/ops/${id}`)
    } catch (err) {
      if (err?.status === 404) {
        // Nach einem Neustart des Servers gibt es die Aktion nicht mehr.
        const cur = list.find((a) => a.key === key)
        if (cur) {
          const entry = { ...cur, status: 'failed', message: 'not_found', result: cur.result || { done: 0, skipped: 0, errors: [] } }
          upsert(entry)
          settle(entry, { done: 0, skipped: 0, errors: [] })
        }
        return
      }
      pollFile(id)
      return
    }
    const entry = fromFileOp(op)
    upsert(entry)
    if (isFinished(entry)) settle(entry, op.result)
    else pollFile(id)
  })
}

// runFileOp startet eine Aktion der Ablage (/m/files/move, /delete, /trash/delete) im
// Hintergrund. Ist sie schnell fertig, kommt das Ergebnis sofort; sonst erscheint sie in der
// Karte, und das Versprechen erfüllt sich mit dem Ergebnis ({done, skipped, errors}), sobald
// sie endet (auch abgebrochen), dann mit inCard.
export async function runFileOp(path, body) {
  const res = await post(path, { ...body, background: true })
  if (!res?.op) return res
  const entry = fromFileOp(res.op)
  upsert(entry)
  return new Promise((resolve) => {
    // inCard: die Karte zeigt das Ergebnis samt Fehlern schon, die Seite braucht keine Meldung.
    waiters.set(entry.key, { resolve: (r) => resolve({ done: 0, skipped: 0, errors: [], ...(r || {}), inCard: true }) })
    if (isFinished(entry)) settle(entry, res.op.result)
    else pollFile(res.op.id)
  })
}

// resumeFileOps holt laufende Aktionen der Ablage nach, etwa nach dem Neuladen der Seite.
export async function resumeFileOps() {
  let ops
  try {
    ops = await get('/m/files/ops')
  } catch {
    return
  }
  for (const op of ops || []) {
    if (op.finishedAt > 0 || list.some((a) => a.key === 'f' + op.id)) continue
    upsert(fromFileOp(op))
    pollFile(op.id)
  }
}

function pollTransfer(id, first = false) {
  const key = 'r' + id
  schedule(
    key,
    async () => {
      let tr
      try {
        tr = await api('GET', `/m/deploy/transfers/${id}`)
      } catch {
        pollTransfer(id)
        return
      }
      const entry = fromTransfer(tr)
      if (isFinished(entry) && first && !entry.result?.errors?.length && entry.status === 'done') {
        // Schnell und ohne Fehler: keine Karte.
        settle(entry, tr)
        return
      }
      upsert(entry)
      if (isFinished(entry)) settle(entry, tr)
      else pollTransfer(id)
    },
    first ? showAfterMs : pollMs,
  )
}

// trackTransfer verfolgt eine Übertragung (oder Löschen, Verschieben) auf einem Server; das
// Versprechen erfüllt sich mit ihrem letzten Stand.
export function trackTransfer(id) {
  return new Promise((resolve) => {
    waiters.set('r' + id, { resolve })
    pollTransfer(id, true)
  })
}

export async function cancelActivity(key) {
  const a = list.find((x) => x.key === key)
  if (!a || isFinished(a)) return
  const url = a.source === 'files' ? `/m/files/ops/${a.id}/cancel` : `/m/deploy/transfers/${a.id}/cancel`
  await post(url).catch(() => {})
}

export function closeActivity(key) {
  const a = list.find((x) => x.key === key)
  if (a && !isFinished(a)) return
  clearTimeout(timers.get(key))
  timers.delete(key)
  list = list.filter((x) => x.key !== key)
}

// resetActivities vergisst alles (Abmelden); auf dem Server laufen die Aktionen weiter.
export function resetActivities() {
  for (const timer of timers.values()) clearTimeout(timer)
  timers.clear()
  waiters.clear()
  list = []
}

export function closeFinished() {
  list = list.filter((a) => !isFinished(a))
}
