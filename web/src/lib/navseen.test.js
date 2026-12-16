import { describe, expect, it } from 'vitest'
import { badgeCount, badgeDot, badgeOf, badgeText, moreCount, sectionOf, sectionVisits, sinceQuery } from './navseen.js'

describe('navseen', () => {
  it('knows the sections with a badge', () => {
    expect(sectionOf('mail')).toBe('mail')
    expect(sectionOf('docs')).toBe('docs')
    expect(sectionOf('files')).toBe('')
    expect(sectionOf('')).toBe('')
  })

  it('marks the section left and the section opened', () => {
    expect(sectionVisits('files', 'mail')).toEqual(['mail'])
    expect(sectionVisits('mail', 'docs')).toEqual(['mail', 'docs'])
    expect(sectionVisits('watch', 'overview')).toEqual(['watch'])
    expect(sectionVisits('mail', 'mail')).toEqual([])
    expect(sectionVisits('', 'files')).toEqual([])
  })

  it('adds since to a path', () => {
    expect(sinceQuery('/m/watch/summary', 1800000000)).toBe('/m/watch/summary?since=1800000000')
    expect(sinceQuery('/x?a=1', 12.7)).toBe('/x?a=1&since=12')
    expect(sinceQuery('/x', 0)).toBe('/x')
    expect(sinceQuery('/x', undefined)).toBe('/x')
  })

  it('hides the badge of the open section', () => {
    const fresh = { docs: 2, mail: 5, watch: 0 }
    expect(badgeCount('mail', fresh, 'files')).toBe(5)
    expect(badgeCount('mail', fresh, 'mail')).toBe(0)
    expect(badgeCount('watch', fresh, '')).toBe(0)
    expect(badgeCount(undefined, fresh, '')).toBe(0)
    expect(badgeCount('docs', null, '')).toBe(0)
    expect(badgeText(7)).toBe('7')
    expect(badgeText(120)).toBe('99+')
  })

  it('sums the badges behind "more"', () => {
    const entries = [{ id: 'docs', badge: 'docs' }, { id: 'mail', badge: 'mail' }, { id: 'watch', badge: 'watch' }, { id: 'music' }]
    const fresh = { docs: 2, mail: 5, watch: 3 }
    const tabs = [{ id: 'overview' }, { id: 'files' }, entries[0], entries[1]]
    expect(moreCount(entries, tabs, fresh, '')).toBe(3)
    expect(moreCount(entries, tabs, fresh, 'watch')).toBe(0)
  })

  it('shows new documents once, at the inbox when the bar has it', () => {
    const docs = { id: 'docs', badge: 'docs' }
    const inbox = { id: 'inbox', badge: 'docs' }
    const fresh = { docs: 2 }
    expect([badgeOf(docs, [docs]), badgeOf(docs, [docs, inbox]), badgeOf(inbox, [docs, inbox])]).toEqual(['docs', '', 'docs'])
    // Beide nur in der Schublade: einmal. Einer davon unten: dort, nicht auch an "Mehr".
    expect(moreCount([docs, inbox], [], fresh, '')).toBe(2)
    expect(moreCount([docs, inbox], [docs], fresh, '')).toBe(0)
    expect(moreCount([docs], [inbox], fresh, '')).toBe(0)
    expect(moreCount([docs, inbox], [], fresh, 'docs')).toBe(0)
  })

  it('badgeDot zeigt Fehler von Beobachten nur ausserhalb des Abschnitts und nur neue', () => {
    expect(badgeDot('watch', { watchErrors: 1 }, 'files')).toBe(true)
    expect(badgeDot('watch', { watchErrors: 1 }, 'watch')).toBe(false)
    expect(badgeDot('watch', { watchErrors: 0 }, 'files')).toBe(false)
    expect(badgeDot('watch', {}, 'files')).toBe(false)
    expect(badgeDot('mail', { watchErrors: 3 }, 'files')).toBe(false)
  })
  it('sinceQuery haengt since auch an Wege mit Abfrage', () => {
    expect(sinceQuery('/m/watch/summary?counts=1', 5)).toBe('/m/watch/summary?counts=1&since=5')
  })
})
