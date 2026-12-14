// Langes Drücken auf dem Handy als Ersatz für den Rechtsklick. Als Svelte-Aktion:
//   <div use:longpress={() => ...}>
// Bewegt sich der Finger, gilt es als Wischen und nicht als Drücken. Gibt der Aufruf false zurück,
// galt das Drücken nicht diesem Element (etwa einem Eintrag auf der Fläche), alles bleibt wie ohne.
export function longpress(node, callback) {
  let timer = null
  let startX = 0
  let startY = 0
  let fired = false

  function start(e) {
    if (e.touches.length !== 1) return
    fired = false
    startX = e.touches[0].clientX
    startY = e.touches[0].clientY
    timer = setTimeout(() => {
      if (callback(e) === false) return
      fired = true
      if (navigator.vibrate) navigator.vibrate(10)
    }, 500)
  }

  function move(e) {
    if (!timer) return
    const t = e.touches[0]
    if (Math.abs(t.clientX - startX) > 10 || Math.abs(t.clientY - startY) > 10) cancel()
  }

  function cancel() {
    clearTimeout(timer)
    timer = null
  }

  // Loslassen nach einem langen Drücken: sonst klickt der Browser auf das, was jetzt unter dem Finger
  // liegt, also auf einen Eintrag des eben geöffneten Menüs.
  function end(e) {
    cancel()
    if (fired && e.cancelable) {
      e.preventDefault()
      fired = false
    }
  }

  // Nach einem langen Drücken darf der folgende Klick nicht auch noch öffnen.
  function click(e) {
    if (fired) {
      e.preventDefault()
      e.stopPropagation()
      fired = false
    }
  }

  node.addEventListener('touchstart', start, { passive: true })
  node.addEventListener('touchmove', move, { passive: true })
  node.addEventListener('touchend', end, { passive: false })
  node.addEventListener('touchcancel', cancel)
  node.addEventListener('click', click, true)

  return {
    update(cb) {
      callback = cb
    },
    destroy() {
      cancel()
      node.removeEventListener('touchstart', start)
      node.removeEventListener('touchmove', move)
      node.removeEventListener('touchend', end)
      node.removeEventListener('touchcancel', cancel)
      node.removeEventListener('click', click, true)
    },
  }
}

// onEmpty: traf das Ereignis die freie Fläche einer Liste und nicht einen Eintrag oder ein
// Bedienelement darauf?
export function onEmpty(e) {
  return !e.target?.closest?.('[data-nav-key], [data-key], button, a, input, .chead')
}

// Grobe Zeiger (Finger) öffnen mit einem Tipp; Maus wählt mit einem Klick und öffnet mit zweien.
export function coarsePointer() {
  return typeof matchMedia !== 'undefined' && matchMedia('(pointer: coarse)').matches
}
