<script>
  import { t } from '../../lib/i18n.js'
  let { value = $bindable(''), departments, onchange = null } = $props()
</script>

<label>{t('shopping.department')}
  <select bind:value onchange={() => onchange?.(value)}>
    <option value="">{t('shopping.noDepartment')}</option>
    {#each departments as d (d)}<option value={d}>{t('shopping.dep.' + d)}</option>{/each}
  </select>
</label>

<style>
  select {
    width: 100%;
  }
</style>
