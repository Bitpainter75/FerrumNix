<script>
  // Seite Über FerrumNix im Bereich Konto: Version, Lizenz, Ort des Quelltexts (die AGPL verlangt, dass jeder Nutzer an
  // den Quelltext der laufenden Fassung kommt) und alle Projekte, auf denen FerrumNix aufbaut,
  // mit Lizenz. Aufgebaut wie die Seite Technologie in FerrumPix.
  import { onMount } from 'svelte'
  import { buildLabel } from '../../lib/appupdate.js'
  import Icon from '../Icon.svelte'
  import { get } from '../../lib/api.js'
  import { t } from '../../lib/i18n.js'
  import { withVersions } from '../../lib/about.js'

  let about = $state(null)
  let lists = $derived(withVersions(about))

  onMount(async () => {
    about = await get('/about').catch(() => null)
  })
</script>

<div class="panel">
  <div class="head">
    <img src="/icon.svg" alt="" />
    <div>
      <strong>FerrumNix</strong>
      <span class="dim">{t('about.version', { v: buildLabel(about?.version ?? '', about?.build) })}</span>
      <span class="dim">{t('about.license', { l: about?.license ?? 'AGPL-3.0-or-later' })}</span>
    </div>
  </div>
  <p class="dim">{t('about.intro')}</p>
  <div class="links">
    <a class="btn" href={about?.source ?? 'https://github.com/Bitpainter75/FerrumNix'} target="_blank" rel="noopener noreferrer"><Icon name="code" size={16} /> {t('about.source')}</a>
    <a class="btn" href="https://spdx.org/licenses/AGPL-3.0-or-later.html" target="_blank" rel="noopener noreferrer"><Icon name="file-text" size={16} /> {t('about.licenseText')}</a>
  </div>

  {#snippet list(items)}
    {#each items as p (p.id)}
      <div class="row">
        <div class="name">
          <strong>{p.name}{#if p.version}{' '}<span class="ver">{p.version}</span>{/if}</strong>
          <span class="dim small">
            {t('about.purpose.' + p.id)}
            {#if p.buildOnly} ({t('about.buildOnly')}){/if}
            {#if p.found === false} ({t('about.notInstalled')}){/if}
          </span>
        </div>
        <span class="lic">{p.licenseName}</span>
        <a class="icon" href={p.url} target="_blank" rel="noopener noreferrer" title={t('about.project')}><Icon name="link" size={16} /></a>
        <a class="icon" href={p.licenseUrl} target="_blank" rel="noopener noreferrer" title={t('about.licenseText')}><Icon name="file-text" size={16} /></a>
      </div>
    {/each}
  {/snippet}

  <h3>{t('about.server')}</h3>
  {@render list(lists.server)}
  <h3>{t('about.web')}</h3>
  {@render list(lists.web)}
  <h3>{t('about.tools')}</h3>
  {@render list(lists.tools)}
  <h3>{t('about.services')}</h3>
  {@render list(lists.services)}

  {#if about?.modules?.length}
    <details>
      <summary class="dim">{t('about.allModules', { n: about.modules.length })}</summary>
      <ul class="mods">
        {#each about.modules as m (m.path)}<li><code>{m.path}</code> <span class="dim">{m.version}</span></li>{/each}
      </ul>
    </details>
  {/if}
</div>

<style>
  .head {
    display: flex;
    gap: 14px;
    align-items: center;
    margin-bottom: 8px;
  }

  .head img {
    width: 56px;
    height: 56px;
  }

  .head div {
    display: flex;
    flex-direction: column;
  }

  .links {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-bottom: 8px;
  }

  .btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 7px 12px;
    border: 1px solid var(--border);
    border-radius: 8px;
    color: var(--text);
    text-decoration: none;
  }

  h3 {
    margin: 16px 0 6px;
    font-size: 0.95rem;
  }

  .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto 32px 32px;
    align-items: center;
    gap: 8px;
    padding: 7px 0;
    border-bottom: 1px solid var(--border);
  }

  .name {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .ver {
    font-weight: 400;
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  .small {
    font-size: 0.82rem;
  }

  .lic {
    font-size: 0.82rem;
    white-space: nowrap;
  }

  .icon {
    display: inline-grid;
    place-items: center;
    color: var(--text-dim);
  }

  .icon:hover {
    color: var(--accent);
  }

  details {
    margin-top: 14px;
  }

  .mods {
    margin: 8px 0 0;
    padding-left: 18px;
    font-size: 0.82rem;
  }
</style>
