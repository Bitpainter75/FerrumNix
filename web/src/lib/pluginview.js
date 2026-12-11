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
