<script lang="ts">
  import Dialog from './Dialog.svelte';
  import { api, Oops } from '../lib/api';
  import { count, errorText, t } from '../lib/i18n.svelte';
  import { attempt, store, toast } from '../lib/store.svelte';

  let { text, page = '' }: { text: string; page?: string } = $props();
  // svelte-ignore state_referenced_locally
  let value = $state(text);
  let links = $state.raw<string[]>([]);
  let failed = $state('');
  let dir = $state('');
  let busy = $state(false);
  let turn = 0;

  $effect(() => {
    const now = value, mine = ++turn;
    const timer = setTimeout(async () => {
      try {
        const r = (await api.expand(now)) ?? [];
        if (mine === turn) { links = r; failed = ''; }
      } catch (e) {
        if (mine === turn) { links = []; failed = e instanceof Oops ? e.code : 'other'; }
      }
    }, 150);
    return () => clearTimeout(timer);
  });

  const close = () => { store.dialog = null; };
  async function add(later: boolean) {
    busy = true;
    const n = await attempt(api.addMany({ links, dir, page, later }));
    busy = false;
    if (n === undefined) return;
    close();
    toast({ text: t('addedMany'), detail: String(n) });
  }
  async function choose() {
    const p = await attempt(api.pickFolder(dir || store.settings.dir));
    if (p) dir = p;
  }
</script>

<Dialog title={t('manyTitle')} onclose={close} width={600}>
  <!-- svelte-ignore a11y_autofocus -->
  <textarea class="field" dir="ltr" rows="9" spellcheck="false" autofocus aria-label={t('link')} bind:value
    {@attach (e) => { if (text) { e.setSelectionRange(0, 0); e.scrollTop = 0; } }}></textarea>
  <p class="hint">{t('manyHint')}
    {#if !page}<button class="text" onclick={() => { store.dialog = { kind: 'grab', url: '' }; }}>{t('manyGrab')}</button>{/if}</p>
  <div class="line">
    {#if failed}<span class="bad">{errorText(failed)}</span>{:else}<span>{links.length ? count('links', links.length) : ''}</span>{/if}
    <button class="btn quiet" onclick={choose}><bdi dir="ltr">{dir || t('change') + ' ' + t('savedIn')}</bdi></button>
  </div>
  {#snippet foot()}
    <button class="btn main" disabled={!links.length || busy} onclick={() => add(false)}>{t('manyAdd')}</button>
    <button class="btn" disabled={!links.length || busy} onclick={() => add(true)}>{t('later')}</button>
    <button class="btn quiet push" onclick={close}>{t('cancel')}</button>
  {/snippet}
</Dialog>

<style>
  textarea { resize: vertical; white-space: pre; overflow: auto; font-size: 13px; }
  .hint { color: var(--ink-3); font-size: 12.5px; }
  .text { color: var(--bolt-text); }
  .text:hover { text-decoration: underline; }
  .line { display: flex; justify-content: space-between; align-items: center; min-height: 34px; }
  .bad { color: var(--ember); }
  .push { margin-inline-start: auto; }
</style>
