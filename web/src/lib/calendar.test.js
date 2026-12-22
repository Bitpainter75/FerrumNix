import { describe, it, expect } from 'vitest'
import {
  calendarList,
  toDateKey,
  monthGrid,
  viewRange,
  shiftAnchor,
  startOfWeek,
  byDay,
  layoutDay,
  snapMinutes,
  movedTimes,
  ruleText,
  ruleForm,
  buildRule,
  ruleToSave,
  alarmText,
  nthOfMonth,
  calendarLink,
  parseCalendarQuery,
  toRFC3339,
  formOf,
  applyForm,
  emptyItem,
  writableCalendars,
  subIntervals,
  intervalText,
  plainHttp,
} from './calendar.js'

const tr = (key, vars = {}) => key + (Object.keys(vars).length ? JSON.stringify(vars) : '')

describe('calendar ranges', () => {
  it('builds a month grid starting on Monday', () => {
    const g = monthGrid(2026, 11) // Dezember 2026, der 1. ist ein Dienstag
    expect(g).toHaveLength(6)
    expect(toDateKey(g[0][0])).toBe('2026-11-30')
    expect(toDateKey(g[0][1])).toBe('2026-12-01')
    expect(g.every((w) => w.length === 7)).toBe(true)
  })

  it('computes the range of each view', () => {
    const a = new Date(2026, 11, 3)
    expect(toDateKey(viewRange('week', a).from)).toBe('2026-11-30')
    expect(toDateKey(viewRange('week', a).to)).toBe('2026-12-07')
    expect(toDateKey(viewRange('day', a).to)).toBe('2026-12-04')
    expect(toDateKey(viewRange('agenda', a).to)).toBe('2027-01-02')
    expect(toDateKey(viewRange('month', a).to)).toBe('2027-01-11')
    expect(toDateKey(startOfWeek(new Date(2026, 11, 6)))).toBe('2026-11-30') // Sonntag
  })

  it('shifts the anchor per view', () => {
    const a = new Date(2026, 0, 31)
    expect(toDateKey(shiftAnchor('month', a, 1))).toBe('2026-02-01')
    expect(toDateKey(shiftAnchor('week', a, -1))).toBe('2026-01-24')
    expect(toDateKey(shiftAnchor('day', a, 1))).toBe('2026-02-01')
  })
})

describe('placing events', () => {
  it('spreads multi-day all-day events and timed events over days', () => {
    const days = [new Date(2026, 11, 1), new Date(2026, 11, 2), new Date(2026, 11, 3)]
    const items = [
      { id: 1, allDay: true, start: '2026-12-01', end: '2026-12-02', kind: 'event' },
      { id: 2, allDay: false, start: toRFC3339(new Date(2026, 11, 2, 23, 0)), end: toRFC3339(new Date(2026, 11, 3, 1, 0)), kind: 'event' },
      { id: 3, allDay: true, start: '2026-12-03', end: '2026-12-03', kind: 'todo' },
    ]
    const map = byDay(items, [{ date: '2026-12-03', name: 'Oma' }], days)
    expect(map.get('2026-12-01').allDay.map((i) => i.id)).toEqual([1])
    expect(map.get('2026-12-02').allDay.map((i) => i.id)).toEqual([1])
    expect(map.get('2026-12-02').timed.map((i) => i.id)).toEqual([2])
    expect(map.get('2026-12-03').timed.map((i) => i.id)).toEqual([2])
    expect(map.get('2026-12-03').allDay.map((i) => i.id)).toEqual([3])
    expect(map.get('2026-12-03').birthdays).toHaveLength(1)
  })

  it('lays out overlapping events in columns', () => {
    const day = new Date(2026, 11, 1)
    const at = (h, m = 0) => toRFC3339(new Date(2026, 11, 1, h, m))
    const out = layoutDay(
      [
        { id: 'a', start: at(9), end: at(10) },
        { id: 'b', start: at(9, 30), end: at(11) },
        { id: 'c', start: at(12), end: at(13) },
      ],
      day,
    )
    const by = Object.fromEntries(out.map((o) => [o.item.id, o]))
    expect(by.a.top).toBe(540)
    expect(by.a.cols).toBe(2)
    expect(by.b.col).toBe(1)
    expect(by.c.cols).toBe(1)
    expect(by.c.height).toBe(60)
  })

  it('snaps and moves when dragging', () => {
    expect(snapMinutes(50, 48)).toBe(60)
    expect(snapMinutes(10, 48)).toBe(15)
    const s = new Date(2026, 11, 1, 9, 0)
    const e = new Date(2026, 11, 1, 10, 0)
    const moved = movedTimes(s, e, 30, 1)
    expect(moved.start.getDate()).toBe(2)
    expect(moved.start.getHours()).toBe(9)
    expect(moved.start.getMinutes()).toBe(30)
    const resized = movedTimes(s, e, -60, 0, true)
    expect((resized.end - resized.start) / 60000).toBe(15)
  })
})

