<script lang="ts">
  import Icon, { type IconName } from './Icon.svelte';
  let { icon, text, hint = '', bad = false, on = false, onclick }: {
    icon?: IconName; text: string; hint?: string; bad?: boolean; on?: boolean; onclick: () => void;
  } = $props();
</script>

<button class={{ bad }} {onclick}>
  <span class="slot">{#if on}<Icon name="check" size={14} />{:else if icon}<Icon name={icon} size={15} />{/if}</span>
  <span class="text">{text}</span>
  {#if hint}<kbd>{hint}</kbd>{/if}
</button>

<style>
  button { display: flex; align-items: center; gap: 8px; width: 100%; min-height: 32px; padding: 0 8px; border-radius: var(--r1); text-align: start; }
  button:hover, button:focus-visible { background: var(--press); }
  .slot { width: 16px; color: var(--ink-3); }
  .text { flex: 1; }
  .bad, .bad .slot { color: var(--ember); }
  kbd { font: 11px var(--dial); color: var(--ink-3); }
</style>
