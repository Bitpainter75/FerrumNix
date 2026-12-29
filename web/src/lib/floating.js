// Aufklappliste eines Eingabefelds (Schlagworte, Korrespondent, Adressen) am Ende der Seite.
// Absolut im Feld positioniert schnitt jeder Vorfahr mit overflow die Liste ab, etwa der
// rollende Inhalt eines Dialogs: dort war die Liste nur ein schmaler Streifen oder gar nicht zu
// sehen. Als Portal liegt sie fest über allem (wie views/Menu.svelte), unter dem Feld, bei
// Platzmangel darüber, nie über den Rand des sichtbaren Bereichs.

// dropPlacement rechnet die Lage aus dem Rechteck des Felds, der natürlichen Höhe der Liste und
// dem sichtbaren Bereich. Ergebnis in Pixeln: left, width, maxHeight und entweder top (unter dem
// Feld) oder bottom (Abstand vom unteren Rand, über dem Feld).
export function dropPlacement(rect, height, view, opts = {}) {
  const gap = opts.gap ?? 4
  const margin = opts.margin ?? 8
  const cap = opts.maxHeight ?? 260
  const minWidth = opts.minWidth ?? 200
  const width = Math.min(Math.max(rect.width, minWidth), view.width - 2 * margin)
  const left = Math.max(margin, Math.min(rect.left, view.width - width - margin))
  const below = view.bottom - rect.bottom - gap - margin
  const above = rect.top - view.top - gap - margin
  const want = Math.min(height, cap)
  if (below >= want || below >= above) {
    return { left, width, top: rect.bottom + gap, maxHeight: Math.max(80, Math.min(cap, below)) }
  }
  return { left, width, bottom: view.height - rect.top + gap, maxHeight: Math.max(80, Math.min(cap, above)) }
}

function viewport() {
  const v = window.visualViewport
  const height = window.innerHeight
  // Bei offener Bildschirmtastatur ist nur der visualViewport sichtbar.
  const top = v ? v.offsetTop : 0
  const bottom = v ? v.offsetTop + v.height : height
  return { width: window.innerWidth, height, top, bottom }
}

// floating ist eine Svelte-Aktion: use:floating={anker}. Die Liste wandert ans Ende von body und
// folgt dem Anker bei Rollen, Größenänderung und wachsender Höhe des Felds (neue Chips).
export function floating(node, anchor) {
  let a = anchor
  document.body.appendChild(node)
  node.style.position = 'fixed'
  node.style.zIndex = '1000'

  function place() {
    if (!a || !node.isConnected) return
    const p = dropPlacement(a.getBoundingClientRect(), node.scrollHeight, viewport())
    node.style.left = p.left + 'px'
    node.style.width = p.width + 'px'
    node.style.maxHeight = p.maxHeight + 'px'
    node.style.top = p.top !== undefined ? p.top + 'px' : 'auto'
    node.style.bottom = p.bottom !== undefined ? p.bottom + 'px' : 'auto'
  }

  // Geht die Bildschirmtastatur auf, rückt ein Dialog erst nach derselben Meldung nach oben
  // (Dialog.svelte). Deshalb im nächsten Bild noch einmal, sonst bliebe die Liste an der alten
  // Stelle hinter der Tastatur.
  let frame = 0
  function follow() {
    place()
    cancelAnimationFrame(frame)
    frame = requestAnimationFrame(place)
  }

  follow()
  window.addEventListener('scroll', place, true)
  window.addEventListener('resize', follow)
  window.visualViewport?.addEventListener('resize', follow)
  window.visualViewport?.addEventListener('scroll', follow)
  const ro = typeof ResizeObserver === 'function' ? new ResizeObserver(place) : null
  if (ro && a) ro.observe(a)
  if (ro) ro.observe(node)

  return {
    update(next) {
      if (ro && a) ro.unobserve(a)
      a = next
      if (ro && a) ro.observe(a)
      place()
    },
    destroy() {
      cancelAnimationFrame(frame)
      window.removeEventListener('scroll', place, true)
      window.removeEventListener('resize', follow)
      window.visualViewport?.removeEventListener('resize', follow)
      window.visualViewport?.removeEventListener('scroll', follow)
      ro?.disconnect()
      node.remove()
    },
  }
}
