<script>
  // Zwei Dateien vergleichen, die nicht zeilenweise gehen (Bilder, PDF, Office, Binäres): Angaben
  // nebeneinander, bei Bildern und Dateien mit Vorschaubild auch die Vorschau, dazu "Inhalt gleich"
  // bzw. "verschieden" über die Prüfsumme des Servers (bei verschiedener Größe ohne Rechnen).
  import { onMount, onDestroy } from 'svelte'
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { api } from '../../lib/api.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { fileKind, fileUrl, needsPreview, previewUrl, thumbUrl, hasThumb, Level } from '../../lib/files.js'

  // left, right: {area, path, name, place, info} (info aus /info); ondelete(side).
  let { left, right, ondelete } = $props()

  let result = $state(null)
  let error = $state('')
  const ctrl = typeof AbortController === 'undefined' ? null : new AbortController()

  onMount(async () => {
    try {
      const fetchWithSignal = (url, init) => fetch(url, { ...init, signal: ctrl?.signal })
      result = await api('POST', '/m/files/compare/hash', { left: { area: left.area, path: left.path }, right: { area: right.area, path: right.path } }, fetchWithSignal)
    } catch (err) {
      if (err?.name !== 'AbortError') error = errorText(err)
    }
  })

  onDestroy(() => ctrl?.abort())

  // Bildquelle der Vorschau: Bilder, die der Browser zeigt, direkt; RAW und Ähnliches über /preview;
  // sonst das Vorschaubild, wenn es eines gibt.
  function picture(d) {
    if (fileKind(d.name) === 'image') return needsPreview(d.name) ? previewUrl(d.area, d.path, d.info.mtime) : fileUrl(d.area, d.path)
    if (hasThumb(d.name)) return thumbUrl(d.area, d.path, 512, d.info.mtime)
    return ''
  }

  async function remove(side) {
    const d = side === 'left' ? left : right
    if (!(await askConfirm(t('files.deleteOne', { name: d.name }), { danger: true, okLabel: t('files.delete') }))) return
    ondelete?.(side)
  }

  const differ = (key) => left.info[key] !== right.info[key]
</script>

<div class="cmeta">
  <div class="verdict card" class:same={result?.same} class:diff={result && !result.same}>
    {#if error}
      <Icon name="alert" size={18} /><span>{error}</span>
    {:else if !result}
      <span class="spin"></span><span>{t('compare.hashing')}</span>
    {:else if result.same}
      <Icon name="check" size={18} /><span>{t('compare.contentSame')}</span>
    {:else}
      <Icon name="diff" size={18} /><span>{t(result.reason === 'size' ? 'compare.contentDiffersSize' : 'compare.contentDiffers')}</span>
    {/if}
  </div>
  <div class="cols">
    {#each [['left', left], ['right', right]] as [side, d] (side)}
      {@const src = picture(d)}
      <section class="side card">
        <header>
          <span class="tag">{t(side === 'left' ? 'compare.left' : 'compare.right')}</span>
          <strong title={d.name}>{d.name}</strong>
          {#if d.info.level >= Level.write}
            <button class="small" title={t('files.delete')} onclick={() => remove(side)}><Icon name="trash" size={15} /><span class="lbl">{t('files.delete')}</span></button>
          {/if}
        </header>
        {#if src}
          <div class="pic"><img {src} alt={d.name} loading="lazy" /></div>
        {/if}
        <dl>
          <dt>{t('compare.place')}</dt>
          <dd>{d.place}</dd>
          <dt>{t('files.size')}</dt>
          <dd class:hi={differ('size')}>{formatBytes(d.info.size)}</dd>
          <dt>{t('files.modified')}</dt>
          <dd class:hi={differ('mtime')}>{formatDateTime(d.info.mtime * 1000)}</dd>
          {#if d.info.width}
            <dt>{t('compare.dimensions')}</dt>
            <dd class:hi={left.info.width !== right.info.width || left.info.height !== right.info.height}>{d.info.width} x {d.info.height}</dd>
          {/if}
          {#if result?.[side]?.sha256}
            <dt>SHA-256</dt>
            <dd class="hash">{result[side].sha256}</dd>
          {/if}
        </dl>
      </section>
    {/each}
  </div>
</div>

<style>
  .cmeta {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .verdict {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 14px;
    font-weight: 600;
  }

  .verdict.same {
    color: #3fb950;
  }

  .verdict.diff {
    color: var(--accent);
  }

  .cols {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 10px;
  }

  .side {
    padding: 12px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  header {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  header strong {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .tag {
    font-size: 0.75rem;
    color: var(--text-dim);
    text-transform: uppercase;
  }

  .small {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 4px 8px;
  }

  .pic {
    display: flex;
    justify-content: center;
    background: var(--surface-2);
    border-radius: 8px;
    padding: 8px;
  }

  .pic img {
    max-width: 100%;
    max-height: 50vh;
    object-fit: contain;
  }

  dl {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 6px 12px;
    margin: 0;
    font-size: 0.9rem;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    margin: 0;
    word-break: break-word;
  }

  dd.hi {
    color: var(--accent);
    font-weight: 600;
  }

  .hash {
    font-family: var(--font-mono);
    font-size: 0.75rem;
  }

  .spin {
    width: 14px;
    height: 14px;
    border: 2px solid var(--border);
    border-top-color: var(--accent);
    border-radius: 50%;
    animation: spin 0.8s linear infinite;
  }

  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }

  @media (max-width: 900px) {
    .cols {
      grid-template-columns: 1fr;
    }

    .lbl {
      display: none;
    }
  }
</style>
