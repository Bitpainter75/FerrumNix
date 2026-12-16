// Anbindung der gemerkten Filter (sectionmemory.js) an Router und Bereiche. Ein Bereich ruft beim
// Aufbau openSection (womit er beginnt), dann keepSection (was er gerade zeigt) und, wenn er offen
// bleiben kann, während ein gezielter Link auf ihn trifft, onSectionLink.
import { untrack } from 'svelte'
import { arrival, navigate, route } from './router.svelte.js'
import { takePendingSearch } from './searchstore.svelte.js'
import { cleanState, createMemory, slotOfRoute } from './sectionmemory.js'

function tabStorage() {
  try {
    return typeof sessionStorage === 'undefined' ? null : sessionStorage
  } catch {
    return null
  }
}

const memory = createMemory(tabStorage())

const here = () => location.pathname + location.search

// bindSections nach der Anmeldung, clearSections beim Abmelden und am Ende der Sitzung.
export const bindSections = (me, isOn) => memory.bind(`${me.id}:${me.username}`, isOn)
export const clearSections = () => memory.clear()
export const forgetSection = (slot) => memory.forget(slot)

// openSection liefert die gemerkten Felder oder null. Ein Suchwort aus "Alle anzeigen" der
// Übersicht (searchInSection) geht vor und steht im Feld field.
export function openSection(slot, field = 'q') {
  return untrack(() => {
    const kept = memory.open(slot, arrival.current, here())
    const q = takePendingSearch()
    return q ? { ...cleanState(slot, null), [field]: q } : kept
  })
}

// keepSection merkt laufend, was read() liefert: { path?, state }. slot darf eine Funktion sein.
export function keepSection(slot, read) {
  $effect(() => {
    const s = typeof slot === 'function' ? slot() : slot
    const entry = read()
    const by = arrival.current
    // Beim Verlassen kann dieser Effekt noch einmal laufen, dann steht schon die nächste Adresse da.
    if (slotOfRoute(route.current) === s) memory.write(s, by, here(), entry)
  })
}

// onSectionLink ruft reset, wenn ein gezielter Link (auch ein Klick auf das Symbol des offenen
// Bereichs) auf den schon offenen Bereich trifft.
export function onSectionLink(slot, reset) {
  let seen = untrack(() => arrival.current.seq)
  $effect(() => {
    const a = arrival.current
    if (a.seq === seen) return
    seen = a.seq
    if (a.kind === 'link' && untrack(() => slotOfRoute(route.current)) === slot) untrack(reset)
  })
}

// openFromMenu öffnet einen Eintrag von Symbolleiste, unterer Leiste oder Schublade (entries): an der
// gemerkten Stelle; der Eintrag des offenen Bereichs (active) setzt ihn zurück auf den Anfang.
export function openFromMenu(entry, active, entries) {
  const slots = memory.slotsOf(entry.id, entries)
  if (active) {
    slots.forEach(memory.forget)
    navigate(entry.path)
    if (slots.length) window.scrollTo(0, 0)
  } else navigate(memory.menuPath(slots, entry.path), { menu: true })
}
