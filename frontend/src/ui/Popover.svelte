<script lang="ts">
  import type { Snippet } from 'svelte';
  let { trigger, children, end = true, up = false, width = 220 }: {
    trigger: Snippet<[() => void, boolean]>; children: Snippet<[() => void]>; end?: boolean; up?: boolean; width?: number;
  } = $props();
  let open = $state(false);
  let root: HTMLElement;
  let above = $state(false);

  function toggle() {
    open = !open;
    if (open) above = up || root.getBoundingClientRect().bottom > innerHeight - 280;
  }
  const close = () => { open = false; };
</script>

<svelte:window
  onpointerdown={(e) => { if (open && !root.contains(e.target as Node)) close(); }}
  onkeydowncapture={(e) => { if (open && e.key === 'Escape') { e.stopPropagation(); close(); } }}
  onblur={close}
/>

<div class="root" bind:this={root}>
  {@render trigger(toggle, open)}
  {#if open}
    <div class={['panel', { end, above }]} style:width="{width}px">{@render children(close)}</div>
  {/if}
</div>

<style>
  .root { position: relative; }
  .panel {
    position: absolute; z-index: 30; inset-block-start: calc(100% + 6px); inset-inline-start: 0;
    background: var(--cloud-high); border: 1px solid var(--seam-strong); border-radius: var(--r2); box-shadow: var(--lift);
    padding: 6px; animation: in 0.12s var(--ease);
  }
  .end { inset-inline: auto 0; }
  .above { inset-block: auto calc(100% + 6px); }
  @keyframes in { from { opacity: 0; transform: translateY(-4px); } }
</style>
