<script lang="ts">
  import Icon from './ui/Icon.svelte';
  import Weave from './ui/Weave.svelte';
  import { api } from './lib/api';
  import { t } from './lib/i18n.svelte';
  import { store } from './lib/store.svelte';
  import { duration, parts } from './lib/format';

  const big = $derived(parts(store.speed));
  const item = $derived([...store.running].sort((a, b) => (store.progress.get(b.id)?.speed ?? 0) - (store.progress.get(a.id)?.speed ?? 0))[0]);
  const p = $derived(item && store.progress.get(item.id));
  const eta = $derived(store.left > 0 && store.speed > 0 ? duration(store.left / store.speed) : '');
</script>

<div class="mini" role="presentation" ondblclick={() => api.showMain()}>
  <div class="line">
    <span class="dial v"><b>{big[0]}</b> {big[1]}/s</span>
    <span class="eta">{item ? eta : t('idle')}</span>
    <button class="tool" aria-label={store.running.length ? t('pauseAll') : t('resumeAll')} title={store.running.length ? t('pauseAll') : t('resumeAll')}
      onclick={() => (store.running.length ? api.pauseAll() : api.resumeAll())}><Icon name={store.running.length ? 'pause' : 'play'} /></button>
    <button class="tool" aria-label={t('close')} onclick={() => api.mini()}><Icon name="x" size={13} /></button>
  </div>
  <Weave segs={p?.segs} size={p?.size ?? 1} bytes={p?.bytes ?? 0} />
  <bdi>{item?.name ?? ''}</bdi>
</div>

<style>
  .mini { height: 100vh; padding: 5px 12px 8px; display: grid; align-content: space-between; border: 1px solid var(--seam-strong); --wails-draggable: drag; }
  .line { display: flex; align-items: center; gap: 4px; }
  .v { color: var(--ink-2); font-size: 12px; }
  .v b { font-size: 20px; color: var(--ink); font-weight: 600; }
  .eta { flex: 1; text-align: end; color: var(--ink-3); font-size: 12px; white-space: nowrap; }
  .mini .tool { --wails-draggable: no; width: 26px; height: 26px; }
  bdi { font-size: 11.5px; color: var(--ink-3); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-height: 17px; }
</style>
