<script lang="ts">
  let { on, label, onchange }: { on: boolean; label: string; onchange: (v: boolean) => void } = $props();
</script>

<button role="switch" aria-checked={on} aria-label={label} class={{ on }} onclick={() => onchange(!on)}><i></i></button>

<style>
  button { width: 38px; height: 22px; border-radius: 11px; background: var(--well); border: 1px solid var(--seam-strong); position: relative; flex: none; transition: background 0.15s; }
  i { position: absolute; inset-block-start: 3px; inset-inline-start: 3px; width: 14px; height: 14px; border-radius: 50%; background: var(--ink-3); transition: inset-inline-start 0.15s var(--ease), background 0.15s; }
  .on { background: var(--bolt); border-color: transparent; }
  .on i { inset-inline-start: 19px; background: #2a1f00; }
</style>
