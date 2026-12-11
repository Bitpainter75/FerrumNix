import { describe, it, expect } from 'vitest'
import { zoomAt, clampPan } from './zoom.js'

describe('zoom', () => {
  it('keeps the point under the cursor', () => {
    const z = zoomAt({ s: 1, x: 0, y: 0 }, 2, 100, 50)
    expect(z).toEqual({ s: 2, x: -100, y: -50 })
    // Bildpunkt (100, 50) liegt danach wieder bei 100, 50: x + s*u
    expect(z.x + z.s * 100).toBe(100)
  })

  it('limits the zoom and resets at 1', () => {
    expect(zoomAt({ s: 2, x: -40, y: -10 }, 0.5, 10, 10)).toEqual({ s: 1, x: 0, y: 0 })
    expect(zoomAt({ s: 1, x: 0, y: 0 }, 50, 0, 0).s).toBe(10)
  })

  it('keeps the image inside the frame', () => {
    // Bild 400 x 200 bei 100/100, Rahmen 600 x 400 bei 0/0, 2-fach: 800 x 400
    const b = { left: 100, top: 100, w: 400, h: 200 }
    const c = { left: 0, top: 0, width: 600, height: 400 }
    const z = clampPan({ s: 2, x: 500, y: -999 }, b, c)
    expect(z.x).toBe(-100) // linke Kante am Rahmen
    expect(z.y).toBe(-100) // Höhe passt genau: mittig
  })
})
