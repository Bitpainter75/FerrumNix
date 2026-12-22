// Kalender: Aufrufe des Moduls calendar und reine Hilfen für Ansichten, Wiederholungen und das
// Ziehen im Wochenraster. Zeiten aus der API: ganztägig "JJJJ-MM-TT" (Ende einschließlich),
// sonst RFC 3339 mit Versatz.
import { api, get, ApiError } from './api.js'

const base = '/m/calendar'
export const calendarPath = '/calendar'

// --- Aufrufe ---

export const getCalendars = () => get(`${base}/calendars`)
// calendarList: nur die Liste der Kalender (die Antwort trägt daneben Geburtstage und Zeitzone).
export const calendarList = async (load = getCalendars) => (await load())?.calendars || []
export const createCalendar = (body) => api('POST', `${base}/calendars`, body)
export const updateCalendar = (id, body) => api('PUT', `${base}/calendars/${id}`, body)
export const deleteCalendar = (id) => api('DELETE', `${base}/calendars/${id}`)
export const setShares = (id, shares) => api('PUT', `${base}/calendars/${id}/shares`, { shares })
export const setHidden = (id, hidden) => api('PUT', `${base}/calendars/${id}/hidden`, { hidden })

// Abonnierte Kalender (.ics-Adresse oder CalDAV-Konto, nur lesbar).
export const testSubscription = (body) => api('POST', `${base}/subscriptions/test`, body)
export const createSubscription = (body) => api('POST', `${base}/subscriptions`, body)
export const updateSubscription = (id, body) => api('PUT', `${base}/subscriptions/${id}`, body)
export const checkSubscription = (id) => api('POST', `${base}/subscriptions/${id}/check`)
// subIntervals: Abstände der Abrufe in Minuten, wie subIntervals im Server.
export const subIntervals = [15, 30, 60, 180, 720, 1440]
export function intervalText(minutes, t) {
  if (minutes < 60) return t('calendar.subEveryMinutes', { n: minutes })
  if (minutes === 60) return t('calendar.subEveryHour')
  if (minutes === 1440) return t('calendar.subEveryDay')
  return t('calendar.subEveryHours', { n: minutes / 60 })
}
// plainHttp: das Kennwort ginge unverschlüsselt durchs Netz.
export const plainHttp = (url) => /^\s*http:\/\//i.test(url || '')

export const exportUrl = (id) => `/api${base}/calendars/${id}/export`

export function getEvents(from, to, calendars = null) {
  const q = new URLSearchParams({ from: toDateKey(from), to: toDateKey(to) })
  if (calendars) q.set('calendars', calendars.join(','))
  return get(`${base}/events?${q}`)
}
export const getUpcoming = (days = 14) => get(`${base}/upcoming?days=${days}`)
export const getTasks = (done = false) => get(`${base}/tasks${done ? '?done=1' : ''}`)
export function getObject(id, recurrence = 0) {
  return get(`${base}/objects/${id}${recurrence ? `?recurrence=${recurrence}` : ''}`)
}
export const createObject = (item) => api('POST', `${base}/objects`, item)
export const updateObject = (id, item) => api('PUT', `${base}/objects/${id}`, item)
export function deleteObject(id, { scope = '', recurrence = 0, etag = '' } = {}) {
  const q = new URLSearchParams()
  if (scope) q.set('scope', scope)
  if (recurrence) q.set('recurrence', String(recurrence))
  if (etag) q.set('etag', etag)
  const s = q.toString()
  return api('DELETE', `${base}/objects/${id}${s ? '?' + s : ''}`)
}
export const completeObject = (id, completed) => api('POST', `${base}/objects/${id}/complete`, { completed })
// Verknüpfte Mails: anhängen, lösen, Termine einer Mail suchen.
export const linkMail = (id, link) => api('POST', `${base}/objects/${id}/mails`, link)
export const unlinkMail = (id, account, messageId) =>
  api('DELETE', `${base}/objects/${id}/mails?${new URLSearchParams({ account: String(account), messageId })}`)
export const eventsForMail = (messageId) => get(`${base}/by-mail?${new URLSearchParams({ messageId })}`)

