<script>
  // Heimat des Players: einmal in Shell eingebunden und beim Blättern nie neu angelegt. Lädt den
  // gemerkten Stand des Kontos (ohne abzuspielen), speichert ihn gedrosselt, meldet Medientasten
  // und zeigt Leiste, Volldarstellung oder Miniplayer. Der Miniplayer läuft als eigenes Fenster
  // (Document Picture-in-Picture), wo der Browser es kann, sonst schwebt er verschiebbar in der
  // Ecke der Seite.
  import { onMount, mount, unmount } from 'svelte'
  import PlayerBar from './PlayerBar.svelte'
  import PlayerFull from './PlayerFull.svelte'
  import MiniPlayer from './MiniPlayer.svelte'
  import { pipSupported, clampPosition, putState, showPlayerBar } from '../../lib/music.js'
  import { route } from '../../lib/router.svelte.js'
  import { nav } from '../../lib/navstate.svelte.js'
  import { restoreDevice } from '../../lib/lyrionremote.svelte.js'
  import { player, loadState, setSaver, saveNow, closePlayer, initMediaSession, setMiniOpener, openFull, goBar } from '../../lib/player.svelte.js'

  const BAR_HEIGHT = 72
  const POS_KEY = 'fnx-mini-pos'

  let pipWin = $state(null)
  let pipPending = $state(false)
  let pipApp = null
  let floatPos = $state(loadPos())
  let dragging = null

  function loadPos() {
    try {
      const p = JSON.parse(localStorage.getItem(POS_KEY) || 'null')
      if (p && Number.isFinite(p.x) && Number.isFinite(p.y)) return p
    } catch {
      // Vorgabe
    }
    return null
  }

  // Mit gewähltem Lyrion-Gerät gibt es die Leiste auch ohne eigene Warteschlange.
  let hasQueue = $derived(player.queue.length > 0 || !!player.remote)
  // Zuletzt gehört (ms, nur diese Sitzung): solange Musik läuft laufend aufgefrischt, danach
  // zählen die 15 Minuten (playerIdleMs) bis zum Ausblenden außerhalb der Musik-Seite.
  let lastHeard = $state(0)
  let now = $state(Date.now())
  $effect(() => {
    const playing = player.playing
    if (playing) lastHeard = Date.now()
    const id = setInterval(() => {
      now = Date.now()
      if (playing) lastHeard = now
    }, 30000)
    return () => {
      // Ende der Wiedergabe: ab hier zählt die Stille.
      if (playing) lastHeard = now = Date.now()
      clearInterval(id)
    }
  })
  let visible = (mini) =>
    showPlayerBar({ hasQueue, view: player.view, playing: player.playing, lastHeard, now, onMusic: route.current.view === 'music', mini, always: nav.playerBarAlways })
  let showBar = $derived(visible(false))
  let showFloat = $derived(visible(true) && !pipWin && !pipPending)

  // Platz für die Leiste: AppFrame lässt unten so viel frei.
  $effect(() => {
    document.documentElement.style.setProperty('--player-space', showBar ? `calc(${BAR_HEIGHT}px + var(--safe-foot))` : '0px')
  })

  // Ohne Warteschlange kein Fenster.
  $effect(() => {
    if (!hasQueue && pipWin) closePip()
  })

  // Speichern: gedrosselt über die API, beim Verlassen mit keepalive.
  function save(body, leaving = false) {
    if (leaving) {
      try {
        fetch('/api/m/music/state', {
          method: 'PUT',
          credentials: 'same-origin',
          keepalive: true,
          headers: { 'X-FerrumNix': '1', 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
        }).catch(() => {})
      } catch {
        // nicht gespeichert
      }
      return
    }
    return putState(body).catch(() => {})
  }

  onMount(() => {
    setSaver(save)
    loadState()
    initMediaSession()
    restoreDevice()
    setMiniOpener(openMini)
    const leave = () => saveNow()
    window.addEventListener('pagehide', leave)
    return () => {
      window.removeEventListener('pagehide', leave)
      setMiniOpener(null)
      closePip()
      // Ausgehängt wird nur beim Abmelden, am Ende der Sitzung und wenn der Bereich wegfällt.
      closePlayer()
    }
  })

  // --- Miniplayer als eigenes Fenster ---

  async function openMini() {
    if (!pipSupported() || pipWin) return
    pipPending = true
    try {
      const win = await window.documentPictureInPicture.requestWindow({ width: 460, height: 80 })
      copyStyles(win)
      win.document.title = document.title
      win.document.body.style.margin = '0'
      pipApp = mount(MiniPlayer, {
        target: win.document.body,
        props: {
          pip: true,
          onexpand: () => {
            // Hauptfenster nach vorn und dort die Volldarstellung; zugeklappt öffnet sich der
            // Miniplayer wieder.
            try {
              window.focus()
            } catch {
              // ohne Fokus
            }
            closePip()
            openFull()
          },
          onclose: () => {
            closePip()
            goBar()
          },
          // Link aus dem Fenster: Hauptfenster nach vorn, dort die Seite, Miniplayer zur Leiste.
          onleave: () => {
            try {
              window.focus()
            } catch {
              // ohne Fokus
            }
            closePip()
            goBar()
          },
        },
      })
      win.addEventListener('pagehide', () => {
        if (pipApp) unmount(pipApp)
        pipApp = null
        pipWin = null
        // Fenster vom Benutzer geschlossen: zurück zur Leiste.
        if (player.view === 'mini') goBar()
      })
      pipWin = win
    } catch {
      // abgelehnt oder ohne Benutzeraktion: schwebender Miniplayer
      pipWin = null
    } finally {
      pipPending = false
    }
  }

  function closePip() {
    const w = pipWin
    if (pipApp) {
      try {
        unmount(pipApp)
      } catch {
        // schon weg
      }
      pipApp = null
    }
    pipWin = null
    try {
      w?.close()
    } catch {
      // schon zu
    }
  }

  // Stile und Thema der App in das kleine Fenster übernehmen.
  function copyStyles(win) {
    const doc = win.document
    const root = document.documentElement
    for (const a of root.attributes) doc.documentElement.setAttribute(a.name, a.value)
    for (const sheet of document.styleSheets) {
      try {
        const css = [...sheet.cssRules].map((r) => r.cssText).join('\n')
        const style = doc.createElement('style')
        style.textContent = css
        doc.head.appendChild(style)
      } catch {
        if (sheet.href) {
          const link = doc.createElement('link')
          link.rel = 'stylesheet'
          link.href = sheet.href
          doc.head.appendChild(link)
        }
      }
    }
    doc.body.className = document.body.className
  }

  // --- Schwebender Miniplayer ---

  function startDrag(e) {
    const el = e.currentTarget.closest('.float')
    if (!el) return
    const r = el.getBoundingClientRect()
    dragging = { dx: e.clientX - r.left, dy: e.clientY - r.top, w: r.width, h: r.height }
    e.currentTarget.setPointerCapture?.(e.pointerId)
    const move = (ev) => {
      if (!dragging) return
      floatPos = clampPosition({ x: ev.clientX - dragging.dx, y: ev.clientY - dragging.dy }, { w: dragging.w, h: dragging.h }, { w: window.innerWidth, h: window.innerHeight })
    }
    const up = () => {
      dragging = null
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
      try {
        localStorage.setItem(POS_KEY, JSON.stringify(floatPos))
      } catch {
        // nicht gemerkt
      }
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
  }
</script>

{#if showBar}
  <PlayerBar />
{/if}

{#if showFloat}
  <div class="float" style={floatPos ? `left:${floatPos.x}px;top:${floatPos.y}px;right:auto;bottom:auto` : ''}>
    <MiniPlayer onexpand={openFull} onclose={goBar} onleave={goBar} ondragstart={startDrag} />
  </div>
{/if}

{#if hasQueue && player.view === 'full'}
  <PlayerFull />
{/if}


<style>
  .float {
    position: fixed;
    right: 16px;
    bottom: calc(16px + env(safe-area-inset-bottom));
    z-index: 65;
    width: min(520px, calc(100vw - 32px));
  }
</style>
