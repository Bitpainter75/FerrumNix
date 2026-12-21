<script>
  import { hasSection } from '../../lib/navstate.svelte.js'
  import { imgready } from '../../lib/imgready.js'
  // Detailleiste rechts: Vorschau, Angaben zur Datei und bei Fotos die Aufnahmedaten.
  import Icon from '../Icon.svelte'
  import { offline, isMarked, mark, unmark } from '../../lib/offlinestore.svelte.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { get } from '../../lib/api.js'
  import { t } from '../../lib/i18n.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { hasThumb, thumbUrl, parentPath, fileKind } from '../../lib/files.js'
  import { iconFor } from './icons.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { calendarLink } from '../../lib/calendar.js'
  import { versionsRoute } from '../../lib/versions.js'
  import DocMeta from '../docs/DocMeta.svelte'
  import Resizer from '../Resizer.svelte'
  import { panelStyle } from '../../lib/panels.svelte.js'

  // isAdmin: Hinweis auf die Rechte über Kategorien im Abschnitt Dokument.
  let { item, areaName, onclose, isAdmin = false } = $props()

  // Offline lesen: Datei oder Ordner auf diesem Gerät speichern.
  let offlineItem = $derived(item ? { kind: item.isDir ? 'folder' : 'file', area: item.area, path: item.path, name: item.name, mtime: item.mtime, size: item.size } : null)
  let offlineOn = $derived(offlineItem ? isMarked(offlineItem) : false)
  async function toggleOfflineItem() {
    if (!offlineItem) return
    if (offlineOn) return unmark(offlineItem)
    if (item.isDir && !(await askConfirm(t('offline.confirmFolder', { name: item.name })))) return
    await mark(offlineItem)
  }

  let info = $state(null)
  // Fotos, Videos und Tondateien sind erst nach "Als Dokument behandeln" Dokumente (Issue 11).
  let isMedia = $derived(!!item && ['image', 'video', 'audio'].includes(fileKind(item.name)))
  let docShown = $state(false)
  let thumbFailed = $state(false)

  $effect(() => {
    info = null
    thumbFailed = false
    if (!item) return
    const current = item
    const q = new URLSearchParams({ area: String(item.area), path: item.path })
    get(`/m/files/info?${q}`)
      .then((res) => {
        if (current === item) info = res
      })
      .catch(() => {})
  })

  const date = (s) => formatDateTime(new Date(s * 1000).toISOString())
  let exif = $derived(info?.exif)
  let camera = $derived([exif?.make, exif?.model].filter(Boolean).join(' '))
</script>

