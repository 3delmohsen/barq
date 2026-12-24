<script lang="ts">
  import Switch from './Switch.svelte';
  import { t } from '../lib/i18n.svelte';
  let { on, value, onchange }: { on: boolean; value: number; onchange: (on: boolean, value: number) => void } = $props();
  const MB = 1 << 20;
  const presets = [0.5, 1, 2, 5, 10, 20];
  function set(text: string) {
    const v = parseFloat(text.replace(',', '.'));
    if (v > 0) onchange(true, Math.round(v * MB));
  }
</script>

<div class="panel">
  <label class="row"><span>{t('limit')}</span><Switch {on} label={t('limit')} onchange={(v) => onchange(v, value)} /></label>
  <div class="presets">
    {#each presets as p (p)}<button class={['dial', { on: on && value === p * MB }]} onclick={() => onchange(true, p * MB)}>{p}</button>{/each}
  </div>
  <label class="own"><input class="field dial" dir="ltr" inputmode="decimal" value={+(value / MB).toFixed(2)} aria-label={t('limit')}
    onchange={(e) => set(e.currentTarget.value)} /><span class="dial">MB/s</span></label>
</div>

<style>
  .panel { padding: 8px; display: grid; gap: 10px; }
  .row { display: flex; justify-content: space-between; align-items: center; }
  .presets { display: grid; grid-template-columns: repeat(6, 1fr); gap: 4px; direction: ltr; }
  .presets button { height: 30px; border-radius: var(--r1); background: var(--well); color: var(--ink-2); }
  .presets button:hover { color: var(--ink); background: var(--press); }
  .presets .on { background: var(--bolt); color: #2a1f00; font-weight: 600; }
  .own { display: flex; align-items: center; gap: 8px; direction: ltr; color: var(--ink-2); }
</style>
