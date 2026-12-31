// Sprungleiste am Rand langer Listen: Buchstaben oder Zeit, je nach Sortierung. Hier nur die
// Rechnungen; gezeichnet wird sie von views/JumpRail.svelte, an eine Liste gehängt von
// views/JumpList.svelte (Musik, Bücher, Kontakte) bzw. im Raster der Fotos.
//
// marks: {kind: 'letter'|'time', items: [{label, at}]}, at ist die Stelle in der sortierten Liste.
// Seitenweise geladene Listen bekommen sie vom Server (internal/jumpmarks), aus genau der Liste,
// aus der auch die Seiten kommen.

export const RAIL_PAD = 10

// railY: Lage auf der Leiste für eine Stelle im Inhalt (proportional zum Scrollbereich).
export function railY(contentY, railHeight, range) {
  const f = Math.min(1, Math.max(0, contentY / Math.max(1, range)))
  return RAIL_PAD + f * Math.max(1, railHeight - 2 * RAIL_PAD)
}

// contentAt: Umkehrung von railY (y relativ zur Leiste).
export function contentAt(y, railHeight, range) {
  const f = Math.min(1, Math.max(0, (y - RAIL_PAD) / Math.max(1, railHeight - 2 * RAIL_PAD)))
  return f * range
}

// railMarks: Jahreszahlen (mit mindestens 16 px Abstand) und, wenn Platz ist, ein Punkt je Monat.
// rows sind die Zeilen des Rasters mit dem Monat ihres ersten Eintrags (month: "2024-05").
export function railMarks(rows, railHeight, range) {
  const years = []
  const months = []
  let lastYear = ''
  let lastMonth = ''
  for (const row of rows) {
    const month = row.month || ''
    if (!month || month === lastMonth) continue
    lastMonth = month
    const year = month.slice(0, 4)
    const at = railY(row.y, railHeight, range)
    if (year !== lastYear) {
      lastYear = year
      years.push({ at, year })
    } else months.push(at)
  }
  const placed = []
  for (const y of years) {
    if (placed.length && y.at - placed[placed.length - 1].at < 16) continue
    if (y.at > railHeight - 6) continue
    placed.push(y)
  }
  const dots = []
  if (months.length && railHeight / (months.length + years.length) >= 7) {
    for (const at of months) if (!placed.some((p) => Math.abs(p.at - at) < 9)) dots.push(at)
  }
  return { years: placed, dots }
}

// Buchstaben ohne Zerlegung in Unicode; in internal/jumpmarks gleich halten.
const PLAIN = { ß: 'S', æ: 'A', œ: 'O', ø: 'O', ł: 'L', đ: 'D', ð: 'D', ı: 'I', þ: 'T' }

// letterOf ist der Buchstabe zu einem Namen: Buchstaben mit Zeichen wie ihr Grundbuchstabe (Ä bei
// A), auch kyrillisch oder griechisch. Ziffern, Zeichen, Leeres und Schriften ohne Groß und Klein
// stehen unter "#".
export function letterOf(name) {
  const c = [...String(name || '').trim()][0]
  if (!c) return '#'
  const low = [...c.normalize('NFD')][0].toLowerCase()
  if (PLAIN[low]) return PLAIN[low]
  const up = low.toUpperCase()
  return up !== low ? up : '#'
}

// letterMarks: Marken einer ganz geladenen, nach Namen sortierten Liste.
export function letterMarks(items, nameOf) {
  const out = []
  items.forEach((it, at) => {
    const label = letterOf(nameOf(it))
    if (!out.length || out[out.length - 1].label !== label) out.push({ label, at })
  })
  return { kind: 'letter', items: out }
}

// canJump: erst ab zwei verschiedenen Beschriftungen lohnt die Leiste.
export function canJump(marks) {
  return new Set((marks?.items || []).map((m) => m.label).filter(Boolean)).size > 1
}

// wantsRail: nur bei langen Listen, ab zwei Bildschirmhöhen. Wo sie schon steht, bleibt sie bis
// 1,6 Höhen: sie macht die Liste schmaler und damit niedriger oder höher und flackerte sonst.
export function wantsRail(listHeight, viewHeight, shown) {
  return viewHeight > 0 && listHeight >= viewHeight * (shown ? 1.6 : 2)
}

// jumpLabels: was auf der Leiste steht. ys sind die Stellen der Marken im Inhalt (px). Buchstaben
// mit mindestens 14 px Abstand, die übrigen als Punkt, wo Platz ist; Jahre wie bei den Fotos.
// y an einer Beschriftung ist die genaue Stelle, zu der ein Tipp darauf führt.
export function jumpLabels(marks, ys, railHeight, range) {
  const items = marks?.items || []
  if (marks?.kind === 'time') {
    const { years, dots } = railMarks(items.map((m, i) => ({ y: ys[i] || 0, month: m.label })), railHeight, range)
    const labels = years.map((l) => ({ at: l.at, text: l.year, y: ys[items.findIndex((m) => m.label.startsWith(l.year))] || 0 }))
    return { labels, dots }
  }
  const labels = []
  const dots = []
  items.forEach((m, i) => {
    const y = ys[i] || 0
    const at = railY(y, railHeight, range)
    const last = labels[labels.length - 1]
    if (!last || at - last.at >= 14) labels.push({ at, text: m.label, y })
    else if (at - last.at >= 9 && (!dots.length || at - dots[dots.length - 1] >= 7)) dots.push(at)
  })
  return { labels, dots: dots.filter((d) => !labels.some((l) => Math.abs(l.at - d) < 9)) }
}

// markAt: die Marke, in deren Abschnitt die Stelle y des Inhalts liegt (ys aufsteigend).
export function markAt(ys, y) {
  let lo = 0
  let hi = ys.length - 1
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1
    if (ys[mid] <= y + 1) lo = mid
    else hi = mid - 1
  }
  return lo
}

// labelNear: Beschriftung unter dem Finger, sonst null.
export function labelNear(labels, y, reach = 7) {
  let best = null
  for (const l of labels) if (Math.abs(l.at - y) <= reach && (!best || Math.abs(l.at - y) < Math.abs(best.at - y))) best = l
  return best
}