// mailLink: Adresse, die im Mail-Client eine Mail über ihre Message-ID öffnet.
export function mailLink(account, messageId) {
  return '/mail?' + new URLSearchParams({ account: String(account), mid: messageId })
}

// mailLinksPayload: Verweise für das Speichern (ohne "own", das nur der Server setzt).
export function mailLinksPayload(list) {
  return (list || []).map((l) => ({ account: l.account, messageId: l.messageId, subject: l.subject || '' }))
}

// linkCandidates: Termine zum Verknüpfen aus einer Liste von Vorkommen, je Termin einmal (das
// nächste Vorkommen), ohne Aufgaben und ohne schreibgeschützte, gefiltert nach Titel und Ort.
export function linkCandidates(items, q = '') {
  const needle = q.trim().toLowerCase()
  const seen = new Set()
  const out = []
  for (const it of [...(items || [])].sort((a, b) => (a.start || '').localeCompare(b.start || ''))) {
    if (it.kind === 'todo' || it.readOnly || seen.has(it.id)) continue
    if (needle && !`${it.summary || ''} ${it.location || ''}`.toLowerCase().includes(needle)) continue
    seen.add(it.id)
    out.push(it)
  }
  return out
}

// draftToItem baut aus der Vorbelegung einer Mail einen neuen Termin für den Dialog.
export function draftToItem(draft, calendarId) {
  const it = emptyItem(calendarId)
  it.summary = draft.summary || ''
  it.location = draft.location || ''
  it.description = draft.description || ''
  it.allDay = !!draft.allDay
  it.start = draft.start
  it.end = draft.end
  it.mails = draft.mail ? [draft.mail] : []
  return it
}

export const documentDraft = (area, path) => get(`${base}/document-draft?${new URLSearchParams({ area: String(area), path })}`)
export const getFeed = () => get(`${base}/feeds/birthdays`)
export const createFeed = () => api('POST', `${base}/feeds/birthdays`)
export const deleteFeed = () => api('DELETE', `${base}/feeds/birthdays`)

// importCalendar schickt eine .ics-Datei unverändert (Kopfzeile X-FerrumNix gegen CSRF).
export async function importCalendar(id, file, fetchImpl = globalThis.fetch) {
  const res = await fetchImpl(`/api${base}/calendars/${id}/import`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'X-FerrumNix': '1', 'Content-Type': 'text/calendar' },
    body: file,
  })
  let data = null
  try {
    data = await res.json()
  } catch {
    data = null
  }
  if (!res.ok) throw new ApiError(res.status, data && data.error)
  return data
}

// --- Adressen ---

// calendarLink baut eine Adresse der Seite: Ansicht, Tag und optional ein Termin zum Öffnen.
export function calendarLink({ mode = '', at = '', event = 0, recurrence = 0, doc = null } = {}) {
  const q = new URLSearchParams()
  if (mode) q.set('mode', mode)
  if (at) q.set('at', at)
  if (event) q.set('event', String(event))
  if (recurrence) q.set('recurrence', String(recurrence))
  if (doc) q.set('doc', `${doc.area}:${doc.path}`)
  const s = q.toString()
  return calendarPath + (s ? '?' + s : '')
}

// parseCalendarQuery liest die Angaben aus der Abfrage einer Adresse.
export function parseCalendarQuery(query) {
  const q = new URLSearchParams(query || '')
  const out = { mode: '', at: '', event: 0, recurrence: 0, doc: null }
  const mode = q.get('mode')
  if (modes.includes(mode)) out.mode = mode
  const at = q.get('at')
  if (at && /^\d{4}-\d{2}-\d{2}$/.test(at)) out.at = at
  out.event = Number(q.get('event')) || 0
  out.recurrence = Number(q.get('recurrence')) || 0
  const doc = q.get('doc')
  if (doc) {
    const i = doc.indexOf(':')
    const area = Number(doc.slice(0, i))
    const path = doc.slice(i + 1)
    if (i > 0 && area > 0 && path) out.doc = { area, path }
  }
  return out
}

// --- Datum ---

export const modes = ['month', 'week', 'day', 'agenda', 'tasks']

const pad = (n) => String(n).padStart(2, '0')

