<script>
  // Seite "Versionen" der Ablage (/m/files/versions?area&path[&left&right]): zwei Stände einer Datei
  // nebeneinander, eine Version gegen den aktuellen Stand oder zwei Versionen gegeneinander. Text
  // in derselben Ansicht wie der Dateivergleich (CompareText): der aktuelle Stand mit Schreibrecht
  // bearbeitbar, Blöcke aus der Version übernehmen und normal speichern (neue Version, Konfliktschutz).
  // Office-Dateien als ausgelesener Text, nur lesen; andere Dateien mit Angaben und Prüfsumme
  // (VersionsMeta). Ganze Versionen zurückholen über den vorhandenen Weg restore.
  import Icon from '../Icon.svelte'
  import PageBar from '../PageBar.svelte'
  import CompareText from './CompareText.svelte'
  import VersionsMeta from './VersionsMeta.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { get } from '../../lib/api.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { baseName, parentPath, routeFor, fileKind, fileUrl, Level } from '../../lib/files.js'
  import { listVersions, restoreVersion } from '../../lib/wiki.js'
  import { CURRENT, versionsRoute, pickSides, editableSide, versionLabel } from '../../lib/versions.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { placeLabel } from '../../lib/compare.js'

  // area, path: die Datei; left, right: gewählte Seiten aus der Adresse (Nummer, CURRENT oder null);
  // areas und areaLabel für den Ort in den Köpfen.
  let { area, path, left = null, right = null, areas = [], areaLabel } = $props()

  let versions = $state(null)
  let cur = $state(null)
  let error = $state('')
  let notice = $state('')
  let busy = $state(false)
  let generation = $state(0)
  let childTools = $state(null)
  let textRef = $state()
  // Angaben zu Versionen für Dateien ohne Text (Prüfsumme), je Nummer.
  let metaOf = $state({})

  let name = $derived(path ? baseName(path) : '')
  let place = $derived.by(() => {
    const a = areas.find((x) => x.id === area)
    return placeLabel(areaLabel?.(a) || a?.name || '', parentPath(path || ''))
  })

  async function load() {
    const at = area + ':' + path
    error = ''
    try {
      const [list, now] = await Promise.all([listVersions(area, path), get(`/m/files/textof?${new URLSearchParams({ area: String(area), path })}`)])
      if (at !== area + ':' + path) return
      versions = list
      cur = now
    } catch (err) {
      if (at === area + ':' + path) error = errorText(err)
    }
  }

  $effect(() => {
    if (!area || !path) return
    versions = null
    cur = null
    metaOf = {}
    load()
  })

  let sides = $derived(versions ? pickSides(versions, left, right) : null)

  // Ohne Wahl in der Adresse die Vorgabe festschreiben: sonst rückte links nach dem Speichern (neue
  // Version) auf die neue Version weiter.
  $effect(() => {
    if (!sides || (left === sides.left && right === sides.right) || !versions.length) return
    navigate(versionsRoute(area, path, sides.left, sides.right), { replace: true, keep: true })
  })
  let kind = $derived(cur?.kind || '')
  let editable = $derived(sides ? editableSide(kind, sides.left, sides.right, !!cur?.canWrite) : '')
  const byId = (id) => versions?.find((v) => v.id === id) ?? null
  const fmt = {
    time: (s) => formatDateTime(new Date(s * 1000).toISOString()),
    bytes: (n) => formatBytes(n),
    note: (k) => t('history.note.' + k),
    unknown: t('history.unknown'),
    current: t('versions.current'),
  }
  const labelOf = (ref) => versionLabel(ref === CURRENT ? CURRENT : byId(ref), fmt)

  // Seite für CompareText: der aktuelle Stand über /textof, eine Version über /versions/{id}/text.
  function textSide(ref, which) {
    const isCurrent = ref === CURRENT
    return {
      area,
      path,
      name: '',
      title: name,
      quietReadOnly: !isCurrent,
      readOnly: editable !== which,
      load: async () => {
        if (isCurrent) {
          const now = await get(`/m/files/textof?${new URLSearchParams({ area: String(area), path })}`)
          return { content: now.content || '', etag: now.etag, level: now.canWrite ? Level.write : Level.read }
        }
        const v = await get(`/m/files/versions/${ref}/text`)
        return { content: v.content || '', etag: v.etag, level: Level.read }
      },
    }
  }

  // Angaben einer Seite für Dateien ohne Text.
  function metaSide(ref) {
    if (ref === CURRENT) {
      return {
        label: t('versions.current'),
        size: cur.size,
        sha256: cur.sha256,
        when: cur.mtime,
        image: fileKind(name) === 'image' ? fileUrl(area, path) + `&v=${cur.mtime}` : '',
      }
    }
    const v = byId(ref)
    const m = metaOf[ref]
    return {
      label: labelOf(ref),
      size: v?.size ?? 0,
      sha256: m?.sha256 || '',
      when: v?.createdAt,
      author: v?.author,
      note: v?.note,
      image: fileKind(name) === 'image' ? `/api/m/files/versions/${ref}/file` : '',
    }
  }

  // Prüfsummen der gewählten Versionen nachladen (nur bei Dateien ohne Text).
  $effect(() => {
    if (kind !== 'binary' || !sides) return
    for (const ref of [sides.left, sides.right]) {
      if (ref === CURRENT || metaOf[ref]) continue
      get(`/m/files/versions/${ref}/text`)
        .then((m) => (metaOf = { ...metaOf, [ref]: m }))
        .catch((err) => (error = errorText(err)))
    }
  })

  async function mayDiscard() {
    return !textRef?.dirtyAny?.() || askConfirm(t('editor.discard'), { danger: true })
  }

  async function mayLeaveText() {
    if (!(await mayDiscard())) return false
    textRef?.discard?.()
    return true
  }

  async function choose(which, select) {
    const ref = select.value === CURRENT ? CURRENT : Number(select.value)
    if (!(await mayLeaveText())) {
      // Nur die Auswahl zurück: der Editor mit den Änderungen bleibt stehen.
      select.value = String(refOf(which))
      return
    }
    const next = { ...sides, [which]: ref }
    notice = ''
    navigate(versionsRoute(area, path, next.left, next.right), { replace: true, keep: true })
  }

  async function swap() {
    if (!(await mayLeaveText())) return
    navigate(versionsRoute(area, path, sides.right, sides.left), { replace: true, keep: true })
  }

  // Ganze Version zurückholen: der aktuelle Stand bleibt als Version erhalten.
  async function restore(id) {
    // Verworfen wird erst mit dem Neuaufbau nach dem Zurückholen; scheitert es, bleibt alles stehen.
    if (!(await mayDiscard())) return
    if (!(await askConfirm(t('versions.restoreConfirm'), { okLabel: t('history.restore') }))) return
    busy = true
    error = ''
    try {
      const now = await get(`/m/files/textof?${new URLSearchParams({ area: String(area), path })}`)
      await restoreVersion(id, now.etag)
      notice = t('versions.restored')
      await load()
      generation++
    } catch (err) {
      error = err.code === 'conflict' ? t('versions.conflict') : errorText(err)
    } finally {
      busy = false
    }
  }

  // Nach dem Speichern im Vergleich: die Liste hat eine neue Version.
  async function saved() {
    try {
      versions = await listVersions(area, path)
      cur = await get(`/m/files/textof?${new URLSearchParams({ area: String(area), path })}`)
    } catch (err) {
      error = errorText(err)
    }
  }

  function leave() {
    if (history.length > 1) history.back()
    else navigate(routeFor(area, parentPath(path)))
  }

  async function back() {
    if (kind !== 'binary' && textRef) await textRef.leave()
    else leave()
  }

  let refOf = (which) => (which === 'left' ? sides.left : sides.right)
