<script>
  // Eine Statusanzeige für alles, was in der Ablage länger dauert: Hochladen aus dem Browser,
  // Kopieren, Verschieben und Löschen (auch im Papierkorb) und Übertragungen, Löschen und
  // Verschieben auf einem Server. Je Aktion Überschrift mit Zahl, Balken, aktueller Name und
  // Abbrechen; danach eine Ergebniszeile mit Fehlern, schließbar. Einmal in Shell.svelte eingehängt,
  // damit sie in jedem Bereich stehen bleibt.
  import Icon from '../Icon.svelte'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { formatBytes } from '../../lib/format.js'
  import { activities, cancelActivity, closeActivity } from '../../lib/progress.svelte.js'
  import { uploads, clearUploads } from '../../lib/uploads.svelte.js'
  import { activityTitle, resultLine, errorList, progressShare, isFinished, baseOf } from '../../lib/progress.js'

  let uploadStats = $derived(uploads.stats)

  let locale = $derived(currentLanguage())

  function messageText(code) {
    const key = 'error.' + code
    const s = t(key)
    return s === key ? code : s
  }
</script>

{#if uploads.list.length || activities.list.length}
  <div class="progress-card card" class:lift={activities.lift} role="status" aria-live="polite">
    {#each activities.list as a (a.key)}
      {@const share = progressShare(a)}
      {@const done = isFinished(a)}
      <div class="act" class:done>
        <div class="head">
          <strong class="title">{activityTitle(a, t, locale)}</strong>
          {#if done}
            <button class="icon-btn" onclick={() => closeActivity(a.key)} aria-label={t('files.close')} title={t('files.close')}><Icon name="close" size={16} /></button>
          {:else}
            <button class="icon-btn" onclick={() => cancelActivity(a.key)} aria-label={t('progress.cancel')} title={t('progress.cancel')}><Icon name="stop" size={16} /></button>
          {/if}
        </div>
        {#if !done}
          {#if share === null}<progress class="bar"></progress>{:else}<progress class="bar" value={share}></progress>{/if}
          <div class="sub">
            <span class="name" title={a.current}>{baseOf(a.current)}</span>
            {#if a.totalBytes > 0}<span class="dim small nowrap">{t('progress.bytes', { done: formatBytes(a.bytes), total: formatBytes(a.totalBytes) })}</span>{/if}
          </div>
        {:else}
          <div class="small">{resultLine(a, t, locale)}</div>
          {#if a.message}<div class="error small">{messageText(a.message)}</div>{/if}
          {#if a.result?.errors?.length}<div class="error small errs">{errorList(a, t)}</div>{/if}
        {/if}
      </div>
    {/each}

    {#if uploads.list.length}
      <div class="act">
        <div class="head">
          <strong class="title">{uploadStats.active ? t('files.uploading', { done: uploadStats.done, n: uploadStats.count }) : t('files.uploaded', { done: uploadStats.done, n: uploadStats.count })}</strong>
          {#if uploadStats.failed}<span class="error small">{t('files.uploadFailed', { n: uploadStats.failed })}</span>{/if}
          {#if !uploadStats.active}<button class="icon-btn" onclick={clearUploads} aria-label={t('files.close')} title={t('files.close')}><Icon name="close" size={16} /></button>{/if}
        </div>
        {#if uploadStats.active}<progress class="bar" value={uploadStats.share}></progress>{/if}
        <div class="up-list">
          {#each uploads.list as u (u.id)}
            <div class="up">
              <span class="name" title={u.name}>{u.name}</span>
              {#if u.state === 'error'}<span class="error small" title={u.error}>{u.error}</span>
              {:else if u.state === 'done'}<Icon name="check" size={16} />
              {:else if u.state === 'queued'}<span class="dim small">{t('files.uploadQueued')}</span>
              {:else}<progress class="mini" value={u.progress}></progress>{/if}
            </div>
          {/each}
        </div>
        {#if uploadStats.done || uploadStats.failed}<button class="plain small" onclick={clearUploads}>{t('files.clear')}</button>{/if}
      </div>
    {/if}
  </div>
{/if}

<style>
  .progress-card {
    position: fixed;
    right: 16px;
    bottom: calc(16px + var(--foot-offset, 0px) + env(safe-area-inset-bottom, 0px));
    z-index: 30;
    width: min(380px, calc(100vw - 32px));
    max-height: 45vh;
    overflow: auto;
    padding: 10px 12px;
    box-shadow: var(--shadow);
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .progress-card.lift {
    bottom: calc(68px + var(--foot-offset, 0px));
  }

  .act + .act {
    border-top: 1px solid var(--border);
    padding-top: 8px;
  }

  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.9rem;
  }

  .title {
    flex: 1;
    min-width: 0;
  }

  .icon-btn {
    display: inline-flex;
    padding: 4px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .bar {
    width: 100%;
    margin: 6px 0 2px;
    accent-color: var(--accent);
  }

  .sub {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.85rem;
    color: var(--text-dim);
  }

  .nowrap {
    white-space: nowrap;
  }

  .errs {
    overflow-wrap: anywhere;
  }

  .up-list {
    margin-top: 4px;
  }

  .up {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 0;
  }

  .up .name {
    color: inherit;
    font-size: 0.88rem;
  }

  .mini {
    width: 90px;
    accent-color: var(--accent);
  }

  /* Auf dem Handy über dem schwebenden Knopf "Neu". */
  @media (max-width: 900px) {
    .progress-card {
      bottom: calc(80px + var(--foot-offset, 0px) + env(safe-area-inset-bottom, 0px));
    }
  }
</style>