// toDateKey: "JJJJ-MM-TT" in der Ortszeit des Browsers.
export function toDateKey(d) {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

// fromDateKey: Mitternacht des Tags in Ortszeit.
export function fromDateKey(key) {
  const [y, m, d] = String(key).split('-').map(Number)
  return new Date(y, (m || 1) - 1, d || 1)
}

export function addDays(d, n) {
  const x = new Date(d.getFullYear(), d.getMonth(), d.getDate() + n, d.getHours(), d.getMinutes())
  return x
}

export function sameDay(a, b) {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
}

// startOfWeek: Montag der Woche (ISO), Mitternacht.
export function startOfWeek(d) {
  const day = (d.getDay() + 6) % 7
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() - day)
}

// monthGrid: sechs Wochen ab dem Montag vor dem Ersten des Monats.
export function monthGrid(year, month) {
  const first = startOfWeek(new Date(year, month, 1))
  const weeks = []
  for (let w = 0; w < 6; w++) {
    const days = []
    for (let i = 0; i < 7; i++) days.push(addDays(first, w * 7 + i))
    weeks.push(days)
  }
  return weeks
}

// viewRange: Zeitraum einer Ansicht um den Tag anchor (to ausschließlich).
export function viewRange(mode, anchor) {
  const a = new Date(anchor.getFullYear(), anchor.getMonth(), anchor.getDate())
  switch (mode) {
    case 'month': {
      const grid = monthGrid(a.getFullYear(), a.getMonth())
      return { from: grid[0][0], to: addDays(grid[5][6], 1) }
    }
    case 'week': {
      const from = startOfWeek(a)
      return { from, to: addDays(from, 7) }
    }
    case 'day':
      return { from: a, to: addDays(a, 1) }
    default:
      return { from: a, to: addDays(a, 30) }
  }
}

// shiftAnchor: einen Schritt vor (dir 1) oder zurück (-1) in der Ansicht.
export function shiftAnchor(mode, anchor, dir) {
  switch (mode) {
    case 'month':
      return new Date(anchor.getFullYear(), anchor.getMonth() + dir, 1)
    case 'week':
      return addDays(anchor, 7 * dir)
    case 'day':
      return addDays(anchor, dir)
    default:
      return addDays(anchor, 30 * dir)
  }
}

// parseTime liest eine Zeit der API in ein Date (ganztägig: Mitternacht Ortszeit).
export function parseTime(value, allDay) {
  if (!value) return null
  if (allDay || /^\d{4}-\d{2}-\d{2}$/.test(value)) return fromDateKey(value)
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? null : d
}

// toRFC3339 schreibt ein Date mit dem Versatz der Ortszeit des Browsers.
export function toRFC3339(d) {
  const off = -d.getTimezoneOffset()
  const sign = off >= 0 ? '+' : '-'
  const abs = Math.abs(off)
  return `${toDateKey(d)}T${pad(d.getHours())}:${pad(d.getMinutes())}:00${sign}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`
}

// timeOf und combine für die Felder des Dialogs ("HH:MM").
export const timeOf = (d) => `${pad(d.getHours())}:${pad(d.getMinutes())}`
export function combine(dateKey, hm) {
  const d = fromDateKey(dateKey)
  const [h, m] = String(hm || '0:0').split(':').map(Number)
  d.setHours(h || 0, m || 0, 0, 0)
  return d
}

// --- Termine je Tag ---

// byDay ordnet Vorkommen und Geburtstage den Tagen zu. Mehrtägige ganztägige Termine erscheinen
// an jedem Tag; Termine mit Uhrzeit am Tag ihres Beginns (und in der Woche an jedem berührten).
export function byDay(items, birthdays, days) {
  const map = new Map(days.map((d) => [toDateKey(d), { allDay: [], timed: [], birthdays: [] }]))
  for (const it of items || []) {
    const start = parseTime(it.start, it.allDay)
    const end = parseTime(it.end, it.allDay) || start
    if (!start) continue
    if (it.allDay || it.kind === 'todo') {
      for (let d = new Date(start); d <= end; d = addDays(d, 1)) {
        map.get(toDateKey(d))?.allDay.push(it)
        if (it.kind === 'todo') break
      }
    } else {
      let d = new Date(start.getFullYear(), start.getMonth(), start.getDate())
      for (let guard = 0; d < end || sameDay(d, start); guard++) {
        map.get(toDateKey(d))?.timed.push(it)
        d = addDays(d, 1)
        if (guard > 60) break
      }
    }
  }
  for (const b of birthdays || []) map.get(b.date)?.birthdays.push(b)
  return map
}

