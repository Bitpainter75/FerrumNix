import { describe, it, expect } from 'vitest'
import { zoomAt, clampPan, rotatedFit, quarterTurn } from './zoom.js'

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

describe('rotated image', () => {
  it('swaps width and height for quarter turns', () => {
    expect(quarterTurn(90)).toBe(true)
    expect(quarterTurn(270)).toBe(true)
    expect(quarterTurn(180)).toBe(false)
    expect(quarterTurn(0)).toBe(false)
    // Querformat 4000 x 3000 im Rahmen 1000 x 800: gedreht 3000 x 4000, Faktor 0,2
    expect(rotatedFit(4000, 3000, 1000, 800, 90)).toEqual({ w: 600, h: 800, imgW: 800, imgH: 600 })
    expect(rotatedFit(4000, 3000, 1000, 800, 270)).toEqual({ w: 600, h: 800, imgW: 800, imgH: 600 })
    // 180 Grad wie ungedreht: Faktor 0,25
    expect(rotatedFit(4000, 3000, 1000, 800, 180)).toEqual({ w: 1000, h: 750, imgW: 1000, imgH: 750 })
  })

  it('never enlarges and tolerates missing sizes', () => {
    expect(rotatedFit(300, 200, 1000, 800, 90)).toEqual({ w: 200, h: 300, imgW: 300, imgH: 200 })
    expect(rotatedFit(0, 0, 1000, 800, 90).w).toBe(0)
  })

  it('zooms and pans the rotated area like any other', () => {
    // Rahmen 1000 x 800, gedrehte Fläche 600 x 800 mittig bei 200/0.
    const fit = rotatedFit(4000, 3000, 1000, 800, 90)
    const b = { left: (1000 - fit.w) / 2, top: 0, w: fit.w, h: fit.h }
    const c = { left: 0, top: 0, width: 1000, height: 800 }
    // 2-fach um den Punkt 300/400 (in der Fläche 100/400): er bleibt unter dem Zeiger.
    const z = clampPan(zoomAt({ s: 1, x: 0, y: 0 }, 2, 300 - b.left, 400 - b.top), b, c)
    expect(z.s).toBe(2)
    // 1200 breit, also nicht mehr mittig: Kanten am Rahmen erlaubt, kein Rand innen.
    const left = b.left + z.x
    expect(left).toBeLessThanOrEqual(0)
    expect(left + fit.w * z.s).toBeGreaterThanOrEqual(1000)
    expect(b.top + z.y).toBeLessThanOrEqual(0)
    expect(b.top + z.y + fit.h * z.s).toBeGreaterThanOrEqual(800)
    // Um die Mitte (500/400, in der Fläche 300/400) greift keine Grenze: der Punkt bleibt stehen.
    const m = clampPan(zoomAt({ s: 1, x: 0, y: 0 }, 2, 500 - b.left, 400 - b.top), b, c)
    expect(b.left + m.x + 300 * m.s).toBe(500)
    expect(b.top + m.y + 400 * m.s).toBe(400)
  })
})
