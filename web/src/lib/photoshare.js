// Fotos teilen (Patrick, 2026-12-11): Link für ein Foto oder eine Auswahl (ShareDialog) und
// Senden der Bilddateien an Apps über die Teilen-Funktion des Geräts (Web Share).

// MAX_SEND: so viele Fotos gehen höchstens auf einmal an eine App (jede Datei wird erst geladen).
export const MAX_SEND = 20

// shareRef: was von einem Eintrag geteilt wird. Bei RAW mit JPEG gleichen Namens (pairPath) das
// JPEG, weil Empfänger es direkt ansehen können.
export function shareRef(it) {
  return { area: it.area, path: it.pairPath || it.path }
}

export function shareRefs(list) {
  const seen = new Set()
  const out = []
  for (const it of list || []) {
    const r = shareRef(it)
    const k = r.area + ':' + r.path
    if (seen.has(k)) continue
    seen.add(k)
    out.push(r)
  }
  return out
}

// canSendFiles: kann der Browser Dateien an Apps weitergeben?
export function canSendFiles(nav = typeof navigator === 'undefined' ? null : navigator) {
  if (!nav?.canShare || !nav?.share || typeof File === 'undefined') return false
  try {
    return nav.canShare({ files: [new File([''], 'x.jpg', { type: 'image/jpeg' })] })
  } catch {
    return false
  }
}

const nameOf = (p) => String(p).split('/').pop()

// sendFiles lädt die Dateien und gibt sie an das Teilen-Menü des Geräts. url(ref) liefert die
// Adresse einer Datei. Abbrechen durch den Benutzer ist kein Fehler (Rückgabe false).
export async function sendFiles(refs, url, nav = navigator, fetchImpl = fetch) {
  const files = []
  for (const r of refs) {
    const res = await fetchImpl(url(r), { credentials: 'same-origin' })
    if (!res.ok) throw new Error('fetch')
    const blob = await res.blob()
    files.push(new File([blob], nameOf(r.path), { type: blob.type || 'application/octet-stream' }))
  }
  if (!nav.canShare({ files })) throw new Error('unsupported')
  try {
    await nav.share({ files })
    return true
  } catch (err) {
    if (err?.name === 'AbortError') return false
    throw err
  }
}