// layoutDay legt die Termine mit Uhrzeit eines Tags in Spalten nebeneinander, wenn sie sich
// überschneiden. top und height in Minuten ab Mitternacht des Tags (abgeschnitten auf den Tag).
export function layoutDay(items, day) {
  const dayStart = new Date(day.getFullYear(), day.getMonth(), day.getDate())
  const dayEnd = addDays(dayStart, 1)
  const evs = items
    .map((it) => {
      const s = parseTime(it.start, false)
      const e = parseTime(it.end, false) || s
      const from = Math.max(s, dayStart)
      const to = Math.min(Math.max(e, new Date(s.getTime() + 15 * 60000)), dayEnd)
      return { it, top: (from - dayStart) / 60000, bottom: (to - dayStart) / 60000 }
    })
    .sort((a, b) => a.top - b.top || b.bottom - a.bottom)
  const out = []
  let group = []
  let groupEnd = -1
  const flush = () => {
    const cols = []
    for (const g of group) {
      let c = cols.findIndex((end) => end <= g.top)
      if (c < 0) {
        c = cols.length
        cols.push(0)
      }
      cols[c] = g.bottom
      g.col = c
    }
    for (const g of group) out.push({ item: g.it, top: g.top, height: Math.max(g.bottom - g.top, 15), col: g.col, cols: cols.length })
    group = []
  }
  for (const e of evs) {
    if (group.length && e.top >= groupEnd) flush()
    group.push(e)
    groupEnd = Math.max(groupEnd, e.bottom)
  }
  if (group.length) flush()
  return out
}

// snapMinutes rundet eine Verschiebung im Raster (Pixel) auf step Minuten.
export function snapMinutes(px, pxPerHour, step = 15) {
  const minutes = (px / pxPerHour) * 60
  return Math.round(minutes / step) * step
}

// movedTimes verschiebt Beginn und Ende um Minuten und Tage (Ziehen im Wochenraster) bzw. ändert
// nur das Ende (Ziehen am unteren Rand). Das Ende bleibt mindestens 15 Minuten nach dem Beginn.
export function movedTimes(start, end, minutes, days = 0, resize = false) {
  const s = new Date(start)
  const e = new Date(end)
  if (resize) {
    const ne = new Date(e.getTime() + minutes * 60000)
    const min = new Date(s.getTime() + 15 * 60000)
    return { start: s, end: ne < min ? min : ne }
  }
  const ns = addDays(s, days)
  ns.setTime(ns.getTime() + minutes * 60000)
  const ne = addDays(e, days)
  ne.setTime(ne.getTime() + minutes * 60000)
  return { start: ns, end: ne }
}

// --- Texte ---

const weekdayOrder = ['MO', 'TU', 'WE', 'TH', 'FR', 'SA', 'SU']

// weekdayName: Kurzname eines Wochentags (MO..SU) in der Sprache lang.
export function weekdayName(code, lang, style = 'short') {
  const i = weekdayOrder.indexOf(code)
  // 2024-01-01 war ein Montag.
  return new Date(2024, 0, 1 + (i < 0 ? 0 : i)).toLocaleDateString(lang, { weekday: style })
}

// byDayCode des Wochentags eines Datums.
export const byDayCode = (d) => weekdayOrder[(d.getDay() + 6) % 7]

// nthOfMonth: welcher Wochentag im Monat (1..4, -1 für den letzten).
export function nthOfMonth(d) {
  const n = Math.floor((d.getDate() - 1) / 7) + 1
  const last = new Date(d.getFullYear(), d.getMonth() + 1, 0).getDate()
  return d.getDate() + 7 > last ? -1 : n
}

// ruleForm: die Felder des Dialogs zu einer Wiederholung.
export function ruleForm(rule) {
  return {
    repeat: rule ? rule.freq : 'none',
    interval: rule?.interval || 1,
    byDay: weekdayOrder.filter((d) => rule?.byDay?.includes(d)),
    monthlyMode: rule?.byDay?.length === 1 && rule.byDay[0].length > 2 ? 'nth' : 'day',
    endMode: rule?.count ? 'count' : rule?.until ? 'until' : 'never',
    count: rule?.count || 10,
    until: rule?.until || '',
  }
}

