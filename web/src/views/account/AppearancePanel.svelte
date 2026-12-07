<script>
  // Seite Erscheinungsbild im Bereich Konto: Thema, Akzentfarbe und Akzentstärke wie in FerrumPix.
  // Jede Wahl wirkt sofort und wird am Konto gespeichert, gilt also auf jedem Gerät.
  import Icon from '../Icon.svelte'
  import { post } from '../../lib/api.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { themes, accentColors, accentStrengths, defaultAccent, applyAppearance, appearanceOf, withStrength, normalizeAccent } from '../../lib/theme.js'
  import { instance } from '../../lib/instance.svelte.js'
  import { hasSection, nav, setPlayerBarAlways } from '../../lib/navstate.svelte.js'

  let { me } = $props()

  // Musikleiste immer anzeigen: nur mit Bereich Musik, gespeichert am Konto.
  let barBusy = $state(false)
  async function toggleBar() {
    const next = !nav.playerBarAlways
    barBusy = true
    try {
      const res = await post('/me/settings', { playerBarAlways: next })
      setPlayerBarAlways(res.playerBarAlways)
      if (me) me.playerBarAlways = res.playerBarAlways === true
      error = ''
    } catch (err) {
      error = errorText(err)
    } finally {
      barBusy = false
    }
  }

  // Vorgaben der Installation (Einstellungen): gelten, solange das Konto selbst nichts gewählt hat.
  let baseAccent = $derived(normalizeAccent(instance.defaultAccent) || defaultAccent)
  let current = $derived(appearanceOf(me, instance.defaultTheme, baseAccent))
  let error = $state('')

  // Vorschaufarben der Themen (Hintergrund, Fläche, Schrift aus theme.css).
  const swatch = {
    dark: ['#0b0e11', '#1f2830', '#e7ecf0'],
    light: ['#fcfcfc', '#f0f1f3', '#111827'],
    'gray-dark': ['#1b1f20', '#323536', '#f1f2f2'],
    'gray-light': ['#33383b', '#5a6065', '#f1f2f2'],
    'blue-gray': ['#161920', '#2e333e', '#e8eaee'],
  }

  async function save(change) {
    const next = { ...current, ...change }
    applyAppearance(next)
    try {
      const res = await post('/me/settings', { theme: next.theme, accent: next.accent, accentStrength: next.strength })
      me.theme = res.theme
      me.accent = res.accent
      me.accentStrength = res.accentStrength
      error = ''
    } catch (err) {
      error = errorText(err)
      applyAppearance(appearanceOf(me, instance.defaultTheme, baseAccent))
    }
  }

  let shown = $derived(current.accent || baseAccent)
</script>

<div class="panel">
  {#if error}<p class="error">{error}</p>{/if}

  <h3>{t('appearance.theme')}</h3>
  <div class="themes">
    {#each themes as th (th)}
      <button class="theme" class:on={current.theme === th} onclick={() => save({ theme: th })} aria-pressed={current.theme === th}>
        <span class="tile" style:background={swatch[th][0]}>
          <span class="bar" style:background={swatch[th][1]}></span>
          <span class="line" style:background={swatch[th][2]}></span>
          <span class="dot" style:background={withStrength(shown, current.strength)}></span>
        </span>
        <span class="label">{t('theme.' + th)}</span>
      </button>
    {/each}
  </div>

  <h3>{t('appearance.accent')}</h3>
  <div class="colors">
    {#each accentColors as c (c)}
      {@const active = (current.accent || baseAccent) === c}
      <button
        class="color"
        class:on={active}
        style:background={c}
        title={t('accent.' + c.slice(1))}
        aria-label={t('accent.' + c.slice(1))}
        aria-pressed={active}
        onclick={() => save({ accent: c === baseAccent ? '' : c })}
      >
        {#if active}<Icon name="check" size={16} />{/if}
      </button>
    {/each}
  </div>

  <h3>{t('appearance.strength')}</h3>
  <p class="dim hint">{t('appearance.strengthHint')}</p>
  <div class="strengths">
    {#each accentStrengths as s (s)}
      <button class="strength" class:on={current.strength === s} onclick={() => save({ strength: s })} aria-pressed={current.strength === s}>
        <span class="sample" style:background={withStrength(shown, s)}></span>
        <span>{s} %</span>
      </button>
    {/each}
  </div>

  {#if hasSection('music')}
    <h3>{t('appearance.playerBar')}</h3>
    <label class="check">
      <input type="checkbox" checked={nav.playerBarAlways} disabled={barBusy} onchange={toggleBar} data-write />
      {t('appearance.playerBarAlways')}
    </label>
    <p class="dim hint-after">{t('appearance.playerBarHint')}</p>
  {/if}
</div>

<style>
  .check {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .hint-after {
    margin: 6px 0 0;
    font-size: 0.85rem;
  }

  h3 {
    margin: 14px 0 8px;
    font-size: 0.95rem;
  }

  h3:first-of-type {
    margin-top: 0;
  }

  .themes {
    display: grid;
    grid-template-columns: repeat(5, 1fr);
    gap: 8px;
  }

  .theme {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 6px;
    border: 2px solid transparent;
    border-radius: var(--radius);
    background: none;
  }

  .theme.on {
    border-color: var(--accent);
  }

  .tile {
    position: relative;
    display: block;
    aspect-ratio: 4 / 3;
    border-radius: 8px;
    border: 1px solid var(--border);
    overflow: hidden;
  }

  .bar {
    position: absolute;
    inset: 0 auto 0 0;
    width: 30%;
  }

  .line {
    position: absolute;
    left: 40%;
    right: 12%;
    top: 30%;
    height: 4px;
    border-radius: 2px;
    opacity: 0.8;
  }

  .dot {
    position: absolute;
    left: 40%;
    top: 55%;
    width: 30%;
    height: 14%;
    border-radius: 4px;
  }

  .label {
    font-size: 0.82rem;
    text-align: center;
  }

  .colors {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
  }

  .color {
    display: grid;
    place-items: center;
    width: 36px;
    height: 36px;
    padding: 0;
    border: 2px solid transparent;
    border-radius: 50%;
    color: #fff;
    box-shadow: inset 0 0 0 1px rgb(0 0 0 / 0.15);
  }

  .color.on {
    border-color: var(--text);
  }

  .hint {
    margin: -4px 0 8px;
    font-size: 0.85rem;
  }

  .strengths {
    display: grid;
    grid-template-columns: repeat(5, 1fr);
    gap: 6px;
  }

  .strength {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    padding: 8px 4px;
    border: 2px solid transparent;
    border-radius: 8px;
    background: none;
    font-size: 0.82rem;
  }

  .strength.on {
    border-color: var(--accent);
  }

  .sample {
    width: 100%;
    height: 14px;
    border-radius: 4px;
  }

  @media (max-width: 520px) {
    .themes {
      grid-template-columns: repeat(2, 1fr);
    }
  }
</style>
