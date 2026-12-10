<script>
  // Konfliktdialog: links der vorhandene Eintrag im Zielordner, rechts der kommende, je mit
  // Vorschau und Angaben; abweichende Werte rechts in Akzentfarbe. Die Antwort geht über
  // answerConflict aus lib/conflicts.svelte.js. Abbrechen bricht die ganze Operation ab.
  import Dialog from './Dialog.svelte'
  import Icon from '../Icon.svelte'
  import { conflictState, answerConflict } from '../../lib/conflicts.svelte.js'
  import { differs, validNewName } from '../../lib/conflicts.js'
  import { hasThumb, thumbUrl } from '../../lib/files.js'
  import { iconFor } from './icons.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { t } from '../../lib/i18n.js'

  let req = $derived(conflictState.current)
  let c = $derived(req?.conflict)
  let all = $state(false)
  let renaming = $state(false)
  let newName = $state('')
  let objectUrl = $state('')

  // Bei jedem neuen Konflikt: Vorschlag ins Namensfeld, Umbenennen zu, Vorschau der Datei aus
  // dem Browser neu anlegen und die alte freigeben.
  $effect(() => {
    const cur = req
    newName = cur?.conflict?.suggestion || ''
    renaming = false
    let url = ''
    if (cur?.file && cur.file.type?.startsWith('image/')) url = URL.createObjectURL(cur.file)
    objectUrl = url
    return () => {
      if (url) URL.revokeObjectURL(url)
    }
  })

  function previewOf(side, fromBrowser) {
    if (fromBrowser) return objectUrl
    if (side.isDir || !side.path || !hasThumb(side.name)) return ''
    return thumbUrl(side.area, side.path, 256)
  }

  let diff = $derived(c ? differs(c.existing, c.incoming) : { size: false, modified: false })
  let incomingFromBrowser = $derived(c ? !c.incoming.path : false)
  let nameOk = $derived(validNewName(newName) && newName.trim() !== c?.name)

  function choose(action) {
    if (action === 'rename') {
      if (!renaming) {
        renaming = true
        return
      }
      if (!nameOk) return
      answerConflict({ action, name: newName.trim(), all })
    } else {
      answerConflict({ action, all })
    }
    all = false
  }

  function cancel() {
    all = false
    answerConflict(null)
  }

  function onkey(e) {
    if (!req || e.key !== 'Enter' || e.isComposing) return
    // Im Namensfeld bestätigt Enter das Umbenennen, sonst heißt Enter: beide behalten.
    e.preventDefault()
    choose(e.target?.id === 'conflict-name' ? 'rename' : 'keep')
  }
</script>

<svelte:window onkeydown={onkey} />

{#snippet card(side, title, subtitle, fromBrowser, highlight)}
  <section class="side">
    <h3>{title}</h3>
    <p class="dim small">{subtitle}</p>
    <div class="preview">
      {#if previewOf(side, fromBrowser)}
        <img src={previewOf(side, fromBrowser)} alt="" />
      {:else}
        <Icon name={side.isDir ? 'folder' : iconFor(side.name)} size={48} />
      {/if}
    </div>
    <dl>
      <dt>{t('conflict.name')}</dt>
      <dd title={side.name}>{side.name}</dd>
      <dt>{t('conflict.size')}</dt>
      <dd class:hl={highlight.size}>{side.isDir ? t('conflict.folder') : formatBytes(side.size)}</dd>
      <dt>{t('conflict.modified')}</dt>
      <dd class:hl={highlight.modified}>{side.modified ? formatDateTime(side.modified * 1000) : '-'}</dd>
      {#if side.width}
        <dt>{t('conflict.dimensions')}</dt>
        <dd>{side.width} x {side.height}</dd>
      {/if}
    </dl>
  </section>
{/snippet}

{#if req && c}
  <Dialog title={t('conflict.title', { name: c.name })} onclose={cancel} large>
    {#if req.total > 1}<p class="count dim">{t('conflict.count', { i: req.index + 1, n: req.total })}</p>{/if}
    <div class="cards">
      {@render card(c.existing, t('conflict.existing'), t('conflict.existingHint'), false, { size: false, modified: false })}
      {@render card(c.incoming, t('conflict.incoming'), incomingFromBrowser ? t('conflict.incomingUpload') : t('conflict.incomingHint'), incomingFromBrowser, diff)}
    </div>
    {#if renaming}
      <label class="rename">
        {t('conflict.newName')}
        <!-- svelte-ignore a11y_autofocus -->
        <input id="conflict-name" bind:value={newName} autofocus />
      </label>
      {#if newName && !nameOk}<p class="error small">{t('conflict.badName')}</p>{/if}
    {/if}
    <p class="dim small">{t('conflict.replaceHint')}</p>
    {#if req.total - req.index > 1}
      <label class="all"><input type="checkbox" bind:checked={all} /> {t('conflict.forAll', { n: req.total - req.index - 1 })}</label>
    {/if}
    {#snippet actions()}
      <div class="acts">
        <button onclick={cancel}>{t('conflict.cancel')}</button>
        <span class="grow"></span>
        <button onclick={() => choose('skip')}>{t('conflict.skip')}</button>
        <button onclick={() => choose('rename')} disabled={renaming && !nameOk}>{renaming ? t('conflict.renameApply') : t('conflict.rename')}</button>
        <button onclick={() => choose('replace')}>{t('conflict.replace')}</button>
        <button class="accent" onclick={() => choose('keep')}>{t('conflict.keep')}</button>
      </div>
    {/snippet}
  </Dialog>
{/if}

<style>
  .count {
    margin: 0 0 10px;
  }

  .cards {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 18px;
  }

  .side {
    min-width: 0;
    padding: 14px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface-2);
  }

  .side h3 {
    margin: 0;
    font-size: 1rem;
  }

  .side p {
    margin: 2px 0 10px;
  }

  .preview {
    display: grid;
    place-items: center;
    height: 180px;
    border-radius: 8px;
    background: var(--input);
    color: var(--text-dim);
    overflow: hidden;
  }

  /* Das ganze Motiv zeigen, nicht beschneiden: der Vergleich braucht das ganze Bild. */
  .preview img {
    max-width: 100%;
    max-height: 100%;
    object-fit: contain;
  }

  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 6px 12px;
    margin: 12px 0 0;
    font-size: 0.9rem;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    min-width: 0;
    margin: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  dd.hl {
    color: var(--accent);
    font-weight: 600;
  }

  .rename {
    margin: 14px 0 4px;
  }

  .rename input {
    margin-top: 4px;
  }

  .all {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 8px 0 0;
    color: var(--text);
  }

  .all input {
    width: auto;
  }

  .acts {
    display: flex;
    flex: 1;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 8px;
  }

  .grow {
    flex: 1;
  }

  @media (max-width: 720px) {
    .cards {
      grid-template-columns: minmax(0, 1fr);
      gap: 10px;
    }

    .preview {
      height: 120px;
    }
  }
</style>
