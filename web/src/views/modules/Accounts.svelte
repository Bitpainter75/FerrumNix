<script>
  // Seite des Moduls "Accounts": Benutzer und Gruppen. Nur für Administratoren.
  import { untrack } from 'svelte'
  import { get, post, api, sessionEnded } from '../../lib/api.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import DeleteUserDialog from '../DeleteUserDialog.svelte'
  import VaultResetDialog from '../VaultResetDialog.svelte'
  import LibraryRootsAdmin from '../LibraryRootsAdmin.svelte'
  import PageBar from '../PageBar.svelte'
  import Icon from '../Icon.svelte'
  import AccountSectionsPage from '../AccountSectionsPage.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { sections as allSections } from '../../lib/sections.js'

  // rest: "sections/<id>" zeigt die Seite Bereiche eines Kontos statt der Liste.
  let { me, icon = 'users', title = '', rest = '' } = $props()
  let sectionsFor = $derived.by(() => {
    const m = /^sections\/(\d+)$/.exec((rest || '').split('?')[0])
    return m ? Number(m[1]) : 0
  })
  let users = $state([])
  let groups = $state([])
  let error = $state('')
  let notice = $state('')
  let busy = $state(false)

  // Formular "Neuer Benutzer"
  let showNewUser = $state(false)
  let newName = $state('')
  let newPassword = $state('')
  let newAdmin = $state(false)

  // Kennwort setzen: Nummer des Kontos, dessen Formular offen ist
  let passwordFor = $state(0)
  let passwordValue = $state('')

  let newGroupName = $state('')

  // Konto, für das der Löschdialog offen ist
  let deleting = $state(null)
  // Konto, dessen Passwort-Tresor zurückgesetzt werden soll
  let vaultResetting = $state(null)

  async function resetVault(confirm) {
    const u = vaultResetting
    const ok = await run(() => post(`/m/accounts/users/${u.id}/vault-reset`, { confirm }), t('accounts.vaultResetDone', { name: u.username }))
    if (ok) vaultResetting = null
  }

  async function load() {
    try {
      ;[users, groups] = await Promise.all([get('/m/accounts/users'), get('/m/accounts/groups')])
    } catch (err) {
      error = errorText(err)
    }
  }

  // run führt eine Aktion aus, zeigt einen Fehler an und lädt danach die Listen neu.
  async function run(action, success = '') {
    error = ''
    notice = ''
    busy = true
    try {
      await action()
      notice = success
      await load()
      return true
    } catch (err) {
      error = errorText(err)
      return false
    } finally {
      busy = false
    }
  }

  async function createUser(e) {
    e.preventDefault()
    const ok = await run(() =>
      post('/m/accounts/users', { username: newName, password: newPassword, isAdmin: newAdmin }),
    )
    if (ok) {
      showNewUser = false
      newName = ''
      newPassword = ''
      newAdmin = false
    }
  }

  function deleteUser(u) {
    deleting = u
  }

  // confirmDelete löscht das Konto; mode sagt, ob der persönliche Ordner bleibt (keep) oder
  // endgültig gelöscht wird (delete).
  async function confirmDelete(mode) {
    const u = deleting
    const ok = await run(() => api('DELETE', `/m/accounts/users/${u.id}?files=${mode}`))
    if (ok) deleting = null
  }

  function toggleAdmin(u) {
    run(() => post(`/m/accounts/users/${u.id}/admin`, { isAdmin: !u.isAdmin }))
  }

  // selfAction führt eine Aktion am eigenen Konto aus, die alle eigenen Sitzungen beendet
  // (zweiten Faktor zurücksetzen, Kennwort setzen). Meldet der Server loggedOut, geht es ohne
  // Neuladen der Listen (die bekämen nur 401) direkt zur Anmeldung.
  async function selfAction(action, reason) {
    error = ''
    notice = ''
    busy = true
    try {
      const res = await action()
      if (res?.loggedOut) {
        sessionEnded(reason)
        return true
      }
      await load()
      return true
    } catch (err) {
      error = errorText(err)
      return false
    } finally {
      busy = false
    }
  }

  async function resetTotp(u) {
    if (u.id === me.id) {
      const ok = await askConfirm(t('accounts.confirmResetTotpSelf'), {
        title: t('accounts.resetTotp'),
        danger: true,
        okLabel: t('accounts.resetTotpSelfOk'),
      })
      if (!ok) return
      selfAction(() => post(`/m/accounts/users/${u.id}/totp-reset`), 'totpReset')
      return
    }
    if (!(await askConfirm(t('accounts.confirmResetTotp', { name: u.username })))) return
    run(() => post(`/m/accounts/users/${u.id}/totp-reset`))
  }

  function openPassword(u) {
    passwordFor = passwordFor === u.id ? 0 : u.id
    passwordValue = ''
  }

  async function savePassword(e, u) {
    e.preventDefault()
    // Passwort-Tresor: mit einem gesetzten Kennwort öffnet er sich nur noch mit dem
    // Wiederherstellungsschlüssel.
    if (u.hasVault && !u.vaultLocked && !(await askConfirm(t('accounts.vaultWarn', { name: u.username }), { danger: true, okLabel: t('accounts.vaultWarnOk') }))) return
    // Eigenes Konto: alle eigenen Sitzungen enden, auch diese. Vorher deutlich sagen.
    if (u.id === me.id) {
      const ok = await askConfirm(t('accounts.confirmPasswordSelf'), {
        title: t('accounts.setPassword'),
        danger: true,
        okLabel: t('accounts.passwordSelfOk'),
      })
      if (!ok) return
      selfAction(() => post(`/m/accounts/users/${u.id}/password`, { password: passwordValue }), 'passwordSet')
      return
    }
    // Fremdes Konto: Sitzungen enden und App-Kennwörter werden widerrufen, das vorher sagen.
    if (!(await askConfirm(t('accounts.confirmPassword', { name: u.username }), { okLabel: t('accounts.confirmPasswordOk') }))) return
    const ok = await run(
      () => post(`/m/accounts/users/${u.id}/password`, { password: passwordValue }),
      t('accounts.passwordSet'),
    )
    if (ok) {
      passwordFor = 0
      passwordValue = ''
    }
  }

  async function createGroup(e) {
    e.preventDefault()
    if (await run(() => post('/m/accounts/groups', { name: newGroupName.trim() }))) newGroupName = ''
  }

  async function deleteGroup(g) {
    if (!(await askConfirm(t('accounts.confirmDeleteGroup', { name: g.name })))) return
    run(() => api('DELETE', `/m/accounts/groups/${g.id}`))
  }

  function toggleMember(g, u, member) {
    run(() => post(`/m/accounts/groups/${g.id}/members`, { userId: u.id, member }))
  }

  // Kontextmenüs (Rechtsklick, auf dem Handy langes Drücken): dieselben Aktionen und Bedingungen
  // wie die Knöpfe eines Kontos bzw. einer Gruppe.
  let ctx = $state(null)
  function showMenu(e, title, items) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : title, items }
  }

  function userMenu(e, u) {
    const self = u.id === me.id
    const items = [
      { icon: 'layers', label: t('sections.title'), disabled: busy, action: () => navigate('/m/accounts/sections/' + u.id) },
      { icon: 'key', label: t('accounts.setPassword'), disabled: busy, action: () => openPassword(u) },
    ]
    if (!self) items.push({ icon: 'shield', label: u.isAdmin ? t('accounts.revokeAdmin') : t('accounts.makeAdmin'), disabled: busy, action: () => toggleAdmin(u) })
    if (u.totpEnabled) items.push({ icon: 'lock-open', label: t('accounts.resetTotp'), disabled: busy, action: () => resetTotp(u) })
    const danger = []
    if (u.hasVault && !self) danger.push({ icon: 'lock-key', label: t('accounts.vaultReset'), danger: true, disabled: busy, action: () => (vaultResetting = u) })
    if (!self) danger.push({ icon: 'trash', label: t('accounts.delete'), danger: true, disabled: busy, action: () => deleteUser(u) })
    if (danger.length) items.push({ divider: true }, ...danger)
    showMenu(e, u.username, items)
  }

  function groupMenu(e, g) {
    showMenu(e, g.name, [{ icon: 'trash', label: t('accounts.delete'), danger: true, disabled: busy, action: () => deleteGroup(g) }])
  }

  // Liste laden, auch beim Zurückkehren von der Seite Bereiche (Zahl der Bereiche je Konto).
  $effect(() => {
    if (!sectionsFor) untrack(load)
  })
