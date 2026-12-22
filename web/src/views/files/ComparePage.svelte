<script>
  // Seite "Vergleichen" der Ablage (/m/files/compare?la&lp&ra&rp): zwei Dateien oder zwei Ordner,
  // auch aus verschiedenen Bereichen. Je nach Art Textvergleich (CompareText), Angaben mit
  // Prüfsumme (CompareMeta) oder Ordnervergleich (CompareDirs). Die Leiste hat Zurück; die
  // Zurück-Taste des Browsers führt dorthin, wo man herkam (beim Dateivergleich aus einem
  // Ordnervergleich zurück zu diesem, mit gleichem Stand).
  import Icon from '../Icon.svelte'
  import PageBar from '../PageBar.svelte'
  import CompareText from './CompareText.svelte'
  import CompareMeta from './CompareMeta.svelte'
  import CompareDirs from './CompareDirs.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { get, post } from '../../lib/api.js'
  import { baseName, joinPath, parentPath, routeFor } from '../../lib/files.js'
  import { compareRoute, isTextCompare, placeLabel } from '../../lib/compare.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { showInFolder } from '../../lib/reveal.js'

  // left, right: {area, path}; areas: sichtbare Bereiche; areaLabel(a): Name eines Bereichs;
  // onchanged: nach Kopieren oder Löschen (Ordnerbaum neu).
  let { left, right, areas = [], areaLabel, onchanged } = $props()

  let info = $state(null)
  let error = $state('')
  // Gescheitertes Löschen steht über dem Vergleich: dessen offene Änderungen bleiben stehen.
  let failure = $state('')
  let deleted = $state(null)
  let childTools = $state(null)
  let textRef = $state()

  function side(ref, i) {
    const a = areas.find((x) => x.id === ref.area)
    const areaName = areaLabel?.(a) || a?.name || ''
    return {
      area: ref.area,
      path: ref.path,
      name: ref.path ? baseName(ref.path) : areaName,
      place: placeLabel(areaName, parentPath(ref.path)),
      info: i,
    }
  }

  $effect(() => {
    const l = left
    const r = right
    info = null
    error = ''
    failure = ''
    deleted = null
    const q = (x) => `/m/files/info?${new URLSearchParams({ area: String(x.area), path: x.path })}`
    Promise.all([get(q(l)), get(q(r))])
      .then(([a, b]) => {
        if (l !== left || r !== right) return
        info = { left: side(l, a), right: side(r, b) }
      })
      .catch((err) => {
        if (l === left && r === right) error = errorText(err)
      })
  })

  let mode = $derived.by(() => {
    if (!info) return ''
    const l = info.left.info
    const r = info.right.info
    if (l.isDir !== r.isDir) return 'mixed'
    if (l.isDir) return 'dirs'
    return isTextCompare(info.left.name, info.right.name) ? 'text' : 'meta'
  })

  function leave() {
    if (history.length > 1) history.back()
    else navigate(routeFor(left.area, parentPath(left.path)))
  }

  async function back() {
    if (mode === 'text' && !deleted && textRef) await textRef.leave()
    else leave()
  }

  // Eine Seite des Dateivergleichs in den Papierkorb (die Komponente hat schon nachgefragt).
  async function removeSide(which) {
    const d = info[which]
    failure = ''
    try {
      const res = await post('/m/files/delete', { area: d.area, paths: [d.path] })
      if (res?.errors?.length) throw { code: res.errors[0].error || 'internal' }
      deleted = which
      onchanged?.()
    } catch (err) {
      failure = errorText(err)
    }
  }

  function openFile(e) {
    navigate(compareRoute({ area: left.area, path: joinPath(left.path, e.path) }, { area: right.area, path: joinPath(right.path, e.path) }))
  }

  let title = $derived(mode === 'dirs' ? t('compare.titleDirs') : t('compare.title'))
  let other = $derived(deleted ? info?.[deleted === 'left' ? 'right' : 'left'] : null)
</script>

{#snippet barInfo()}
  {#if info}<span class="pair" title="{info.left.name} / {info.right.name}">{info.left.name} <Icon name="diff" size={14} /> {info.right.name}</span>{/if}
{/snippet}

{#snippet bar()}
  {#if childTools && !deleted}{@render childTools()}{/if}
{/snippet}

<PageBar icon="diff" {title} onback={back} backLabel={t('compare.back')} info={barInfo} tools={childTools && !deleted ? bar : null} />

<div class="cpage" class:fill={mode === 'text' || mode === 'dirs'}>
  {#if failure}<p class="error">{failure}</p>{/if}
  {#if error}
    <p class="error">{error}</p>
  {:else if !info}
    <p class="dim"><span class="spin"></span> {t('compare.loading')}</p>
  {:else if mode === 'mixed'}
    <p class="error">{t('compare.mixed')}</p>
  {:else if deleted && other}
    <div class="gone card">
      <p><Icon name="trash" size={18} /> {t('compare.deletedSide', { name: info[deleted].name })}</p>
      <p class="dim">{t('compare.remaining', { name: other.name, place: other.place })}</p>
      <div class="row">
        <button onclick={() => showInFolder(other.area, other.path)}><Icon name="folder" size={16} /> {t('files.showInFolder')}</button>
        <button onclick={leave}><Icon name="chevron-left" size={16} /> {t('compare.back')}</button>
      </div>
    </div>
  {:else if mode === 'text'}
    {#key `${left.area}:${left.path}|${right.area}:${right.path}`}
      <CompareText bind:this={textRef} left={info.left} right={info.right} ondelete={removeSide} onleave={leave} onbar={(s) => (childTools = s)} />
    {/key}
  {:else if mode === 'meta'}
    <CompareMeta left={info.left} right={info.right} ondelete={removeSide} />
  {:else if mode === 'dirs'}
    {#key `${left.area}:${left.path}|${right.area}:${right.path}`}
      <CompareDirs left={info.left} right={info.right} onopenfile={openFile} onbar={(s) => (childTools = s)} {onchanged} />
    {/key}
  {/if}
</div>

<style>
  .cpage {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .cpage.fill {
    flex: 1;
    min-height: 0;
  }

  .pair {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-left: 8px;
    color: var(--text-dim);
    font-size: 0.85rem;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }

  .dim {
    color: var(--text-dim);
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .gone {
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .gone p {
    margin: 0;
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .row {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }

  .row button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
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
    .pair {
      display: none;
    }
  }
</style>
