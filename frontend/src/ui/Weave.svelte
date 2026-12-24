<script lang="ts">
  // The file as a strip of cloth: every connection is a thread that fills its
  // own place. This replaces the usual progress bar everywhere.
  import type { Seg } from '../lib/types';
  let { segs, size, bytes, big = false, tone = 'live', label = '' }: {
    segs?: Seg[]; size: number; bytes: number; big?: boolean; tone?: 'live' | 'still' | 'bad'; label?: string;
  } = $props();
  const known = $derived(size > 0);
  const threads = $derived(known && segs?.length ? segs : null);
</script>

<div class={[`weave ${tone}`, { big }]} role="progressbar" aria-label={label} aria-valuemin="0" aria-valuemax="100"
  aria-valuenow={known ? Math.floor((bytes / size) * 100) : undefined}>
  {#if threads}
    {#each threads as g (g.s)}
      <i class="place" style:inset-inline-start="{(g.s / size) * 100}%" style:width="{((g.e - g.s) / size) * 100}%">
        <b class={{ on: g.on && g.p < g.e }} style:width="{((g.p - g.s) / Math.max(1, g.e - g.s)) * 100}%"></b>
      </i>
    {/each}
  {:else if known}
    <i class="place" style:inset-inline-start="0" style:width="100%"><b class={{ on: tone === 'live' }} style:width="{Math.min(100, (bytes / size) * 100)}%"></b></i>
  {:else if tone === 'live'}
    <span class="unknown"></span>
  {/if}
</div>

<style>
  .weave { position: relative; height: 6px; background: var(--well); border-radius: 3px; overflow: hidden; }
  .big { height: 34px; border-radius: var(--r1); }
  .place { position: absolute; inset-block: 0; }
  .big .place { border-inline-end: 1px solid var(--sky); }
  b { position: absolute; inset-block: 0; inset-inline-start: 0; background: var(--bolt-dim); transition: width 0.22s linear; }
  .still b { background: var(--rain); }
  .bad b { background: color-mix(in srgb, var(--ember) 55%, var(--well)); }
  .live b.on::after { content: ''; position: absolute; inset-block: 0; inset-inline-end: 0; width: max(2px, min(22px, 40%)); background: var(--bolt); opacity: 0.95; }
  .live b.on { background: color-mix(in srgb, var(--bolt) 62%, var(--bolt-dim)); }
  .unknown { position: absolute; inset-block: 0; width: 28%; background: var(--bolt); border-radius: 3px; animation: wander 1.6s ease-in-out infinite alternate; }
  @keyframes wander { from { inset-inline-start: 0; } to { inset-inline-start: 72%; } }
</style>
