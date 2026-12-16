// Zahlen an den Symbolen der Navigation (Leiste am Rechner, untere Leiste und Schublade auf dem
// Handy): nur was seit dem letzten Besuch des Abschnitts neu ist. Den letzten Besuch je Abschnitt
// hält der Server (GET/POST /api/me/nav-seen), damit er auf jedem Gerät gilt; was offen ist,
// zeigt der Abschnitt selbst (Eingänge, fett gesetzte Mails, ungesehene Beobachtungen) und die
// Statusleiste. Ohne Svelte, damit testbar.

// Abschnitte mit einer Zahl am Symbol, wie auth.NavSections auf dem Server.
export const navSections = ['docs', 'mail', 'watch']

// sectionOf liefert zum aktiven Eintrag der Symbolleiste (railActive) den Abschnitt mit Zahl,
// sonst ''.
export function sectionOf(railId) {
  return navSections.includes(railId) ? railId : ''
}

// sectionVisits sagt, welche Abschnitte beim Wechsel von prev nach next als besucht gelten:
// der verlassene (was beim Lesen dort ankam, ist danach nicht neu) und der geöffnete.
export function sectionVisits(prev, next) {
  if (prev === next) return []
  return [sectionOf(prev), sectionOf(next)].filter(Boolean)
}

// sinceQuery hängt den letzten Besuch als since an einen Weg; ohne gültigen Wert bleibt er.
export function sinceQuery(path, seen) {
  if (!Number.isFinite(seen) || seen <= 0) return path
  return path + (path.includes('?') ? '&' : '?') + 'since=' + Math.floor(seen)
}

// badgeCount: Zahl am Symbol eines Eintrags. Im geöffneten Abschnitt keine Zahl, dort steht
// alles im Abschnitt selbst.
export function badgeCount(badge, fresh, active) {
  if (!badge || badge === active) return 0
  const n = fresh?.[badge]
  return Number.isFinite(n) && n > 0 ? n : 0
}

// badgeOf: Abschnitt, dessen Zahl ein Eintrag in der Leiste entries trägt. Steht dort "Eingang", trägt
// er die Zahl neuer Dokumente, und "Dokumente" keine.
export function badgeOf(e, entries) {
  return e.id === 'docs' && (entries || []).some((x) => x.id === 'inbox') ? '' : e.badge
}

// badgeDot: Punkt am Symbol von Beobachten, wenn seit dem letzten Besuch eine Beobachtung
// (eingeschaltet) in Fehler geraten ist. Im geöffneten Abschnitt keiner, nach dem Besuch weg.
export function badgeDot(badge, fresh, active) {
  if (badge !== 'watch' || badge === active) return false
  const n = fresh?.watchErrors
  return Number.isFinite(n) && n > 0
}

// badgeText kürzt große Zahlen.
export function badgeText(n) {
  return n > 99 ? '99+' : String(n)
}

// moreCount: Summe der Zahlen, die nur die Schublade zeigt (entries), nicht die untere Leiste (tabs);
// für "Mehr" auf dem Handy. Jeder Abschnitt zählt einmal, auch wenn ihn zwei Einträge tragen
// ("Dokumente" und "Eingang").
export function moreCount(entries, tabs, fresh, active) {
  const below = (tabs || []).map((e) => e.badge)
  const only = new Set((entries || []).map((e) => e.badge).filter((b) => b && !below.includes(b)))
  return [...only].reduce((sum, b) => sum + badgeCount(b, fresh, active), 0)
}
