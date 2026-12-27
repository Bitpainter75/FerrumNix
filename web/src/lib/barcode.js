// Barcodes von Waren lesen: EAN-13, EAN-8, UPC-A, UPC-E, in reinem JavaScript für Browser ohne
// BarcodeDetector (Safari, Firefox). Eigener kleiner Leser statt einer Bibliothek: er vergleicht die
// Kanten auf Bruchteile eines Bildpunkts genau und kommt so auch mit unscharfen, verrauschten und
// gedrehten Bildern zurecht. Diese Datei kommt ohne Browser aus (Vitest); Kamera und Auswahl des
// Lesers stehen in barcodescan.js.

import { checkDigit, expandUpcE, normalizeBarcode } from './gtin.js'

const checked = (code) => checkDigit(code.slice(0, -1)) === Number(code.at(-1))

// --- Muster ---

// Breiten der vier Streifen je Ziffer (Satz L; R hat dieselben Breiten, G die umgekehrte Folge).
const L = ['3211', '2221', '2122', '1411', '1132', '1231', '1114', '1312', '1213', '3112'].map((s) => [...s].map(Number))
const G = L.map((p) => [...p].reverse())
// Folge aus L und G in der linken Hälfte: erste Ziffer eines EAN-13 (1 heißt G).
const first13 = ['000000', '001011', '001101', '001110', '010011', '011001', '011100', '010101', '010110', '011010']
// Dasselbe beim UPC-E: Prüfziffer bei Systemziffer 0 (bei 1 umgekehrt).
const lastE = ['111000', '110100', '110010', '110001', '101100', '100110', '100011', '101010', '101001', '100101']

// Verschmierte Bilder machen alle dunklen Streifen gleichmäßig breiter oder schmaler (bias). Wie stark,
// verraten die Randzeichen, deren Streifen alle eine Einheit breit sind; davon darf eine Ziffer nur
// wenig abweichen. Erst das trennt 1 von 7 und 2 von 8, die sich sonst nur darin unterscheiden.
function cost(w, p, dark, bias) {
  const s = dark ? 1 : -1
  const b0 = w[0] - p[0]
  const b1 = w[1] - p[1]
  const b2 = w[2] - p[2]
  const b3 = w[3] - p[3]
  const own = (s * (b0 - b1 + b2 - b3)) / 4
  const d = own - bias
  return (b0 - s * own) ** 2 + (b1 + s * own) ** 2 + (b2 - s * own) ** 2 + (b3 + s * own) ** 2 + 2 * d * d
}

// digitAt liest eine Ziffer aus vier Streifen ab Stelle i: {d, g, c} oder null. both: L und G.
function digitAt(runs, i, both, dark, module, bias) {
  const t = runs[i] + runs[i + 1] + runs[i + 2] + runs[i + 3]
  if (!(t > module * 5.2 && t < module * 9)) return null
  const w = [0, 1, 2, 3].map((k) => (runs[i + k] * 7) / t)
  let best = null
  let second = Infinity
  for (let g = 0; g < (both ? 2 : 1); g++) {
    for (let d = 0; d < 10; d++) {
      const c = cost(w, g ? G[d] : L[d], dark, bias)
      if (!best || c < best.c) {
        second = best ? best.c : Infinity
        best = { d, g, c }
      } else if (c < second) second = c
    }
  }
  return best.c < 1 && second - best.c > 0.2 ? best : null
}

// biasOf: um wie viel dunkle Streifen zu breit sind (in Einheiten), aus den Randzeichen parts
// ([Stelle, Zahl der Streifen]).
function biasOf(runs, parts, module) {
  let dark = 0
  let light = 0
  let nd = 0
  let nl = 0
  for (const [i, n] of parts) {
    for (let k = i; k < i + n; k++) {
      if (k % 2) {
        dark += runs[k]
        nd++
      } else {
        light += runs[k]
        nl++
      }
    }
  }
  return (dark / nd - light / nl) / 2 / module
}

// guard: sind n Streifen ab i alle etwa eine Einheit breit?
function guard(runs, i, n, module) {
  let sum = 0
  for (let k = i; k < i + n; k++) {
    if (!(runs[k] > module * 0.2 && runs[k] < module * 2.1)) return false
    sum += runs[k]
  }
  return Math.abs(sum / n - module) < module * 0.45
}

