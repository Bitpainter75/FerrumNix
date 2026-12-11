<script>
  // Seite Sprache im Bereich Konto (Patrick, 2026-12-11: statt der vielen Einträge im Kontomenü).
  // Die Wahl gilt sofort und wird am Konto gespeichert, also auf jedem Gerät; "Wie der Browser"
  // speichert nichts Eigenes.
  import Icon from '../Icon.svelte'
  import { post } from '../../lib/api.js'
  import { t, errorText, languages, setLanguage } from '../../lib/i18n.js'

  let { me } = $props()
  let busy = $state('')
  let error = $state('')

  const choices = [{ code: '', name: '' }, ...languages.map((l) => ({ code: l.code, name: l.name }))]

  async function choose(code) {
    if (busy || (me.language || '') === code) return
    busy = code || '-'
    error = ''
    try {
      const res = await post('/me/settings', { language: code })
      me.language = res.language
      setLanguage(res.language)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = ''
    }
  }
</script>

<p class="dim">{t('language.hint')}</p>
<div class="list" role="radiogroup" aria-label={t('frame.language')}>
  {#each choices as c (c.code)}
    {@const on = (me.language || '') === c.code}
    <button class="row" class:on role="radio" aria-checked={on} disabled={!!busy} onclick={() => choose(c.code)}>
      <span class="mark"><Icon name={on ? 'check' : 'globe'} size={18} /></span>
      <span class="name">{c.code ? c.name : t('frame.languageBrowser')}</span>
      {#if c.code}<span class="code dim">{c.code}</span>{/if}
    </button>
  {/each}
</div>
{#if error}<p class="error">{error}</p>{/if}

<style>
  .list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-top: 12px;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    width: 100%;
    padding: 10px 14px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    color: var(--text);
    text-align: left;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.on {
    border-color: var(--accent);
  }

  .row.on .mark {
    color: var(--accent);
  }

  .name {
    flex: 1;
  }

  .code {
    font-family: var(--font-mono);
    font-size: 0.8rem;
  }
</style>
