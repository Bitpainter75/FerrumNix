<script>
  // Kachel eines Plugins (internal/plugins). Das Plugin meldet nur Werte, gezeichnet wird hier,
  // ohne Code des Plugins: so sieht jede Kachel aus wie die übrigen und bleibt aus dem
  // Zwischenspeicher lesbar. Arten:
  //   status-list: { items: [{ name, state: ok|warning|error|running|unknown, detail, link }] }
  //   number:      { value, unit, detail, level: ok|warning|error }
  //   facts:       { title, state, sub, link, rows: [{ label, value, pct, state }] }, meist je Gerät
  //                label, value und sub als Text oder je Sprache ({en, de}); pct zeichnet einen Balken
  //                mit trend (Prozentwerte, null ohne Messung) zu pct ein Ring mit Kurve, detail darunter
  //   chart:       { points: [Zahlen], unit, max, detail }
  // link in einem Eintrag ist ein Unterpfad der Seiten des Plugins.
  import Tile from './Tile.svelte'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { nav } from '../../lib/navstate.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { pluginPath, textIn } from '../../lib/plugins.js'
  import { relativeTime } from '../../lib/backup.js'
  import { sparkPath, splitFacts, stateClass, trendPath } from '../../lib/pluginview.js'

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
  {:else if td.kind === 'facts'}
    <p class="head"><span class="ov-dot {stateClass(data.state)}"></span><span class="dim">{textIn(data.sub, lang)}</span></p>
    {@const facts = splitFacts(data.rows)}
    {#if facts.gauges.length}
      <div class="gauges">
        {#each facts.gauges as r, i (i)}
          {@const pct = Math.round(Math.min(100, Math.max(0, r.pct)))}
          {@const curve = trendPath(r.trend)}
          {@const label = `${textIn(r.label, lang)}: ${textIn(r.value, lang)}`}
          <div class="gauge {stateClass(r.state)}" role="img" aria-label={label} title={label}>
            <span class="ring">
              <svg viewBox="0 0 44 44">
                <circle cx="22" cy="22" r="19" />
                {#if pct}<circle class="on" cx="22" cy="22" r="19" pathLength="100" stroke-dasharray="{pct} 100" transform="rotate(-90 22 22)" />{/if}
              </svg>
              <span>{pct} %</span>
            </span>
            <span class="trend">
              <span class="gname">{textIn(r.label, lang)}</span>
              <span class="gname dim">{textIn(r.detail, lang)}</span>
              <svg viewBox="0 0 100 30" preserveAspectRatio="none">
                <line x1="0" x2="100" y1="30" y2="30" />
                {#if curve.area}<path class="area" d={curve.area} />{/if}
                {#if curve.line}<path d={curve.line} />{/if}
              </svg>
            </span>
          </div>
        {/each}
      </div>
    {/if}
    <dl class="facts">
      {#each facts.rows as r, i (i)}
        <dt title={textIn(r.label, lang)}>{textIn(r.label, lang)}</dt>
        <dd class={stateClass(r.state)}>
          {#if Number.isFinite(r.pct)}<span class="bar"><span class={stateClass(r.state)} style:width="{Math.min(100, Math.max(0, r.pct))}%"></span></span>{/if}
          <span class="val">{textIn(r.value, lang)}</span>
        </dd>
      {/each}
    </dl>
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
  .head {
    display: flex;
    align-items: baseline;
    gap: 8px;
    margin: 0 0 8px;
    font-size: 0.9rem;
  }
  .gauges {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(135px, 1fr));
    gap: 10px 14px;
    margin: 0 0 12px;
  }
  .gauge {
    --g: var(--accent);
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
  }
  .gauge.warning {
    --g: var(--warn, #d29922);
  }
  .gauge.error {
    --g: var(--danger);
  }
  .ring {
    position: relative;
    display: grid;
    flex: none;
    width: 48px;
    height: 48px;
    place-items: center;
    font-size: 0.75rem;
    font-weight: 600;
    white-space: nowrap;
  }
  .ring svg {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
  }
  .ring circle {
    fill: none;
    stroke: var(--border);
    stroke-width: 4;
  }
  .ring circle.on {
    stroke: var(--g);
  }
  .trend {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-width: 0;
  }
  .gname {
    min-height: 1.25em;
    overflow: hidden;
    font-size: 0.8rem;
    line-height: 1.25;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .trend svg {
    display: block;
    width: 100%;
    height: 28px;
    margin-top: 4px;
    overflow: visible;
  }
  .trend line {
    stroke: var(--border);
    stroke-width: 1;
    vector-effect: non-scaling-stroke;
  }
  .trend path {
    fill: none;
    stroke: var(--g);
    stroke-width: 1.5;
    stroke-linecap: round;
    stroke-linejoin: round;
    vector-effect: non-scaling-stroke;
  }
  .trend path.area {
    fill: var(--g);
    fill-opacity: 0.16;
    stroke: none;
  }
  .facts {
    display: grid;
    grid-template-columns: minmax(0, auto) minmax(0, 1fr);
    gap: 5px 12px;
    margin: 0;
    font-size: 0.9rem;
  }
  .facts dt {
    max-width: 12em;
    overflow: hidden;
    color: var(--text-dim);
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .facts dd {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    margin: 0;
  }
  .facts .val {
    min-width: 0;
    margin-left: auto;
    overflow-wrap: anywhere;
    text-align: right;
  }
  .facts dd.warning .val {
    color: var(--warn, #d29922);
  }
  .facts dd.error .val {
    color: var(--danger);
  }
  .bar {
    flex: 1 1 40px;
    min-width: 30px;
    max-width: 160px;
    height: 6px;
    overflow: hidden;
    border-radius: 3px;
    background: var(--surface-2);
  }
  .bar span {
    display: block;
    height: 100%;
    background: var(--ok, var(--accent));
  }
  .bar span.warning {
    background: var(--warn, #d29922);
  }
  .bar span.error {
    background: var(--danger);
  }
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
    color: var(--warn, #d29922);
  }
  .num.error strong {
    color: var(--danger);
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
    font-size: 0.8rem;
  }
</style>
