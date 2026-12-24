<script lang="ts">
  import { slide } from 'svelte/transition';
  import Icon, { type IconName } from './Icon.svelte';
  import Popover from './Popover.svelte';
  import MenuItem from './MenuItem.svelte';
  import Weave from './Weave.svelte';
  import { api } from '../lib/api';
  import { count, errorText, t } from '../lib/i18n.svelte';
  import { attempt, openTorrent, remove, store, toast } from '../lib/store.svelte';
  import { duration, ext, percent, size, speed, when } from '../lib/format';
  import type { Item } from '../lib/types';

  let { item, open, selected, onpick }: { item: Item; open: boolean; selected: boolean; onpick: (e: MouseEvent) => void } = $props();
  let sum = $state('');
  let busy = $state(false);

  const p = $derived(store.progress.get(item.id));
  const total = $derived(p?.size ?? item.size);
  const bytes = $derived(p?.bytes ?? item.bytes);
  const pct = $derived(percent(bytes, total));
  const live = $derived(item.status === 'running');
  const done = $derived(item.status === 'done');
  const eta = $derived(p && p.speed > 0 && total > 0 ? duration((total - bytes) / p.speed) : '');
  const tone = $derived(live ? 'live' : item.status === 'failed' ? 'bad' : 'still');
  const kind = $derived(item.torrent ? 'BT' : ext(item.name));
  const host = $derived(item.torrent ? t('torrent') : item.host);
  const calm = matchMedia('(prefers-reduced-motion: reduce)').matches ? 0 : 140;

  const action: { icon: IconName; text: string; run: () => void } = $derived(
    live || item.status === 'queued' ? { icon: 'pause', text: t('pause'), run: () => void api.pause([item.id]) }
    : done ? { icon: 'folder', text: t('folder'), run: () => void attempt(api.showFile(item.id)) }
    : item.err === 'link_expired' ? { icon: 'link', text: t('relink'), run: relink }
    : item.err === 'login' ? { icon: 'key', text: t('loginTitle'), run: () => { store.dialog = { kind: 'login', id: item.id }; } }
    : item.err === 'changed' || item.err === 'hash_mismatch' ? { icon: 'retry', text: t('restart'), run: () => void attempt(api.restart(item.id)) }
    : item.status === 'paused' ? { icon: 'play', text: t('resume'), run: () => void api.resume([item.id]) }
    : { icon: 'retry', text: t('retry'), run: () => void api.resume([item.id]) },
  );
  const go = (close: () => void, f: () => void) => () => { close(); f(); };
  function relink() { store.dialog = { kind: 'relink', id: item.id }; }
  function copy(text: string) { void api.copy(text); toast({ text: t('copied') }, 2000); }
  async function compute() {
    busy = true;
    sum = (await attempt(api.hash(item.id, 'sha256'))) ?? '';
    busy = false;
  }
  const retryIn = $derived.by(() => {
    void store.items; void store.history;
    return duration(Math.max(1, (+new Date(item.retryAt) - Date.now()) / 1000));
  });
</script>

