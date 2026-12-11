<script>
  // Hinweis unten in der Mitte, wenn der Server einen neuen Stand ausliefert (neues Abbild):
  // nicht blockierend, mit "Neu laden" und "Später" (bis zum nächsten Laden der Seite).
  import Icon from './Icon.svelte'
  import { t } from '../lib/i18n.js'
  import { appUpdate, reloadApp, dismissAppUpdate } from '../lib/appupdate.svelte.js'
</script>

{#if appUpdate.available && !appUpdate.dismissed}
  <div class="update card" role="status">
    <Icon name="refresh" size={18} />
    <span>{t('update.available')}{#if appUpdate.server}{' '}<span class="dim">({appUpdate.server})</span>{/if}</span>
    <button class="primary" onclick={reloadApp}>{t('update.reload')}</button>
    <button onclick={dismissAppUpdate}>{t('update.later')}</button>
  </div>
{/if}

<style>
  .update {
    position: fixed;
    left: 50%;
    transform: translateX(-50%);
    bottom: calc(var(--player-space, 0px) + var(--statusbar, 0px) + var(--bottom-nav, 0px) + 16px);
    z-index: 85;
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    justify-content: center;
    max-width: calc(100vw - 32px);
    padding: 10px 14px;
    box-shadow: 0 6px 24px rgba(0, 0, 0, 0.35);
  }

  .update > span {
    flex: 1 1 200px;
  }
</style>
