<script lang="ts">
  import Icon from './Icon.svelte';
  import { api, Oops } from '../lib/api';
  import { errorText, t } from '../lib/i18n.svelte';

  let { link, wrong = false, user = $bindable(''), onsaved }: { link: string; wrong?: boolean; user?: string; onsaved: () => void } = $props();
  let pass = $state('');
  let failed = $state('');
  let busy = $state(false);
  const open = $derived(/^(http|ftp):/i.test(link));

  async function go(e: SubmitEvent) {
    e.preventDefault();
    busy = true; failed = '';
    try {
      await api.login(link, user.trim(), pass);
      onsaved();
    } catch (x) {
      failed = x instanceof Oops ? x.code : 'other';
    }
    busy = false;
  }
</script>

<form onsubmit={go}>
  <p class="head"><Icon name="key" size={15} />{wrong ? t('loginWrong') : t('loginAsk')}</p>
  <div class="pair">
    <!-- svelte-ignore a11y_autofocus -->
    <input class="field" dir="auto" autofocus autocomplete="off" spellcheck="false" placeholder={t('user')} aria-label={t('user')} bind:value={user} />
    <input class="field" dir="auto" type="password" autocomplete="off" placeholder={t('pass')} aria-label={t('pass')} bind:value={pass} />
    <button class="btn" disabled={busy || !user.trim()}>{t('signIn')}</button>
  </div>
  {#if failed}<p class="bad" role="alert">{errorText(failed)}</p>{/if}
  <small>{t('loginKept')}{#if open}{' '}{t('loginOpen')}{/if}</small>
</form>

<style>
  form { display: grid; gap: 8px; }
  .head { display: flex; align-items: center; gap: 8px; }
  .head :global(svg) { color: var(--bolt-text); }
  .pair { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto; gap: 8px; }
  small { color: var(--ink-3); font-size: 12.5px; }
  .bad { color: var(--ember); }
</style>