</script>

{#if sectionsFor}
  {#key sectionsFor}<AccountSectionsPage {me} userId={sectionsFor} />{/key}
{:else}
<PageBar {icon} title={title || t('module.accounts')} newLabel={t('accounts.newUser')} onnew={() => (showNewUser = true)}>
  {#snippet tools()}
    <button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={load}><Icon name="refresh" size={18} /></button>
  {/snippet}
</PageBar>

{#if error}<p class="error">{error}</p>{/if}
{#if notice}<p class="notice">{notice}</p>{/if}

<section>
  <div class="head">
    <h2>{t('accounts.users')}</h2>
  </div>

  {#if showNewUser}
    <form class="card form" onsubmit={createUser}>
      <label>{t('login.username')}<input bind:value={newName} autocomplete="off" required /></label>
      <label>{t('login.password')}<input type="password" bind:value={newPassword} autocomplete="new-password" required /></label>
      <label class="check"><input type="checkbox" bind:checked={newAdmin} />{t('accounts.admin')}</label>
      <div class="actions">
        <button class="accent" disabled={busy}>{t('accounts.create')}</button>
        <button type="button" onclick={() => (showNewUser = false)}>{t('accounts.cancel')}</button>
      </div>
    </form>
  {/if}

  <div class="list">
    {#each users as u (u.id)}
      <div class="card item">
        <div class="row" role="group" oncontextmenu={(e) => userMenu(e, u)} use:longpress={() => userMenu(null, u)}>
          <div class="info">
            <strong>{u.username}{#if u.id === me.id}<span class="dim"> ({t('accounts.you')})</span>{/if}</strong>
            <span class="dim">
              {#if u.isAdmin}<span class="badge">{t('accounts.admin')}</span>{/if}
              {u.totpEnabled ? t('accounts.totpOn') : t('accounts.totpOff')}
              {#if u.hasVault}<span class="badge" title={u.vaultLocked ? t('accounts.vaultLockedHint') : ''}>{u.vaultLocked ? t('accounts.vaultLocked') : t('accounts.vault')}</span>{/if}
              {#if u.enabledSections && u.enabledSections.length < allSections.length}<span class="badge">{t('sections.count', { n: u.enabledSections.length, total: allSections.length })}</span>{/if}
            </span>
          </div>
          <div class="buttons">
            <button onclick={() => navigate('/m/accounts/sections/' + u.id)} disabled={busy}><Icon name="layers" size={16} /> {t('sections.title')}</button>
            <button onclick={() => openPassword(u)} disabled={busy}>{t('accounts.setPassword')}</button>
            {#if u.id !== me.id}
              <button onclick={() => toggleAdmin(u)} disabled={busy}>
                {u.isAdmin ? t('accounts.revokeAdmin') : t('accounts.makeAdmin')}
              </button>
            {/if}
            {#if u.totpEnabled}
              <button onclick={() => resetTotp(u)} disabled={busy}>{t('accounts.resetTotp')}</button>
            {/if}
            {#if u.hasVault && u.id !== me.id}
              <button class="danger" onclick={() => (vaultResetting = u)} disabled={busy}>{t('accounts.vaultReset')}</button>
            {/if}
            {#if u.id !== me.id}
              <button class="danger" onclick={() => deleteUser(u)} disabled={busy}>{t('accounts.delete')}</button>
            {/if}
          </div>
        </div>
        {#if passwordFor === u.id}
          <form class="inline" onsubmit={(e) => savePassword(e, u)}>
            <input type="password" bind:value={passwordValue} placeholder={t('accounts.newPassword')} autocomplete="new-password" required />
            <button class="accent" disabled={busy}>{t('accounts.save')}</button>
          </form>
          {#if u.hasVault}<p class="vault-warn">{t('accounts.vaultWarnShort')}</p>{/if}
        {/if}
      </div>
    {/each}
  </div>
</section>

<section>
  <div class="head">
    <h2>{t('accounts.groups')}</h2>
  </div>

  <form class="inline new-group" onsubmit={createGroup}>
    <input bind:value={newGroupName} placeholder={t('accounts.groupName')} maxlength="64" required />
    <button disabled={busy}>{t('accounts.newGroup')}</button>
  </form>

  {#if groups.length === 0}
    <p class="dim">{t('accounts.noGroups')}</p>
  {/if}
  <div class="list">
    {#each groups as g (g.id)}
      <div class="card item">
        <div class="row" role="group" oncontextmenu={(e) => groupMenu(e, g)} use:longpress={() => groupMenu(null, g)}>
          <strong>{g.name}</strong>
          <button class="danger" onclick={() => deleteGroup(g)} disabled={busy}>{t('accounts.delete')}</button>
        </div>
        <div class="dim small">{t('accounts.members')}</div>
        <div class="members">
          {#each users as u (u.id)}
            <label class="check">
              <input
                type="checkbox"
                checked={g.memberIds.includes(u.id)}
                disabled={busy}
                onchange={(e) => toggleMember(g, u, e.currentTarget.checked)}
              />{u.username}
            </label>
          {/each}
        </div>
      </div>
    {/each}
  </div>
</section>

<LibraryRootsAdmin {users} {groups} />

{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if deleting}
  <DeleteUserDialog user={deleting} {busy} onconfirm={confirmDelete} onclose={() => (deleting = null)} />
{/if}

{#if vaultResetting}
  <VaultResetDialog user={vaultResetting} {busy} onconfirm={resetVault} onclose={() => (vaultResetting = null)} />
{/if}

<style>
  .vault-warn {
    margin: 6px 0 0;
    color: var(--danger);
    font-size: 0.85rem;
  }

  section {
    margin-bottom: 28px;
  }

  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    margin-bottom: 12px;
  }

  .head h2 {
    margin: 0;
  }

  .list {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  }

  .info {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .buttons button {
    padding: 6px 10px;
    font-size: 0.85rem;
  }

  .badge {
    color: var(--accent);
    margin-right: 6px;
  }

  .form {
    margin-bottom: 12px;
    max-width: 420px;
  }

  .actions {
    display: flex;
    gap: 8px;
  }

  .inline {
    display: flex;
    gap: 8px;
    margin-top: 10px;
  }

  .inline input {
    flex: 1;
    min-width: 0;
  }

  .new-group {
    margin: 0 0 12px;
    max-width: 420px;
  }

  label.check {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text);
    margin: 0;
  }

  label.check input {
    width: auto;
    margin: 0;
  }

  .members {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 18px;
    margin-top: 6px;
  }

  .small {
    font-size: 0.85rem;
    margin-top: 8px;
  }

  .danger:hover:not(:disabled) {
    border-color: var(--danger);
    color: var(--danger);
  }

  .notice {
    color: var(--ok);
    margin: 0 0 12px;
  }

  @media (max-width: 720px) {
    .buttons {
      width: 100%;
    }
  }
</style>
