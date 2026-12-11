<script>
  // Statusleiste am unteren Rand der Gestaltung "Werkbank". Links, was die Seite meldet
  // (lib/statusbar.svelte.js), rechts der gemeinsame Teil: Verbindung, neue Dokumente in den
  // Eingängen, ungelesene Mails und die Version.
  import { onMount } from 'svelte'
  import { t } from '../lib/i18n.js'
  import { get } from '../lib/api.js'
  import { navigate } from '../lib/router.svelte.js'
  import { statusbar } from '../lib/statusbar.svelte.js'
  import { offline } from '../lib/offlinestore.svelte.js'
  import { nav } from '../lib/navstate.svelte.js'
  import { docData } from '../lib/docstore.svelte.js'
  import { docsRoute } from '../lib/files.js'
  import { mailPath } from '../lib/mailclient.js'
  import { instance } from '../lib/instance.svelte.js'
  import { buildLabel } from '../lib/appupdate.js'

  // Version einmal je Sitzung, für alle Seiten gemeinsam.
  let version = $state(cachedVersion)
  onMount(async () => {
    if (version) return
    const about = await get('/about').catch(() => null)
    if (about?.version) version = cachedVersion = buildLabel(about.version, about.build)
  })

  let newDocs = $derived((docData.inboxes || []).reduce((n, i) => n + (i.count || 0), 0))
  let unseen = $derived(nav.mail?.unseen || 0)
</script>

<script module>
  let cachedVersion = ''
</script>

<footer class="status">
  {#each statusbar.page as item, i (i)}
    <span class="item {item.tone || ''}" title={item.title || undefined}>{item.text}</span>
  {/each}
  <span class="grow"></span>
  <span class="item" title={offline.active ? t('offline.readOnlyHint') : ''}>
    <span class="led" class:off={offline.active}></span>{offline.active ? t('status.offline') : t('status.online')}
  </span>
  {#if newDocs > 0}
    <button class="item link accent" onclick={() => navigate(docsRoute())}>{t('status.newDocs', { n: newDocs })}</button>
  {/if}
  {#if unseen > 0}
    <button class="item link" onclick={() => navigate(mailPath)}>{t('status.unseenMail', { n: unseen })}</button>
  {/if}
  <span class="item">{instance.name || 'FerrumNix'}{version ? ' ' + version : ''}</span>
</footer>

<style>
  .status {
    display: flex;
    align-items: center;
    gap: 18px;
    height: var(--statusbar);
    padding: 0 16px;
    box-sizing: border-box;
    border-top: 1px solid var(--border);
    background: var(--bg);
    color: var(--text-dim);
    font-family: var(--font-mono);
    font-size: 11px;
    white-space: nowrap;
    overflow: hidden;
  }

  .item {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .grow {
    flex: 1;
  }

  .accent {
    color: var(--accent);
  }

  .ok {
    color: var(--ok);
  }

  .warn {
    color: var(--warning, #d97706);
  }

  .danger {
    color: var(--danger);
  }

  .link {
    padding: 0;
    border: none;
    background: none;
    font: inherit;
    cursor: pointer;
  }

  .link:not(.accent) {
    color: inherit;
  }

  .link:hover {
    text-decoration: underline;
  }

  .led {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--ok);
  }

  .led.off {
    background: var(--warning, #d97706);
  }
</style>
