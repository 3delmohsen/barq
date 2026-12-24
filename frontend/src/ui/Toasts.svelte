<script lang="ts">
  import { fly } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { t } from '../lib/i18n.svelte';
  import { dismiss, store } from '../lib/store.svelte';
  const ms = matchMedia('(prefers-reduced-motion: reduce)').matches ? 0 : 160;
</script>

<div class="toasts" role="status">
  {#each store.toasts as x (x.id)}
    <div class={['toast', { bad: x.bad }]} transition:fly={{ y: 12, duration: ms }}>
      <div class="words"><b>{x.text}</b>{#if x.detail}<bdi>{x.detail}</bdi>{/if}</div>
      {#if x.action}<button class="act" onclick={() => { x.run?.(); dismiss(x.id); }}>{x.action}</button>{/if}
      <button class="tool" aria-label={t('cancel')} onclick={() => dismiss(x.id)}><Icon name="x" size={14} /></button>
    </div>
  {/each}
</div>

<style>
  .toasts { position: fixed; z-index: 50; inset-block-end: 16px; inset-inline-end: 16px; display: grid; gap: 8px; width: min(360px, calc(100vw - 32px)); }
  .toast { display: flex; align-items: center; gap: 6px; padding: 8px 6px; padding-inline-start: 14px; background: var(--cloud-high); border: 1px solid var(--seam-strong); border-radius: var(--r2); box-shadow: var(--lift); }
  .words { flex: 1; min-width: 0; display: grid; }
  .words b { font-weight: 600; }
  .words bdi { color: var(--ink-2); font-size: 12.5px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; text-align: start; }
  .bad b { color: var(--ember); }
  .act { height: 30px; padding: 0 10px; border-radius: var(--r1); color: var(--bolt-text); font-weight: 600; white-space: nowrap; }
  .act:hover { background: var(--press); }
</style>