const quiet = (w, module, n) => w === undefined || w > module * n

function digitsAt(runs, i, n, both, dark, module, bias) {
  let digits = ''
  let set = ''
  let c = 0
  for (let k = 0; k < n; k++) {
    const r = digitAt(runs, i + 4 * k, both, dark, module, bias)
    if (!r) return null
    digits += r.d
    set += r.g
    c += r.c
  }
  return { digits, set, c }
}

// decodeRuns sucht in einer Folge von Streifen (runs, der erste mit dem Index 0 hell) einen Code.
// Liefert {code, format} (code in der Form von normalizeBarcode) oder null.
export function decodeRuns(runs) {
  for (let s = 1; s + 26 < runs.length; s += 2) {
    const m = (runs[s] + runs[s + 1] + runs[s + 2]) / 3
    if (!quiet(s > 1 ? runs[s - 1] : undefined, m, 4)) continue
    if (!guard(runs, s, 3, m)) continue
    const at = s + 3
    // EAN-13 und UPC-A: sechs Ziffern, Mitte (5), sechs Ziffern, Ende (3).
    if (at + 56 <= runs.length && guard(runs, at + 24, 5, m) && guard(runs, at + 53, 3, m) && quiet(runs[at + 56], m, 3)) {
      const bias = biasOf(runs, [[s, 3], [at + 24, 5], [at + 53, 3]], m)
      const l = digitsAt(runs, at, 6, true, false, m, bias)
      const f = l ? first13.indexOf(l.set) : -1
      const r = f >= 0 && digitsAt(runs, at + 29, 6, false, true, m, bias)
      const code = r ? f + l.digits + r.digits : ''
      if (code && checked(code)) return { code, format: 'ean_13' }
    }
    // EAN-8: vier Ziffern, Mitte, vier Ziffern, Ende.
    if (at + 40 <= runs.length && guard(runs, at + 16, 5, m) && guard(runs, at + 37, 3, m) && quiet(runs[at + 40], m, 4)) {
      const bias = biasOf(runs, [[s, 3], [at + 16, 5], [at + 37, 3]], m)
      const l = digitsAt(runs, at, 4, false, false, m, bias)
      const r = l && digitsAt(runs, at + 21, 4, false, true, m, bias)
      const code = r ? l.digits + r.digits : ''
      if (code && checked(code)) return { code, format: 'ean_8' }
    }
    // UPC-E: sechs Ziffern, Ende (6).
    if (at + 30 <= runs.length && guard(runs, at + 24, 6, m) && quiet(runs[at + 30], m, 4)) {
      const l = digitsAt(runs, at, 6, true, false, m, biasOf(runs, [[s, 3], [at + 24, 6]], m))
      if (l) {
        const inv = [...l.set].map((x) => (x === '1' ? '0' : '1')).join('')
        const p = lastE.indexOf(l.set)
        const q = lastE.indexOf(inv)
        const raw = p >= 0 ? '0' + l.digits + p : q >= 0 ? '1' + l.digits + q : ''
        const code = raw && normalizeBarcode(raw, 'upc_e')
        if (code) return { code, format: 'upc_e' }
      }
    }
  }
  return null
}

// --- Bild ---