// buildRule: die Wiederholung aus den Feldern, bezogen auf den Tag des Beginns. "custom" bleibt
// die gespeicherte Regel.
export function buildRule(form, rule, startDay) {
  if (form.repeat === 'none') return null
  if (form.repeat === 'custom') return rule
  const r = { freq: form.repeat, interval: Math.max(1, Number(form.interval) || 1) }
  if (form.repeat === 'weekly' && form.byDay.length) r.byDay = weekdayOrder.filter((d) => form.byDay.includes(d))
  if (form.repeat === 'monthly') {
    if (form.monthlyMode === 'nth') r.byDay = [`${nthOfMonth(startDay)}${byDayCode(startDay)}`]
    else r.byMonthDay = startDay.getDate()
  }
  if (form.endMode === 'count') r.count = Math.max(1, Number(form.count) || 1)
  if (form.endMode === 'until' && form.until) r.until = form.until
  return r
}

// ruleToSave: solange an den Feldern nichts geändert wurde, die gespeicherte Regel selbst. Der
// Server lässt sie dann wörtlich stehen und nimmt sie mit, wenn sich der Tag verschiebt.
export function ruleToSave(form, rule, startDay) {
  const norm = (f) => JSON.stringify(Object.values({ ...f, interval: Number(f.interval), count: Number(f.count), byDay: weekdayOrder.filter((d) => f.byDay.includes(d)) }))
  return rule && norm(form) === norm(ruleForm(rule)) ? rule : buildRule(form, rule, startDay)
}

// ruleText beschreibt eine Wiederholung in einem Satz.
export function ruleText(rule, tr, lang) {
  if (!rule) return ''
  if (rule.freq === 'custom') return tr('calendar.rule.custom')
  const n = rule.interval > 1 ? rule.interval : 1
  let text = tr(`calendar.rule.every.${rule.freq}`, { n })
  if (rule.freq === 'weekly' && rule.byDay?.length) {
    text += ' ' + tr('calendar.rule.on', { days: rule.byDay.map((d) => weekdayName(d, lang)).join(', ') })
  }
  if (rule.freq === 'monthly' && rule.byDay?.length === 1 && /^-?\d/.test(rule.byDay[0])) {
    const code = rule.byDay[0]
    const nth = Number(code.slice(0, -2))
    text += ' ' + tr('calendar.rule.onNth', { nth: tr(`calendar.nth.${nth}`), day: weekdayName(code.slice(-2), lang, 'long') })
  } else if (rule.freq === 'monthly' && rule.byMonthDay) {
    text += ' ' + tr('calendar.rule.onDay', { day: rule.byMonthDay })
  }
  if (rule.count) text += ', ' + tr('calendar.rule.times', { n: rule.count })
  else if (rule.until) text += ', ' + tr('calendar.rule.until', { date: fromDateKey(rule.until).toLocaleDateString(lang) })
  return text
}

// alarmText beschreibt eine Erinnerung (Minuten vor Beginn).
export function alarmText(minutes, tr) {
  if (!minutes) return tr('calendar.alarm.atStart')
  if (minutes % 1440 === 0) return tr('calendar.alarm.days', { n: minutes / 1440 })
  if (minutes % 60 === 0) return tr('calendar.alarm.hours', { n: minutes / 60 })
  return tr('calendar.alarm.minutes', { n: minutes })
}

export const alarmPresets = [0, 5, 10, 15, 30, 60, 120, 1440, 2880, 10080]

// formatRange: Zeitangabe eines Termins für Listen.
export function formatRange(it, lang) {
  const s = parseTime(it.start, it.allDay)
  const e = parseTime(it.end, it.allDay)
  if (!s) return ''
  if (it.allDay) {
    if (!e || sameDay(s, e)) return s.toLocaleDateString(lang, { day: 'numeric', month: 'short' })
    return `${s.toLocaleDateString(lang, { day: 'numeric', month: 'short' })} - ${e.toLocaleDateString(lang, { day: 'numeric', month: 'short' })}`
  }
  const t = (d) => d.toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' })
  if (!e || sameDay(s, e)) return e && e > s ? `${t(s)} - ${t(e)}` : t(s)
  return `${s.toLocaleDateString(lang, { day: 'numeric', month: 'short' })} ${t(s)} - ${e.toLocaleDateString(lang, { day: 'numeric', month: 'short' })} ${t(e)}`
}