<article id="i-{item.id}" class={{ selected, open, done }}>
  <div class="row" role="button" tabindex="0" aria-expanded={open} onclick={onpick}
    onkeydown={(e) => { if (e.target === e.currentTarget && e.key === 'Enter' && !done) onpick(e as unknown as MouseEvent); }}
    ondblclick={() => { if (done) void attempt(api.openFile(item.id)); }}>
    <span class={[`kind dial ${item.category}`, { long: kind.length > 4 }]}>{kind || '?'}</span>
    <div class="body">
      <div class="line">
        <bdi class="name" title={item.name}>{item.name}</bdi>
        {#if live}
          <span class="now dial">{p?.muxing || p?.preparing || p?.checking ? '' : speed(p?.speed ?? 0)}</span>
        {:else if done}
          <span class="meta dial">{size(item.size)}</span>
        {/if}
      </div>
      {#if !done && !open}<Weave segs={p?.segs} size={total} {bytes} {tone} label={item.name} />{/if}
      <div class="line meta">
        {#if done}
          <span>{host}</span><span class="dial">{when(item.finished)}</span>
        {:else if item.status === 'failed'}
          <span class="bad">{errorText(item.err)}</span>
        {:else if item.status === 'waiting'}
          <span>{item.err === 'bt_nobody' ? t('waitingPeers') : t('waitingNet')} {t('within')} {retryIn}</span>
        {:else}
          <span>
            {#if p?.muxing}{t('joining')}
            {:else if p?.preparing}{item.torrent ? t('askingHolds') : t('findingVideo')}
            {:else if p?.checking}{t('checkingDisk')}
            {:else if live && !bytes}{t('starting')}
            {:else if total > 0}<span class="dial">{size(bytes)} / {size(total)}</span>
            {:else if bytes > 0}<span class="dial">{size(bytes)}</span>
            {:else}{host}{/if}
            {#if live && p && p.conns > 0 && !p.preparing}<i></i>{count(item.torrent ? 'peers' : 'conns', p.conns)}{/if}
          </span>
          <span>{#if live && eta && !p?.muxing}{eta}{:else if !live && pct > 0}<span class="dial">{pct.toFixed(0)}%</span>{/if}</span>
        {/if}
      </div>
    </div>
    <button class="tool" title={action.text} aria-label={action.text} onclick={(e) => { e.stopPropagation(); action.run(); }}><Icon name={action.icon} size={18} /></button>
    <div role="presentation" onclick={(e) => e.stopPropagation()} ondblclick={(e) => e.stopPropagation()}>
      <Popover width={228}>
        {#snippet trigger(toggle, shown)}
          <button class="tool dots" aria-label={t('menu')} aria-expanded={shown} onclick={toggle}><Icon name="more" /></button>
        {/snippet}
        {#snippet children(close)}
          {#if done}
            <MenuItem icon="check" text={t('open')} hint="Enter" onclick={go(close, () => void attempt(api.openFile(item.id)))} />
            {#if !item.torrent && /\.torrent$/i.test(item.name)}<MenuItem icon="peers" text={t('inside')} onclick={go(close, async () => openTorrent(await attempt(api.inside(item.id))))} />{/if}
          {:else if !live}
            <MenuItem icon="play" text={t('startNow')} onclick={go(close, () => void api.resume([item.id], true))} />
          {/if}
          {#if item.status === 'queued'}
            <MenuItem icon="up" text={t('first')} onclick={go(close, () => { const first = [...store.items.values()].filter((i) => i.status === 'queued').sort((a, b) => a.order - b.order)[0]; void api.move(item.id, first.id); })} />
          {/if}
          <MenuItem icon="folder" text={t('folder')} onclick={go(close, () => void attempt(api.showFile(item.id)))} />
          <MenuItem icon="copy" text={t('copyLink')} onclick={go(close, () => copy(item.url))} />
          {#if item.page}<MenuItem icon="globe" text={t('page')} onclick={go(close, () => void attempt(api.openPage(item.id)))} />{/if}
          {#if !done && !live && !item.video && !item.torrent}<MenuItem icon="link" text={t('relink')} onclick={go(close, relink)} />{/if}
          {#if !live}<MenuItem icon="retry" text={t('restart')} onclick={go(close, () => void attempt(api.restart(item.id)))} />{/if}
          <hr />
          <MenuItem icon="x" text={t('remove')} hint="Del" onclick={go(close, () => remove([item.id], false))} />
          {#if done}<MenuItem icon="bin" text={t('removeFile')} bad onclick={go(close, () => remove([item.id], true))} />{/if}
        {/snippet}
      </Popover>
    </div>
  </div>

  {#if open}
    <div class="more" transition:slide={{ duration: calm }}>
      {#if !done}
        <Weave big segs={p?.segs} size={total} {bytes} {tone} label={item.name} />
        {#if live && !item.resumable && bytes > 0}<p class="tip">{t('noResume')}</p>{/if}
      {/if}
      <dl>
        <div><dt>{t('source')}</dt><dd><bdi dir="ltr" title={item.url}>{item.url}</bdi></dd></div>
        {#if item.status === 'failed' && item.errText}<div><dt>{t('reason')}</dt><dd><bdi dir="ltr" title={item.errText}>{item.errText.replace(/^[a-z_]+: /, '')}</bdi></dd></div>{/if}
        <div><dt>{t('savedIn')}</dt><dd><bdi dir="ltr" title={item.dir}>{item.dir}</bdi></dd></div>
        {#if done && item.avgSpeed}<div><dt>{t('avg')}</dt><dd class="dial">{speed(item.avgSpeed)}</dd></div>{/if}
        {#if p?.total}<div><dt>{t('parts')}</dt><dd class="dial">{p.parts} / {p.total}</dd></div>{/if}
        {#if live && item.torrent && p?.up !== undefined}<div><dt>{t('upSpeed')}</dt><dd class="dial">{speed(p.up)}</dd></div>{/if}
        {#if done && !item.torrent}
          <div><dt>{t('check')}</dt><dd>
            {#if sum}<button class="sum dial" title={t('copied')} onclick={() => copy(sum)}>{sum}</button>
            {:else}<button class="text" disabled={busy} onclick={compute}>{busy ? t('checking') : t('checkRun')}</button>{/if}
          </dd></div>
        {/if}
      </dl>
    </div>
  {/if}
</article>

<style>
  article { border-radius: var(--r2); border: 1px solid transparent; }
  .selected { background: var(--hover); }
  .open { background: var(--cloud); border-color: var(--seam); margin-block: 4px; }
  .row { display: grid; grid-template-columns: 46px minmax(0, 1fr) 32px 28px; align-items: center; gap: 12px; padding: 9px 8px 9px 12px; padding-inline: 12px 8px; border-radius: var(--r2); }
  article:not(.open) .row:hover { background: var(--hover); }
  .row:focus-visible { outline-offset: -2px; }
  .kind { display: grid; place-items: center; height: 38px; border-radius: var(--r1); background: var(--well); color: var(--ink-2); font-size: 13px; font-weight: 600; letter-spacing: 0.02em; }
  .long { font-size: 11px; }
  .done .kind { background: none; border: 1px solid var(--seam-strong); }
  .body { display: grid; gap: 4px; min-width: 0; }
  .line { display: flex; justify-content: space-between; align-items: baseline; gap: 16px; min-width: 0; }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 600; font-size: 14px; }
  .now { font-size: 15px; font-weight: 600; color: var(--bolt-text); white-space: nowrap; }
  .meta { color: var(--ink-3); font-size: 12.5px; }
  .meta > span { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .meta i { display: inline-block; width: 3px; height: 3px; border-radius: 50%; background: var(--ink-4); margin-inline: 7px; vertical-align: middle; }
  .bad { color: var(--ember); white-space: normal !important; }
  .dots { width: 28px; color: var(--ink-3); }
  hr { border: 0; border-block-start: 1px solid var(--seam); margin: 5px 8px; }
  .more { padding: 2px 12px 14px; padding-inline-start: 70px; }
  .tip { color: var(--ink-2); margin-block-start: 8px; }
  dl { display: grid; gap: 4px; margin-block-start: 12px; }
  dl div { display: grid; grid-template-columns: 92px minmax(0, 1fr); gap: 12px; }
  dt { color: var(--ink-3); }
  dd { min-width: 0; color: var(--ink-2); display: flex; }
  dd bdi { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; user-select: text; }
  .text { color: var(--bolt-text); }
  .text:hover { text-decoration: underline; }
  .sum { overflow: hidden; text-overflow: ellipsis; font-size: 12.5px; }
</style>
