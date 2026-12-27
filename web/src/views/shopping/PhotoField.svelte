<script>
  // Foto eines Artikels: aufnehmen (auf dem Handy öffnet das die Kamera) oder wählen. Verkleinert wird
  // gleich hier, damit unterwegs wenig zu übertragen ist. blob ist das neue Bild, removed: Bild weg.
  import { onDestroy } from 'svelte'
  import Icon from '../Icon.svelte'
  import Picture from './Picture.svelte'
  import { t } from '../../lib/i18n.js'
  import { shrinkImage } from '../../lib/barcodescan.js'

  let { image = '', src = '', department = '', blob = $bindable(null), removed = $bindable(false), size = 110 } = $props()
  let preview = $state('')
  let error = $state('')
  let camera = $state(null)
  let chooser = $state(null)
  const phone = typeof matchMedia !== 'undefined' && matchMedia('(pointer: coarse)').matches

  onDestroy(() => preview && URL.revokeObjectURL(preview))

  async function take(e) {
    const file = e.currentTarget.files?.[0]
    e.currentTarget.value = ''
    if (!file) return
    error = ''
    try {
      const small = await shrinkImage(file)
      if (preview) URL.revokeObjectURL(preview)
      preview = URL.createObjectURL(small)
      blob = small
      removed = false
    } catch {
      error = t('error.unsupported_image')
    }
  }

  function clear() {
    if (preview) URL.revokeObjectURL(preview)
    preview = ''
    blob = null
    removed = true
  }
  let has = $derived(!!preview || (!removed && !!(image || src)))
</script>

<div class="photo">
  <Picture image={preview || removed ? '' : image} src={preview || (removed ? '' : src)} {department} {size} />
  <div class="btns">
    {#if phone}<button type="button" onclick={() => camera?.click()}><Icon name="camera" size={18} /> {t('shopping.takePhoto')}</button>{/if}
    <button type="button" onclick={() => chooser?.click()}><Icon name="image" size={18} /> {t('shopping.choosePhoto')}</button>
    {#if has}<button type="button" class="plain" onclick={clear}>{t('shopping.removePhoto')}</button>{/if}
  </div>
  <input type="file" accept="image/*" capture="environment" bind:this={camera} onchange={take} hidden />
  <input type="file" accept="image/*" bind:this={chooser} onchange={take} hidden />
</div>
{#if error}<p class="error">{error}</p>{/if}

<style>
  .photo {
    display: flex;
    align-items: center;
    gap: 14px;
    margin-bottom: 14px;
  }

  .btns {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 6px;
  }

  .plain {
    padding: 4px 2px;
    border: none;
    background: none;
    color: var(--text-dim);
  }
</style>
