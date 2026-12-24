<script lang="ts">
  import Dialog from './Dialog.svelte';
  import LoginForm from './LoginForm.svelte';
  import { t } from '../lib/i18n.svelte';
  import { reveal, store } from '../lib/store.svelte';

  let { id }: { id: string } = $props();
  const item = $derived(store.items.get(id));
  const close = () => { store.dialog = null; };
</script>

<Dialog title={t('loginTitle')} onclose={close}>
  <div class="who"><bdi class="name">{item?.name}</bdi><bdi class="host" dir="ltr">{item?.host}</bdi></div>
  <!-- The program continues every download of this site by itself. -->
  <LoginForm link={item?.url ?? ''} onsaved={() => { close(); reveal(id); }} />
  {#snippet foot()}<button class="btn quiet" onclick={close}>{t('cancel')}</button>{/snippet}
</Dialog>

<style>
  .who { display: grid; }
  .name { font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .host { color: var(--ink-3); }
</style>
