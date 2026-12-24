<script lang="ts">
  import { onMount } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import Choice from './Choice.svelte';
  import Checklist, { type Entry } from './Checklist.svelte';
  import LoginForm from './LoginForm.svelte';
  import { api, Oops } from '../lib/api';
  import { count, errorText, t } from '../lib/i18n.svelte';
  import { attempt, decodeName, isMagnet, isVideoPage, reveal, store, toast } from '../lib/store.svelte';
  import { duration, ext, size } from '../lib/format';
  import type { Ask, Probe, Variant } from '../lib/types';

  let { url, ask, info: given }: { url: string; ask?: Ask; info?: Probe } = $props();
  // The props disappear the moment the dialog closes, even if a check is still running.
  // svelte-ignore state_referenced_locally
  const link = url, from = ask, ready = given;
  const magnet = isMagnet(link), page = isVideoPage(link);
  let name = $state(from?.name || (magnet ? decodeName(link) : ''));
  let touched = $state(false);
  let info = $state.raw<Probe | null>(null);
  let failed = $state('');
  let why = $state(''); // what the site itself said
  let searching = $state(false); // for a video in an ordinary page
  let nothing = $state(''); // and why none was found
  let dir = $state('');
  let quality = $state(0);
  let more = $state(false);
  let conns = $state('');
  let hash = $state('');
  let mirrors = $state('');
  let dup = $state('');
  let busy = $state(false);
  let asked = $state(false); // a login was entered already, so it was wrong
  let user = $state('');
  const chosen = new SvelteSet<number>();

  // The quality people chose last time is most likely what they want again.
  const LAST = 'barq.height', SOUND = -1, heights = [2160, 1080, 720, 480];
  const wanted = Number(localStorage.getItem(LAST)) || 1080;
  let want = $state(heights.includes(wanted) || wanted === SOUND ? wanted : 1080);
  const keep = (h: number) => localStorage.setItem(LAST, String(h));

  let stop = () => {};
  let gone = false;
  onMount(() => {
    if (ready) take(ready); else void look();
    return () => { gone = true; stop(); };
  });

  async function look(deep = false) {
    failed = why = nothing = '';
    searching = deep;
    const job = deep ? api.look(link) : api.probe(link, from?.token);
    stop = job.stop;
    try {
      const r = await job.done;
      if (!gone) take(r);
    } catch (e) {
      if (gone) return;
      const code = e instanceof Oops ? e.code : 'other';
      if (deep) nothing = code;
      else {
        failed = code;
        if (code === 'site' && e instanceof Oops) why = e.details.replace(/^site: /, '');
        if (!name && !page) name = decodeName(link);
      }
    }
    searching = false;
  }
  function take(r: Probe) {
    info = r;
    const v = r.variants ?? [];
    quality = 0;
    if (r.site) quality = Math.max(0, wanted === SOUND ? v.findIndex((x) => x.sound) : v.findIndex((x) => !x.sound && x.height <= wanted));
    if (!touched) {
      if (r.site || r.torrent || !name || !ext(name)) name = from?.video && name && !r.site ? name + '.mp4' : r.name;
      if (r.site) rename(v[quality]);
    }
    chosen.clear();
    r.torrent?.files.forEach((f, i) => { if (f.size > 0) chosen.add(i); });
    r.list?.forEach((_, i) => chosen.add(i));
  }
  function rename(v?: Variant) {
    if (v) name = name.replace(/\.(mp4|m4a|mp3|opus|webm)$/i, '') + (v.sound && v.ext ? v.ext : '.mp4');
  }
  function choose(i: number) {
    const v = variants[i];
    quality = i;
    if (!info?.site) return;
    rename(v);
    keep(v.sound ? SOUND : v.height);
  }

  const host = $derived.by(() => { try { return magnet || info?.torrent ? t('torrent') : new URL(link).hostname; } catch { return link; } });
  const variants = $derived(info?.variants ?? []);
  const torrent = $derived(info?.torrent);
  const list = $derived(info?.list);
  // Empty files are left out, but every file keeps its number.
  const entries = $derived.by<Entry[]>(() => {
    if (list) return list.map((v, id) => ({ id, name: v.title || v.url }));
    return (torrent?.files ?? []).map((f, id) => {
      const parts = f.path.split('/');
      return { id, name: parts.at(-1)!, folder: parts.slice(0, -1).join(' / '), note: size(f.size), size: f.size };
    }).filter((f) => f.size > 0);
  });
  const total = $derived(torrent ? torrent.files.reduce((n, f, i) => n + (chosen.has(i) ? f.size : 0), 0) : 0);
  const sound = $derived(list ? want === SOUND : !!variants[quality]?.sound);
  const folder = $derived(dir || (sound && info?.soundDir) || info?.dir || store.settings.dir);
  const title = $derived(dup ? t('dupTitle') : magnet || torrent ? t('torrentTitle') : list ? t('listTitle') : t('addTitle'));
  // Links that cannot work are not worth queueing; a network hiccup is.
  const hopeless = $derived(['bad_link', 'protected', 'live_stream', 'no_video', 'site_login', 'no_tool', 'bt_bad', 'bt_proxy'].includes(failed)
    || ((!!torrent || !!list) && !chosen.size));

  function close() {
    if (from) void api.forget(from.token);
    store.dialog = null;
  }
  async function add(later: boolean, again = false) {
    busy = true;
    if (list) return addList(later);
    const v = variants[quality];
    const all = !torrent || chosen.size === entries.length;
    const res = await attempt(api.add({
      url: torrent?.link ?? link, dir, again, later, hash: hash.trim(), conns: Math.min(64, Math.max(0, parseInt(conns) || 0)),
      name: touched || (!torrent && !magnet && (variants.length || from?.name)) ? name.trim() : '',
      size: !torrent && info?.size && info.size > 0 ? info.size : 0,
      mirrors: mirrors.split(/\s+/).filter(Boolean),
      files: all ? undefined : [...chosen],
      stream: v ? { url: v.url, audio: v.audio, height: v.height, site: !!info?.site, pick: v.pick, sound: v.sound, ext: v.ext } : undefined,
    }, from?.token));
    busy = false;
    if (!res) return;
    if (res.duplicate) { dup = res.duplicate; return; }
    store.dialog = null;
    reveal(res.id);
  }
  async function addList(later: boolean) {
    const picked = list!.filter((_, i) => chosen.has(i));
    keep(want);
    const n = await attempt(api.addMany({
      links: picked.map((v) => v.url), titles: picked.map((v) => v.title), videos: true, dir, page: link, later, height: Math.max(0, want), sound: want === SOUND,
    }));
    busy = false;
    if (n === undefined) return;
    close();
    toast({ text: t('addedMany'), detail: String(n) });
  }
  async function pick() {
    const p = await attempt(api.pickFolder(folder));
    if (p) dir = p;
  }
  // An unfinished torrent cannot have a second copy.
  const copy = $derived(!(magnet || torrent) || store.items.get(dup)?.status === 'done');
