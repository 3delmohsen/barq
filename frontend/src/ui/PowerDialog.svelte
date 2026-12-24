<script lang="ts">
  import Dialog from './Dialog.svelte';
  import { api } from '../lib/api';
  import { t, type Key } from '../lib/i18n.svelte';
  import { store } from '../lib/store.svelte';
  function stay() { store.powerIn = 0; store.power = ''; void api.power(''); }
</script>

<Dialog title={t('powerTitle')} onclose={stay} width={400}>
  <p>{t('powerText').replace('{a}', t((store.power || 'nothing') as Key)).replace('{n}', String(store.powerIn))}</p>
  {#snippet foot()}
    <!-- svelte-ignore a11y_autofocus -->
    <button class="btn main" autofocus onclick={stay}>{t('stay')}</button>
  {/snippet}
</Dialog>
