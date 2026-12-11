<script>
  // Kachel eines Plugins (internal/plugins). Das Plugin meldet nur Werte, gezeichnet wird hier,
  // ohne Code des Plugins: so sieht jede Kachel aus wie die übrigen und bleibt aus dem
  // Zwischenspeicher lesbar. Arten:
  //   status-list: { items: [{ name, state: ok|warning|error|running|unknown, detail, link }] }
  //   number:      { value, unit, detail, level: ok|warning|error }
  //   chart:       { points: [Zahlen], unit, max, detail }
  // link in einem Eintrag ist ein Unterpfad der Seiten des Plugins.
  import Tile from './Tile.svelte'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { nav } from '../../lib/navstate.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { pluginPath } from '../../lib/plugins.js'
  import { relativeTime } from '../../lib/backup.js'
  import { sparkPath, stateClass } from '../../lib/pluginview.js'

  let { tl } = $props()

  let entry = $derived((nav.plugins || []).find((p) => p.id === tl.plugin))
  let td = $derived(entry?.tiles?.find((x) => x.tile === tl.tile) || null)
  let data = $derived(td?.data && typeof td.data === 'object' ? td.data : null)
  let lang = $derived(currentLanguage())
  let error = $derived(!entry ? t('plugins.tile.gone') : !entry.reachable ? t('plugins.unreachable') : '')

  function open(e, link) {
    e.preventDefault()
    navigate(pluginPath(tl.plugin, link))
  }
</script>

<Tile icon={tl.icon} title={tl.text} href={tl.href} {error} loading={!error && !td}>
  {#if !data}
    <p class="dim small">{t('plugins.tile.noData')}</p>
  {:else if td.kind === 'status-list'}
    <ul class="ov-list">
      {#each (data.items || []).slice(0, 12) as it, i (i)}
        {#if it.link}
          <a class="ov-row" href={pluginPath(tl.plugin, it.link)} onclick={(e) => open(e, it.link)}>
            <span class="ov-dot {stateClass(it.state)}"></span>
            <span class="ov-main"><span class="ov-name">{it.name}</span>{#if it.detail}<span class="ov-sub">{it.detail}</span>{/if}</span>
          </a>
        {:else}
          <li class="ov-row">
            <span class="ov-dot {stateClass(it.state)}"></span>
            <span class="ov-main"><span class="ov-name">{it.name}</span>{#if it.detail}<span class="ov-sub">{it.detail}</span>{/if}</span>
          </li>
        {/if}
      {:else}
        <li class="dim small">{t('plugins.tile.empty')}</li>
      {/each}
    </ul>
  {:else if td.kind === 'number'}
    <div class="num {stateClass(data.level)}">
      <strong>{data.value ?? '?'}</strong>{#if data.unit}<span class="unit">{data.unit}</span>{/if}
    </div>
    {#if data.detail}<p class="dim small">{data.detail}</p>{/if}
  {:else if td.kind === 'chart'}
    {@const pts = (data.points || []).filter((x) => Number.isFinite(x))}
    {#if pts.length > 1}
      <svg class="spark" viewBox="0 0 100 30" preserveAspectRatio="none" aria-hidden="true">
        <path d={sparkPath(pts, data.max)} />
      </svg>
      <div class="ov-stats"><span><strong>{pts[pts.length - 1]}</strong>{data.unit ? ' ' + data.unit : ''}</span>{#if data.detail}<span>{data.detail}</span>{/if}</div>
    {:else}
      <p class="dim small">{t('plugins.tile.noData')}</p>
    {/if}
  {/if}
  {#if td?.updated}<p class="dim small upd">{t('plugins.tile.updated', { when: relativeTime(Date.parse(td.updated) / 1000, lang) })}</p>{/if}
</Tile>

<style>
  .num {
    display: flex;
    align-items: baseline;
    gap: 6px;
    font-size: 2rem;
  }
  .num .unit {
    font-size: 1rem;
    color: var(--text-dim);
  }
  .num.warning strong {
    color: var(--warning, #d9a400);
  }
  .num.error strong {
    color: var(--danger, #e5484d);
  }
  .spark {
    width: 100%;
    height: 48px;
  }
  .spark path {
    fill: none;
    stroke: var(--accent);
    stroke-width: 1.5;
    vector-effect: non-scaling-stroke;
  }
  .upd {
    margin: 8px 0 0;
  }
</style>
