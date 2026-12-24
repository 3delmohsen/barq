<script lang="ts">
  import Switch from './Switch.svelte';
  import { api } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { attempt, change, store } from '../lib/store.svelte';
  import { qr } from '../lib/qr';
  import type { Phone } from '../lib/types';

  let info = $state.raw<Phone | null>(null);
  let at = $state(0);
  const link = $derived(info?.links[at] ?? info?.links[0] ?? '');
  const code = $derived(link ? qr(link) : null);
  // One path: every dark square as a small box.
  const path = $derived(code?.map((row, y) => row.map((on, x) => (on ? `M${x} ${y}h1v1h-1z` : '')).join('')).join('') ?? '');
  const host = (l: string) => l.replace(/^http:\/\//, '').replace(/\/.*$/, '');

  async function load() { info = (await attempt(api.phone())) ?? null; at = 0; }
  async function turn(remote: boolean) { await change({ remote }); await load(); }
  async function renew() { info = (await attempt(api.renewPhone())) ?? info; }
  void load();
</script>

<div class="row"><div><p>{t('phoneOn')}</p><small>{t('phoneOnH')}</small></div><Switch on={store.settings.remote} label={t('phoneOn')} onchange={turn} /></div>

{#if store.settings.remote && info}
  {#if info.error || !link}
    <p class="note">{info.error ? t('phoneFail') : t('phoneNoNet')}</p>
  {:else}
    <div class="pair">
      <!-- Always dark on light: many cameras cannot read the opposite. -->
      <svg viewBox="-4 -4 41 41" role="img" aria-label="QR"><rect x="-4" y="-4" width="41" height="41" rx="2" fill="#f3f5f9" /><path d={path} fill="#1b2230" shape-rendering="crispEdges" /></svg>
      <div>
        <ol><li>{t('phone1')}</li><li>{t('phone2')}</li><li>{t('phone3')}</li></ol>
        {#if info.links.length > 1}
          <p class="nets"><span>{t('phoneNets')}</span>{#each info.links as l, i (l)}<button aria-pressed={i === at} class={['dial', { on: i === at }]} onclick={() => { at = i; }}>{host(l)}</button>{/each}</p>
        {:else}<p class="dial addr">{host(link)}</p>{/if}
        <button class="btn" onclick={renew}>{t('phoneRenew')}</button>
      </div>
    </div>
    <p class="note">{t('phoneSafe')}</p>
  {/if}
{/if}

<style>
  .row { display: flex; align-items: center; justify-content: space-between; gap: 24px; min-height: 58px; padding-block: 10px; border-block-end: 1px solid var(--seam); }
  small { color: var(--ink-3); font-size: 12.5px; display: block; }
  .pair { display: flex; flex-wrap: wrap; gap: 24px; align-items: start; margin-block-start: 20px; }
  .pair > div { flex: 1; min-width: 220px; display: grid; gap: 14px; justify-items: start; }
  svg { width: 212px; height: 212px; flex: none; }
  ol { padding-inline-start: 20px; display: grid; gap: 6px; color: var(--ink-2); }
  .addr { color: var(--ink-3); }
  .nets { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; color: var(--ink-3); }
  .nets button { padding: 3px 9px; border: 1px solid var(--seam-strong); border-radius: var(--r1); }
  .nets .on { border-color: var(--ink-3); background: var(--cloud-high); color: var(--ink); }
  .note { color: var(--ink-2); margin-block: 16px; }
</style>
