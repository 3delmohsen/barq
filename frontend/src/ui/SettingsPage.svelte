<script lang="ts">
  import type { Snippet } from 'svelte';
  import { onMount } from 'svelte';
  import Brand from './Brand.svelte';
  import Icon, { type IconName } from './Icon.svelte';
  import Switch from './Switch.svelte';
  import Choice from './Choice.svelte';
  import PhoneSettings from './PhoneSettings.svelte';
  import UpdateCard from './UpdateCard.svelte';
  import type { SiteLogin } from '../lib/types';
  import { api } from '../lib/api';
  import { t, type Key } from '../lib/i18n.svelte';
  import { attempt, change, store } from '../lib/store.svelte';

  const sections: { key: Key; icon: IconName }[] = [
    { key: 's_general', icon: 'gear' }, { key: 's_download', icon: 'down' }, { key: 's_browser', icon: 'globe' },
    { key: 's_schedule', icon: 'clock' }, { key: 's_network', icon: 'link' }, { key: 's_phone', icon: 'phone' }, { key: 's_about', icon: 'list' },
  ];
  const s = $derived(store.settings);
  let folder = $state('');
  let logins = $state.raw<SiteLogin[]>([]);
  $effect(() => { if (store.section === 's_network') void attempt(api.logins()).then((l) => { logins = l ?? []; }); });
  // Which program gets magnet links is decided in Windows, so it is asked again
  // whenever the user comes back from there.
  let opener = $state.raw<{ mine: boolean; name: string } | null>(null);
  const look = async () => { if (store.section === 's_download' && s.openTorrents) opener = (await attempt(api.magnetOpener())) ?? null; };
  $effect(() => { void look(); });
  async function forget(site: string) { await attempt(api.forgetLogin(site)); logins = logins.filter((l) => l.site !== site); }
  type Mode = typeof s.proxy.mode;
  // An address for one kind of proxy means nothing to another.
  const setProxy = (mode: Mode) => change({ proxy: { mode, url: mode === s.proxy.mode ? s.proxy.url : '' } });
  onMount(async () => { folder = (await attempt(api.extensionFolder())) ?? ''; });

  async function pick() {
    const p = await attempt(api.pickFolder(s.dir));
    if (p) void change({ dir: p });
  }
  const sites = (text: string) => text.split(/\s+/).map((x) => x.replace(/^https?:\/\//, '').replace(/\/.*$/, '').toLowerCase()).filter(Boolean);
  function toggleDay(d: number) {
    const days = s.schedule.days.includes(d) ? s.schedule.days.filter((x) => x !== d) : [...s.schedule.days, d].sort();
    void change({ schedule: { ...s.schedule, days } });
  }
  const time = (k: 'from' | 'to', v: string) => { if (/^([01]\d|2[0-3]):[0-5]\d$/.test(v)) void change({ schedule: { ...s.schedule, [k]: v } }); };
</script>

{#snippet row(title: string, hint: string, control: Snippet)}
  <div class="row"><div><p>{title}</p>{#if hint}<small>{hint}</small>{/if}</div>{@render control()}</div>
{/snippet}

<svelte:window onfocus={look} />

<div class="page">
  <nav>
    <button class="back" onclick={() => { store.view = 'list'; }}><Icon name="back" />{t('back')}</button>
    {#each sections as x (x.key)}
      <button class={{ on: store.section === x.key }} aria-current={store.section === x.key} onclick={() => { store.section = x.key; }}><Icon name={x.icon} />{t(x.key)}{#if x.key === 's_about' && store.update?.step === 'ready'}<i class="news"></i>{/if}</button>
    {/each}
  </nav>
  <main>
    <h1>{t(store.section as Key)}</h1>

    {#if store.section === 's_general'}
      {#snippet lang()}<Choice label={t('language')} value={s.lang} options={[{ value: 'ar', text: 'العربية' }, { value: 'en', text: 'English' }]} onchange={(v) => change({ lang: v as 'ar' | 'en' })} />{/snippet}
      {@render row(t('language'), '', lang)}
      {#snippet theme()}<Choice label={t('theme')} value={s.theme} options={[{ value: 'system', text: t('t_system') }, { value: 'light', text: t('t_light') }, { value: 'dark', text: t('t_dark') }]} onchange={(v) => change({ theme: v as 'system' })} />{/snippet}
      {@render row(t('theme'), '', theme)}
      {#snippet auto()}<Switch on={s.autostart} label={t('autostart')} onchange={(autostart) => change({ autostart })} />{/snippet}
      {@render row(t('autostart'), t('autostartH'), auto)}
      {#snippet notify()}<Switch on={s.notify} label={t('notify')} onchange={(v) => change({ notify: v })} />{/snippet}
      {@render row(t('notify'), '', notify)}
      {#snippet clip()}<Switch on={s.clipboard} label={t('clipboard')} onchange={(clipboard) => change({ clipboard })} />{/snippet}
      {@render row(t('clipboard'), t('clipboardH'), clip)}

    {:else if store.section === 's_download'}
      {#snippet dir()}<button class="btn dir" onclick={pick}><Icon name="folder" /><bdi dir="ltr">{s.dir}</bdi></button>{/snippet}
      {@render row(t('dirS'), '', dir)}
      {#snippet cats()}<Switch on={s.useCategories} label={t('cats')} onchange={(useCategories) => change({ useCategories })} />{/snippet}
      {@render row(t('cats'), t('catsH'), cats)}
      {#snippet act()}<Choice label={t('maxActive')} value={s.maxActive} options={[1, 2, 3, 5, 10].map((v) => ({ value: v, text: String(v) }))} onchange={(maxActive) => change({ maxActive })} />{/snippet}
      {@render row(t('maxActive'), '', act)}
      {#snippet conns()}<Choice label={t('connsS')} value={s.conns} options={[{ value: 0, text: t('auto') }, ...[4, 8, 16, 32, 64].map((v) => ({ value: v, text: String(v) }))]} onchange={(conns) => change({ conns })} />{/snippet}
      {@render row(t('connsS'), t('connsH'), conns)}
      {#snippet up()}<Choice label={t('upload')} value={s.uploadKB} options={[{ value: 0, text: t('p_none') }, { value: 64, text: '64 KB/s' }, { value: 256, text: '256 KB/s' }, { value: 1024, text: '1 MB/s' }]} onchange={(uploadKB) => change({ uploadKB })} />{/snippet}
      {@render row(t('upload'), t('uploadH'), up)}
      {#snippet tor()}<Switch on={s.openTorrents} label={t('openTorrents')} onchange={async (openTorrents) => { await change({ openTorrents }); await look(); }} />{/snippet}
      {@render row(t('openTorrents'), t('openTorrentsH'), tor)}
      {#if s.openTorrents && opener && !opener.mine}
        <div class="row other"><p>{#if opener.name}{t('openerOther')} <bdi>{opener.name}</bdi>{:else}{t('openerNone')}{/if}</p><button class="btn" onclick={() => attempt(api.chooseOpener())}>{t('openerPick')}</button></div>
      {/if}
      <p class="note">{store.ffmpeg ? t('ffmpegOk') : t('ffmpegNo')}<br />{!store.tool ? t('toolNo') : store.script ? t('toolOk') : t('noScript')}</p>

    {:else if store.section === 's_browser'}
      <div class={['ext', { ok: store.browser }]}>
        <p><i></i>{store.browser ? t('extOn') : t('extOff')}</p>
        {#if !store.browser}
          <ol>
            <li>{t('ext1')}<div class="btns"><button class="btn" onclick={() => attempt(api.openExtensions('chrome'))}>{t('extOpenC')}</button><button class="btn" onclick={() => attempt(api.openExtensions('edge'))}>{t('extOpenE')}</button></div></li>
            <li>{t('ext2')}</li>
            <li>{t('ext3')}<div class="btns"><button class="btn" disabled={!folder} onclick={() => attempt(api.openFolder(folder.replace(/[\\/]extension$/, '')))}><Icon name="folder" />{t('extFolder')}</button></div></li>
          </ol>
        {/if}
      </div>
      {#snippet take()}<Switch on={s.catch} label={t('catchS')} onchange={(v) => change({ catch: v })} />{/snippet}
      {@render row(t('catchS'), '', take)}
      {#snippet min()}<Choice label={t('minKB')} value={s.catchMinKB} options={[{ value: 0, text: '0' }, { value: 256, text: '256 KB' }, { value: 1024, text: '1 MB' }, { value: 10240, text: '10 MB' }]} onchange={(catchMinKB) => change({ catchMinKB })} />{/snippet}
      {@render row(t('minKB'), '', min)}
      {#snippet askS()}<Switch on={s.ask} label={t('askS')} onchange={(ask) => change({ ask })} />{/snippet}
      {@render row(t('askS'), '', askS)}
      {#snippet peek()}<Switch on={s.peek} label={t('peek')} onchange={(v) => change({ peek: v })} />{/snippet}
      {@render row(t('peek'), t('peekH'), peek)}
      <label class="stack"><p>{t('skip')}</p><small>{t('skipH')}</small>
        <textarea class="field" dir="ltr" rows="3" spellcheck="false" value={s.skipSites.join('\n')} onchange={(e) => change({ skipSites: sites(e.currentTarget.value) })}></textarea></label>

    {:else if store.section === 's_schedule'}
      {#snippet on()}<Switch on={s.schedule.on} label={t('schedOn')} onchange={(v) => change({ schedule: { ...s.schedule, on: v } })} />{/snippet}
      {@render row(t('schedOn'), t('schedH'), on)}
      <div class={['sched', { off: !s.schedule.on }]}>
        <label>{t('from')}<input class="field dial" dir="ltr" value={s.schedule.from} maxlength="5" onchange={(e) => time('from', e.currentTarget.value)} /></label>
        <label>{t('to')}<input class="field dial" dir="ltr" value={s.schedule.to} maxlength="5" onchange={(e) => time('to', e.currentTarget.value)} /></label>
        <div class="days">
          {#each [6, 0, 1, 2, 3, 4, 5] as d (d)}<button aria-pressed={s.schedule.days.includes(d)} class={{ on: s.schedule.days.includes(d) }} onclick={() => toggleDay(d)}>{t(('d' + d) as Key)}</button>{/each}
        </div>
      </div>

    {:else if store.section === 's_network'}
      {#snippet proxy()}<Choice label={t('proxy')} value={s.proxy.mode} options={[{ value: 'system', text: t('p_system') }, { value: 'none', text: t('p_none') }, { value: 'manual', text: t('p_manual') }, { value: 'pac', text: t('p_pac') }]} onchange={(v) => setProxy(v as Mode)} />{/snippet}
      {@render row(t('proxy'), '', proxy)}
      {#if s.proxy.mode === 'manual' || s.proxy.mode === 'pac'}
        <label class="stack"><small>{s.proxy.mode === 'pac' ? t('pacH') : t('proxyH')}</small><input class="field" dir="ltr" spellcheck="false" value={s.proxy.url} onchange={(e) => change({ proxy: { mode: s.proxy.mode, url: e.currentTarget.value.trim() } })} /></label>
      {/if}
      {#snippet h3()}<Switch on={s.http3} label="HTTP/3" onchange={(http3) => change({ http3 })} />{/snippet}
      {@render row(t('http3'), t('http3H'), h3)}
      <h2>{t('logins')}</h2>
      {#each logins as l (l.site)}
        <div class="row login"><div><bdi dir="ltr">{l.site}</bdi><small><bdi>{l.user}</bdi></small></div><button class="btn quiet" onclick={() => forget(l.site)}>{t('forget')}</button></div>
      {:else}
        <p class="note">{t('loginsNone')}</p>
      {/each}

    {:else if store.section === 's_phone'}
      <PhoneSettings />

    {:else}
      <div class="about">
        <Brand size={64} />
        <p>{t('aboutText')}</p>
        <div class="links">
          {#if store.home}
            <button onclick={() => attempt(api.openAbout('code'))}>{t('lnkCode')}</button>
            <button onclick={() => attempt(api.openAbout('problem'))}>{t('lnkProblem')}</button>
            <button onclick={() => attempt(api.openAbout('privacy'))}>{t('lnkPrivacy')}</button>
          {/if}
          <button onclick={() => attempt(api.openAbout('licenses'))}>{t('lnkLicenses')}</button>
        </div>
      </div>
      {#if store.updates}<UpdateCard />{:else}<p class="note">{t('version')} <span class="dial">{store.version}</span></p>{/if}
      <h2>{t('keys')}</h2>
      <dl>
        {#each [['Ctrl V', 'k_paste'], ['Ctrl K', 'k_omni'], ['Space', 'k_space'], ['Enter', 'k_enter'], ['Del', 'k_del'], ['Ctrl A', 'k_all']] as [k, d] (k)}
          <div><dt><kbd>{k}</kbd></dt><dd>{t(d as Key)}</dd></div>
        {/each}
      </dl>
      <button class="btn" onclick={() => api.quit()}>{t('quit')}</button>
    {/if}
  </main>
</div>

<style>
  .page { flex: 1; min-height: 0; display: grid; grid-template-columns: 190px minmax(0, 1fr); border-block-start: 1px solid var(--seam); }
  nav { padding: 14px 10px; display: flex; flex-direction: column; gap: 2px; border-inline-end: 1px solid var(--seam); }
  nav button { display: flex; align-items: center; gap: 10px; height: 36px; padding: 0 10px; border-radius: var(--r1); color: var(--ink-2); }
  nav button:hover { background: var(--hover); color: var(--ink); }
  nav .on { background: var(--press); color: var(--ink); font-weight: 600; }
  .back { margin-block-end: 10px; }
  .news { width: 7px; height: 7px; border-radius: 50%; background: var(--bolt); margin-inline-start: auto; }
  main { overflow-y: auto; padding: 18px 28px 48px; }
  main > :global(*) { max-width: 640px; }
  h1 { font-size: 20px; font-weight: 700; margin-block-end: 8px; }
  h2 { font-size: 14px; margin-block: 20px 6px; }
  .row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px 24px; min-height: 58px; padding-block: 10px; border-block-end: 1px solid var(--seam); }
  .row > div { flex: 1 1 200px; }
  small { color: var(--ink-3); font-size: 12.5px; display: block; }
  .other { background: var(--cloud); padding-inline: 14px; border-radius: 0 0 var(--r2) var(--r2); color: var(--ink-2); }
  .other p { flex: 1 1 200px; }
  .dir { max-width: 340px; }
  .dir bdi { overflow: hidden; text-overflow: ellipsis; }
  .about { padding-block: 14px 18px; }
  .about p { color: var(--ink-2); max-width: 46ch; margin-block: 16px 10px; }
  .links { display: flex; flex-wrap: wrap; gap: 4px 20px; }
  .links button { min-height: 28px; text-decoration: underline; text-decoration-color: var(--ink-4); text-underline-offset: 4px; }
  .links button:hover { text-decoration-color: var(--bolt); }
  .note { color: var(--ink-2); margin-block: 16px; }
  .stack { display: grid; gap: 6px; padding-block: 14px; }
  textarea { resize: vertical; }
  .ext { background: var(--cloud); border: 1px solid var(--seam); border-radius: var(--r2); padding: 14px 18px; margin-block: 6px 8px; }
  .ext > p { display: flex; align-items: center; gap: 9px; font-weight: 600; }
  .ext i { width: 8px; height: 8px; border-radius: 50%; background: var(--ink-4); }
  .ext.ok i { background: var(--calm); }
  ol { padding-inline-start: 20px; margin-block-start: 10px; display: grid; gap: 10px; color: var(--ink-2); }
  .btns { display: flex; flex-wrap: wrap; gap: 8px; margin-block-start: 6px; }
  .sched { display: flex; flex-wrap: wrap; align-items: center; gap: 16px; padding-block: 16px; }
  .off { opacity: 0.5; }
  .sched label { display: flex; align-items: center; gap: 8px; color: var(--ink-2); }
  .sched input { width: 72px; text-align: center !important; font-size: 15px; }
  .days { display: flex; gap: 4px; }
  .days button { width: 32px; height: 32px; border-radius: 50%; background: var(--well); color: var(--ink-3); }
  .days .on { background: var(--bolt); color: #2a1f00; font-weight: 600; }
  dl { display: grid; gap: 6px; margin-block-end: 24px; }
  dl div { display: grid; grid-template-columns: 90px 1fr; align-items: center; }
  dd { color: var(--ink-2); }
  kbd { font: 12px var(--dial); border: 1px solid var(--seam-strong); border-radius: 4px; padding: 3px 8px; direction: ltr; display: inline-block; }
</style>