// runsOf macht aus den Helligkeiten einer Linie die Streifenbreiten: abwechselnd hell und dunkel,
// beginnend mit hell. Eine Kante liegt dort, wo die Helligkeit die Mitte zwischen dem hellen und
// dem dunklen Gipfel links und rechts von ihr kreuzt; Schwankungen unter minStep gelten als Rauschen.
export function runsOf(line, minStep) {
  const ext = []
  let dir = 0
  let lo = 0
  let hi = 0
  for (let i = 1; i < line.length; i++) {
    const v = line[i]
    if (dir >= 0) {
      if (v > line[hi]) hi = i
      if (line[hi] - v > minStep) {
        ext.push(hi)
        dir = -1
        lo = i
        continue
      }
    }
    if (dir <= 0) {
      if (v < line[lo]) lo = i
      if (v - line[lo] > minStep) {
        ext.push(lo)
        dir = 1
        hi = i
      }
    }
  }
  ext.push(dir >= 0 ? hi : lo)
  if (ext.length < 20) return []
  const edges = []
  for (let k = 0; k + 1 < ext.length; k++) {
    const a = ext[k]
    const b = ext[k + 1]
    const mid = (line[a] + line[b]) / 2
    const falling = line[a] > line[b]
    let i = a
    while (i < b && (falling ? line[i + 1] > mid : line[i + 1] < mid)) i++
    const span = line[i + 1] - line[i]
    edges.push(i + (span ? (mid - line[i]) / span : 0.5))
  }
  const runs = []
  // Vor der ersten Kante hell? Sonst ein leerer heller Streifen, damit die Folge stimmt.
  if (line[ext[0]] > line[ext[1]]) runs.push(edges[0])
  else runs.push(0, edges[0])
  for (let k = 1; k < edges.length; k++) runs.push(edges[k] - edges[k - 1])
  runs.push(line.length - 1 - edges[edges.length - 1])
  return runs
}

// grayOf: Helligkeit je Bildpunkt aus RGBA.
export function grayOf(data, width, height) {
  const g = new Float32Array(width * height)
  for (let i = 0, j = 0; i < g.length; i++, j += 4) g[i] = 0.299 * data[j] + 0.587 * data[j + 1] + 0.114 * data[j + 2]
  return g
}

// sampleLine liest eine Linie durch das Bild mit dem Winkel cos/sin im Abstand off von der Mitte und
// mittelt quer dazu über depth Punkte (die Streifen sind lang, das dämpft Rauschen).
function sampleLine(gray, width, height, cos, sin, off, depth, step) {
  const cx = width / 2 - sin * off
  const cy = height / 2 + cos * off
  // Strecke, die im Bild liegt.
  let from = -Infinity
  let to = Infinity
  for (const [c, d, max] of [[cx, cos, width - 2], [cy, sin, height - 2]]) {
    if (Math.abs(d) < 1e-6) {
      if (c < 1 || c > max) return null
      continue
    }
    const a = (1 - c) / d
    const b = (max - c) / d
    from = Math.max(from, Math.min(a, b))
    to = Math.min(to, Math.max(a, b))
  }
  const n = Math.floor((to - from) / step)
  if (!(n > 90)) return null
  const out = new Float32Array(n)
  for (let k = 0; k < depth; k++) {
    const q = (k - (depth - 1) / 2) * 1.5
    let x = cx + cos * from - sin * q
    let y = cy + sin * from + cos * q
    for (let i = 0; i < n; i++, x += cos * step, y += sin * step) {
      const xi = Math.max(0, Math.min(width - 2, x | 0))
      const yi = Math.max(0, Math.min(height - 2, y | 0))
      const fx = x - xi
      const fy = y - yi
      const p = yi * width + xi
      out[i] += (gray[p] * (1 - fx) + gray[p + 1] * fx) * (1 - fy) + (gray[p + width] * (1 - fx) + gray[p + width + 1] * fx) * fy
    }
  }
  for (let i = 0; i < n; i++) out[i] /= depth
  return out
}

// smooth glättet eine Linie mit 1 2 1.
function smooth(line) {
  const out = new Float32Array(line.length)
  out[0] = line[0]
  out[line.length - 1] = line[line.length - 1]
  for (let i = 1; i < line.length - 1; i++) out[i] = (line[i - 1] + 2 * line[i] + line[i + 1]) / 4
  return out
}

// sharpen hebt Kanten einer unscharfen Linie an: der Unterschied zum Mittel über eine Umgebung von r
// Punkten zählt zusätzlich amount mal. Auf den Bereich der Linie begrenzt, sonst bekäme die helle Fläche
// neben dem Code einen Saum, der wie ein weiterer Streifen aussieht.
function sharpen(line, r, amount) {
  let mean = line
  // Zweimal gemittelt kommt einer Glocke nahe genug.
  for (let pass = 0; pass < 2; pass++) {
    const out = new Float32Array(line.length)
    let sum = 0
    const n = 2 * r + 1
    for (let i = -r; i <= r; i++) sum += mean[Math.max(0, i)]
    for (let i = 0; i < line.length; i++) {
      out[i] = sum / n
      sum += mean[Math.min(line.length - 1, i + r + 1)] - mean[Math.max(0, i - r)]
    }
    mean = out
  }
  let lo = Infinity
  let hi = -Infinity
  for (const v of line) {
    if (v < lo) lo = v
    if (v > hi) hi = v
  }
  return line.map((v, i) => Math.max(lo, Math.min(hi, v + amount * (v - mean[i]))))
}

