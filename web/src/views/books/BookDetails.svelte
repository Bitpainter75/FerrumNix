<script>
  // Detailleiste der Bücher: bei genau einem ausgewählten Buch Cover, Angaben aus der Datei
  // (Titel, Autoren, Serie, Sprache, Format, Größe, Ort, Änderungszeit), eigener Lesestand,
  // Lesezeichen und Markierungen, eigene Kategorien (änderbar) und die Knöpfe Lesen,
  // Herunterladen, Offline verfügbar und Löschen (nur mit Schreibrecht im Ordner). Bei mehreren
  // die Zahl mit Kategorien und Löschen. Aufbau und Lage wie die Detailleisten der Ablage und der
  // Dokumente (files/Details.svelte, docs/DocDetails.svelte), eigene Breite "book-details".
  import Icon from '../Icon.svelte'
  import Resizer from '../Resizer.svelte'
  import CategoryPicker from './CategoryPicker.svelte'
  import { panelStyle } from '../../lib/panels.svelte.js'
  import { isMarked, isLoading, toggleMark, offline } from '../../lib/offlinestore.svelte.js'
  import { fileUrl, parentPath, routeFor, thumbUrl, thumbSrcset } from '../../lib/files.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { relativeTime } from '../../lib/backup.js'
  import { percent, hasCoverThumb, formatLabel, libraryOfflineItem } from '../../lib/books.js'

  // books: die ausgewählten Bücher; categories: eigene Kategorien. onread(b) öffnet, ondelete(list)
  // löscht (mit Rückfrage beim Aufrufer), onsetcategories(b, ids) speichert, oncreate(name) legt
  // eine Kategorie an, onbulkcategories() öffnet die Auswahl für mehrere.
  let { books = [], categories = [], onclose, onread, ondelete, onsetcategories, oncreate, onbulkcategories } = $props()

  let book = $derived(books.length === 1 ? books[0] : null)
  let lang = $derived(currentLanguage())
  let coverFailed = $state(false)
  $effect(() => {
    book?.path
    coverFailed = false
  })

  const date = (s) => (s ? formatDateTime(new Date(s * 1000).toISOString()) : '')

  let place = $derived.by(() => {
    if (!book) return ''
    const dir = parentPath(book.path)
    const area = book.areaName || t('files.myFiles')
    return dir ? area + ' / ' + dir : area
  })

  let offlineItem = $derived(book ? libraryOfflineItem(book) : null)
  let canDeleteAll = $derived(books.length > 0 && books.every((b) => b.canDelete))
</script>

