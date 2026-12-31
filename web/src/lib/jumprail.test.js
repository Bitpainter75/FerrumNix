import { describe, it, expect } from 'vitest'
import { letterOf, letterMarks, canJump, wantsRail, jumpLabels, markAt, labelNear, railY } from './jumprail.js'

describe('jump rail', () => {
  it('knows letters like the server (internal/jumpmarks)', () => {
    const want = { Abba: 'A', ' Ärzte': 'A', Öz: 'O', ßa: 'S', Łódź: 'L', Ørsted: 'O', Æon: 'A', Кино: 'К', Йога: 'И', Ωmega: 'Ω', '99 Luftballons': '#', '(What)': '#', '': '#', 音楽: '#' }
    for (const [name, l] of Object.entries(want)) expect(letterOf(name), name).toBe(l)
  })

  it('marks where each letter starts', () => {
    expect(letterMarks(['1', 'a', 'Ä', 'b'], (x) => x).items).toEqual([{ label: '#', at: 0 }, { label: 'A', at: 1 }, { label: 'B', at: 3 }])
  })

  it('shows only for long lists with something to jump to', () => {
    expect(canJump(null)).toBe(false)
    expect(canJump({ items: [{ label: '2024' }, { label: '' }] })).toBe(false)
    expect(canJump({ items: [{ label: 'A' }, { label: 'B' }] })).toBe(true)
    expect(wantsRail(1900, 1000, false)).toBe(false)
    expect(wantsRail(1900, 1000, true)).toBe(true)
    expect(wantsRail(2000, 1000, false)).toBe(true)
  })

  it('thins crowded letters and keeps the exact place', () => {
    const marks = { kind: 'letter', items: ['A', 'B', 'C', 'D'].map((label, at) => ({ label, at })) }
    const { labels, dots } = jumpLabels(marks, [0, 5, 500, 1000], 600, 1000)
    expect(labels.map((l) => l.text)).toEqual(['A', 'C', 'D'])
    expect(labels[1].y).toBe(500)
    expect(dots).toEqual([])
  })

  it('labels years, also descending and with a part without date', () => {
    const marks = { kind: 'time', items: [{ label: '2024-05', at: 0 }, { label: '2024-01', at: 5 }, { label: '1999-12', at: 9 }, { label: '', at: 12 }] }
    const { labels, dots } = jumpLabels(marks, [0, 300, 600, 900], 600, 1000)
    expect(labels.map((l) => [l.text, l.y])).toEqual([['2024', 0], ['1999', 600]])
    expect(dots).toEqual([railY(300, 600, 1000)])
  })

  it('finds the section of a place and the label under the finger', () => {
    expect([0, 99, 100, 5000].map((y) => markAt([0, 100, 100, 300], y))).toEqual([0, 2, 2, 3])
    const labels = [{ at: 10, text: 'A' }, { at: 24, text: 'B' }]
    expect(labelNear(labels, 19).text).toBe('B')
    expect(labelNear(labels, 40)).toBe(null)
  })
})
