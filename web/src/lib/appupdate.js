// Neuer Stand (Patrick, 2026-12-11): der Server nennt in jeder Antwort unter /api/ die Kennung
// seines Baus (Kopfzeile X-FerrumNix-Build, Version und Bau wie pkgrel, "0.9.13-2"). Weicht sie
// von der ab, die beim Laden der Seite im Cookie fnx_build stand, läuft ein neues Abbild: dann bittet die
// Oberfläche um Neuladen. Reine Hilfen ohne Svelte, damit sie sich prüfen lassen.

export const BUILD_HEADER = 'X-FerrumNix-Build'

// buildFromCookie: Kennung aus dem Cookie fnx_build, das der Server mit der Seite setzt.
export function buildFromCookie(cookie) {
  for (const part of String(cookie || '').split(';')) {
    const [k, ...v] = part.trim().split('=')
    if (k === 'fnx_build') return decodeURIComponent(v.join('='))
  }
  return ''
}

// isOtherBuild: nur mit beiden Kennungen; "anders" genügt (auch ein Zurückrollen ist ein neuer
// Stand).
export function isOtherBuild(own, server) {
  return !!own && !!server && own !== String(server).trim()
}

// buildLabel: Version und Bau für die Anzeige ("0.9.13-2"), ohne Bau nur die Version.
export function buildLabel(version, build) {
  if (!version) return ''
  return build ? version + '-' + build : version
}