function spread(line) {
  let lo = 255
  let hi = 0
  for (const v of line) {
    if (v < lo) lo = v
    if (v > hi) hi = v
  }
  return hi - lo
}

// passes: dieselbe Linie wie sie ist, geglättet (Rauschen) und geschärft (Unschärfe).
const passes = [
  (raw) => [raw, 0.22],
  (raw, soft) => [soft, 0.12],
  (raw, soft) => [smooth(smooth(soft)), 0.06],
  (raw, soft) => [sharpen(soft, 2, 2), 0.2],
  (raw, soft) => [sharpen(soft, 2, 5), 0.2],
  (raw, soft) => [sharpen(smooth(soft), 3, 8), 0.2],
]

const angles = [0, 90, 8, -8, 82, 98, 16, -16, 74, 106, 25, -25, 65, 115, 35, -35, 55, 125, 45, 135]

// decodeGray sucht einen Barcode im Bild. Ein Ergebnis gilt erst, wenn mehrere Linien dasselbe
// lesen: zwei bei 13 Stellen, drei bei den kurzen Codes, deren Prüfziffer weniger sagt.
export function decodeGray(gray, width, height, { lines = 15 } = {}) {
  const votes = new Map()
  for (const deg of angles) {
    const cos = Math.cos((deg * Math.PI) / 180)
    const sin = Math.sin((deg * Math.PI) / 180)
    const reach = (Math.abs(sin) * width + Math.abs(cos) * height) / 2
    for (let n = 0; n < lines; n++) {
      // Von der Mitte nach außen, dort zielt man hin.
      const off = (((n + 1) >> 1) * (n % 2 ? 1 : -1) * reach * 1.7) / lines
      const raw = sampleLine(gray, width, height, cos, sin, off, 7, 1)
      if (!raw) continue
      const s = spread(raw)
      if (s < 24) continue
      const soft = smooth(raw)
      for (const make of passes) {
        const [line, part] = make(raw, soft)
        const runs = runsOf(line, Math.max(5, s * part))
        if (runs.length < 33) continue
        const r = decodeRuns(runs) || decodeRuns(reversed(runs))
        if (!r) continue
        const key = r.format + r.code
        const v = (votes.get(key) || 0) + 1
        votes.set(key, v)
        if (v >= (r.format === 'ean_13' ? 2 : 3)) return r
        break
      }
    }
  }
  return null
}

function reversed(runs) {
  const out = [...runs].reverse()
  // Wieder mit hell beginnen (die Folge wechselt immer).
  if (runs.length % 2 === 0) out.unshift(0)
  return out
}

export const decodePixels = (data, width, height, opts) => decodeGray(grayOf(data, width, height), width, height, opts)

// --- Zeichnen (für Tests) ---

// encodeModules liefert die Einheiten eines Codes als Text aus 0 und 1 (13, 8 oder UPC-E mit acht Stellen).
export function encodeModules(code, format = '') {
  const bits = (p, dark) => p.map((n, i) => ((i % 2 === 0) === dark ? '1' : '0').repeat(n)).join('')
  const left = (d, g) => bits(g ? G[d] : L[d], false)
  if (format === 'upc_e') {
    const set = code[0] === '1' ? [...lastE[code[7]]].map((x) => (x === '1' ? '0' : '1')) : [...lastE[code[7]]]
    return '101' + set.map((g, i) => left(code[i + 1], g === '1')).join('') + '010101'
  }
  const half = code.length === 13 ? 6 : 4
  const body = code.length === 13 ? code.slice(1) : code
  const set = code.length === 13 ? first13[code[0]] : '0000'
  return '101' + [...body.slice(0, half)].map((d, i) => left(d, set[i] === '1')).join('') + '01010' + [...body.slice(half)].map((d) => bits(L[d], true)).join('') + '101'
}
