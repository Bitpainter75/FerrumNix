// Angaben über die Installation aus GET /api/instance (auch ohne Anmeldung): Name, öffentliche
// Adresse, Vorgaben für Sprache und Erscheinungsbild, Regeln für Freigabelinks. Reaktiv, damit
// eine Änderung im Einstellungsdialog sofort überall ankommt.

export const instance = $state({
  name: 'FerrumNix',
  publicUrl: '',
  defaultLanguage: '',
  defaultTheme: 'dark',
  defaultAccent: '#F08A1A',
  sharesEnabled: true,
  shareMaxDays: 0,
  // Vorgabe für neue Beobachtungen in Minuten; 0 heißt 6 Stunden.
  watchDefaultMinutes: 0,
  // Tage, die Gelöschtes im Papierkorb bleibt.
  trashDays: 30,
  // Mindestlänge neuer Kennwörter.
  minPasswordLength: 8,
  // Es gibt Passkeys für die Anmeldung; erst dann zeigt die Anmeldeseite den Knopf.
  passkeyLogin: false,
  // Version des eigenen Logos; leer heißt FerrumNix-Logo.
  logo: '',
  // Das Symbol der installierten App folgt dem Logo; false trotz Logo heißt, dass der Server es
  // nicht selbst erzeugen kann (SVG) und noch eine PNG-Fassung braucht.
  appIcon: false,
})

// logoUrl ist die Adresse des Logos: das eigene der Installation mit Version (darf der Browser
// dauerhaft behalten, eine neue Version ändert die Adresse), sonst das FerrumNix-Logo.
export function logoUrl(version = instance.logo, fallback = '/icon.svg') {
  return version ? `/api/instance/logo?v=${encodeURIComponent(version)}` : fallback
}

// applyFavicon setzt das Symbol im Browser-Tab auf das eigene Logo bzw. zurück auf die
// ursprünglichen Symbole aus index.html.
function applyFavicon() {
  if (typeof document === 'undefined') return
  for (const link of document.querySelectorAll('link[rel~="icon"]')) {
    if (!link.dataset.fnxOrig) link.dataset.fnxOrig = link.getAttribute('href') || ''
    if (instance.logo) {
      link.setAttribute('href', logoUrl())
      link.removeAttribute('type')
      link.removeAttribute('sizes')
    } else {
      link.setAttribute('href', link.dataset.fnxOrig)
    }
  }
}

// applyInstance übernimmt eine Antwort des Servers und setzt den Seitentitel.
export function applyInstance(data) {
  if (!data) return
  for (const k of Object.keys(instance)) if (data[k] !== undefined) instance[k] = data[k]
  if (typeof document !== 'undefined') {
    const name = instance.name || 'FerrumNix'
    document.title = name
    // Name der App auf dem iPhone, wenn sie zum Home-Bildschirm hinzugefügt wird.
    document.querySelector?.('meta[name="apple-mobile-web-app-title"]')?.setAttribute('content', name)
  }
  applyFavicon()
}

export async function loadInstance(fetchImpl = globalThis.fetch) {
  try {
    const res = await fetchImpl('/api/instance', { credentials: 'same-origin' })
    if (res.ok) applyInstance(await res.json())
  } catch {
    // Ohne Antwort bleiben die Vorgaben.
  }
  return instance
}

// publicOrigin ist der Anfang von Links, die man weitergibt: die öffentliche Adresse aus den
// Einstellungen, sonst die Adresse, unter der die Seite gerade geöffnet ist.
export function publicOrigin() {
  if (instance.publicUrl) return instance.publicUrl
  return typeof location === 'undefined' ? '' : location.origin
}