describe('texts', () => {
  it('describes repeat rules', () => {
    expect(ruleText({ freq: 'weekly', interval: 2, byDay: ['MO'] }, tr, 'de')).toContain('calendar.rule.every.weekly{"n":2}')
    expect(ruleText({ freq: 'monthly', interval: 1, byDay: ['-1FR'] }, tr, 'de')).toContain('calendar.nth.-1')
    expect(ruleText({ freq: 'yearly', interval: 1, count: 5 }, tr, 'de')).toContain('calendar.rule.times{"n":5}')
    expect(ruleText({ freq: 'custom', raw: 'FREQ=DAILY;BYHOUR=9' }, tr, 'de')).toBe('calendar.rule.custom')
    expect(ruleText(null, tr, 'de')).toBe('')
  })

  it('describes alarms', () => {
    expect(alarmText(0, tr)).toBe('calendar.alarm.atStart')
    expect(alarmText(1440, tr)).toBe('calendar.alarm.days{"n":1}')
    expect(alarmText(120, tr)).toBe('calendar.alarm.hours{"n":2}')
    expect(alarmText(15, tr)).toBe('calendar.alarm.minutes{"n":15}')
  })

  it('finds the nth weekday of a month', () => {
    expect(nthOfMonth(new Date(2026, 11, 8))).toBe(2)
    expect(nthOfMonth(new Date(2026, 11, 29))).toBe(-1)
  })
})

describe('links and forms', () => {
  it('round-trips calendar links', () => {
    const link = calendarLink({ mode: 'week', at: '2026-12-01', event: 5, recurrence: 99, doc: { area: 2, path: 'A/b c.pdf' } })
    const q = parseCalendarQuery(link.split('?')[1])
    expect(q).toEqual({ mode: 'week', at: '2026-12-01', event: 5, recurrence: 99, doc: { area: 2, path: 'A/b c.pdf' } })
    expect(parseCalendarQuery('mode=evil&at=x').mode).toBe('')
  })

  it('splits and rebuilds times for the dialog', () => {
    const item = emptyItem(1, '2026-12-01', 10)
    const f = formOf(item)
    expect(f.startDate).toBe('2026-12-01')
    expect(f.startTime).toBe('10:00')
    expect(f.endTime).toBe('11:00')
    f.endTime = '09:00' // vor dem Beginn: eine Stunde nach dem Beginn
    const back = applyForm(item, f)
    expect(new Date(back.end) - new Date(back.start)).toBe(3600000)
    const allDay = applyForm({ ...item, allDay: true }, { ...f, endDate: '2026-11-30' })
    expect(allDay.end).toBe('2026-12-01')
    const todo = applyForm(emptyItem(1, '2026-12-01', 9, 'todo'), { dueDate: '2026-12-05', dueTime: '' })
    expect(todo.due).toBe('2026-12-05')
    expect(todo.allDay).toBe(true)
  })

  it('offers only writable calendars that accept the kind', () => {
    const cals = [
      { id: 1, level: 3, kind: 'both' },
      { id: 2, level: 1, kind: 'both' },
      { id: 3, level: 2, kind: 'todo' },
    ]
    expect(writableCalendars(cals, 'event').map((c) => c.id)).toEqual([1])
    expect(writableCalendars(cals, 'todo').map((c) => c.id)).toEqual([1, 3])
  })
})

import { attendeesFrom, inviteAccounts } from './calendar.js'

describe('Einladungen', () => {
  it('keeps the status of known attendees', () => {
    const before = [{ email: 'Ben@example.org', name: 'Ben', status: 'ACCEPTED' }]
    expect(attendeesFrom([{ addr: 'ben@example.org' }, { name: 'Cara', addr: 'cara@example.org' }, { addr: '' }], before)).toEqual([
      { email: 'ben@example.org', name: 'Ben', status: 'ACCEPTED' },
      { email: 'cara@example.org', name: 'Cara' },
    ])
    expect(attendeesFrom([], null)).toEqual([])
  })

  it('offers only mailboxes that can send', () => {
    expect(inviteAccounts([{ id: 1, canSend: true, address: 'a@x' }, { id: 2, canSend: false, address: 'b@x' }, { id: 3, canSend: true, address: '' }]).map((a) => a.id)).toEqual([1])
  })
})

import { linkCandidates, draftToItem, mailLink, mailLinksPayload } from './calendar.js'

