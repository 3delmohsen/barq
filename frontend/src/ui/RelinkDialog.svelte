<script lang="ts">
  import Dialog from './Dialog.svelte';
  import { api, Oops } from '../lib/api';
  import { errorText, t } from '../lib/i18n.svelte';
  import { reveal, store } from '../lib/store.svelte';

  let { id }: { id: string } = $props();
  let url = $state('');
  let failed = $state('');
  let busy = $state(false);
  const item = $derived(store.items.get(id));
  const close = () => { store.dialog = null; };

  async function go() {
    busy = true; failed = '';
    try {
      await api.relink(id, url.trim());
      close();
      reveal(id);
    } catch (e) {
      failed = e instanceof Oops ? e.code : 'other';
    }
    busy = false;
  }
</script>

<Dialog title={t('relinkTitle')} onclose={close}>
  <bdi class="name">{item?.name}</bdi>
  <p class="hint">{t('relinkText')}</p>
  <!-- svelte-ignore a11y_autofocus -->
  <input class="field" dir="ltr" spellcheck="false" placeholder="https://" autofocus aria-label={t('link')} bind:value={url}
    onkeydown={(e) => { if (e.key === 'Enter' && url.trim() && !busy) void go(); }} />
  {#if failed}<p class="bad" role="alert">{errorText(failed)}</p>{/if}
  {#snippet foot()}
    <button class="btn main" disabled={busy || !/^(https?|ftp):\/\//i.test(url.trim())} onclick={go}>{t('relinkGo')}</button>
    {#if item?.page}<button class="btn" onclick={() => api.openPage(id)}>{t('page')}</button>{/if}
    <button class="btn quiet push" onclick={close}>{t('cancel')}</button>
  {/snippet}
</Dialog>

<style>
  .name { font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .hint { color: var(--ink-2); }
  .bad { color: var(--ember); }
  .push { margin-inline-start: auto; }
</style>
