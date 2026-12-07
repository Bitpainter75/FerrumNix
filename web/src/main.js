import { mount } from 'svelte'
import './lib/fonts.css'
import './lib/theme.css'
import './lib/markdown.css'
import { applyAppearance, storedAppearance } from './lib/theme.js'
import { registerServiceWorker, onWorkerMessage } from './lib/push.js'
import { navigate } from './lib/router.svelte.js'
import { isLocalLink } from './lib/offlinecore.js'
import App from './App.svelte'

// Thema vor dem ersten Zeichnen setzen, sonst blitzt kurz das falsche auf.
applyAppearance(storedAppearance())

mount(App, { target: document.getElementById('app') })

// Service Worker für Web-Push und "Offline lesen" (siehe public/sw.js); über http im Heimnetz
// tut das nichts.
registerServiceWorker()

// Klick auf eine Mitteilung bei offener App: der Service Worker holt das Fenster nach vorn und
// sagt, wohin; gewechselt wird ohne Neuladen. Nur Ziele innerhalb von FerrumNix.
onWorkerMessage('fnx-navigate', ({ link }) => {
  if (isLocalLink(link)) navigate(link)
})
