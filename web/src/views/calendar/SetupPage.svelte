<script>
  // Seite "Auf dem Handy einrichten" (/calendar/setup): Kalender auf dem Handy oder in Thunderbird einrichten: CalDAV-Adresse, Benutzername und ein
  // App-Kennwort (nie das normale Kennwort). Dazu die Abo-Adresse des Geburtstagskalenders für
  // Programme ohne CalDAV; sie lässt sich jederzeit neu erzeugen, die alte gilt dann nicht mehr.
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import { navigate } from '../../lib/router.svelte.js'
  import { accountPath } from '../../lib/account.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { publicOrigin } from '../../lib/instance.svelte.js'
  import { davUrls } from '../../lib/contacts.js'
  import { getFeed, createFeed, deleteFeed } from '../../lib/calendar.js'

  let { me, birthdays } = $props()

  let urls = $derived(davUrls(publicOrigin(), me.username))
  let feedActive = $state(false)
  let feedUrl = $state('')
  let copied = $state('')
  let error = $state('')

  onMount(async () => {
    if (!birthdays?.available) return
    try {
      feedActive = (await getFeed()).active
    } catch {
      feedActive = false
    }
  })

  async function copy(text, key) {
    try {
      await navigator.clipboard.writeText(text)
      copied = key
      setTimeout(() => (copied = ''), 1500)
    } catch {
      copied = ''
    }
  }

  async function newFeed() {
    if (feedActive && !(await askConfirm(t('calendar.feedRenewConfirm')))) return
    try {
      const res = await createFeed()
      feedUrl = publicOrigin().replace(/\/+$/, '') + res.path
      feedActive = true
    } catch (err) {
      error = errorText(err)
    }
  }

  async function stopFeed() {
    if (!(await askConfirm(t('calendar.feedStopConfirm'), { danger: true }))) return
    try {
      await deleteFeed()
      feedActive = false
      feedUrl = ''
    } catch (err) {
      error = errorText(err)
    }
  }
</script>

<div class="page">
  <p>{t('calendar.setupIntro')}</p>
  {#if !urls.secure}<p class="warn"><Icon name="info" size={16} /> {t('calendar.setupHttp')}</p>{/if}
  <dl>
    <dt>{t('calendar.setupServer')}</dt>
    <dd><code>{urls.base}</code><button class="icon" onclick={() => copy(urls.base, 'base')} title={t('calendar.copy')}><Icon name={copied === 'base' ? 'check' : 'copy'} size={16} /></button></dd>
    <dt>{t('calendar.setupCalendars')}</dt>
    <dd><code>{urls.caldav}</code><button class="icon" onclick={() => copy(urls.caldav, 'cal')} title={t('calendar.copy')}><Icon name={copied === 'cal' ? 'check' : 'copy'} size={16} /></button></dd>
    <dt>{t('calendar.setupUser')}</dt>
    <dd><code>{me.username}</code></dd>
  </dl>
  <ul class="steps">
    <li>{t('calendar.setupAndroid')}</li>
    <li>{t('calendar.setupIOS')}</li>
    <li>{t('calendar.setupThunderbird')}</li>
  </ul>
  <button onclick={() => navigate(accountPath('devices'))}><Icon name="key" size={16} /> {t('calendar.setupAppPassword')}</button>

  {#if birthdays?.available}
    <h3>{t('calendar.feedTitle')}</h3>
    <p class="dim">{t('calendar.feedIntro')}</p>
    {#if feedUrl}
      <div class="feed">
        <code>{feedUrl}</code>
        <button class="icon" onclick={() => copy(feedUrl, 'feed')} title={t('calendar.copy')}><Icon name={copied === 'feed' ? 'check' : 'copy'} size={16} /></button>
      </div>
      <p class="dim small">{t('calendar.feedOnce')}</p>
    {:else if feedActive}
      <p class="dim small">{t('calendar.feedActive')}</p>
    {/if}
    <div class="row">
      <button onclick={newFeed}>{feedActive ? t('calendar.feedRenew') : t('calendar.feedCreate')}</button>
      {#if feedActive}<button class="danger-text" onclick={stopFeed}>{t('calendar.feedStop')}</button>{/if}
    </div>
  {/if}
  {#if error}<p class="error">{error}</p>{/if}

</div>

<style>
  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 6px 12px;
    align-items: center;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    margin: 0;
  }

  code {
    overflow-wrap: anywhere;
  }

  .icon {
    display: inline-flex;
    flex: none;
    padding: 4px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .steps {
    padding-left: 20px;
  }

  .steps li {
    margin: 4px 0;
  }

  h3 {
    margin: 20px 0 6px;
    font-size: 1rem;
  }

  .feed {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .row {
    display: flex;
    gap: 8px;
    margin-top: 8px;
  }

  .small {
    font-size: 0.85rem;
  }

  .warn {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--danger);
  }
</style>
