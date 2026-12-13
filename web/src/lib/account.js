// Bereich "Konto": die Seiten, die früher als Dialoge aus dem Kontomenü kamen (Erscheinungsbild,
// Benachrichtigungen, Offline, Geräte und App-Kennwörter, Wiederherstellungscodes, Über
// FerrumNix). Ohne Svelte, damit testbar.

// Alle Seiten in der Reihenfolge der Leiste; totp: nur mit eingerichtetem zweiten Faktor.
export const accountPages = [
  { id: 'appearance', icon: 'palette', label: 'appearance.title' },
  { id: 'language', icon: 'globe', label: 'frame.language' },
  { id: 'navigation', icon: 'sidebar', label: 'navlayout.title' },
  { id: 'password', icon: 'password', label: 'password.title' },
  { id: 'passkeys', icon: 'fingerprint', label: 'passkeys.title' },
  { id: 'notifications', icon: 'bell', label: 'push.title' },
  { id: 'offline', icon: 'download', label: 'offline.title' },
  { id: 'devices', icon: 'devices', label: 'apppw.title' },
  { id: 'recovery', icon: 'key', label: 'recovery.title', totp: true },
  { id: 'about', icon: 'info', label: 'about.title' },
]

// accountPagesFor: die Seiten, die ein Konto sieht.
export function accountPagesFor(me) {
  return accountPages.filter((p) => !p.totp || !!me?.totpEnabled)
}

// accountPath: Adresse einer Seite des Kontos ('' heißt die erste).
export function accountPath(page = '') {
  return page ? `/account/${page}` : '/account'
}

// accountPage: die gültige Seite zu einer Angabe aus der Adresse; Unbekanntes und Seiten, die das
// Konto nicht sieht, ergeben die erste Seite.
export function accountPage(page, me) {
  const list = accountPagesFor(me)
  return list.find((p) => p.id === page)?.id || list[0].id
}
