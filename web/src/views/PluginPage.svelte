<script module>
  // Je Plugin die Oberfläche, die dieses Fenster geladen hat. Ein Custom Element lässt sich nur
  // einmal anmelden: nach einem Update des Plugins hilft nur Neuladen.
  const loadedModules = new Map()
</script>

<script>
  // Seite eines Plugins (/x/<id>/...). Die Oberfläche bringt das Plugin als Web Component in
  // einem ES-Modul mit; der Kern liefert es aus der eigenen Herkunft (/plugins/<id>/<sha>.js),
  // nur wenn sein Hash zur Zustimmung passt. Das Element bekommt die Eigenschaft "ferrumnix" mit
  // den Bausteinen des Kerns (API, Rückfragen, Navigation, Sprache) und die Eigenschaft "path"
  // (Unterpfad nach /x/<id>/). Farben und Schriften erbt es über die CSS-Variablen der Seite.
  import { onDestroy } from 'svelte'
  import AppFrame from './AppFrame.svelte'
  import PageBar from './PageBar.svelte'
  import Icon from './Icon.svelte'
  import { t, currentLanguage, errorText } from '../lib/i18n.js'
  import { nav, ensureNav, refreshPlugins } from '../lib/navstate.svelte.js'
  import { appUpdate } from '../lib/appupdate.svelte.js'
  import { navigate } from '../lib/router.svelte.js'
  import { askConfirm, askText, askChoice } from '../lib/ask.svelte.js'
  import { pluginApi, pluginPath, pluginTitle, pluginSubNav, pluginNavEntry, textIn } from '../lib/plugins.js'

  let { me, onLogout, id, rest = '' } = $props()

  let host = $state(null)
  let error = $state('')
  let el = null
  let loadedFor = ''

  let entry = $derived((nav.plugins || []).find((p) => p.id === id) || null)
  let lang = $derived(currentLanguage())
  // Wie in der Navigation (Patrick, 2026-12-15: "Downloads", "Server" statt der Namen der Plugins).
  let title = $derived(entry ? pluginTitle(entry, lang) : id)
  // Mit mehreren Einträgen in der Navigation bekommt das Plugin eine linke Leiste (Unterseiten).
  let subNav = $derived(pluginSubNav(entry))
  let current = $derived(pluginNavEntry(subNav, rest))
  let drawer = $state(false)

  function go(e, path) {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    e.preventDefault()
    navigate(pluginPath(id, path))
  }

  $effect(() => {
    if (nav.plugins === null) ensureNav()
  })

  // Bausteine des Kerns für das Plugin. Alles läuft über den Kern; das Plugin kennt keine
  // Sitzung und kein Cookie.
  function coreFor(pluginId) {
    return {
      id: pluginId,
      apiBase: '/api/x/' + pluginId,
      get lang() {
        return currentLanguage()
      },
      api: (method, path, body) => pluginApi(pluginId, method, path, body),
      get: (path) => pluginApi(pluginId, 'GET', path),
      post: (path, body) => pluginApi(pluginId, 'POST', path, body ?? {}),
      wsUrl: (path) => (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/x/' + pluginId + '/' + String(path || '').replace(/^\/+/, ''),
      confirm: (message, opts) => askConfirm(message, opts),
      ask: (message, initial, opts) => askText(message, initial, opts),
      choose: (title, message, choices, opts) => askChoice(title, message, choices, opts),
      navigate: (sub) => navigate(pluginPath(pluginId, sub)),
      errorText: (err) => errorText(err),
    }
  }

  // Modul laden und Element einhängen, einmal je Plugin und Fassung des Moduls.
  $effect(() => {
    const e = entry
    const target = host
    if (!e || !target || e.blocked || !e.module || !e.element) return
    const old = loadedModules.get(e.id)
    appUpdate.plugin = old && old !== e.module ? textIn(e.name, currentLanguage()) || e.id : ''
    const module = old || e.module
    const key = e.id + '|' + module
    if (key === loadedFor) return
    loadedFor = key
    error = ''
    ;(async () => {
      try {
        await import(/* @vite-ignore */ module)
        loadedModules.set(e.id, module)
        await customElements.whenDefined(e.element)
        if (loadedFor !== key) return
        el?.remove()
        el = document.createElement(e.element)
        el.ferrumnix = coreFor(e.id)
        el.path = rest
        target.replaceChildren(el)
      } catch (err) {
        // loadedFor bleibt stehen: dieselbe Fassung nicht endlos neu versuchen, eine neue schon.
        error = t('plugins.loadFailed')
        console.warn('plugin ui', e.id, err)
        // Vielleicht wurde das Plugin gerade aktualisiert und der Kern kennt schon das neue Modul.
        refreshPlugins()
      }
    })()
  })

  // Unterpfad weitergeben, ohne das Element neu zu bauen.
  $effect(() => {
    const r = rest
    if (el) el.path = r
  })

  // Ob es eine neue Fassung des Plugins gibt: jede Minute und beim Zurückkehren in das Fenster.
  $effect(() => {
    const look = () => {
      if (document.visibilityState === 'visible') refreshPlugins()
    }
    const timer = setInterval(look, 60_000)
    document.addEventListener('visibilitychange', look)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', look)
    }
  })

  onDestroy(() => {
    appUpdate.plugin = ''
    el?.remove()
    el = null
  })
