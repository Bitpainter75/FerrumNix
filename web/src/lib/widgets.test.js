import { describe, it, expect, beforeAll } from 'vitest'
import { weatherKind, weatherIcon, weatherTextKey, temp, windDirection, upcomingDays, todayOf, placeLabel, notePlace, noteDirs, defaultNotePath } from './widgets.js'
import { iconMap } from './iconmap.js'
import { _messages, loadAllLanguages } from './i18n.js'

beforeAll(() => loadAllLanguages())

describe('weather codes', () => {
  it('maps WMO codes to kinds and icons', () => {
    expect(weatherKind(0)).toBe('clear')
    expect(weatherIcon(0, true)).toBe('sun')
    expect(weatherIcon(0, false)).toBe('moon')
    expect(weatherIcon(2, false)).toBe('cloud-moon')
    expect(weatherIcon(3)).toBe('cloud')
    expect(weatherIcon(45)).toBe('cloud-fog')
    expect(weatherIcon(63)).toBe('cloud-rain')
    expect(weatherIcon(81)).toBe('cloud-rain')
    expect(weatherIcon(75)).toBe('cloud-snow')
    expect(weatherIcon(99)).toBe('cloud-lightning')
    expect(weatherIcon(1234)).toBe('cloud')
    expect(weatherIcon(null)).toBe('cloud')
  })

  it('has an icon drawing and a text in every language for every code', () => {
    for (let c = 0; c <= 99; c++) {
      expect(iconMap[weatherIcon(c, true)]).toBeTruthy()
      expect(iconMap[weatherIcon(c, false)]).toBeTruthy()
      for (const msgs of Object.values(_messages)) expect(msgs[weatherTextKey(c)], weatherTextKey(c)).toBeTruthy()
    }
    expect(weatherTextKey(65)).toBe('weather.code.rainHeavy')
    expect(weatherTextKey(2)).toBe('weather.code.partlyCloudy')
  })
})

describe('weather formatting', () => {
  it('rounds temperatures', () => {
    expect(temp(3.4)).toBe('3°')
    expect(temp(-0.4)).toBe('0°')
    expect(temp(-1.6)).toBe('-2°')
    expect(temp(null)).toBe('')
    expect(temp(undefined)).toBe('')
  })

  it('names wind directions', () => {
    expect(windDirection(0)).toBe('n')
    expect(windDirection(250)).toBe('w')
    expect(windDirection(359)).toBe('n')
    expect(windDirection(-90)).toBe('w')
    expect(windDirection(null)).toBe('')
    for (const msgs of Object.values(_messages)) for (const d of ['n', 'ne', 'e', 'se', 's', 'sw', 'w', 'nw']) expect(msgs['weather.dir.' + d]).toBeTruthy()
  })

  it('picks today and the following days', () => {
    const w = {
      current: { time: '2026-11-30T14:00' },
      days: ['2026-11-30', '2026-12-01', '2026-12-02', '2026-12-03', '2026-12-04', '2026-12-05'].map((date) => ({ date })),
    }
    expect(todayOf(w).date).toBe('2026-11-30')
    expect(upcomingDays(w).map((d) => d.date)).toEqual(['2026-12-01', '2026-12-02', '2026-12-03', '2026-12-04', '2026-12-05'])
    expect(upcomingDays(w, 2).length).toBe(2)
    expect(upcomingDays({ days: w.days }).length).toBe(5)
    expect(upcomingDays(null)).toEqual([])
    expect(todayOf({ days: [] })).toBe(null)
  })

  it('labels places', () => {
    expect(placeLabel({ name: 'Berlin', admin: 'Berlin', country: 'Deutschland' })).toBe('Berlin, Deutschland')
    expect(placeLabel({ name: 'Springfield', admin: 'Illinois', country: 'USA' })).toBe('Springfield, Illinois, USA')
    expect(placeLabel(null)).toBe('')
  })
})

describe('note place', () => {
  const areas = [{ id: 4, own: false }, { id: 7, own: true }]

  it('defaults to the own personal area', () => {
    expect(notePlace({}, areas)).toEqual({ area: 7, path: defaultNotePath })
    expect(notePlace(null, areas)).toEqual({ area: 7, path: 'Notizen/Pinnwand.md' })
    expect(notePlace({ noteArea: 4, notePath: 'Team/Notiz.md' }, areas)).toEqual({ area: 4, path: 'Team/Notiz.md' })
    expect(notePlace({}, [])).toEqual({ area: 0, path: defaultNotePath })
  })

  it('lists folders to create before the first save', () => {
    expect(noteDirs('Notizen/Pinnwand.md')).toEqual([{ dir: '', name: 'Notizen' }])
    expect(noteDirs('a/b/c.md')).toEqual([
      { dir: '', name: 'a' },
      { dir: 'a', name: 'b' },
    ])
    expect(noteDirs('c.md')).toEqual([])
  })
})
