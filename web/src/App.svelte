<script>
  // Wurzel der Oberfläche: entscheidet anhand des Servers, ob Ersteinrichtung, Anmeldung,
  // Einrichtung des zweiten Faktors oder die eigentliche Anwendung zu sehen ist. Ein
  // Freigabelink (/s/<token>) braucht nichts davon und zeigt sofort die öffentliche Seite.
  import { onMount } from 'svelte'
  import { get, ApiError, setSessionEndedHook } from './lib/api.js'
  import { t, setLanguage } from './lib/i18n.js'
  import { applyAppearance, appearanceOf } from './lib/theme.js'
  import { shareToken } from './lib/shares.js'
  import { instance, loadInstance } from './lib/instance.svelte.js'
  import { offline, startOffline } from './lib/offlinestore.svelte.js'
  import { lockVault, sessionUserId } from './lib/vaultstore.svelte.js'
  import { hasSection, setAppBadgeEnabled, setNavLayout, setPlayerBarAlways, setSections } from './lib/navstate.svelte.js'
  import { bindSections, clearSections } from './lib/sectionmemory.svelte.js'
  import { clearAppBadge } from './lib/appbadge.js'
  import { stopUploads } from './lib/uploads.svelte.js'
  import { resetActivities } from './lib/progress.svelte.js'
  import Setup from './views/Setup.svelte'
  import Login from './views/Login.svelte'
  import TotpSetup from './views/TotpSetup.svelte'
  import Shell from './views/Shell.svelte'
  import SharePage from './views/SharePage.svelte'
  import AskHost from './views/AskHost.svelte'
  import UpdateNotice from './views/UpdateNotice.svelte'
  import { startAppUpdate } from './lib/appupdate.svelte.js'

  const token = shareToken(location.pathname)

  let phase = $state('loading')
  let me = $state(null)
  // Hinweis auf der Anmeldeseite, wenn die Sitzung mitten in der Arbeit endete.
  let loginNotice = $state('')

  const endedNotices = {
    totpReset: 'login.totpResetSelf',
    passwordSet: 'login.passwordSetSelf',
  }

  // Sitzung beendet (api.js meldet 401 "unauthorized", oder eine Seite weiß es selbst): Tresor
  // sperren und über refresh zur Anmeldung. refresh fragt /me; dessen 401 lässt den Service
  // Worker die Offline-Daten löschen wie beim Abmelden. Nur aus der laufenden App heraus, sonst
  // lösten gleichzeitige Anfragen mehrere Wechsel aus.
  setSessionEndedHook((reason) => {
    if (phase !== 'app' && phase !== 'totp') return
    loginNotice = t(endedNotices[reason] || 'login.sessionEnded')
    lockVault()
    refresh()
  })

  // Das Konto, dessen Daten diese Seite schon im Speicher haben kann.
  let loadedAccount = ''

  async function refresh() {
    phase = 'loading'
    try {
      const setup = await get('/setup')
      if (setup.needed) {
        phase = 'setup'
        return
      }
      const next = await get('/me')
      // Meldet sich ohne Neuladen ein anderes Konto an, fängt die Seite ganz neu an, bevor etwas von
      // ihm erscheint: viele Module halten Listen und Einstellungen des Kontos im Speicher, und noch
      // laufende Anfragen des vorigen könnten sie später überschreiben. Danach ist loadedAccount
      // leer, es bleibt also bei einem Mal. Die Adresse bleibt.
      const account = `${next.id}:${next.username}`
      if (loadedAccount && loadedAccount !== account) {
        location.reload()
        return
      }
      loadedAccount = account
      me = next
      // Bereiche je Konto: was abgeschaltet ist, blendet die Oberfläche aus.
      setSections(me.sections)
      // Gemerkte Filter gelten nur für dieses Konto.
      bindSections(me, hasSection)
      setNavLayout(me.navLayout)
      // Zahl am App-Symbol (ungelesene Mails), je Konto abschaltbar.
      setAppBadgeEnabled(me.appBadge)
      // Musikleiste auf allen Seiten statt nur während und kurz nach der Wiedergabe.
      setPlayerBarAlways(me.playerBarAlways)
      // Passwort-Tresor: ein anderes Konto sieht nie den entsperrten Tresor des vorigen.
      if (sessionUserId() && sessionUserId() !== me.id) lockVault()
      // Offline lesen: Konto merken, gespeicherte Einträge laden, Warteschlange senden. Kam die
      // Antwort aus dem Offline-Speicher, startet die Oberfläche im Modus "nur lesen".
      startOffline(me, offline.active).catch(() => {})
      // Sprache des Kontos; ohne eigene Wahl die Vorgabe der Installation, sonst die des Browsers.
      await setLanguage(me.language || instance.defaultLanguage)
      // Erscheinungsbild des Kontos, ohne eigene Wahl die Vorgabe der Installation; der Browser
      // hatte schon den zuletzt bekannten Stand gesetzt.
      applyAppearance(appearanceOf(me, instance.defaultTheme, instance.defaultAccent))
      phase = me.totpRequired ? 'totp' : 'app'
      loginNotice = ''
    } catch (e) {
      phase = e instanceof ApiError && e.status === 401 ? 'login' : 'error'
      if (phase === 'login') {
        lockVault()
        clearSections()
        stopUploads()
        resetActivities()
        // Abgemeldet: keine Zahl mehr am App-Symbol.
        clearAppBadge()
      }
    }
  }

  onMount(async () => {
    startAppUpdate()
    // Name und Vorgaben der Installation zuerst: die Anmeldeseite zeigt den Namen schon, ebenso
    // Freigabelinks (Name, Logo, Titel des Tabs, Akzentfarbe).
    await loadInstance()
    // Noch nie ein Erscheinungsbild gewählt (auch nicht auf diesem Gerät): Vorgabe der Installation.
    let known = false
    try {
      known = !!localStorage.getItem('fnx-appearance')
    } catch {
      known = false
    }
    if (!known) applyAppearance(appearanceOf(null, instance.defaultTheme, instance.defaultAccent))
    if (token) return
    refresh()
  })
</script>

{#if token}
  <SharePage {token} />
{:else if phase === 'loading'}
  <div class="page-center"><p class="dim">{t('app.loading')}</p></div>
{:else if phase === 'setup'}
  <Setup onDone={refresh} />
{:else if phase === 'login'}
  <Login onDone={refresh} notice={loginNotice} />
{:else if phase === 'totp'}
  <TotpSetup onDone={refresh} />
{:else if phase === 'app'}
  <Shell {me} onLogout={refresh} />
{:else}
  <div class="page-center">
    <div class="card">
      <p class="error">{t('app.error')}</p>
      <button onclick={refresh}>{t('app.retry')}</button>
    </div>
  </div>
{/if}

<AskHost />
<UpdateNotice />
