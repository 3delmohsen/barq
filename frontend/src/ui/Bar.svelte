<script lang="ts">
  // Title bar and omnibox in one: paste, search and commands share one field.
  import Brand from './Brand.svelte';
  import Icon, { type IconName } from './Icon.svelte';
  import { api } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { attempt, change, isLink, openAdd, openTorrent, store } from '../lib/store.svelte';

  let { query = $bindable(''), onlink }: { query: string; onlink: (text: string) => void } = $props();
  let input: HTMLInputElement;
  let focused = $state(false);
  let at = $state(-1);

  /** The visible way in for someone who does not know that pasting works anywhere. */
  async function add() {
    const text = await api.paste().catch(() => '');
    if (!openAdd(text)) store.dialog = { kind: 'many', text: '' };
  }

  export const focus = () => { input.focus(); input.select(); };

  const commands: { icon: IconName; text: string; words: string; run: () => void }[] = $derived([
    { icon: 'plus', text: t('addLinks'), words: 'add links روابط اضافة إضافة', run: () => { store.dialog = { kind: 'many', text: '' }; } },
    { icon: 'peers', text: t('openTorrent'), words: 'torrent magnet file open تورنت تورنيت ماجنت ملف فتح', run: async () => openTorrent(await attempt(api.openTorrent())) },
    { icon: 'net', text: t('grabTitle'), words: 'grab site website crawl موقع سحب ملفات', run: () => { store.dialog = { kind: 'grab', url: '' }; } },
    { icon: 'pause', text: t('pauseAll'), words: 'pause stop وقف ايقاف إيقاف', run: () => void api.pauseAll() },
    { icon: 'play', text: t('resumeAll'), words: 'resume start كمل استكمال', run: () => void api.resumeAll() },
    { icon: 'gauge', text: store.settings.limitOn ? t('limitOff') : t('limit'), words: 'limit speed سرعة حد', run: () => void change({ limitOn: !store.settings.limitOn }) },
    { icon: 'mini', text: t('mini'), words: 'mini window صغيرة نافذة', run: () => void api.mini() },
    { icon: 'gear', text: t('settings'), words: 'settings options اعدادات إعدادات', run: () => { store.view = 'settings'; } },
  ]);
  const q = $derived(query.trim().toLowerCase());
  const shown = $derived(q ? commands.filter((c) => (c.text + ' ' + c.words).toLowerCase().includes(q)) : commands);
  const link = $derived(isLink(q));

  function run(i: number) {
    const c = shown[i];
    query = ''; at = -1;
    input.blur();
    c?.run();
  }
  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') { query = ''; input.blur(); }
    else if (e.key === 'ArrowDown') { e.preventDefault(); at = Math.min(at + 1, shown.length - 1); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); at = Math.max(at - 1, -1); }
    else if (e.key === 'Enter') {
      e.preventDefault(); // or the same key press would also confirm the dialog it opens
      if (link) { const text = query; query = ''; input.blur(); onlink(text); }
      else if (at >= 0) run(at);
    }
  }
  function onpaste(e: ClipboardEvent) {
    if (openAdd(e.clipboardData?.getData('text') ?? '')) { e.preventDefault(); query = ''; input.blur(); }
  }
</script>

