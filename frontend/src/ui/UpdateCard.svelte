<script lang="ts">
  import Switch from './Switch.svelte';
  import { api } from '../lib/api';
  import { percent, size } from '../lib/format';
  import { errorText, locale, t } from '../lib/i18n.svelte';
  import { attempt, change, store } from '../lib/store.svelte';

  const u = $derived(store.update);
  let asking = $state(false);
  // Barq closes for a moment, and a server that cannot resume starts the file over.
  const loses = $derived(store.running.some((i) => !i.resumable && i.started));

  async function look() {
    asking = true;
    store.update = (await attempt(api.checkUpdate())) ?? store.update;
    asking = false;
  }
</script>

<section class={{ news: u?.step }}>
  <div class="head">
    <div>
      <p>{#if u?.step}{t('updReady')} <span class="dial">{u.version}</span>{:else}{t('version')} <span class="dial">{store.version}</span>{/if}</p>
      <small>
        {#if u?.step === 'loading'}{t('updLoading')} <span class="dial">{size(u.done)} / {size(u.size)}</span>
        {:else if u?.step === 'installing'}{t('updInstalling')}
        {:else if u?.step}{t('updHave')} <span class="dial">{store.version}</span>
        {:else if asking}{t('updAsking')}
        {:else if u}{t('updNone')}{/if}
      </small>
    </div>
    {#if u?.step === 'ready'}
      <button class="btn main" onclick={() => attempt(api.installUpdate())}>{t('updGo')} <span class="dial">{size(u.size)}</span></button>
    {:else if !u?.step}
      <button class="btn" disabled={asking} onclick={look}>{t('updLook')}</button>
    {/if}
  </div>
  {#if u?.step === 'loading' || u?.step === 'installing'}
    <div class="track" role="progressbar" aria-label={t('updLoading')} aria-valuemin="0" aria-valuemax="100" aria-valuenow={Math.round(percent(u.done, u.size))}><i class={{ busy: u.step === 'installing' }} style:width="{percent(u.done, u.size)}%"></i></div>
  {:else if u?.step === 'ready'}
    {#if u.err}<p class="bad" role="alert">{errorText(u.err)}</p>{/if}
    {#if u.notes?.[locale.lang]}<p class="notes" dir="auto">{u.notes[locale.lang]}</p>{/if}
    <small>{loses ? t('updLoses') : t('updCloses')}</small>
  {/if}
</section>
<div class="row"><div><p>{t('updAuto')}</p><small>{t('updAutoH')}</small></div><Switch on={store.settings.updates} label={t('updAuto')} onchange={(updates) => change({ updates })} /></div>

<style>
  section { background: var(--cloud); border: 1px solid var(--seam); border-radius: var(--r2); padding: 14px 18px; margin-block: 6px 8px; display: grid; gap: 10px; }
  .news { border-color: var(--seam-strong); }
  .head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px 24px; min-height: 40px; }
  .head p { font-weight: 600; }
  small { color: var(--ink-3); font-size: 12.5px; display: block; }
  .notes { color: var(--ink-2); white-space: pre-line; user-select: text; }
  .bad { color: var(--ember); }
  .track { height: 4px; border-radius: 2px; background: var(--well); overflow: hidden; }
  .track i { display: block; height: 100%; border-radius: 2px; background: var(--bolt); transition: width 0.2s linear; }
  .busy { animation: breathe 1.2s ease-in-out infinite alternate; }
  @keyframes breathe { to { opacity: 0.45; } }
  .row { display: flex; align-items: center; justify-content: space-between; gap: 24px; min-height: 58px; padding-block: 10px; border-block-end: 1px solid var(--seam); }
</style>
