<script>
  // Anzeige eines Kontakts: Foto oder Anfangsbuchstaben, Name, Firma, dann Telefone und Mails als
  // Links zum Anrufen und Schreiben, Adressen, Geburtstag, Websites, Gruppen und Notiz.
  import Icon from '../Icon.svelte'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { photoUrl, initials, addressLines, telHref, mailHref, formatBirthday } from '../../lib/contacts.js'

  let { contact, bookName = '', onedit, ondelete } = $props()

  let f = $derived(contact.fields)
  let lang = $derived(currentLanguage())
  let job = $derived([f.title, [f.org, f.department].filter(Boolean).join(', ')].filter(Boolean).join(' · '))

  // Nur Websites mit http oder https werden zu Links; alles andere bleibt Text.
  const safeUrl = (u) => (/^https?:\/\//i.test(u) ? u : '')
</script>

<div class="view">
  <div class="head">
    <span class="avatar">
      {#if contact.hasPhoto}<img src={photoUrl(contact)} alt="" />{:else}<span>{initials(contact.name)}</span>{/if}
    </span>
    <div class="who">
      <h2>{contact.name}</h2>
      {#if f.nickname}<span class="dim">„{f.nickname}“</span>{/if}
      {#if job}<span class="dim">{job}</span>{/if}
      {#if bookName}<span class="dim small"><Icon name="contacts" size={13} /> {bookName}</span>{/if}
    </div>
    <div class="tools">
      {#if contact.canWrite}
        <button onclick={() => onedit?.()}><Icon name="edit" size={16} /> {t('contacts.edit')}</button>
        <button class="icon" title={t('contacts.delete')} aria-label={t('contacts.delete')} onclick={() => ondelete?.()}><Icon name="trash" size={18} /></button>
      {/if}
    </div>
  </div>

  <dl>
    {#each f.phones as p, i (i)}
      <dt><Icon name="phone" size={16} /> {t('contacts.type.' + p.type)}</dt>
      <dd><a href={telHref(p.value)}>{p.value}</a></dd>
    {/each}
    {#each f.emails as m, i (i)}
      <dt><Icon name="mail" size={16} /> {t('contacts.type.' + m.type)}</dt>
      <dd><a href={mailHref(m.value)}>{m.value}</a></dd>
    {/each}
    {#each f.addresses as a, i (i)}
      <dt><Icon name="pin" size={16} /> {t('contacts.type.' + a.type)}</dt>
      <dd>{#each addressLines(a) as l, j (j)}<span class="line">{l}</span>{/each}</dd>
    {/each}
    {#if f.birthday}
      <dt><Icon name="cake" size={16} /> {t('contacts.birthday')}</dt>
      <dd>{formatBirthday(f.birthday, lang)}</dd>
    {/if}
    {#if f.anniversary}
      <dt><Icon name="cake" size={16} /> {t('contacts.anniversary')}</dt>
      <dd>{formatBirthday(f.anniversary, lang)}</dd>
    {/if}
    {#each f.urls as u, i (i)}
      <dt><Icon name="link" size={16} /> {t('contacts.website')}</dt>
      <dd>{#if safeUrl(u.value)}<a href={safeUrl(u.value)} target="_blank" rel="noopener noreferrer">{u.value}</a>{:else}{u.value}{/if}</dd>
    {/each}
    {#if f.groups.length}
      <dt><Icon name="tag" size={16} /> {t('contacts.groups')}</dt>
      <dd class="chips">{#each f.groups as g (g)}<span class="chip">{g}</span>{/each}</dd>
    {/if}
  </dl>

  {#if f.note}
    <div class="note card">{f.note}</div>
  {/if}
</div>

<style>
  .view {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .head {
    display: flex;
    align-items: center;
    gap: 16px;
    flex-wrap: wrap;
  }

  .avatar {
    display: grid;
    place-items: center;
    width: 84px;
    height: 84px;
    flex: none;
    overflow: hidden;
    border-radius: 50%;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: 1.8rem;
    font-weight: 600;
  }

  .avatar img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }

  /* Mindestens 180 px für den Namen: reicht der Platz neben den Knöpfen nicht, rutschen diese in
     eine eigene Zeile, statt über einem langen Nachnamen zu liegen. */
  .who {
    display: flex;
    flex: 1 1 180px;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .who h2 {
    margin: 0;
    font-size: 1.4rem;
    overflow-wrap: anywhere;
  }

  .tools {
    display: flex;
    gap: 6px;
  }

  .tools button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .icon {
    padding: 8px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 10px 16px;
    margin: 0;
  }

  dt {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    color: var(--text-dim);
    font-size: 0.88rem;
  }

  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }

  .line {
    display: block;
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .chip {
    padding: 2px 10px;
    border-radius: 999px;
    background: var(--surface-2);
    font-size: 0.85rem;
  }

  .note {
    padding: 12px;
    white-space: pre-wrap;
  }

  .small {
    font-size: 0.8rem;
  }

  @media (max-width: 520px) {
    dl {
      grid-template-columns: minmax(0, 1fr);
      gap: 2px;
    }

    dd {
      margin-bottom: 8px;
    }
  }
</style>
