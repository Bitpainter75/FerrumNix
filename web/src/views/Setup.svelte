<script>
  import { instance, logoUrl } from '../lib/instance.svelte.js'
  import { post } from '../lib/api.js'
  import { t, errorText } from '../lib/i18n.js'

  let { onDone } = $props()
  let username = $state('admin')
  let password = $state('')
  let confirm = $state('')
  let error = $state('')
  let busy = $state(false)

  async function submit(e) {
    e.preventDefault()
    error = ''
    if (password !== confirm) {
      error = t('setup.mismatch')
      return
    }
    busy = true
    try {
      await post('/setup', { username, password })
      onDone()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<div class="page-center">
  <form class="card" id="setup" method="post" action="/" onsubmit={submit}>
    <div class="brand"><img src={logoUrl(instance.logo, '/icon-192.png')} alt="" />{instance.name}</div>
    <h1>{t('setup.title')}</h1>
    <p class="dim">{t('setup.intro')}</p>
    {#if error}<p class="error">{error}</p>{/if}
    <label>{t('login.username')}<input id="username" name="username" type="text" bind:value={username} autocomplete="username" autocapitalize="none" autocorrect="off" spellcheck="false" required /></label>
    <label>{t('login.password')}<input id="new-password" name="new-password" type="password" bind:value={password} autocomplete="new-password" required /></label>
    <label>{t('setup.confirm')}<input id="confirm-password" name="confirm-password" type="password" bind:value={confirm} autocomplete="new-password" required /></label>
    <button class="accent" disabled={busy}>{t('setup.submit')}</button>
  </form>
</div>