</script>

{#snippet barInfo()}
  <span class="file" title={place}>{name}</span>
{/snippet}

{#snippet bar()}
  {#if childTools && kind !== 'binary'}{@render childTools()}{/if}
  <button title={t('versions.swap')} onclick={swap}><Icon name="convert" size={18} /><span class="lbl">{t('versions.swap')}</span></button>
{/snippet}

<!-- Kopf einer Seite: Auswahl aus der Versionsliste, dazu eine Version herunterladen und als Ganzes
     zurückholen. -->
{#snippet head(which)}
  {@const ref = refOf(which)}
  <select class="pick" value={String(ref)} onchange={(e) => choose(which, e.currentTarget)} aria-label={t(which === 'left' ? 'compare.left' : 'compare.right')}>
    <option value={CURRENT}>{t('versions.current')}</option>
    {#each versions as v (v.id)}
      <option value={String(v.id)}>{labelOf(v.id)}</option>
    {/each}
  </select>
  {#if ref !== CURRENT}
    <a class="small btnlike" href={`/api/m/files/versions/${ref}/file?download=1`} title={t('files.download')}><Icon name="download" size={15} /></a>
    {#if cur?.canWrite}
      <button class="small" disabled={busy} onclick={() => restore(ref)} title={t('history.restore')}><Icon name="restore" size={15} /><span class="lbl">{t('versions.restoreShort')}</span></button>
    {/if}
  {/if}
{/snippet}

<PageBar icon="history" title={t('versions.title')} onback={back} backLabel={t('compare.back')} info={barInfo} tools={versions?.length ? bar : null} />

<div class="vpage" class:fill={kind === 'text' || kind === 'office'}>
  {#if error}<p class="error">{error}</p>{/if}
  {#if notice && !error}<p class="notice">{notice}</p>{/if}
  {#if !versions || !cur}
    {#if !error}<p class="dim"><span class="spin"></span> {t('compare.loading')}</p>{/if}
  {:else if versions.length === 0}
    <div class="empty card">
      <p>{t('history.none')}</p>
      <p class="dim">{place} / {name}</p>
    </div>
  {:else}
    {#if kind === 'office'}
      <p class="hint dim"><Icon name="info" size={14} /> {t('versions.officeHint')}</p>
    {/if}
    {#if kind === 'binary'}
      <VersionsMeta left={metaSide(sides.left)} right={metaSide(sides.right)} {head} />
    {:else}
      {#key `${sides.left}|${sides.right}|${generation}`}
        <CompareText
          bind:this={textRef}
          left={textSide(sides.left, 'left')}
          right={textSide(sides.right, 'right')}
          onleave={leave}
          onsaved={saved}
          onbar={(s) => (childTools = s)}
          {head}
        />
      {/key}
    {/if}
  {/if}
</div>

<style>
  .vpage {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .vpage.fill {
    flex: 1;
    min-height: 0;
  }

  .file {
    margin-left: 8px;
    color: var(--text-dim);
    font-size: 0.85rem;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }

  .pick {
    flex: 1;
    min-width: 0;
  }

  .small {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 4px 8px;
  }

  .btnlike {
    border: 1px solid var(--border);
    border-radius: 8px;
    color: var(--text);
    text-decoration: none;
    background: var(--surface-2);
  }

  .hint,
  .notice {
    margin: 0;
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.85rem;
  }

  .empty {
    padding: 16px;
  }

  .empty p {
    margin: 0 0 6px;
  }

  .dim {
    color: var(--text-dim);
    display: flex;
    align-items: center;
    gap: 8px;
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
    .file,
    .lbl {
      display: none;
    }
  }
</style>
