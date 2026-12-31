// Bereich "Konto": die Seiten, die früher als Dialoge aus dem Kontomenü kamen (Erscheinungsbild,
// Benachrichtigungen, Offline, Geräte und App-Kennwörter, Wiederherstellungscodes, Über
// FerrumNix). Ohne Svelte, damit testbar.

// Alle Seiten in der Reihenfolge der Leiste.
export const accountPages = [
  { id: 'appearance', icon: 'palette', label: 'appearance.title' },
  { id: 'language', icon: 'globe', label: 'frame.language' },
  { id: 'navigation', icon: 'sidebar', label: 'navlayout.title' },
  { id: 'security', icon: 'password', label: 'account.security' },
  { id: 'notifications', icon: 'bell', label: 'push.title' },
  { id: 'offline', icon: 'download', label: 'offline.title' },
  { id: 'devices', icon: 'devices', label: 'apppw.title' },
  { id: 'about', icon: 'info', label: 'about.title' },
]

// Abschnitte der Seite "Anmeldung und Sicherheit". Jeder hat eine eigene Adresse
// (/account/password usw.), die ihn aufgeklappt zeigt; totp: nur mit eingerichtetem zweiten Faktor.
export const securitySections = [
  { id: 'password', icon: 'password', label: 'password.title' },
  { id: 'passkeys', icon: 'fingerprint', label: 'passkeys.title' },
  { id: 'recovery', icon: 'key', label: 'recovery.title', totp: true },
]

// securitySectionsFor: die Abschnitte, die ein Konto sieht.
export function securitySectionsFor(me) {
  return securitySections.filter((s) => !s.totp || !!me?.totpEnabled)
}

// securitySection: der Abschnitt zu einer Angabe aus der Adresse, sonst ''.
export function securitySection(page, me) {
  return securitySectionsFor(me).find((s) => s.id === page)?.id || ''
}

// accountPath: Adresse einer Seite des Kontos ('' heißt die erste).
export function accountPath(page = '') {
  return page ? `/account/${page}` : '/account'
}

// accountPage: die gültige Seite zu einer Angabe aus der Adresse; die Abschnitte der Sicherheit
// gehören zu ihrer Seite, Unbekanntes ergibt die erste.
export function accountPage(page) {
  if (securitySections.some((s) => s.id === page)) return 'security'
  return accountPages.find((p) => p.id === page)?.id || accountPages[0].id
}