<header role="presentation" ondblclick={(e) => { if (!(e.target as HTMLElement).closest('.omni, button')) void api.maximise(); }}>
  <div class="brand">
    <Brand size={25} />
  </div>

  <div class={['omni', { focused }]}>
    <Icon name="search" />
    <input bind:this={input} bind:value={query} placeholder={t('omni')} aria-label={t('omni')} dir="auto" spellcheck="false"
      onfocus={() => { focused = true; at = -1; store.view = 'list'; }} onblur={() => { focused = false; }} oninput={() => { at = -1; }} {onkeydown} {onpaste} />
    {#if query}
      <button class="clear" aria-label={t('clear')} onclick={() => { query = ''; }}><Icon name="x" size={14} /></button>
    {:else if !focused}
      <kbd>Ctrl K</kbd>
    {/if}
    {#if focused && shown.length && !link}
      <div class="commands">
        <p>{t('commands')}</p>
        {#each shown as c, i (c.words)}
          <button class={{ at: i === at }} tabindex="-1" onpointerdown={(e) => { e.preventDefault(); run(i); }}><Icon name={c.icon} size={15} />{c.text}</button>
        {/each}
      </div>
    {/if}
  </div>

  <div class="end">
    <button class="plus" title={t('addLinks')} aria-label={t('addLinks')} onclick={add}><Icon name="plus" /></button>
    <button class={['tool', { news: store.update?.step === 'ready' }]} title={store.update?.step === 'ready' ? t('updNew') : t('settings')} aria-label={t('settings')} aria-pressed={store.view === 'settings'}
      onclick={() => { store.view = store.view === 'settings' ? 'list' : 'settings'; }}><Icon name="gear" /></button>
    <span class="rule"></span>
    <button class="win" title={t('minimise')} aria-label={t('minimise')} onclick={() => api.minimise()}><Icon name="min" /></button>
    <button class="win" title={t('maximise')} aria-label={t('maximise')} onclick={() => api.maximise()}><Icon name="max" size={14} /></button>
    <button class="win close" title={t('close')} aria-label={t('close')} onclick={() => api.close()}><Icon name="x" /></button>
  </div>
</header>

<style>
  header { display: grid; grid-template-columns: minmax(84px, 1fr) minmax(160px, 520px) minmax(max-content, 1fr); align-items: center; gap: 12px; height: 56px; flex: none; padding-inline-start: 20px; --wails-draggable: drag; }
  .brand { display: flex; }
  .omni { --wails-draggable: no; position: relative; display: flex; align-items: center; gap: 8px; height: 36px; padding-inline: 11px 6px; background: var(--well); border: 1px solid var(--seam); border-radius: var(--r2); color: var(--ink-3); }
  .omni:hover { border-color: var(--seam-strong); }
  .focused { border-color: var(--bolt) !important; }
  input { flex: 1; min-width: 0; height: 100%; background: none; border: 0; outline: none; color: var(--ink); }
  input:placeholder-shown { direction: inherit; text-align: start; }
  kbd { font: 11px var(--dial); color: var(--ink-3); border: 1px solid var(--seam); border-radius: 4px; padding: 2px 6px; direction: ltr; }
  .clear { display: grid; place-items: center; width: 24px; height: 24px; border-radius: 4px; }
  .clear:hover { background: var(--press); }
  .commands { position: absolute; z-index: 40; inset-inline: -1px; inset-block-start: calc(100% + 6px); padding: 6px; background: var(--cloud-high); border: 1px solid var(--seam-strong); border-radius: var(--r2); box-shadow: var(--lift); color: var(--ink); }
  .commands p { padding: 4px 8px; color: var(--ink-3); font-size: 12px; }
  .commands button { display: flex; align-items: center; gap: 10px; width: 100%; height: 34px; padding: 0 8px; border-radius: var(--r1); }
  .commands button:hover, .at { background: var(--press); }
  .plus { flex: none; display: grid; place-items: center; width: 34px; height: 34px; margin-inline-end: 12px; border-radius: var(--r2); background: var(--bolt); color: var(--on-bolt); transition: background 0.12s; }
  .plus:hover { background: color-mix(in srgb, var(--bolt) 88%, white); }
  .plus:active { background: color-mix(in srgb, var(--bolt) 90%, black); }
  .plus + .tool { margin-inline-start: auto; }
  .news { position: relative; }
  .news::after { content: ''; position: absolute; inset-block-start: 5px; inset-inline-end: 5px; width: 7px; height: 7px; border-radius: 50%; background: var(--bolt); box-shadow: 0 0 0 2px var(--sky); }
  .end { --wails-draggable: no; display: flex; align-items: center; height: 100%; }
  .rule { flex: none; width: 1px; height: 18px; background: var(--seam-strong); margin-inline: 6px 0; }
  .win { flex: none; display: grid; place-items: center; width: 44px; height: 100%; color: var(--ink-2); }
  .win:hover { background: var(--hover); color: var(--ink); }
  .close:hover { background: #c4372a; color: #fff; }
</style>
