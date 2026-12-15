// Freigabelinks: Verwaltung (angemeldet) und die öffentlichen Adressen einer Freigabe.
import { api } from './api.js'
import { instance, publicOrigin } from './instance.svelte.js'

// canShareLinks: Freigabelinks sind in dieser Installation erlaubt (cfg.shares.enabled). Sonst
// erscheint "Link teilen" nirgends. Liest reaktiven Zustand, wirkt also ohne Neuladen; Rechte
// für Konten, Senden und veröffentlichte Wikis hängen nicht daran. Der Server prüft selbst.
export const canShareLinks = () => instance.sharesEnabled !== false

const q = (o) => new URLSearchParams(Object.fromEntries(Object.entries(o).map(([k, v]) => [k, String(v)])))

// shareLink ist die Adresse, die man weitergibt.
export function shareLink(token, origin = publicOrigin()) {
  return `${origin}/s/${token}`
}

// shareToken liest das Kennzeichen aus einem Pfad der Oberfläche (/s/<token>), sonst null.
export function shareToken(pathname) {
  const m = /^\/s\/([A-Za-z0-9_-]{8,64})\/?$/.exec(pathname || '')
  return m ? m[1] : null
}

// Öffentliche Adressen innerhalb einer Freigabe; path ist relativ zum geteilten Ordner
// ("" bei einer einzelnen Datei).
export function publicUrls(token) {
  const base = `/api/p/files/s/${token}`
  return {
    info: base,
    unlock: `${base}/unlock`,
    list: (path) => `${base}/list?${q({ path })}`,
    file: (path) => `${base}/file?${q({ path })}`,
    download: (path) => `${base}/file?${q({ path, download: 1 })}`,
    // SVG zeigt die Kachel als Datei; das geht auch ohne Download (der Browser zeigt sie selbst).
    thumb: (path, size = 256, name = path) =>
      /\.svg$/i.test(name || '') ? `${base}/file?${q({ path })}` : `${base}/thumb?${q({ path, size })}`,
    preview: (path) => `${base}/preview?${q({ path })}`,
    zip: (path) => `${base}/zip?${q({ path })}`,
  }
}

// Vorgaben für die Gültigkeit eines Links, in Tagen; 0 heißt unbegrenzt.
export const expiryPresets = [1, 7, 30, 0]

// allowedExpiry sind die Vorgaben, die zur höchsten Gültigkeit aus den Einstellungen passen
// (maxDays 0 heißt: keine Grenze, auch unbegrenzt erlaubt). Liegt die Grenze zwischen zwei
// Vorgaben, wird sie selbst angeboten.
export function allowedExpiry(maxDays) {
  if (!maxDays || maxDays <= 0) return expiryPresets
  const out = expiryPresets.filter((d) => d > 0 && d <= maxDays)
  if (!out.includes(maxDays)) out.push(maxDays)
  return out.sort((a, b) => a - b)
}

// expiresAtFor rechnet eine Vorgabe in einen Zeitpunkt (Unix-Sekunden) um, 0 für unbegrenzt.
export function expiresAtFor(days, now = Date.now()) {
  return days > 0 ? Math.floor(now / 1000) + days * 86400 : 0
}

// isExpired: abgelaufen, wenn ein Ablauf gesetzt und erreicht ist.
export function isExpired(share, now = Date.now()) {
  return share.expiresAt > 0 && share.expiresAt * 1000 <= now
}

export function listShares(filter) {
  return api('GET', '/m/files/shares' + (filter ? `?${q(filter)}` : ''))
}

export function createShare(body) {
  return api('POST', '/m/files/shares', body)
}

export function updateShare(id, body) {
  return api('POST', `/m/files/shares/${id}`, body)
}

export function deleteShare(id) {
  return api('DELETE', `/m/files/shares/${id}`)
}

// copyText legt Text in die Zwischenablage; ohne sichere Verbindung gibt es die API nicht,
// dann über ein unsichtbares Textfeld.
export async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    ta.remove()
    return ok
  }
}

// shareLabel: Name einer Freigabe für Listen und Titel; eine Auswahl (kind "set") hat keinen
// eigenen Namen, nur die Zahl ihrer Dateien.
export function shareLabel(s, tr) {
  if (s?.kind === 'set' || s?.set) return tr('share.setTitle', { n: s.count ?? 0 })
  if (s?.docId && s?.docTitle) return s.docTitle
  return s?.name || ''
}
