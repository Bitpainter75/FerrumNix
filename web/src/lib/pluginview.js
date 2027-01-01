// Hilfen für die Darstellung von Plugins ohne Svelte (Kacheln der Übersicht), damit testbar.

// stateClass ordnet einen gemeldeten Zustand einer Farbe der Punkte (ov-dot) zu; Unbekanntes
// bleibt ohne Farbe.
export function stateClass(state) {
  return ['ok', 'warning', 'error', 'running'].includes(state) ? state : ''
}

// sparkPath baut den Pfad einer Verlaufslinie im Feld 100 mal 30. max: Obergrenze der Werte
// (etwa 100 bei Prozent); ohne sie der größte Wert. Höchstens die letzten 200 Punkte.
export function sparkPath(points, max) {
  const pts = (points || []).filter((x) => Number.isFinite(x)).slice(-200)
  if (pts.length < 2) return ''
  const lo = Math.min(0, ...pts)
  const hi = Number.isFinite(max) && max > lo ? max : Math.max(...pts)
  const span = hi - lo || 1
  const step = 100 / (pts.length - 1)
  return pts
    .map((v, i) => {
      const y = 30 - ((Math.min(v, hi) - lo) / span) * 30
      return (i === 0 ? 'M' : 'L') + (i * step).toFixed(2) + ' ' + y.toFixed(2)
    })
    .join(' ')
}

// trendPath zeichnet Prozentwerte ins Feld 100 mal 30: die Linie und die Fläche darunter, an Lücken
// (kein Messwert) unterbrochen. Ein einzelner Wert zwischen Lücken wird ein Punkt. Höchstens die
// letzten 200 Werte.
export function trendPath(values) {
  const list = (Array.isArray(values) ? values : []).slice(-200)
  const x = (i) => ((i / Math.max(1, list.length - 1)) * 100).toFixed(1)
  const y = (v) => (30 - Math.max(0, Math.min(100, v)) * 0.3).toFixed(1)
  let line = ''
  let area = ''
  for (let i = 0; i < list.length; i++) {
    if (!Number.isFinite(list[i])) continue
    const from = i
    let run = ''
    for (; i < list.length && Number.isFinite(list[i]); i++) run += (run ? 'L' : 'M') + x(i) + ' ' + y(list[i])
    line += i - from > 1 ? run : run + 'h0.1'
    if (i - from > 1) area += `${run}L${x(i - 1)} 30L${x(from)} 30Z`
  }
  return { line, area }
}

// splitFacts trennt die Zeilen einer Kachel: mit Verlauf (trend) ein Ring samt Kurve, sonst eine
// gewöhnliche Zeile.
export function splitFacts(rows) {
  const list = (Array.isArray(rows) ? rows : []).slice(0, 40)
  const gauge = (r) => Number.isFinite(r.pct) && Array.isArray(r.trend)
  return { gauges: list.filter(gauge), rows: list.filter((r) => !gauge(r)) }
}
