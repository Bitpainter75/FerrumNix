<script>
  // "Wird abgelegt unter: Bereich / Pfad" für die Eingangskarte und die Detailleiste: der Server
  // rechnet mit den übergebenen Angaben (auch ungespeicherten), kurz nach jeder Änderung. Während
  // er rechnet, bleibt der letzte Stand stehen; ohne Speicherpfad gibt es keine Zeile.
  // fields: {title, correspondentId, docTypeId, date, tagIds}.
  import { targetPreviewRequest, targetKey, targetDisplay } from '../../lib/storagepaths.js'
  import { previewDocTarget } from '../../lib/docs.js'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { t } from '../../lib/i18n.js'

  let { doc, areas = [], fields, storagePathId = 0 } = $props()

  let target = $state(null)
  let targetReq = $derived(targetPreviewRequest(doc, { ...fields, storagePathId }))
  let targetSeq = 0
  $effect(() => {
    const req = targetReq
    const key = targetKey(req)
    const seq = ++targetSeq
    if (!req || offline.active) {
      target = null
      return
    }
    if (target?.key === key) return
    const timer = setTimeout(async () => {
      try {
        const res = await previewDocTarget(req)
        if (seq === targetSeq) target = res?.path ? { ...res, key } : null
      } catch {
        if (seq === targetSeq) target = null
      }
    }, 300)
    return () => clearTimeout(timer)
  })
  let parts = $derived(target ? targetDisplay(target.path) : null)
  let areaName = $derived.by(() => {
    if (!target) return ''
    const a = (areas || []).find((x) => x.id === target.areaId)
    if (!a) return target.area
    return a.own ? t('files.myFiles') : a.kind === 'personal' ? t('files.sharedBy', { name: a.ownerName }) : a.name
  })
</script>

{#if storagePathId && target}
  <p class="target" aria-live="polite">
    <span class="dim">{t('storage.willFileTo')}</span>
    <span class="where"><span>{areaName}</span> / <span class="mono">{#if parts.dir}{parts.dir}/{/if}<strong>{parts.file}</strong></span></span>
    {#if target.taken}<span class="dim">{t('storage.nameTaken')}</span>{/if}
  </p>
{/if}

<style>
  /* Ziel des Ablegens: ruhig, Pfad in Mono, lange Pfade brechen um. */
  .target {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 6px;
    margin: 0;
    font-size: 0.8rem;
    line-height: 1.45;
    min-width: 0;
  }

  .where {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .mono {
    font-family: var(--font-mono);
    font-size: 0.95em;
  }

  strong {
    font-weight: 600;
  }
</style>