</script>

{#snippet side()}
  <nav class="side">
    {#each subNav as n (n.path)}
      <a class="item" class:here={current === n} href={pluginPath(id, n.path)} onclick={(e) => go(e, n.path)} aria-current={current === n ? 'page' : undefined}>
        <Icon name={n.icon || entry?.icon || 'server'} size={18} /><span>{textIn(n.label, lang)}</span>
      </a>
    {/each}
  </nav>
{/snippet}

<AppFrame {me} {onLogout} bind:drawer sidebar={subNav.length ? side : undefined}>
  <PageBar icon={current?.icon || entry?.icon || 'server'} title={current ? textIn(current.label, lang) : title} />
  {#if nav.plugins === null}
    <p class="dim">{t('app.loading')}</p>
  {:else if !entry}
    <p class="dim">{t('notfound')}</p>
  {:else if entry.blocked}
    <div class="card note"><Icon name="lock" size={20} /><p>{t('plugins.blocked')}</p></div>
  {:else if !entry.reachable}
    <div class="card note"><Icon name="info" size={20} /><p>{t('plugins.unreachable')}</p></div>
  {:else if !entry.module}
    <p class="dim">{t('plugins.noUi')}</p>
  {/if}
  {#if entry?.pending}
    <div class="card note"><Icon name="info" size={20} /><p>{t('plugins.pendingHere')} <a href="/m/plugins" onclick={(e) => { e.preventDefault(); navigate('/m/plugins') }}>{t('plugins.pendingOpen')}</a></p></div>
  {/if}
  {#if error}<p class="error">{error}</p>{/if}
  <div class="plugin-host" bind:this={host} class:hidden={!entry || entry.blocked || !entry.module}></div>
</AppFrame>

<style>
  .note {
    display: flex;
    gap: 12px;
    align-items: center;
    padding: 14px 16px;
  }
  .note p {
    margin: 0;
  }
  .plugin-host {
    min-height: 200px;
  }
  .side {
    display: flex;
    flex-direction: column;
    gap: 1px;
  }
  .item {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 12px;
    border-radius: 999px;
    color: var(--text);
    text-decoration: none;
  }
  .item span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .item:hover {
    background: var(--surface-2);
  }
  .item.here {
    background: var(--accent-soft, var(--surface-2));
    color: var(--accent);
    font-weight: 600;
  }
  .plugin-host.hidden {
    display: none;
  }
</style>
