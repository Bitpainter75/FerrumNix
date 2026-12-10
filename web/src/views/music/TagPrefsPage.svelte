<script>
  // Tag-Einstellungen als eigene Seite der Musik, mit den Abschnitten "Tags" und
  // "Audio-Konverter" wie in den Einstellungen von FerrumKix: dieselben Felder, Texte und
  // Vorgaben, jede Änderung gilt sofort (gespeichert nach kurzer Pause, wie FerrumKix beim
  // Umlegen speichert). Die JPEG-Güte des Covers und der Modus des Konverters haben wie dort
  // kein Feld. Die Einträge zur Audio-CD fehlen, weil ein Browser keine CD liest.
  import { onMount, onDestroy } from 'svelte'
  import PageBar from '../PageBar.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { getTagPrefs, putTagPrefs, defaultTagPrefs, convBitrates, convFormats, convertExt, genresText, parseGenres, patternPreview } from '../../lib/musickix.js'

  let prefs = $state(null)
  let genres = $state('')
  let error = $state('')
  let saved = $state(false)
  let timer = null
  let pending = {}

  onMount(async () => {
    try {
      const res = await getTagPrefs()
      prefs = { ...defaultTagPrefs, ...res.prefs }
      genres = genresText(prefs.genres)
    } catch (err) {
      error = errorText(err)
    }
  })

  onDestroy(() => {
    if (timer) {
      clearTimeout(timer)
      flush()
    }
  })

  // set merkt eine Änderung vor und speichert nach einer kurzen Pause.
  function set(key, value) {
    prefs[key] = value
    pending[key] = value
    saved = false
    clearTimeout(timer)
    timer = setTimeout(flush, 500)
  }

  async function flush() {
    timer = null
    const body = pending
    pending = {}
    if (!Object.keys(body).length) return
    try {
      const res = await putTagPrefs(body)
      // Was der Server angepasst hat (Grenzen, leeres Muster), steht danach im Feld; was seit dem
      // Absenden getippt wurde, bleibt.
      for (const k of Object.keys(body)) if (!(k in pending) && k !== 'genres') prefs[k] = res.prefs[k]
      error = ''
      saved = true
    } catch (err) {
      error = errorText(err)
    }
  }

  // Ein leeres Muster stellt beim Verlassen des Feldes die Vorgabe wieder her.
  function patternBlur(key) {
    if (!String(prefs[key] || '').trim()) set(key, defaultTagPrefs[key])
  }

  let tagExample = $derived(prefs ? patternPreview(prefs.namePattern, defaultTagPrefs.namePattern, prefs.padTrack, '.mp3') : '')
  let convExample = $derived(prefs ? patternPreview(prefs.convPattern, defaultTagPrefs.convPattern, prefs.convPadTrack, convertExt[prefs.convFormat] || '.mp3') : '')
</script>

<PageBar icon="settings" title={t('tagprefs.title')}>
  {#snippet info()}{#if saved}<span class="dim small">{t('tagprefs.saved')}</span>{/if}{/snippet}
</PageBar>

{#if !prefs}
  {#if error}<p class="error">{error}</p>{:else}<p class="dim">{t('music.loading')}</p>{/if}
{:else}
  {#if error}<p class="error">{error}</p>{/if}
  <section class="section card">
    <h2>{t('tagprefs.tags')}</h2>
    <div class="col">
      <span class="st">{t('tagprefs.coverSize')}</span>
      <div class="inline">
        <input type="number" min="64" max="3000" step="100" value={prefs.coverSize} oninput={(e) => set('coverSize', Number(e.currentTarget.value) || 0)} aria-label={t('tagprefs.coverSize')} />
        <span class="note">{t('tagprefs.coverSizeHint')}</span>
      </div>
    </div>
    {#each ['albumArtistFollows', 'albumSortFollows', 'removeOther', 'padTrack'] as k (k)}
      <label class="row">
        <div><span class="st">{t('tagprefs.' + k)}</span><span class="note">{t('tagprefs.' + k + 'Hint')}</span></div>
        <input type="checkbox" class="toggle" checked={prefs[k]} onchange={(e) => set(k, e.currentTarget.checked)} />
      </label>
    {/each}
    <div class="col">
      <span class="st">{t('tagprefs.namePattern')}</span>
      <span class="note">{t('tagprefs.namePatternHint')}</span>
      <input value={prefs.namePattern} placeholder={defaultTagPrefs.namePattern} spellcheck="false" oninput={(e) => set('namePattern', e.currentTarget.value)} onblur={() => patternBlur('namePattern')} aria-label={t('tagprefs.namePattern')} />
      <span class="note">{t('tagprefs.example', { name: tagExample })}</span>
    </div>
    <div class="col">
      <span class="st">{t('tagprefs.genres')}</span>
      <span class="note">{t('tagprefs.genresHint')}</span>
      <textarea rows="5" bind:value={genres} oninput={() => set('genres', parseGenres(genres))} aria-label={t('tagprefs.genres')}></textarea>
    </div>
  </section>

  <section class="section card">
    <h2>{t('tagprefs.convert')}</h2>
    <div class="row">
      <span class="st">{t('tagprefs.convFormat')}</span>
      <select value={prefs.convFormat} onchange={(e) => set('convFormat', e.currentTarget.value)} aria-label={t('tagprefs.convFormat')}>
        {#each convFormats as f (f)}<option value={f}>{t('conv.fmt.' + f)}</option>{/each}
      </select>
    </div>
    <div class="row">
      <span class="st">{t('tagprefs.convBitrate')}</span>
      <select value={prefs.convBitrate} onchange={(e) => set('convBitrate', Number(e.currentTarget.value))} aria-label={t('tagprefs.convBitrate')}>
        {#each convBitrates as b (b)}<option value={b}>{b} kbit/s</option>{/each}
      </select>
    </div>
    <label class="row">
      <span class="st">{t('tagprefs.convVbr')}</span>
      <input type="checkbox" class="toggle" checked={prefs.convVbr} onchange={(e) => set('convVbr', e.currentTarget.checked)} />
    </label>
    <div class="col">
      <span class="st">{t('tagprefs.convPattern')}</span>
      <span class="note">{t('tagprefs.convPatternHint')}</span>
      <input value={prefs.convPattern} placeholder={defaultTagPrefs.convPattern} spellcheck="false" oninput={(e) => set('convPattern', e.currentTarget.value)} onblur={() => patternBlur('convPattern')} aria-label={t('tagprefs.convPattern')} />
      <span class="note">{t('tagprefs.example', { name: convExample })}</span>
    </div>
    <label class="row">
      <div><span class="st">{t('tagprefs.padTrack')}</span><span class="note">{t('tagprefs.convPadTrackHint')}</span></div>
      <input type="checkbox" class="toggle" checked={prefs.convPadTrack} onchange={(e) => set('convPadTrack', e.currentTarget.checked)} />
    </label>
  </section>
{/if}

<style>
  .section {
    display: flex;
    flex-direction: column;
    gap: 18px;
    max-width: 860px;
    margin-bottom: 16px;
    padding: 18px;
  }

  h2 {
    margin: 0;
    font-size: 1.1rem;
  }

  .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: 12px;
  }

  .row div,
  .col {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }

  .col {
    gap: 5px;
  }

  .st {
    font-weight: 600;
  }

  .note {
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  .inline {
    display: grid;
    grid-template-columns: 148px minmax(0, 1fr);
    align-items: center;
    gap: 10px;
  }

  .row select {
    width: 170px;
  }

  textarea {
    min-height: 100px;
    resize: vertical;
  }

  @media (max-width: 600px) {
    .inline {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
