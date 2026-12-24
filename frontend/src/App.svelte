<script lang="ts">
  import Bar from './ui/Bar.svelte';
  import Stage from './ui/Stage.svelte';
  import List from './ui/List.svelte';
  import SettingsPage from './ui/SettingsPage.svelte';
  import AddDialog from './ui/AddDialog.svelte';
  import ManyDialog from './ui/ManyDialog.svelte';
  import RelinkDialog from './ui/RelinkDialog.svelte';
  import GrabDialog from './ui/GrabDialog.svelte';
  import LoginDialog from './ui/LoginDialog.svelte';
  import PowerDialog from './ui/PowerDialog.svelte';
  import Toasts from './ui/Toasts.svelte';
  import { api } from './lib/api';
  import { attempt, dropTorrent, openAdd, remove, store, toast } from './lib/store.svelte';
  import { errorText } from './lib/i18n.svelte';

  let query = $state('');
  let bar: Bar;
  let list = $state<List>();

  const typing = (e: Event) => (e.target as HTMLElement)?.closest?.('input, textarea');

  function pasteText(text: string) {
    if (!openAdd(text) && text.trim()) toast({ text: errorText('bad_link'), detail: text.trim().slice(0, 80), bad: true });
  }

  function onpaste(e: ClipboardEvent) {
    if (typing(e) || store.dialog) return;
    e.preventDefault();
    pasteText(e.clipboardData?.getData('text') ?? '');
  }

  // The framework refuses files unless it may handle them itself. We come after it.
  function ondrag(e: DragEvent) {
    e.preventDefault();
    if (e.dataTransfer?.types.includes('Files')) e.dataTransfer.dropEffect = 'copy';
  }

  function ondrop(e: DragEvent) {
    e.preventDefault();
    const d = e.dataTransfer;
    const file = [...(d?.files ?? [])].find((f) => /\.torrent$/i.test(f.name));
    if (file) return void dropTorrent(file);
    if (d?.files.length) return void toast({ text: errorText('bt_bad'), detail: d.files[0].name, bad: true });
    openAdd(d?.getData('text/uri-list') || d?.getData('text') || '');
  }

  function onkeydown(e: KeyboardEvent) {
    if (store.dialog) return;
    const ctrl = e.ctrlKey || e.metaKey;
    if (ctrl && (e.code === 'KeyK' || e.code === 'KeyF')) {
      e.preventDefault();
      store.view = 'list';
      bar.focus();
      return;
    }
    if (typing(e) || store.view !== 'list') {
      if (e.key === 'Escape' && store.view === 'settings') store.view = 'list';
      return;
    }
    const sel = [...store.selected];
    if (ctrl && e.code === 'KeyA') {
      e.preventDefault();
      list?.selectAll();
    } else if (e.key === 'Escape') {
      store.selected.clear();
      query = '';
    } else if (e.key === 'Delete') {
      remove(sel, e.shiftKey);
    } else if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && !(e.target as HTMLElement).closest('[role=radiogroup]')) {
      e.preventDefault();
      list?.step(e.key === 'ArrowDown' ? 1 : -1, e.shiftKey);
    } else if (e.key === ' ' && sel.length && !(e.target as HTMLElement).closest('button')) {
      e.preventDefault();
      const moving = sel.filter((id) => ['running', 'queued', 'waiting'].includes(store.items.get(id)!.status));
      if (moving.length) void api.pause(moving);
      else void api.resume(sel);
    } else if (e.key === 'Enter' && sel.length === 1 && !(e.target as HTMLElement).closest('button')) {
      if (store.items.get(sel[0])?.status === 'done') void attempt(api.openFile(sel[0]));
    }
  }
</script>

<svelte:window {onpaste} {onkeydown} {ondrop} ondragenter={ondrag} ondragover={ondrag} />

<div class="app">
  <Bar bind:this={bar} bind:query onlink={pasteText} />
  {#if store.view === 'settings'}
    <SettingsPage />
  {:else}
    <Stage />
    <List bind:this={list} {query} />
  {/if}
</div>

{#if store.dialog?.kind === 'add'}
  {#key store.dialog}<AddDialog url={store.dialog.url} ask={store.dialog.ask} info={store.dialog.info} />{/key}
{:else if store.dialog?.kind === 'many'}
  {#key store.dialog}<ManyDialog text={store.dialog.text} page={store.dialog.page} />{/key}
{:else if store.dialog?.kind === 'relink'}
  <RelinkDialog id={store.dialog.id} />
{:else if store.dialog?.kind === 'grab'}
  <GrabDialog url={store.dialog.url} />
{:else if store.dialog?.kind === 'login'}
  <LoginDialog id={store.dialog.id} />
{/if}
{#if store.powerIn > 0}<PowerDialog />{/if}
<Toasts />

<style>
  .app { height: 100%; display: flex; flex-direction: column; }
</style>
