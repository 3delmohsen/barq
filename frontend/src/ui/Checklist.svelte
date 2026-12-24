<script lang="ts" module>
  export interface Entry { id: number; name: string; folder?: string; note?: string }
  interface Line { key: string; name: string; note?: string; head: boolean; inner: boolean; of: Entry[] }
</script>

<script lang="ts">
  // Choose some of many: the files of a torrent, or the videos of a list.
  import type { SvelteSet } from 'svelte/reactivity';
  import Icon from './Icon.svelte';
  import { t } from '../lib/i18n.svelte';

  let { entries, chosen, label, sum = '' }: { entries: Entry[]; chosen: SvelteSet<number>; label: string; sum?: string } = $props();
  let query = $state('');
  let room = $state(400);
  let at = $state(0); // the one row that Tab stops at
  let last = -1;
  let box: HTMLElement;

  const q = $derived(query.trim().toLowerCase());
  const found = $derived(q ? entries.filter((e) => ((e.folder ?? '') + e.name).toLowerCase().includes(q)) : entries);
  // A folder gets a line of its own, so that a whole season is one click.
  const lines = $derived.by<Line[]>(() => {
    const folders = new Map<string, Entry[]>();
    for (const e of found) {
      const f = e.folder ?? '';
      if (folders.has(f)) folders.get(f)!.push(e); else folders.set(f, [e]);
    }
    const out: Line[] = [];
    for (const [f, of] of folders) {
      if (f) out.push({ key: 'f' + f, name: f, head: true, inner: false, of });
      for (const e of of) out.push({ key: String(e.id), name: e.name, note: e.note, head: false, inner: !!f, of: [e] });
    }
    return out;
  });
  const count = (of: Entry[]) => of.reduce((n, e) => n + (chosen.has(e.id) ? 1 : 0), 0);
  const shown = $derived(lines.slice(0, room).map((x) => ({ ...x, n: count(x.of) })));
  const picked = $derived(count(found));
  const every = $derived(found.length > 0 && picked === found.length);

  const set = (list: Entry[], on: boolean) => { for (const e of list) if (on) chosen.add(e.id); else chosen.delete(e.id); };
  function click(e: MouseEvent, i: number) {
    const on = (e.currentTarget as HTMLInputElement).checked;
    // Shift takes everything between this row and the one before it.
    set(e.shiftKey && last >= 0 ? shown.slice(Math.min(last, i), Math.max(last, i) + 1).filter((x) => !x.head).flatMap((x) => x.of) : shown[i].of, on);
    last = at = i;
  }
  function onkeydown(e: KeyboardEvent) {
    const by = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0;
    if (!by) return;
    e.preventDefault();
    at = Math.max(0, Math.min(shown.length - 1, at + by));
    box.querySelectorAll('input')[at]?.focus();
  }
</script>

<div class="all">
  <div class="top">
    <label><input type="checkbox" checked={every} indeterminate={picked > 0 && !every} onchange={(e) => set(found, e.currentTarget.checked)} />{t('all')}
      <span class="dial">{chosen.size} / {entries.length}</span></label>
    {#if entries.length > 12}
      <span class="find"><Icon name="search" size={14} /><input type="search" dir="auto" spellcheck="false" placeholder={t('filter')} aria-label={t('filter')} bind:value={query} oninput={() => { last = -1; at = 0; }} /></span>
    {/if}
    {#if sum}<b class="dial">{sum}</b>{/if}
  </div>
  <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
  <div class="rows" role="group" aria-label={label} bind:this={box} {onkeydown}>
    {#each shown as x, i (x.key)}
      <label class={['one', { off: !x.n, head: x.head, inner: x.inner }]} title={x.name}>
        <input type="checkbox" checked={x.n === x.of.length} indeterminate={x.n > 0 && x.n < x.of.length} tabindex={i === at ? 0 : -1} onclick={(e) => click(e, i)} />
        <span class="name"><bdi>{x.name}</bdi></span>
        {#if x.head}<span class="dial">{x.n} / {x.of.length}</span>{:else if x.note}<span class="dial">{x.note}</span>{/if}
      </label>
    {:else}
      <p>{t('noMatch')}</p>
    {/each}
    {#if lines.length > room}<button class="btn quiet" onclick={() => { room += 1000; }}>{t('more')}</button>{/if}
  </div>
</div>

<style>
  .all { border: 1px solid var(--seam); border-radius: var(--r2); background: var(--well); overflow: hidden; }
  .top { display: flex; align-items: center; gap: 14px; height: 40px; padding: 0 12px; border-block-end: 1px solid var(--seam); }
  .top label { display: flex; align-items: center; gap: 9px; font-weight: 600; white-space: nowrap; }
  .top label span { color: var(--ink-3); font-weight: 400; }
  .top b { margin-inline-start: auto; font-size: 15px; font-weight: 600; white-space: nowrap; }
  .find { display: flex; align-items: center; gap: 7px; flex: 1; min-width: 0; height: 28px; padding-inline: 9px; border: 1px solid var(--seam); border-radius: var(--r1); color: var(--ink-3); }
  .find:focus-within { border-color: var(--bolt); }
  .find input { flex: 1; min-width: 0; background: none; border: 0; outline: none; color: var(--ink); }
  .rows { max-height: 248px; overflow-y: auto; padding: 4px; }
  .one { display: flex; align-items: center; gap: 9px; min-height: 32px; padding: 4px 8px; border-radius: var(--r1); content-visibility: auto; contain-intrinsic-size: auto 32px; }
  .one:hover { background: var(--hover); }
  .one:has(:focus-visible) { outline: 2px solid var(--bolt); outline-offset: -2px; }
  .one .name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .one .dial { color: var(--ink-3); font-size: 12.5px; white-space: nowrap; }
  .head { font-weight: 600; }
  .inner { padding-inline-start: 32px; }
  .off .name { color: var(--ink-3); }
  input[type='checkbox'] { flex: none; width: 15px; height: 15px; margin: 0; accent-color: var(--bolt); }
  input[type='checkbox']:focus-visible { outline: none; }
  .top input[type='checkbox']:focus-visible { outline: 2px solid var(--bolt); outline-offset: 2px; }
  p { padding: 20px; text-align: center; color: var(--ink-3); }
  .btn { display: flex; margin: 4px auto; }
</style>
