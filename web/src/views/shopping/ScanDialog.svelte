<script>
  // Barcodes nacheinander scannen: Bekanntes kommt sofort auf die Liste (auch ohne Netz), Neues wird
  // nachgeschlagen und mit einem Tipp übernommen, Unbekanntes bekommt hier Namen und Foto. Danach geht es
  // gleich mit dem nächsten weiter. Die Ziffern lassen sich auch tippen; ohne HTTPS gibt der Browser keine
  // Kamera her, dann bleibt nur das. Mit onpick liefert der Dialog nur den Barcode (Feld am Artikel).
  import { onMount, untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import DepartmentSelect from './DepartmentSelect.svelte'
  import PhotoField from './PhotoField.svelte'
  import Picture from './Picture.svelte'
  import ProductInfo from './ProductInfo.svelte'
  import Stepper from './Stepper.svelte'
  import { focusFirst } from './focus.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { api } from '../../lib/api.js'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { addItem, change, putImage, reloadShopping, removeItem, setItem } from '../../lib/shoppingstore.svelte.js'
  import { cameraAvailable } from '../../lib/qrscan.js'
  import { drawFrame, openCamera, prepareReader, readCanvas } from '../../lib/barcodescan.js'
  import { findBarcode, findOpen, foundImageUrl, openItems } from '../../lib/shopping.js'
  import { normalizeBarcode } from '../../lib/gtin.js'

  let { state: stand, list = null, onpick = null, onclose } = $props()

  const withCamera = cameraAvailable()
  let video = $state(null)
  let cameraError = $state('')
  let camera = $state.raw(null)
  let torch = $state(false)
  let typed = $state('')
  let error = $state('')
  let busy = $state(false)
  // Neues, das noch Angaben braucht: {code, name, brand, size, department, imageToken, info, source, found}
  let fresh = $state(null)
  let blob = $state.raw(null)
  let removed = $state(false)
  // Zuletzt eingetragen, neuestes zuerst: {id, name, image, department, quantity, existing}
  let added = $state([])
  let stopped = false
  let last = { code: '', at: 0 }

  onMount(() => {
    if (withCamera) start()
    return stop
  })

  async function start() {
    prepareReader()
    try {
      const c = await openCamera()
      if (stopped) return c.stop()
      camera = c
      video.srcObject = c.stream
      await video.play()
      scan()
    } catch {
      cameraError = t('shopping.cameraFailed')
    }
  }

  function stop() {
    stopped = true
    camera?.stop()
    camera = null
  }

  async function toggleTorch() {
    try {
      await camera.setTorch(!torch)
      torch = !torch
    } catch {
      camera = { ...camera, torch: false }
    }
  }

  async function scan() {
    const canvas = document.createElement('canvas')
    let once = ''
    while (!stopped) {
      await new Promise((r) => setTimeout(r, 110))
      // Solange eine Karte offen ist oder die Seite im Hintergrund liegt, ruht das Lesen.
      if (stopped || fresh || busy || document.hidden || !video?.videoWidth) continue
      let hit = null
      try {
        drawFrame(video, canvas)
        hit = await readCanvas(canvas)
      } catch {
        hit = null
      }
      if (!hit || stopped) continue
      if (!hit.sure && once !== hit.code) {
        once = hit.code
        continue
      }
      once = ''
      // Derselbe Code zählt erst wieder, wenn er kurz aus dem Bild war.
      const again = hit.code === last.code && Date.now() - last.at < 2500
      last = { code: hit.code, at: Date.now() }
      if (!again) await take(hit.code)
    }
  }

  async function take(code) {
    navigator.vibrate?.(30)
    if (onpick) {
      stop()
      onpick(code)
      return
    }
    error = ''
    const own = findBarcode(stand, code)
    if (own) return put(own)
    const blank = { code, name: '', brand: '', size: '', department: '', imageToken: '', info: null, source: '', found: false }
    blob = null
    removed = false
    if (offline.active) {
      fresh = blank
      return
    }
    busy = true
    try {
      const r = await api('POST', '/m/shopping/lookup', { barcode: code })
      if (stopped) return
      if (r.product) put(r.product)
      else fresh = { ...blank, ...r.found, code, found: true }
    } catch (err) {
      if (err.code !== 'product_unknown') error = errorText(err)
      if (!stopped) fresh = blank
    } finally {
      busy = false
    }
  }

  // put trägt einen Artikel (oder freien Text) ein und zeigt ihn oben in der Liste des Gescannten.
  function put(p) {
    const open = findOpen(list, list.foreign ? 0 : p.id || 0, p.name)
    const r = addItem(list, { name: p.name, productId: list.foreign ? 0 : p.id || 0, department: p.department }, open)
    added = [{ id: r.id, name: p.name, image: p.image, department: p.department, quantity: open?.quantity || '', existing: r.existing }, ...added.filter((a) => a.id !== r.id)].slice(0, 30)
    fresh = null
  }

  async function save() {
    const name = fresh.name.replace(/\s+/g, ' ').trim()
    if (!name || busy) return
    // Ohne Netz und auf Listen anderer Haushalte bleibt es beim Namen, ein Artikel entsteht nicht.
    if (offline.active || list.foreign) return put({ name, department: fresh.department })
    busy = true
    error = ''
    try {
      let p = await change('POST', '/products', { name, brand: fresh.brand, size: fresh.size, department: fresh.department, barcode: fresh.code, imageToken: removed || blob ? '' : fresh.imageToken })
      if (blob) {
        // Ein Foto, das nicht durchkommt, hält das Eintragen nicht auf.
        p = await putImage(p.id, blob).catch((err) => ((error = errorText(err)), p))
        reloadShopping()
      }
      put(p)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  function submitTyped() {
    const code = normalizeBarcode(typed)
    if (!code) {
      error = t('error.invalid_barcode')
      return
    }
    typed = ''
    take(code)
  }

  function skip() {
    fresh = null
    error = ''
    last = { code: last.code, at: Date.now() }
  }

  function takeBack(a) {
    removeItem(a.id)
    added = added.filter((x) => x.id !== a.id)
  }

  // Neues Eingetragenes bekommt hier gleich seine Menge.
  const quantityOf = (id) => untrack(() => openItems(list).find((it) => it.id === id)?.quantity || '')
  function close() {
    stop()
    onclose()
  }
</script>

<Dialog title={onpick ? t('shopping.scan') : t('shopping.scanTitle', { list: list.name })} onclose={close} wide>
  <div class="scan" class:has-card={fresh}>
    {#if withCamera && !cameraError}
      <div class="view" class:small={!!fresh}>
        <!-- svelte-ignore a11y_media_has_caption -->
        <video bind:this={video} playsinline muted></video>
        <div class="frame"></div>
        {#if camera?.torch}<button class="torch" class:on={torch} onclick={toggleTorch} title={t('shopping.torch')} aria-label={t('shopping.torch')} aria-pressed={torch}><Icon name="flashlight" size={24} /></button>{/if}
      </div>
    {:else}
      <p class="dim">{cameraError || t('shopping.noCamera')}</p>
    {/if}

    {#if error}<p class="error" role="alert">{error}</p>{/if}

    {#if fresh}
      <form class="fresh card" onsubmit={(e) => (e.preventDefault(), save())}>
        <p class="lead">{fresh.found ? t('shopping.foundNew') : offline.active ? t('shopping.unknownOffline') : t('shopping.unknownCode')} <span class="dim">{fresh.code}</span></p>
        {#if !offline.active && !list.foreign}
          {#key fresh.code}<PhotoField src={foundImageUrl(fresh.imageToken)} department={fresh.department} bind:blob bind:removed size={96} />{/key}
        {/if}
        <label>{t('mail.name')}<input type="text" bind:value={fresh.name} maxlength="200" use:focusFirst={!fresh.found} /></label>
        {#if fresh.brand || fresh.size}<p class="dim">{[fresh.brand, fresh.size].filter(Boolean).join(', ')}</p>{/if}
        <DepartmentSelect bind:value={fresh.department} departments={stand.departments} />
        {#if fresh.source}
          <details><summary>{t('shopping.moreInfo')}</summary><ProductInfo info={fresh.info} source={fresh.source} barcode={fresh.code} /></details>
        {/if}
        <input type="submit" hidden />
      </form>
    {:else}
      <p class="hint" role="status">{busy ? t('shopping.lookingUp') : withCamera && !cameraError ? t('shopping.scanHint') : ''}</p>
      <form class="typed" onsubmit={(e) => (e.preventDefault(), submitTyped())}>
        <input type="text" inputmode="numeric" autocomplete="off" bind:value={typed} maxlength="20" placeholder={t('shopping.typeCode')} aria-label={t('shopping.typeCode')} />
        <button type="submit" disabled={!typed.trim() || busy}>{t('shopping.ok')}</button>
      </form>
      {#if added.length}
        <ul>
          {#each added as a (a.id)}
            <li>
              <Picture image={a.image} department={a.department} size={44} />
              <span class="nm">{a.name}<small class="dim">{a.existing ? t('shopping.alreadyOn') : t('shopping.added')}</small></span>
              <Stepper value={quantityOf(a.id)} onchange={(q) => setItem(a.id, { quantity: q })} compact />
              {#if !a.existing}<button class="x" onclick={() => takeBack(a)} title={t('offline.remove')} aria-label={t('offline.remove') + ': ' + a.name}><Icon name="close" size={18} /></button>{/if}
            </li>
          {/each}
        </ul>
      {/if}
    {/if}
  </div>
  {#snippet actions()}
    {#if fresh}
      <button class="big" onclick={skip}>{t('conflict.skip')}</button>
      <button class="big accent" onclick={save} disabled={busy || !fresh.name.trim()}>{t('shopping.putOnList')}</button>
    {:else}
      <button class="big" class:accent={!onpick} onclick={close}>{onpick ? t('bookmarks.cancel') : t('shopping.done')}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .scan {
    max-width: 620px;
    margin: 0 auto;
  }

  .view {
    position: relative;
    overflow: hidden;
    border-radius: var(--radius-lg);
    background: #000;
  }

  video {
    display: block;
    width: 100%;
    height: min(34dvh, 340px);
    object-fit: cover;
  }

  .small video {
    height: 110px;
  }

  .frame {
    position: absolute;
    inset: 22% 9%;
    border: 2px solid rgb(255 255 255 / 0.85);
    border-radius: 12px;
    box-shadow: 0 0 0 100vmax rgb(0 0 0 / 0.28);
    pointer-events: none;
  }

  .torch {
    position: absolute;
    right: 10px;
    bottom: 10px;
    display: grid;
    place-items: center;
    width: 52px;
    height: 52px;
    padding: 0;
    border-radius: 50%;
    border-color: transparent;
    background: rgb(0 0 0 / 0.6);
    color: #fff;
  }

  .torch.on {
    background: var(--accent);
    color: var(--accent-text);
  }

  .hint {
    min-height: 1.5em;
    margin: 8px 0;
    color: var(--text-dim);
    text-align: center;
  }

  .typed {
    display: flex;
    gap: 8px;
  }

  .typed input {
    flex: 1;
    min-width: 0;
    height: 46px;
    margin: 0;
  }

  .fresh {
    margin-top: 10px;
  }

  .lead {
    margin: 0 0 10px;
  }

  summary {
    margin-bottom: 8px;
    cursor: pointer;
  }

  .big {
    min-height: 48px;
  }

  .error {
    margin: 10px 0 0;
  }

  ul {
    margin: 12px 0 0;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 7px 0;
    border-bottom: 1px solid var(--border);
  }

  .nm {
    display: flex;
    flex: 1;
    min-width: 0;
    flex-direction: column;
    overflow-wrap: anywhere;
    line-height: 1.25;
  }

  .x {
    display: grid;
    flex: none;
    place-items: center;
    width: 44px;
    height: 44px;
    padding: 0;
    border: none;
    background: none;
    color: var(--text-dim);
  }
</style>