<aside class="details card" style={panelStyle('details')}>
  <Resizer name="details" side="right" label={t('panel.resize')} />
  <!-- Gerollt wird innen, damit der Griff an der Kante beim Rollen stehen bleibt. -->
  <div class="scroll">
  <header>
    <span class="ico"><Icon name={item ? (item.isDir ? 'folder' : iconFor(item.name)) : 'info'} /></span>
    <strong class="name">{item ? item.name : t('files.details')}</strong>
    <button class="close" onclick={onclose} aria-label={t('files.close')}><Icon name="close" /></button>
  </header>

  {#if !item}
    <p class="dim pad">{t('files.detailsHint')}</p>
  {:else}
    {#if !item.isDir && hasThumb(item.name) && !thumbFailed}
      <img use:imgready class="preview" src={thumbUrl(item.area, item.path, 512, item.mtime)} alt="" onerror={() => (thumbFailed = true)} />
    {/if}

    {#if exif && (camera || exif.fNumber || exif.exposureTime || exif.iso)}
      <h4>{t('files.mediaInfo')}</h4>
      <div class="tiles">
        {#if exif.fNumber || exif.exposureTime || exif.iso}
          <div class="tile">
            <Icon name="camera" size={18} />
            <div class="trio">
              {#if exif.fNumber}<div><span class="dim">{t('files.aperture')}</span><span>f/{exif.fNumber}</span></div>{/if}
              {#if exif.exposureTime}<div><span class="dim">{t('files.exposure')}</span><span>{exif.exposureTime} s</span></div>{/if}
              {#if exif.iso}<div><span class="dim">ISO</span><span>{exif.iso}</span></div>{/if}
            </div>
          </div>
        {/if}
        {#if camera}
          <div class="tile">
            <Icon name="camera" size={18} />
            <div>
              <div>{camera}</div>
              {#if exif.lens || exif.focalLength}<div class="dim">{[exif.focalLength ? exif.focalLength + ' mm' : '', exif.lens].filter(Boolean).join(' ')}</div>{/if}
            </div>
          </div>
        {/if}
        {#if exif.dateTaken}
          <div class="tile">
            <Icon name="refresh" size={18} />
            <div><div class="dim">{t('files.taken')}</div><div>{formatDateTime(exif.dateTaken)}</div></div>
          </div>
        {/if}
        {#if exif.gpsLat !== undefined && exif.gpsLon !== undefined}
          <div class="tile">
            <Icon name="share" size={18} />
            <div>
              <div class="dim">{t('files.gps')}</div>
              <a href={`https://www.openstreetmap.org/?mlat=${exif.gpsLat}&mlon=${exif.gpsLon}#map=15/${exif.gpsLat}/${exif.gpsLon}`} target="_blank" rel="noopener noreferrer">
                {exif.gpsLat.toFixed(5)}, {exif.gpsLon.toFixed(5)}
              </a>
            </div>
          </div>
        {/if}
      </div>
    {/if}

    <h4>{t('files.basicInfo')}</h4>
    <dl>
      {#if !item.isDir}<dt>{t('files.size')}</dt><dd>{formatBytes(item.size)}</dd>{/if}
      {#if info?.items !== undefined}<dt>{t('files.items')}</dt><dd>{info.items}</dd>{/if}
      {#if info?.width}<dt>{t('files.dimensions')}</dt><dd>{info.width} x {info.height}</dd>{/if}
      <dt>{t('files.modified')}</dt><dd>{date(item.mtime)}</dd>
      <dt>{t('files.location')}</dt><dd class="path">{areaName}{parentPath(item.path) ? ' / ' + parentPath(item.path) : ''}</dd>
      {#if info}<dt>{t('files.yourRights')}</dt><dd>{t('files.levelName.' + info.level)}</dd>{/if}
    </dl>

    {#if !item.isDir && hasSection('docs')}
      {#key item.area + ':' + item.path}<DocMeta area={item.area} path={item.path} {isAdmin} optIn={isMedia} bind:shown={docShown} />{/key}
    {/if}

    <!-- Termin zu einem Dokument nur, wenn die Dokumentfelder zu sehen sind (Issue 11); ohne die
         Sicht Dokumente wie bisher bei jeder Datei außer Fotos, Videos und Tondateien. -->
    {#if !item.isDir && hasSection('calendar') && (hasSection('docs') ? docShown : !isMedia)}
      <button class="offline-btn" onclick={() => navigate(calendarLink({ doc: { area: item.area, path: item.path } }))}>
        <Icon name="calendar" size={16} />{t('calendar.fromDocument')}
      </button>
    {/if}
    {#if !item.isDir && info?.versions}
      <button class="offline-btn" onclick={() => navigate(versionsRoute(item.area, item.path))}>
        <Icon name="history" size={16} />{t('versions.withCount', { n: info.versions })}
      </button>
    {/if}
    {#if offline.supported}
      <button class="offline-btn" class:on={offlineOn} disabled={!!offline.job} onclick={toggleOfflineItem}>
        <Icon name="download" size={16} />{offlineOn ? t('offline.unmark') : t('offline.mark')}
      </button>
    {/if}
  {/if}
</div>
</aside>

<style>
  .offline-btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-top: 12px;
  }

  .offline-btn.on {
    color: var(--accent);
  }

  .details {
    /* Breite verstellbar, höchstens ein Drittel des Fensters. */
    width: min(var(--panel-details, 320px), 32vw);
    flex: none;
    align-self: flex-start;
    position: sticky;
    /* Genau der Abstand des Inhalts unter der Kopfleiste (--panel-top aus AppFrame): mehr würde
       die Leiste schon im Ruhezustand nach unten schieben, und ihre Oberkante fluchtete nicht mit
       der Fläche links. */
    top: var(--panel-top, var(--topbar));
    /* Reicht bis zur selben Unterkante wie die Inhaltsfläche links. */
    height: var(--panel-fill, calc(100dvh - var(--topbar) - var(--gap-edge)));
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 0 0 12px;
  }

  header {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px 8px 12px 14px;
    border-bottom: 1px solid var(--border);
  }

  .ico {
    display: inline-flex;
    color: var(--accent);
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .close {
    display: inline-flex;
    border: none;
    background: none;
    padding: 6px;
    color: var(--text-dim);
  }

  .pad {
    padding: 12px 14px;
  }

  .preview {
    display: block;
    width: calc(100% - 28px);
    margin: 14px 14px 0;
    border-radius: 8px;
  }

  h4 {
    margin: 16px 14px 8px;
    font-size: 0.95rem;
  }

  .tiles {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 0 14px;
  }

  .tile {
    display: flex;
    gap: 12px;
    align-items: flex-start;
    padding: 10px 12px;
    border-radius: 8px;
    background: var(--surface-2);
    font-size: 0.9rem;
    color: var(--text);
  }

  .tile :global(svg) {
    flex: none;
    margin-top: 2px;
    color: var(--text-dim);
  }

  .trio {
    display: flex;
    gap: 16px;
    flex-wrap: wrap;
  }

  .trio div {
    display: flex;
    flex-direction: column;
  }

  dl {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 6px 12px;
    margin: 0;
    padding: 0 14px;
    font-size: 0.9rem;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    margin: 0;
    min-width: 0;
  }

  .path {
    word-break: break-all;
  }

  @media (max-width: 1100px) {
    .details {
      position: fixed;
      /* Über Player-Leiste und unterer Leiste stehen, nicht darunter. */
      inset: auto 0 calc(var(--player-space, 0px) + var(--bottom-nav, 0px)) 0;
      top: auto;
      z-index: 35;
      width: auto;
      height: auto;
      max-height: 70dvh;
      border-radius: var(--radius-lg) var(--radius-lg) 0 0;
      box-shadow: var(--shadow);
      padding-bottom: calc(12px + var(--safe-foot));
    }

    /* Als Blatt von unten: kein Griff. */
    .details :global(.resizer) {
      display: none;
    }
  }
</style>
