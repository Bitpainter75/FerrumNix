import { describe, expect, it } from 'vitest'
import { autoHides, chromeHideMs, exposureText, fileDetails, infoRows, photoDetails, resolutionText } from './photoinfo.js'

const t = (k) => k
const bytes = (n) => n + ' B'

describe('photoinfo', () => {
  it('blendet nur mit der Maus und ohne offene Details aus', () => {
    expect(chromeHideMs).toBe(5000)
    expect(autoHides('mouse', false)).toBe(true)
    expect(autoHides('mouse', true)).toBe(false)
    expect(autoHides('touch', false)).toBe(false)
  })

  it('schreibt die Auflösung mit Megapixeln', () => {
    expect(resolutionText(6000, 4000, 'en')).toBe('6000 x 4000, 24 MP')
    expect(resolutionText(3000, 2000, 'de')).toBe('3000 x 2000, 6 MP')
    expect(resolutionText(1920, 1080, 'de')).toBe('1920 x 1080, 2,1 MP')
    expect(resolutionText(200, 100, 'en')).toBe('200 x 100')
    expect(resolutionText(0, 100, 'en')).toBe('')
  })

  it('fasst die Belichtung zusammen', () => {
    expect(exposureText({ aperture: 2.8, exposure: '1/250', iso: 100, focal: 35 })).toBe('f/2.8, 1/250 s, ISO 100, 35 mm')
    expect(exposureText({ aperture: 0, exposure: '', iso: 0, focal: 4.2499 })).toBe('4.25 mm')
    expect(exposureText({})).toBe('')
  })

  it('übernimmt die Angaben der Sicht Fotos', () => {
    const d = photoDetails(
      {
        item: { name: 'IMG_1.CR3', path: 'Bilder/2024/IMG_1.CR3', w: 6000, h: 4000, size: 2048, pair: 'JPG', live: '', label: '#F08A1A' },
        areaName: 'Meine Dateien',
        takenSrc: 'name',
        camera: 'Canon EOS R6',
        lens: 'RF 35mm',
        aperture: 1.8,
        exposure: '1/60',
        iso: 800,
        focal: 35,
        keywords: [{ id: 1, name: 'Urlaub' }],
      },
      'Mo., 1. Mai 2024, 12:30',
    )
    expect(d.folder).toBe('Meine Dateien / Bilder/2024')
    expect(d.format).toBe('CR3')
    const rows = infoRows(d, t, 'de', bytes)
    expect(rows.map((r) => r.id)).toEqual(['folder', 'resolution', 'size', 'format', 'taken', 'camera', 'lens', 'exposure', 'keywords', 'label'])
    expect(rows.find((r) => r.id === 'format').value).toBe('CR3 + JPG')
    expect(rows.find((r) => r.id === 'taken').value).toBe('Mo., 1. Mai 2024, 12:30 (viewer.info.fromName)')
    expect(rows.find((r) => r.id === 'keywords')).toMatchObject({ type: 'chips', value: ['Urlaub'] })
    expect(rows.find((r) => r.id === 'label').value).toEqual({ hex: '#F08A1A', name: 'photos.label.orange' })
  })

  it('übernimmt die Angaben der Ablage samt Ort', () => {
    const d = fileDetails(
      { width: 800, height: 600, exif: { make: 'Apple', model: 'iPhone 15', fNumber: 1.6, exposureTime: '1/120', iso: 50, gpsLat: 52.5, gpsLon: 13.4 } },
      { name: 'a.jpg', path: 'a.jpg', size: 10 },
      '01.05.24, 12:30',
      'Familie',
    )
    expect(d.folder).toBe('Familie')
    const rows = infoRows(d, t, 'en', bytes)
    expect(rows.map((r) => r.id)).toEqual(['folder', 'resolution', 'size', 'format', 'taken', 'camera', 'exposure', 'place'])
    expect(rows.find((r) => r.id === 'camera').value).toBe('Apple iPhone 15')
    expect(rows.find((r) => r.id === 'place')).toMatchObject({ type: 'place', value: { lat: 52.5, lon: 13.4 } })
  })

  it('liefert ohne Angaben keine Zeilen', () => {
    expect(infoRows(null, t, 'en', bytes)).toEqual([])
    expect(infoRows(fileDetails({}, { name: 'x', path: 'x' }), t, 'en', bytes)).toEqual([])
  })
})