</script>

<Dialog {title} onclose={close} width={torrent || list ? 620 : 520}>
  <p class="link" title={link}><Icon name={magnet || torrent ? 'peers' : 'link'} size={15} /><bdi dir={magnet || torrent ? undefined : 'ltr'}>{host}</bdi></p>

  {#if !dup}
    {#if !list}
      <label class="block">
        <span>{torrent?.folder ? t('folderName') : t('name')}</span>
        <!-- svelte-ignore a11y_autofocus -->
        <input class="field" dir="auto" bind:value={name} placeholder={info || failed ? '' : t('probing')} oninput={() => { touched = true; }}
          onkeydown={(e) => { if (e.key === 'Enter' && !busy && !hopeless) void add(false); }} />
      </label>
    {/if}

    {#if !torrent}
      <div class="facts" aria-live="polite">
        {#if failed === 'login'}
          <LoginForm {link} wrong={asked} bind:user onsaved={() => { asked = true; void look(); }} />
        {:else if failed}
          <span class="bad">{failed === 'link_expired' ? t('refused') : errorText(failed)}</span>
          {#if ['site_check', 'site', 'network'].includes(failed)}<button class="text" onclick={() => look()}>{t('retry')}</button>{/if}
        {:else if !info}
          <span class="wait">{magnet ? t('askingTorrent') : page ? t('probingPage') : t('probing')}</span>
        {:else if list}
          <span>{count('videos', list.length)}</span>
        {:else}
          {#if info.site}<b class="site">{info.site === 'Youtube' ? 'YouTube' : info.site}</b>{#if info.seconds}<span>{duration(info.seconds)}</span>{/if}
          {:else if !variants.length}<b class="dial">{info.size > 0 ? size(info.size) : ''}</b>{#if info.size <= 0}<span>{t('sizeUnknown')}</span>{/if}{/if}
          <span class={{ ok: info.resumable }}>{info.resumable ? t('resumable') : t('notResumable')}</span>
        {/if}
      </div>
    {/if}
    {#if why}<p class="tip"><bdi dir="ltr">{why}</bdi></p>{/if}
    {#if !info && !failed && magnet}<p class="tip">{t('noNeedToWait')}</p>{/if}
    {#if info?.page}
      <div class="tip">
        <p>{t('isPage')}</p>
        {#if searching}<p class="wait">{t('probingPage')}</p>
        {:else}
          {#if nothing}<p class="bad">{errorText(nothing)}</p>{/if}
          <p class="ways">
            {#if store.tool && nothing !== 'no_video'}<button class="text" onclick={() => look(true)}>{t('lookVideo')}</button>{/if}
            <button class="text" onclick={() => { if (from) void api.forget(from.token); store.dialog = { kind: 'grab', url: link }; }}>{t('isPageGrab')}</button>
          </p>
        {/if}
      </div>
    {/if}

    {#if variants.length > 1}
      <fieldset>
        <legend>{t('quality')}</legend>
        {#each variants as v, i (i)}
          <label class={{ on: i === quality }}><input type="radio" name="q" checked={i === quality} onchange={() => choose(i)} />
            {#if v.sound}<b>{t('soundOnly')}</b>{:else}<b class="dial">{v.height ? v.height + 'p' : (v.bandwidth / 1e6).toFixed(1) + ' Mb/s'}{#if (v.fps ?? 0) > 30}<i>{v.fps}</i>{/if}</b>{/if}
            {#if (v.size ?? 0) > 0}<span class="dial">{size(v.size!)}</span>{:else if v.height && v.bandwidth}<span class="dial">{(v.bandwidth / 1e6).toFixed(1)} Mb/s</span>{/if}</label>
        {/each}
      </fieldset>
    {/if}
    {#if variants.length && !store.ffmpeg}<p class="tip">{info?.site ? t('noFFmpegSite') : t('noFFmpeg')}</p>
    {:else if info?.site === 'Youtube' && !store.script}<p class="tip">{t('noScript')}</p>{/if}

    {#if torrent || list}
      <Checklist {entries} {chosen} label={torrent ? t('files') : t('videos')} sum={torrent ? size(total) : ''} />
    {/if}
    {#if list}
      <div class="line"><span>{t('upTo')}</span>
        <Choice label={t('quality')} value={want} options={[...heights.map((h) => ({ value: h, text: h + 'p' })), { value: SOUND, text: t('soundOnly') }]} onchange={(v) => { want = v; }} /></div>
    {/if}

    <div class="block">
      <span>{t('saveTo')}</span>
      <div class="dir"><bdi dir="ltr" class="field" title={folder}>{folder}</bdi><button class="btn" onclick={pick}>{t('change')}</button></div>
    </div>
    {#if torrent || magnet}<p class="hint">{t('btNote')}{#if store.settings.uploadKB > 0}{' '}{t('btNoteUp')}{/if}</p>{/if}

    {#if !torrent && !magnet && !list}
      <button class="toggle" aria-expanded={more} onclick={() => { more = !more; }}><span class={{ turned: more }}><Icon name="down" size={14} /></span>{t('options')}</button>
      {#if more}
        <label class="block small"><span>{t('optConns')}</span><input class="field dial" dir="ltr" inputmode="numeric" placeholder={t('auto')} bind:value={conns} /></label>
        {#if !variants.length}
          <label class="block"><span>{t('optHash')}</span><input class="field dial" dir="ltr" spellcheck="false" bind:value={hash} /></label>
          <label class="block"><span>{t('optMirrors')}</span><textarea class="field" dir="ltr" rows="2" spellcheck="false" bind:value={mirrors}></textarea></label>
        {/if}
      {/if}
    {/if}
  {/if}

  {#snippet foot()}
    {#if dup}
      <button class="btn main" onclick={() => { const id = dup; close(); reveal(id); }}>{t('dupShow')}</button>
      {#if copy}<button class="btn" disabled={busy} onclick={() => add(false, true)}>{t('dupAgain')}</button>{/if}
    {:else}
      <!-- svelte-ignore a11y_autofocus -->
      <button class="btn main" autofocus disabled={busy || hopeless} onclick={() => add(false)}>{t('download')}</button>
      <button class="btn" disabled={busy || hopeless} onclick={() => add(true)}>{t('later')}</button>
    {/if}
    <button class="btn quiet push" onclick={close}>{t('cancel')}</button>
  {/snippet}
</Dialog>

<style>
  .link { display: flex; align-items: center; gap: 8px; color: var(--ink-3); overflow: hidden; }
  .block { display: grid; grid-template-columns: minmax(0, 1fr); gap: 5px; }
  .block > span, legend, .line > span { color: var(--ink-2); font-size: 12.5px; }
  .small { max-width: 160px; }
  .facts { display: flex; gap: 14px; align-items: baseline; min-height: 24px; color: var(--ink-3); }
  .facts > :global(form) { flex: 1; min-width: 0; color: var(--ink); }
  .text { color: var(--bolt-text); }
  .text:hover { text-decoration: underline; }
  .facts b { font-size: 18px; font-weight: 600; color: var(--ink); }
  .facts .site { font-size: 14px; }
  .ok { color: var(--calm); }
  .bad { color: var(--ember); }
  .wait { animation: breathe 1.1s ease-in-out infinite alternate; }
  @keyframes breathe { from { opacity: 0.45; } }
  .tip { background: var(--well); border-radius: var(--r1); padding: 8px 11px; color: var(--ink-2); overflow-wrap: anywhere; }
  .ways { display: flex; flex-wrap: wrap; gap: 4px 18px; }
  .hint { color: var(--ink-3); font-size: 12.5px; }
  .line { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
  .dir { display: flex; gap: 8px; }
  .dir button { flex: none; }
  .dir bdi { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; text-align: left; color: var(--ink-2); }
  fieldset { border: 0; padding: 0; display: flex; flex-wrap: wrap; gap: 6px; }
  legend { margin-block-end: 5px; padding: 0; }
  fieldset label { display: grid; align-content: center; justify-items: center; min-width: 78px; min-height: 52px; padding: 7px 12px; border: 1px solid var(--seam-strong); border-radius: var(--r1); position: relative; }
  fieldset label:hover { background: var(--hover); }
  fieldset label:has(:focus-visible) { outline: 2px solid var(--bolt); outline-offset: 1px; }
  fieldset input { position: absolute; opacity: 0; }
  fieldset label span { font-size: 11.5px; color: var(--ink-3); }
  fieldset i { font-style: normal; font-weight: 400; font-size: 10.5px; color: var(--ink-3); margin-inline-start: 3px; }
  fieldset .on { border-color: var(--bolt); background: color-mix(in srgb, var(--bolt) 10%, transparent); }
  .toggle { display: inline-flex; align-items: center; gap: 6px; color: var(--ink-2); justify-self: start; border-radius: 4px; }
  .toggle:hover { color: var(--ink); }
  .toggle span { transition: rotate 0.15s; }
  .turned { rotate: 180deg; }
  textarea { resize: vertical; }
  .push { margin-inline-start: auto; }
</style>
