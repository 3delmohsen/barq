<script lang="ts">
  import Brand from './Brand.svelte';
  import Row from './Row.svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api';
  import { t, type Key } from '../lib/i18n.svelte';
  import { remove, store } from '../lib/store.svelte';
  import type { Item } from '../lib/types';

  let { query }: { query: string } = $props();
  let category = $state('');
  let limit = $state(60);
  let anchor = '';

  const q = $derived(query.trim().toLowerCase());
  const all = $derived([...store.items.values()]);
  const categories = $derived(['Video', 'Music', 'Images', 'Documents', 'Programs', 'Compressed', 'Other'].filter((c) => all.some((i) => i.category === c)));
  const found = $derived(all.filter((i) => (!category || i.category === category) && (!q || i.name.toLowerCase().includes(q) || i.host.includes(q))));

  const day = (i: Item) => {
    const d = new Date(i.finished), n = new Date();
    n.setHours(0, 0, 0, 0);
    return +d >= +n ? 'g_today' : +d >= +n - 86400000 ? 'g_yesterday' : 'g_older';
  };
  const groups = $derived.by(() => {
    const g: Record<string, Item[]> = { g_running: [], g_attention: [], g_queued: [], g_paused: [], g_today: [], g_yesterday: [], g_older: [] };
    for (const i of found) {
      g[i.status === 'running' ? 'g_running' : i.status === 'failed' ? 'g_attention' : i.status === 'queued' || i.status === 'waiting' ? 'g_queued' : i.status === 'paused' ? 'g_paused' : day(i)].push(i);
    }
    for (const k of ['g_running', 'g_attention', 'g_queued', 'g_paused']) g[k].sort((a, b) => a.order - b.order);
    for (const k of ['g_today', 'g_yesterday', 'g_older']) g[k].sort((a, b) => +new Date(b.finished) - +new Date(a.finished));
    let room = limit;
    const out: { key: Key; items: Item[]; count: number }[] = [];
    for (const [key, items] of Object.entries(g)) {
      if (items.length && room > 0) out.push({ key: key as Key, items: items.slice(0, room), count: items.length });
      room -= items.length;
    }
    return out;
  });
  const flat = $derived(groups.flatMap((g) => g.items.map((i) => i.id)));

  export function selectAll() { found.forEach((i) => store.selected.add(i.id)); }
  export function step(by: number, extend: boolean) {
    const last = [...store.selected].pop();
    const at = last ? flat.indexOf(last) : by > 0 ? -1 : flat.length;
    const id = flat[Math.max(0, Math.min(flat.length - 1, at + by))];
    if (!id) return;
    if (!extend) store.selected.clear();
    store.selected.add(id);
    anchor = id;
    document.getElementById('i-' + id)?.scrollIntoView({ block: 'nearest' });
  }
  function pick(id: string, e: MouseEvent) {
    if (e.shiftKey && anchor) {
      const [a, b] = [flat.indexOf(anchor), flat.indexOf(id)].sort((x, y) => x - y);
      store.selected.clear();
      flat.slice(a, b + 1).forEach((x) => store.selected.add(x));
      return;
    }
    anchor = id;
    if (e.ctrlKey || e.metaKey) {
      if (!store.selected.delete(id)) store.selected.add(id);
      return;
    }
    store.selected.clear();
    store.selected.add(id);
  }
  const many = $derived(store.selected.size > 1);
</script>

<main role="presentation" onclick={(e) => { if (e.target === e.currentTarget) store.selected.clear(); }}>
  {#if !all.length}
    <div class="empty">
      <Brand only="mark" size={92} />
      <h1>{t('emptyTitle')}</h1>
      <p>{t('emptyText')}</p>
      <button class="ext" onclick={() => { store.section = 's_browser'; store.view = 'settings'; }}>
        <Icon name="globe" size={20} /><span><b>{t('emptyExt')}</b>{t('emptyExtText')}</span>
      </button>
    </div>
  {:else}
    {#if categories.length > 1}
      <nav aria-label={t('all')}>
        <button class={{ on: !category }} aria-pressed={!category} onclick={() => { category = ''; }}>{t('all')}</button>
        {#each categories as c (c)}
          <button class={{ on: category === c }} aria-pressed={category === c} onclick={() => { category = category === c ? '' : c; }}>{t(c as Key)}</button>
        {/each}
      </nav>
    {/if}
    {#each groups as g (g.key)}
      <section>
        <h2 class={{ warn: g.key === 'g_attention' }}>{t(g.key)}<span class="dial">{g.count}</span></h2>
        {#each g.items as item (item.id)}
          <Row {item} open={!many && store.selected.has(item.id)} selected={store.selected.has(item.id)} onpick={(e) => pick(item.id, e)} />
        {/each}
      </section>
    {:else}
      <p class="none">{t('noMatch')}</p>
    {/each}
    {#if found.length > limit}<button class="btn quiet more" onclick={() => { limit += 200; }}>{t('more')}</button>{/if}
  {/if}
</main>

{#if many}
  <div class="bulk">
    <span><b class="dial">{store.selected.size}</b> {t('selected')}</span>
    <button class="btn quiet" onclick={() => api.resume([...store.selected])}><Icon name="play" />{t('resume')}</button>
    <button class="btn quiet" onclick={() => api.pause([...store.selected])}><Icon name="pause" />{t('pause')}</button>
    <button class="btn quiet" onclick={() => remove([...store.selected], false)}><Icon name="bin" />{t('remove')}</button>
    <button class="tool" aria-label={t('cancelSel')} title={t('cancelSel')} onclick={() => store.selected.clear()}><Icon name="x" /></button>
  </div>
{/if}

<style>
  main { flex: 1; overflow-y: auto; overflow-x: hidden; padding: 12px 12px 72px; scrollbar-gutter: stable; }
  nav { display: flex; flex-wrap: wrap; gap: 4px; padding: 0 4px 6px; }
  nav button { height: 28px; padding: 0 11px; border-radius: 14px; color: var(--ink-3); }
  nav button:hover { background: var(--hover); color: var(--ink); }
  nav .on { background: var(--press); color: var(--ink); font-weight: 600; }
  section { margin-block-start: 10px; }
  h2 { font-size: 12.5px; font-weight: 600; color: var(--ink-3); padding: 4px 12px; display: flex; gap: 8px; }
  h2 span { font-weight: 400; }
  .warn { color: var(--ember); }
  .none { padding: 48px; text-align: center; color: var(--ink-3); }
  .more { display: flex; margin: 12px auto; }
  .empty { max-width: 440px; margin: 9vh auto 0; padding: 0 16px; }
  h1 { font-size: 28px; font-weight: 700; line-height: 1.3; margin-block-start: 22px; }
  .empty p { color: var(--ink-2); font-size: 15px; margin-block: 6px 28px; }
  .ext { display: flex; gap: 14px; align-items: center; width: 100%; padding: 14px 16px; text-align: start; border: 1px solid var(--seam-strong); border-radius: var(--r2); background: var(--cloud); color: var(--ink-2); }
  .ext:hover { background: var(--cloud-high); }
  .ext b { display: block; color: var(--ink); }
  .bulk { position: fixed; z-index: 20; inset-block-end: 16px; inset-inline-start: 50%; translate: -50% 0; display: flex; align-items: center; gap: 2px; padding: 5px 6px; padding-inline-start: 16px; background: var(--cloud-high); border: 1px solid var(--seam-strong); border-radius: var(--r2); box-shadow: var(--lift); white-space: nowrap; }
  :global([dir='rtl']) .bulk { translate: 50% 0; }
  .bulk > span { margin-inline-end: 8px; }
</style>
