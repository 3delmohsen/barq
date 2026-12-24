<script lang="ts">
  import { onMount, type Snippet } from 'svelte';
  let { title, onclose, children, foot, width = 520 }: {
    title: string; onclose: () => void; children: Snippet; foot: Snippet; width?: number;
  } = $props();
  let box: HTMLDialogElement;
  onMount(() => {
    box.showModal();
    return () => box.close();
  });
</script>

<dialog bind:this={box} style:width="{width}px" aria-label={title} oncancel={(e) => { e.preventDefault(); onclose(); }}>
  <h2>{title}</h2>
  <div class="content">{@render children()}</div>
  <footer>{@render foot()}</footer>
</dialog>

<style>
  dialog { margin: auto; max-width: calc(100vw - 32px); max-height: calc(100vh - 48px); padding: 0; background: var(--cloud); color: var(--ink); border: 1px solid var(--seam-strong); border-radius: var(--r3); box-shadow: var(--lift); overflow: hidden; }
  dialog[open] { display: flex; flex-direction: column; animation: in 0.16s var(--ease); }
  dialog::backdrop { background: var(--veil); }
  h2 { font-size: 17px; font-weight: 700; padding: 18px 20px 4px; }
  .content { padding: 10px 20px 18px; overflow-y: auto; display: grid; grid-template-columns: minmax(0, 1fr); gap: 14px; }
  footer { display: flex; gap: 8px; padding: 12px 20px; border-block-start: 1px solid var(--seam); }
  @keyframes in { from { opacity: 0; transform: translateY(8px); } }
</style>