// --- Formular des Dialogs ---

// emptyItem: neuer Termin am Tag dateKey zur Stunde hour (Dauer eine Stunde).
export function emptyItem(calendarId, dateKey, hour = 9, kind = 'event') {
  const day = dateKey || toDateKey(new Date())
  const start = combine(day, `${hour}:00`)
  const end = new Date(start.getTime() + 3600000)
  const todo = kind === 'todo'
  return {
    id: 0,
    calendarId,
    kind,
    summary: '',
    location: '',
    description: '',
    allDay: todo,
    start: todo ? '' : toRFC3339(start),
    end: todo ? '' : toRFC3339(end),
    due: todo ? dateKey || '' : '',
    rule: null,
    alarms: kind === 'event' ? [15] : [],
    attendees: [],
    status: '',
    completed: false,
    priority: 0,
    doc: null,
    mails: [],
    etag: '',
  }
}

// formOf zerlegt ein Item für die Eingabefelder (Datum und Uhrzeit getrennt).
export function formOf(item) {
  const allDay = !!item.allDay
  const s = parseTime(item.start, allDay)
  const e = parseTime(item.end, allDay) || s
  const due = item.due ? parseTime(item.due, allDay || /^\d{4}-\d{2}-\d{2}$/.test(item.due)) : null
  return {
    startDate: s ? toDateKey(s) : '',
    startTime: s && !allDay ? timeOf(s) : '09:00',
    endDate: e ? toDateKey(e) : '',
    endTime: e && !allDay ? timeOf(e) : '10:00',
    dueDate: due ? toDateKey(due) : '',
    dueTime: due && item.due.length > 10 ? timeOf(due) : '',
  }
}

// itemFromForm baut die Zeiten des Items aus den Feldern zurück.
export function applyForm(item, f) {
  const out = { ...item }
  if (item.kind === 'todo') {
    out.start = ''
    if (!f.dueDate) {
      out.due = ''
      out.allDay = true
    } else if (f.dueTime) {
      out.due = toRFC3339(combine(f.dueDate, f.dueTime))
      out.allDay = false
    } else {
      out.due = f.dueDate
      out.allDay = true
    }
    return out
  }
  if (item.allDay) {
    out.start = f.startDate
    out.end = f.endDate && f.endDate >= f.startDate ? f.endDate : f.startDate
  } else {
    const s = combine(f.startDate, f.startTime)
    let e = combine(f.endDate || f.startDate, f.endTime)
    if (e < s) e = new Date(s.getTime() + 3600000)
    out.start = toRFC3339(s)
    out.end = toRFC3339(e)
  }
  return out
}

// writable: Kalender, in die das Konto schreiben darf und die die Art aufnehmen.
export function writableCalendars(calendars, kind) {
  return (calendars || []).filter((c) => c.level >= 2 && (c.kind === 'both' || c.kind === kind))
}

// --- Einladungen (Etappe 3 des Mail-Clients) ---

// attendeesFrom macht aus den Chips die Teilnehmer für den Server und behält den Status
// vorhandener Teilnehmer (sonst stünde nach jedem Speichern wieder "offen" da).
export function attendeesFrom(list, before = []) {
  const known = new Map((before || []).map((a) => [String(a.email || '').toLowerCase(), a]))
  return (list || [])
    .filter((a) => a && a.addr)
    .map((a) => {
      const prev = known.get(a.addr.toLowerCase())
      const out = { email: a.addr }
      const name = a.name || prev?.name || ''
      if (name) out.name = name
      if (prev?.status) out.status = prev.status
      return out
    })
}

// inviteAccounts sind die Postfächer, über die Einladungen gehen können (SMTP eingetragen).
export function inviteAccounts(accounts) {
  return (accounts || []).filter((a) => a.canSend && a.address)
}
