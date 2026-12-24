<script lang="ts" generics="T extends string | number">
  let { value, options, label, onchange }: {
    value: T; options: { value: T; text: string }[]; label: string; onchange: (v: T) => void;
  } = $props();
</script>

<div role="radiogroup" aria-label={label}>
  {#each options as o (o.value)}
    <button role="radio" aria-checked={o.value === value} class={{ on: o.value === value }} onclick={() => onchange(o.value)}><bdi>{o.text}</bdi></button>
  {/each}
</div>

<style>
  div { display: inline-flex; flex: none; white-space: nowrap; background: var(--well); border: 1px solid var(--seam); border-radius: var(--r1); padding: 2px; }
  button { min-height: 28px; min-width: 34px; padding: 0 11px; border-radius: 4px; color: var(--ink-2); }
  button:hover { color: var(--ink); }
  .on { background: var(--cloud-high); color: var(--ink); font-weight: 600; box-shadow: 0 0 0 1px var(--seam-strong); }
</style>
