<script lang="ts" module>
  // The drawings in /brand are the only ones. Here they just take the colours of the theme.
  import icon from '../../../brand/icon.svg?raw';
  import small from '../../../brand/icon-small.svg?raw';
  import mark from '../../../brand/mark-on-dark.svg?raw';
  import ar from '../../../brand/name-ar-on-dark.svg?raw';
  import en from '../../../brand/name-en-on-dark.svg?raw';

  const themed = (svg: string) => svg.replaceAll('#e9edf5', 'var(--ink)').replaceAll('#ffc940', 'var(--bolt)');
  const names = { ar: themed(ar), en: themed(en) };
  const bare = themed(mark);
</script>

<script lang="ts">
  import { store } from '../lib/store.svelte';

  let { size = 24, only = '' }: { size?: number; only?: '' | 'mark' } = $props();
</script>

{#if only === 'mark'}
  <span class="mark" style:width="{size}px" aria-hidden="true">{@html bare}</span>
{:else}
  <span class="brand" style:--size="{size}px">
    <span class="icon" aria-hidden="true">{@html size > 40 ? icon : small}</span>
    <span class={['name', store.settings.lang]}>{@html names[store.settings.lang === 'ar' ? 'ar' : 'en']}</span>
  </span>
{/if}

<style>
  .brand { display: inline-flex; align-items: center; gap: calc(var(--size) * 0.36); }
  .icon { width: var(--size); height: var(--size); }
  .name { height: calc(var(--size) * 0.86); }
  .name :global(svg) { height: 100%; }
  /* The dots above the qaf and the tail of the q are not the middle of the word. */
  .en { translate: 0 6%; }
  span :global(svg) { display: block; }

  /* Its own margin inside the drawing would set it in from the text below. */
  .mark { display: block; margin-inline-start: -11px; }

  /* Once, when the empty list opens: the bolt falls and the tray takes it. */
  .mark :global(path:first-child) { animation: fall 0.38s cubic-bezier(0.5, 0, 0.9, 0.5) 0.15s both; }
  .mark :global(path:last-child), .mark :global(path:nth-child(2)) { animation: take 0.34s ease-out 0.51s; }
  @keyframes fall { from { transform: translateY(-46px); opacity: 0; } }
  @keyframes take { 35% { transform: translateY(4px); } }
</style>