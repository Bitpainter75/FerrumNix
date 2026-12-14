// Benachrichtigungen an andere Dienste (internal/alerts): Aufrufe der Verwaltung und Hilfen für die
// Auswahl der Ereignisse. Gespeichert sind je Spalte nur die abgewählten, neue sind also an.
import { api, get, post } from './api.js'
import { textIn } from './plugins.js'

export const alertsPath = '/m/notifications'
export const appColumn = 'app'

const A = '/admin/alerts'
export const getAlerts = () => get(A)
export const addTarget = (name, url) => post(A + '/targets', { name, url })
export const updateTarget = (id, t) => api('PUT', `${A}/targets/${id}`, t)
export const removeTarget = (id) => api('DELETE', `${A}/targets/${id}`)
export const testTarget = (id) => post(`${A}/targets/${id}/test`, {})
export const setOff = (column, off) => api('PUT', `${A}/events/${column}`, { off })

// Beispiele für die häufigsten Dienste, zum Anklicken im Dialog.
export const examples = [
  { name: 'ntfy', url: 'ntfys://TOPIC' },
  { name: 'ntfy', key: 'alerts.exampleOwn', url: 'ntfys://USER:PASSWORD@ntfy.example.com/TOPIC' },
  { name: 'Telegram', url: 'tgram://BOT_TOKEN/CHAT_ID' },
  { name: 'Gotify', url: 'gotifys://gotify.example.com/TOKEN' },
  { name: 'Matrix', url: 'matrixs://USER:PASSWORD@matrix.example.com/#ROOM' },
  { name: 'Discord', url: 'discord://WEBHOOK_ID/WEBHOOK_TOKEN' },
  { name: 'Pushover', url: 'pover://USER_KEY@TOKEN' },
]
export const servicesUrl = 'https://appriseit.com/services/'

// columnsOf: die Spalten der Auswahl, zuerst die Mitteilungen der App.
export function columnsOf(view, appLabel) {
  return [
    { id: appColumn, label: appLabel, off: view?.appOff || [], enabled: true },
    ...(view?.targets || []).map((t) => ({ id: t.id, label: t.name, off: t.off || [], enabled: t.enabled })),
  ]
}

// groupsOf fasst die Ereignisse nach Herkunft zusammen, in der Reihenfolge des Servers. tr übersetzt
// die Namen des Kerns, Plugins bringen ihre eigenen mit.
export function groupsOf(events, lang, tr) {
  const out = []
  for (const e of events || []) {
    let g = out.find((x) => x.id === e.group)
    if (!g) {
      g = { id: e.group, label: e.groupName ? textIn(e.groupName, lang) : tr('alerts.group.' + e.group), events: [] }
      out.push(g)
    }
    g.events.push({ key: e.key, level: e.level, label: e.label ? textIn(e.label, lang) : tr('alerts.event.' + e.key) })
  }
  return out
}

// toggled gibt die abgewählten Ereignisse nach dem Umschalten von keys auf on zurück.
export function toggled(off, keys, on) {
  const set = new Set(off || [])
  for (const k of keys) on ? set.delete(k) : set.add(k)
  return [...set]
}

// stateOf: 'all', 'none' oder 'some' für eine Gruppe in einer Spalte.
export function stateOf(off, keys) {
  const n = keys.filter((k) => !(off || []).includes(k)).length
  return n === 0 ? 'none' : n === keys.length ? 'all' : 'some'
}