<aside class="details card" style={panelStyle('book-details')} aria-label={t('files.details')}>
  <Resizer name="book-details" side="right" label={t('panel.resize')} />
  <div class="scroll">
    <header>
      <span class="ico"><Icon name={book ? 'book' : 'info'} /></span>
      <strong class="name" title={book ? book.title : ''}>{book ? book.title || book.name : books.length > 1 ? t('books.details.many', { n: books.length }) : t('files.details')}</strong>
      {#if book?.canDelete}
        <button class="close" data-write title={t('files.delete')} aria-label={t('files.delete')} onclick={() => ondelete?.([book])}><Icon name="trash" /></button>
      {/if}
      <button class="close" onclick={onclose} aria-label={t('files.close')}><Icon name="close" /></button>
    </header>

    {#if books.length > 1}
      <p class="dim pad">{t('books.details.manyHint')}</p>
      <div class="more pad">
        <button onclick={() => onbulkcategories?.()}><Icon name="tag" size={16} />{t('books.cat.title')}</button>
        {#if canDeleteAll}
          <button data-write class="danger-text" onclick={() => ondelete?.(books)}><Icon name="trash" size={16} />{t('files.delete')}</button>
        {/if}
      </div>
    {:else if !book}
      <p class="dim pad">{t('books.details.hint')}</p>
    {:else}
      {#if book.hasCover && hasCoverThumb(book.name) && !coverFailed}
        <button class="preview" onclick={() => onread?.(book)} title={t('books.read')}>
          <img src={thumbUrl(book.areaId, book.path, 512, book.mtime)} srcset={thumbSrcset(book.areaId, book.path, book.mtime, { aspect: 0.67 })} sizes="320px" alt="" onerror={() => (coverFailed = true)} />
        </button>
      {/if}

      <div class="actions">
        <button class="accent" onclick={() => onread?.(book)}><Icon name="book-open" size={16} />{t('books.read')}</button>
        <a class="btn" href={fileUrl(book.areaId, book.path, true)} download><Icon name="download" size={16} />{t('files.download')}</a>
      </div>

      <h4>{t('files.basicInfo')}</h4>
      <dl>
        <dt>{t('books.details.title')}</dt><dd>{book.title || book.name}</dd>
        {#if book.author}<dt>{t('books.details.author')}</dt><dd>{book.author}</dd>{/if}
        {#if book.series}<dt>{t('books.details.series')}</dt><dd>{book.series}{book.seriesIndex ? ' · ' + t('books.details.volume', { n: book.seriesIndex }) : ''}</dd>{/if}
        {#if book.language}<dt>{t('books.details.language')}</dt><dd>{book.language}</dd>{/if}
        <dt>{t('books.details.format')}</dt><dd>{formatLabel(book.kind)}</dd>
        <dt>{t('files.size')}</dt><dd>{formatBytes(book.size)}</dd>
        <dt>{t('files.location')}</dt>
        <dd class="path">
          <button class="link" title={t('files.showInFolder')} onclick={() => navigate(routeFor(book.areaId, parentPath(book.path)))}>{place}</button><br /><span class="dim">{book.name}</span>
        </dd>
        <dt>{t('books.details.modified')}</dt><dd>{date(book.mtime)}</dd>
      </dl>

      <h4>{t('books.details.reading')}</h4>
      <dl>
        <dt>{t('books.details.progress')}</dt>
        <dd>
          {#if book.finished}{t('books.status.finished')}{:else if book.lastRead}{percent(book.fraction)} %{:else}{t('books.status.unread')}{/if}
          {#if !book.finished && book.lastRead}<span class="bar"><span style:width={percent(book.fraction) + '%'}></span></span>{/if}
        </dd>
        {#if book.lastRead}<dt>{t('books.details.lastRead')}</dt><dd>{relativeTime(book.lastRead, lang)}</dd>{/if}
        {#if book.kind !== 'pdf'}
          <dt>{t('books.details.marks')}</dt>
          <dd>{t('books.details.marksCount', { bookmarks: book.bookmarks || 0, highlights: book.highlights || 0 })}</dd>
        {/if}
      </dl>

      <h4>{t('books.cat.title')}</h4>
      <div class="pad-x">
        {#key book.areaId + ':' + book.path}
          <CategoryPicker value={book.categories || []} {categories} onchange={(ids) => onsetcategories?.(book, ids)} {oncreate} />
        {/key}
      </div>

      <div class="more">
        <button onclick={() => navigate(routeFor(book.areaId, parentPath(book.path)))}><Icon name="folder" size={16} />{t('files.showInFolder')}</button>
        {#if offline.supported && offlineItem}
          <button class:on={isMarked(offlineItem)} disabled={isLoading(offlineItem)} onclick={() => toggleMark(offlineItem)}><Icon name="download" size={16} />{isMarked(offlineItem) ? t('offline.unmark') : t('offline.mark')}</button>
        {/if}
        {#if book.canDelete}
          <button data-write class="danger-text" onclick={() => ondelete?.([book])}><Icon name="trash" size={16} />{t('files.delete')}</button>
        {/if}
      </div>
    {/if}
  </div>
</aside>

<style>
  .details {
    width: min(var(--panel-book-details, 320px), 32vw);
    flex: none;
    align-self: flex-start;
    position: sticky;
    top: var(--panel-top, var(--topbar));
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

  .pad-x {
    padding: 0 14px;
  }

  .preview {
    display: block;
    width: calc(100% - 28px);
    margin: 14px 14px 0;
    padding: 0;
    overflow: hidden;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    cursor: pointer;
  }

  .preview img {
    display: block;
    width: 100%;
    max-height: 420px;
    object-fit: contain;
  }

  .actions,
  .more {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    padding: 12px 14px 0;
  }

  .more {
    flex-direction: column;
    align-items: flex-start;
  }

  .actions button,
  .actions .btn,
  .more button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .btn {
    padding: 8px 14px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text);
    text-decoration: none;
  }

  .more button.on {
    color: var(--accent);
  }

  .danger-text {
    color: var(--danger, #e74c3c);
  }

  .link {
    padding: 0;
    border: none;
    background: none;
    color: var(--accent);
    text-align: left;
    overflow-wrap: anywhere;
  }

  h4 {
    margin: 16px 14px 8px;
    font-size: 0.95rem;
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
    overflow-wrap: anywhere;
  }

  .bar {
    display: block;
    height: 4px;
    margin-top: 4px;
    border-radius: 2px;
    background: var(--surface-2);
    overflow: hidden;
  }

  .bar span {
    display: block;
    height: 100%;
    background: var(--accent);
  }

  @media (max-width: 1100px) {
    .details {
      position: fixed;
      inset: auto 0 calc(var(--player-space, 0px) + var(--bottom-nav, 0px)) 0;
      top: auto;
      z-index: 35;
      width: auto;
      height: auto;
      max-height: 70dvh;
      border-radius: var(--radius-lg) var(--radius-lg) 0 0;
      box-shadow: var(--shadow);
      padding-bottom: calc(12px + env(safe-area-inset-bottom));
    }

    .details :global(.resizer) {
      display: none;
    }

    .preview img {
      max-height: 200px;
    }
  }
</style>
