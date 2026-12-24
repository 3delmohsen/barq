<script lang="ts">
  import Icon from './Icon.svelte';
  import Popover from './Popover.svelte';
  import MenuItem from './MenuItem.svelte';
  import LimitPanel from './LimitPanel.svelte';
  import { api } from '../lib/api';
  import { locale, t, type Key } from '../lib/i18n.svelte';
  import { change, ids, store } from '../lib/store.svelte';
  import { duration, parts, size, speed } from '../lib/format';

  const W = 600, H = 84;
  const active = $derived(store.running.length > 0);
  const top = $derived(Math.max(...store.history, 256 * 1024) * 1.15);
  const line = $derived(store.history.map((v, i) => `${((i / (store.history.length - 1)) * W).toFixed(1)},${(H - (v / top) * H).toFixed(1)}`).join(' L'));
  const big = $derived(parts(store.speed));
  const eta = $derived(store.left > 0 && store.speed > 0 ? duration(store.left / store.speed) : '');
  const canResume = $derived(!active && ids('paused').length > 0);
  const canPause = $derived(active || ids('queued', 'waiting').length > 0);
  const powers = ['', 'sleep', 'hibernate', 'shutdown'];
  const powerName = (p: string) => t((p || 'nothing') as Key);
  function setPower(p: string) { store.power = p; void api.power(p); }
</script>

<section class={{ active }}>
  {#if active}
    <svg class="rain" viewBox="0 0 {W} {H}" preserveAspectRatio="none" aria-hidden="true">
      <path class="fill" d="M0,{H} L{line} L{W},{H} Z" /><path class="line" d="M{line}" />
    </svg>
  {/if}
  <div class="now">
    {#if active}
      <p class="speed dial"><b>{big[0]}</b><span>{big[1]}/s</span></p>
      {#if store.left > 0}
        <p class="rest">{#if locale.lang === 'ar'}{t('left')}{' '}{/if}<span class="dial">{size(store.left)}</span>{#if locale.lang === 'en'}{' '}{t('left')}{/if}{#if eta}<i></i>{eta}{/if}</p>
      {/if}
    {:else}
      <p class="idle">{t('idle')}</p>
      {#if store.items.size}<p class="rest">{t('idleHint')}</p>{/if}
    {/if}
  </div>
  <div class="acts">
    {#if canPause}
      <button class="btn" onclick={() => api.pauseAll()}><Icon name="pause" />{t('pauseAll')}</button>
    {:else if canResume}
      <button class="btn" onclick={() => api.resumeAll()}><Icon name="play" />{t('resumeAll')}</button>
    {/if}
    <Popover width={250}>
      {#snippet trigger(toggle, open)}
        <button class={['btn', { lit: store.settings.limitOn }]} aria-expanded={open} onclick={toggle}>
          <Icon name="gauge" />{#if store.settings.limitOn}<span class="dial">{speed(store.settings.limit)}</span>{:else}{t('limitOff')}{/if}
        </button>
      {/snippet}
      {#snippet children()}
        <LimitPanel on={store.settings.limitOn} value={store.settings.limit} onchange={(limitOn, limit) => change({ limitOn, limit })} />
      {/snippet}
    </Popover>
    <Popover width={210}>
      {#snippet trigger(toggle, open)}
        <button class={['btn', { lit: store.power !== '' }]} aria-expanded={open} title={t('whenDone')} onclick={toggle}>
          <Icon name="clock" />{store.power ? powerName(store.power) : t('whenDone')}
        </button>
      {/snippet}
      {#snippet children(close)}
        {#each powers as p (p)}<MenuItem text={powerName(p)} on={store.power === p} onclick={() => { setPower(p); close(); }} />{/each}
      {/snippet}
    </Popover>
    <button class="tool" title={t('mini')} aria-label={t('mini')} onclick={() => api.mini()}><Icon name="mini" /></button>
  </div>
</section>

<style>
  section { position: relative; flex: none; display: flex; align-items: center; justify-content: space-between; gap: 16px; min-height: 64px; padding: 8px 20px; border-block-end: 1px solid var(--seam); transition: min-height 0.2s var(--ease); }
  .active { min-height: 112px; }
  .rain { position: absolute; inset-inline: 0; inset-block-end: 0; width: 100%; height: 84px; }
  :global([dir='rtl']) .rain { transform: scaleX(-1); }
  .fill { fill: color-mix(in srgb, var(--rain) 15%, transparent); }
  .line { fill: none; stroke: color-mix(in srgb, var(--rain) 70%, transparent); stroke-width: 1.5; vector-effect: non-scaling-stroke; }
  .now, .acts { position: relative; }
  .speed { display: inline-flex; align-items: baseline; gap: 7px; line-height: 1; }
  .speed b { font-size: 44px; font-weight: 600; letter-spacing: -0.02em; }
  .speed span { font-size: 16px; color: var(--ink-2); }
  .rest { color: var(--ink-2); margin-block-start: 4px; }
  .rest i { display: inline-block; width: 3px; height: 3px; border-radius: 50%; background: var(--ink-3); margin-inline: 8px; vertical-align: middle; }
  .idle { font-size: 16px; font-weight: 600; }
  .idle + .rest { margin-block-start: 0; color: var(--ink-3); }
  .acts { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; justify-content: flex-end; }
  .btn { background: var(--cloud); }
  .lit { color: var(--bolt-text); border-color: color-mix(in srgb, var(--bolt) 45%, transparent); }
</style>
