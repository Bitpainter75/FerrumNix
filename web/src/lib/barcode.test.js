import { describe, expect, it } from 'vitest'
import { decodePixels, encodeModules } from './barcode.js'
import { checkDigit, expandUpcE, normalizeBarcode } from './gtin.js'

// Fester Zufall, damit jeder Lauf dieselben Bilder prüft.
let seed = 11
const rnd = () => (seed = (seed * 48271) % 2147483647) / 2147483647
const gauss = () => Math.sqrt(-2 * Math.log(rnd() + 1e-9)) * Math.cos(2 * Math.PI * rnd())

// render zeichnet einen Code als Aufkleber auf unruhigen Grund: gedreht, unscharf, verrauscht.
function render(mods, { W = 640, H = 360, mod = 3, deg = 0, blur = 0, noise = 0, lo = 30, hi = 225, shade = 0 } = {}) {
  const c = Math.cos((deg * Math.PI) / 180)
  const s = Math.sin((deg * Math.PI) / 180)
  const w = mods.length * mod
  const half = 30 * mod
  let g = new Float32Array(W * H)
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      let v = 0
      for (const dy of [0.25, 0.75]) {
        for (const dx of [0.17, 0.5, 0.83]) {
          const px = x + dx - W / 2
          const py = y + dy - H / 2
          const u = px * c + py * s + w / 2
          const t = Math.abs(-px * s + py * c)
          if (t < half && u >= 0 && u < w) v += mods[Math.floor(u / mod)] === '1' ? lo : hi
          else v += t < half + 12 && u > -11 * mod && u < w + 11 * mod ? hi : 110 + 60 * Math.sin(x / 9) * Math.cos(y / 13)
        }
      }
      g[y * W + x] = v / 6
    }
  }
  if (blur) {
    const r = Math.ceil(blur * 3)
    const k = Array.from({ length: 2 * r + 1 }, (_, i) => Math.exp(-((i - r) ** 2) / 2 / blur / blur))
    const sum = k.reduce((a, b) => a + b)
    for (const [dx, dy] of [[1, 0], [0, 1]]) {
      const o = new Float32Array(W * H)
      for (let y = 0; y < H; y++) {
        for (let x = 0; x < W; x++) {
          let v = 0
          for (let i = -r; i <= r; i++) v += k[i + r] * g[Math.min(H - 1, Math.max(0, y + dy * i)) * W + Math.min(W - 1, Math.max(0, x + dx * i))]
          o[y * W + x] = v / sum
        }
      }
      g = o
    }
  }
  const d = new Uint8ClampedArray(W * H * 4)
  for (let i = 0; i < W * H; i++) {
    d[i * 4] = d[i * 4 + 1] = d[i * 4 + 2] = g[i] * (1 - (shade * (i % W)) / W) + gauss() * noise
    d[i * 4 + 3] = 255
  }
  return [d, W, H]
}

const codes = [
  ['4006381333931', ''],
  ['9780201379624', ''],
  ['96385074', ''],
  ['01234565', 'upc_e'],
]
const cases = {
  klar: {}, schmal: { mod: 1.6 }, 'leicht gedreht': { deg: 8 }, schräg: { deg: -20 }, hochkant: { deg: 90, mod: 2 }, 'auf dem Kopf': { deg: 180 },
  unscharf: { blur: 1.6 }, verrauscht: { noise: 22 }, 'wenig Kontrast': { lo: 95, hi: 150, noise: 5 }, Schatten: { shade: 0.6, noise: 5 },
  'gedreht, unscharf und verrauscht': { deg: 5, blur: 1.2, noise: 8, mod: 2.6, shade: 0.2 },
}

describe('Barcodes aus Bildern', () => {
  for (const [name, o] of Object.entries(cases)) {
    it(name, () => {
      for (const [code, format] of codes) {
        const want = normalizeBarcode(code, format)
        expect(want).not.toBe('')
        expect(decodePixels(...render(encodeModules(code, format), o))?.code, code).toBe(want)
      }
    })
  }

  it('findet nichts, wo nichts ist', () => {
    for (let i = 0; i < 4; i++) expect(decodePixels(...render('0'.repeat(95), { noise: 25, deg: i * 13 }))).toBeNull()
  })

  it('liest keinen Code mit falscher Prüfziffer', () => {
    expect(decodePixels(...render(encodeModules('4006381333932')))).toBeNull()
  })
})

describe('Prüfziffer und einheitliche Form', () => {
  it('EAN und UPC', () => {
    expect(checkDigit('400638133393')).toBe(1)
    expect(normalizeBarcode('4006381333931')).toBe('4006381333931')
    expect(normalizeBarcode(' 4006381-333931 ')).toBe('4006381333931')
    expect(normalizeBarcode('4006381333932')).toBe('')
    expect(normalizeBarcode('036000291452')).toBe('0036000291452')
    expect(normalizeBarcode('96385074')).toBe('96385074')
    expect(expandUpcE('01234565')).toBe('012345000065')
    expect(normalizeBarcode('01234565')).toBe('0012345000065')
    for (const bad of ['', 'abc', '123', '0000000000000', null]) expect(normalizeBarcode(bad)).toBe('')
  })
})