describe('mail links', () => {
  it('lists each event once, sorted, without tasks and read-only, filtered', () => {
    const items = [
      { id: 2, kind: 'event', summary: 'Zahnarzt', start: '2026-12-05T10:00:00+01:00' },
      { id: 1, kind: 'event', summary: 'Planung', location: 'Rathaus', start: '2026-12-03T14:30:00+01:00' },
      { id: 1, kind: 'event', summary: 'Planung', location: 'Rathaus', start: '2026-12-10T14:30:00+01:00' },
      { id: 3, kind: 'todo', summary: 'Aufgabe', start: '' },
      { id: 4, kind: 'event', summary: 'Fremd', start: '2026-12-01', readOnly: true },
    ]
    expect(linkCandidates(items).map((i) => i.id)).toEqual([1, 2])
    expect(linkCandidates(items, 'rathaus').map((i) => i.id)).toEqual([1])
    expect(linkCandidates(items, 'xyz')).toEqual([])
  })

  it('builds a new item from a mail draft', () => {
    const it = draftToItem({ summary: 'Planung', location: 'Rathaus', description: 'Von: Bob', allDay: true, start: '2026-12-03', end: '2026-12-03', mail: { account: 10, messageId: 'a@b', subject: 'Re: Planung' } }, 7)
    expect(it.calendarId).toBe(7)
    expect(it.allDay).toBe(true)
    expect(it.start).toBe('2026-12-03')
    expect(it.mails).toEqual([{ account: 10, messageId: 'a@b', subject: 'Re: Planung' }])
  })

  it('builds links and payloads', () => {
    expect(mailLink(10, 'a@b')).toBe('/mail?account=10&mid=a%40b')
    expect(mailLinksPayload([{ account: 1, messageId: 'x', subject: 'S', own: true }])).toEqual([{ account: 1, messageId: 'x', subject: 'S' }])
  })
})

it('calendarList liefert nur die Liste aus der Antwort', async () => {
  expect(await calendarList(async () => ({ calendars: [{ id: 1 }], birthdays: {}, timezone: 'Europe/Berlin' }))).toEqual([{ id: 1 }])
  expect(await calendarList(async () => ({}))).toEqual([])
})

describe('Abos', () => {
  it('nennt die Abstände und erkennt unverschlüsselte Adressen', () => {
    const t = (key, p) => key + (p ? p.n : '')
    expect(subIntervals.map((m) => intervalText(m, t))).toEqual([
      'calendar.subEveryMinutes15',
      'calendar.subEveryMinutes30',
      'calendar.subEveryHour',
      'calendar.subEveryHours3',
      'calendar.subEveryHours12',
      'calendar.subEveryDay',
    ])
    expect([' http://nas/', 'https://nas/', 'nas/cal', ''].map(plainHttp)).toEqual([true, false, false, false])
  })
})

describe('Wiederholung im Dialog', () => {
  const tuesday = new Date(2026, 11, 8)
  it('gibt die gespeicherte Regel zurück, solange nichts daran geändert wurde', () => {
    for (const rule of [
      { freq: 'monthly', interval: 1, byDay: ['1TU'] },
      { freq: 'monthly', interval: 1 },
      { freq: 'weekly', byDay: ['TH', 'TU'], until: '2027-01-31' },
      { freq: 'custom', raw: 'FREQ=DAILY;BYDAY=MO,TU' },
    ]) {
      const form = ruleForm(rule)
      expect(ruleToSave(form, rule, tuesday)).toBe(rule)
      // Hin und zurück geklickt, Zahlen als Text aus dem Feld: weiter dieselbe Regel.
      expect(ruleToSave({ ...form, interval: String(form.interval), byDay: [...form.byDay].reverse() }, rule, tuesday)).toBe(rule)
    }
    expect(ruleToSave(ruleForm(null), null, tuesday)).toBe(null)
  })
  it('baut geänderte Regeln aus den Feldern', () => {
    const rule = { freq: 'monthly', interval: 1, byDay: ['1TU'] }
    expect(ruleToSave({ ...ruleForm(rule), interval: 2 }, rule, tuesday)).toEqual({ freq: 'monthly', interval: 2, byDay: ['2TU'] })
    expect(ruleToSave({ ...ruleForm(rule), repeat: 'none' }, rule, tuesday)).toBe(null)
    const form = { ...ruleForm(null), repeat: 'weekly', byDay: ['SU', 'MO'], endMode: 'count', count: '3' }
    expect(buildRule(form, null, tuesday)).toEqual({ freq: 'weekly', interval: 1, byDay: ['MO', 'SU'], count: 3 })
  })
})
