<script lang="ts">
  // Collects the files of a web site. What it finds goes to the dialog for
  // several links, where the user sees the list before anything is downloaded.
  import { onDestroy } from 'svelte';
  import Dialog from './Dialog.svelte';
  import Choice from './Choice.svelte';
  import Switch from './Switch.svelte';
  import { api, Oops } from '../lib/api';
  import { errorText, t, type Key } from '../lib/i18n.svelte';
  import { store } from '../lib/store.svelte';

  let { url }: { url: string } = $props();
  const kindsAll = ['Video', 'Music', 'Images', 'Documents', 'Programs', 'Compressed'] as const;
  // svelte-ignore state_referenced_locally
  let link = $state(url);
  let depth = $state(1);
  let kinds = $state<string[]>(['Video', 'Music', 'Documents', 'Programs', 'Compressed']);
  let below = $state(true);
  let busy = $state(false);
  let stopping = $state(false);
  let failed = $state('');
  let gone = false;

  const good = $derived(/^https?:\/\/[^/]+/i.test(link.trim()));
  const toggle = (k: string) => { kinds = kinds.includes(k) ? kinds.filter((x) => x !== k) : [...kinds, k]; };

  async function go() {
    busy = true; stopping = false; failed = ''; store.grab = null;
    try {
      const page = link.trim();
      const files = (await api.grab({ url: page, depth, kinds, below: below && depth > 0 })) ?? [];
      if (gone) return;
      if (files.length) store.dialog = { kind: 'many', text: files.join('\n'), page };
      else failed = 'nothing';
    } catch (e) {
      failed = e instanceof Oops ? e.code : 'other';
    }
    busy = false;
  }
  function stop() { stopping = true; void api.stopGrab(); }
  onDestroy(() => { gone = true; if (busy) void api.stopGrab(); });
  const close = () => { store.dialog = null; };
</script>

<Dialog title={t('grabTitle')} onclose={close} width={560}>
  <label class="block"><span>{t('grabUrl')}</span>
    <!-- svelte-ignore a11y_autofocus -->
    <input class="field" dir="ltr" autofocus spellcheck="false" placeholder="https://" disabled={busy} bind:value={link}
      onkeydown={(e) => { if (e.key === 'Enter' && good && !busy && kinds.length) void go(); }} /></label>

  <fieldset disabled={busy}>
    <legend>{t('grabKinds')}</legend>
    {#each kindsAll as k (k)}
      <button aria-pressed={kinds.includes(k)} class={{ on: kinds.includes(k) }} onclick={() => toggle(k)}>{t(k as Key)}</button>
    {/each}
  </fieldset>

  <div class={['line', { off: busy }]}><div><p>{t('grabDepth')}</p><small>{t(`grabD${depth}` as Key)}</small></div>
    <Choice label={t('grabDepth')} value={depth} options={[0, 1, 2, 3].map((v) => ({ value: v, text: String(v) }))} onchange={(v) => { if (!busy) depth = v; }} /></div>
  {#if depth > 0}
    <div class={['line', { off: busy }]}><div><p>{t('grabBelow')}</p><small>{t('grabBelowH')}</small></div>
      <Switch on={below} label={t('grabBelow')} onchange={(v) => { if (!busy) below = v; }} /></div>
  {/if}

  {#if busy}
    <div class="count" role="status">
      <span><b class="dial">{store.grab?.files ?? 0}</b> {t('grabFiles')}</span>
      <span><b class="dial">{store.grab?.pages ?? 0}</b> {t('grabPages')}</span>
      <i class={{ calm: stopping }}></i>
    </div>
  {:else if failed}
    <p class="bad" role="alert">{failed === 'nothing' ? t('grabNone') : failed === 'link_expired' ? t('refused') : failed === 'login' ? t('grabLogin') : errorText(failed)}</p>
  {/if}

  {#snippet foot()}
    {#if busy}
      <button class="btn main" disabled={stopping} onclick={stop}>{t('grabStop')}</button>
    {:else}
      <button class="btn main" disabled={!good || !kinds.length} onclick={go}>{t('grabGo')}</button>
    {/if}
    <button class="btn quiet push" onclick={close}>{t('cancel')}</button>
  {/snippet}
</Dialog>

<style>
  .block { display: grid; gap: 5px; }
  .block span, legend { color: var(--ink-2); font-size: 12.5px; }
  fieldset { border: 0; padding: 0; display: flex; flex-wrap: wrap; gap: 6px; }
  legend { margin-block-end: 5px; padding: 0; }
  fieldset button { min-height: 32px; padding: 0 13px; border: 1px solid var(--seam-strong); border-radius: var(--r1); color: var(--ink-2); }
  fieldset button:hover { background: var(--hover); }
  fieldset .on { border-color: var(--ink-3); background: var(--cloud-high); color: var(--ink); font-weight: 600; }
  .line { display: flex; align-items: center; justify-content: space-between; gap: 24px; }
  .off { opacity: 0.5; }
  small { color: var(--ink-3); font-size: 12.5px; }
  .count { display: grid; grid-template-columns: auto 1fr; gap: 4px 22px; align-items: baseline; color: var(--ink-2); }
  .count b { font-size: 24px; font-weight: 600; color: var(--ink); }
  .count i { grid-column: 1 / -1; height: 3px; border-radius: 2px; background: linear-gradient(90deg, transparent, var(--bolt), transparent) 0 0 / 40% 100% no-repeat var(--well); animation: sweep 1.3s ease-in-out infinite alternate; }
  .count .calm { animation: none; background: var(--well); }
  @keyframes sweep { to { background-position: 100% 0; } }
  .bad { color: var(--ember); }
  .push { margin-inline-start: auto; }
</style>
