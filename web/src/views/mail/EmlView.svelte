<script>
  // Eine .eml-Datei im Betrachter der Ablage und der Dokumente: derselbe Lesebereich wie im
  // Mail-Client (MessageView.svelte), aber ohne Postfach und nur zum Lesen. Anhänge öffnen in einem
  // eigenen Betrachter darüber; onnested meldet dem äußeren, dass die Tasten gerade dorthin gehören.
  // Den Konfliktdialog beim Speichern von Anhängen bringt die Seite mit (Files.svelte).
  import MessageView from './MessageView.svelte'
  import Viewer from '../files/Viewer.svelte'
  import Icon from '../Icon.svelte'
  import { get } from '../../lib/api.js'
  import { hasSection } from '../../lib/navstate.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { emlSource, previewName, trustSender } from '../../lib/mailclient.js'

  let { area, path, docId = 0, name = '', download = null, onnested } = $props()

  // svelte-ignore state_referenced_locally
  const src = emlSource({ area, path, docId })
  // svelte-ignore state_referenced_locally
  const source = { attachment: src.attachment, save: src.save, download }

  let message = $state(null)
  let error = $state('')
  let notice = $state('')
  let areas = $state([])
  let viewer = $state(null)

  async function load(images = false) {
    notice = ''
    try {
      message = { uid: 0, ...(await src.load(images)) }
    } catch (err) {
      if (message) notice = errorText(err)
      else error = errorText(err)
    }
  }
  load()
  if (hasSection('files')) get('/m/files/areas').then((list) => (areas = list), () => {})

  async function trust(addr) {
    try {
      await trustSender(addr)
      await load(true)
    } catch (err) {
      notice = errorText(err)
    }
  }

  function preview(list, index) {
    viewer = {
      items: list.map((a) => ({ name: previewName(a), path: String(a.index), size: a.size })),
      index,
      urls: { file: (p) => src.attachment(Number(p)), download: (p) => src.attachment(Number(p), true) },
    }
  }

  $effect(() => {
    onnested?.(!!viewer)
    return () => onnested?.(false)
  })
</script>

{#if error}
  <div class="none">
    <Icon name="mail" size={48} />
    <p class="dim">{error}</p>
    {#if download}<a class="button accent" href={download}>{t('files.download')}</a>{/if}
  </div>
{:else if !message}
  <p class="dim wait">{t('app.loading')}</p>
{:else}
  <div class="eml" aria-label={name} role="document">
    {#if notice}<p class="error">{notice}</p>{/if}
    <MessageView {message} account={0} {source} {areas} onimages={() => load(true)} ontrust={hasSection('mail') ? trust : null} onpreview={preview} />
  </div>
{/if}

{#if viewer}
  <Viewer items={viewer.items} index={viewer.index} urls={viewer.urls} onclose={() => (viewer = null)} onindex={(i) => (viewer = { ...viewer, index: i })} />
{/if}

<style>
  .eml {
    align-self: stretch;
    display: flex;
    flex-direction: column;
    width: 100%;
    max-width: 1100px;
    min-height: 0;
    margin: 0 auto;
  }

  .eml > :global(.msg) {
    flex: 1;
  }

  .none {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 12px;
    margin: auto;
    text-align: center;
  }

  .wait {
    margin: auto;
  }
</style>
